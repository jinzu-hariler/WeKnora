package handler

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type libraryShare struct {
	SourceTenantID uint64
	OrganizationID string
	OriginMemberID string
	CreatedBy      string
	CreatedAt      time.Time
}

func (libraryShare) TableName() string { return "document_library_shares" }

type libraryPath struct {
	OrganizationID string              `json:"organization_id"`
	Organization   string              `json:"organization"`
	Role           types.OrgMemberRole `json:"role"`
}
type libraryGrant struct {
	Source uint64              `json:"id,string"`
	Name   string              `json:"name"`
	Role   types.OrgMemberRole `json:"role"`
	Paths  []libraryPath       `json:"paths"`
	via    string
}

const libraryScopeKey = "documentLibrary.scope"

func sharedLibrary(c *gin.Context) *libraryGrant {
	v, _ := c.Get(libraryScopeKey)
	g, _ := v.(*libraryGrant)
	return g
}
func libraryViewer(c *gin.Context) bool {
	return sharedLibrary(c) != nil && !libraryEditor(c)
}
func libraryApprover(c *gin.Context) bool {
	if g := sharedLibrary(c); g != nil {
		return g.Role == types.OrgRoleAdmin
	}
	return routingAdmin(c)
}

func libraryInteractive(c *gin.Context, caller types.Caller) bool {
	ctx := c.Request.Context()
	p, ok := types.PrincipalFromContext(ctx)
	_, machine := types.TenantAPIKeyScopeFromContext(ctx)
	return ok && !machine && !types.IsAutomationRead(ctx) && p.Type == types.PrincipalWebUser && p.ActingVia == "" && p.ID == caller.UserID &&
		types.PrincipalAuthSourceFromContext(ctx) == types.AuthSourceWeb && caller.TenantID != 0 && caller.TenantID == documentLibraryTenant(c) && caller.Role.IsValid()
}

// Keep a binding tied to the origin membership. Leaving and rejoining
// cannot silently re-enable a previous grant. Membership and account roles
// are read live, including when a deferred operation is resumed.
func librarySources(db *gorm.DB, caller types.Caller, owner uint64, lock bool) ([]libraryGrant, error) {
	var rows []struct {
		Source                             uint64
		Name, OrganizationID, Organization string
		Role                               types.OrgMemberRole
		MemberRole                         types.TenantRole
	}
	q := db.Table("document_library_shares s").
		Select("s.source_tenant_id AS source, t.name, s.organization_id, o.name AS organization, dst.role, m.role AS member_role").
		Joins("JOIN organizations o ON o.id=s.organization_id AND o.deleted_at IS NULL").
		Joins("JOIN tenants t ON t.id=s.source_tenant_id AND t.deleted_at IS NULL AND t.status='active'").
		Joins("JOIN organization_tenant_members src ON src.id=s.origin_member_id AND src.organization_id=o.id AND src.tenant_id=t.id AND src.role IN ('admin','editor')").
		Joins("JOIN organization_tenant_members dst ON dst.organization_id=o.id AND dst.tenant_id=?", caller.TenantID).
		Joins("JOIN tenants b ON b.id=dst.tenant_id AND b.deleted_at IS NULL AND b.status='active'").
		Joins("JOIN tenant_members m ON m.tenant_id=b.id AND m.user_id=? AND m.status='active' AND m.deleted_at IS NULL", caller.UserID).
		Joins("JOIN users u ON u.id=m.user_id AND u.is_active=? AND u.deleted_at IS NULL", true).
		Where("t.id<>?", caller.TenantID)
	if owner != 0 {
		q = q.Where("t.id=?", owner)
	}
	if lock {
		q = q.Clauses(clause.Locking{Strength: "SHARE"})
	}
	if err := q.Order("t.name,t.id,o.name,o.id").Find(&rows).Error; err != nil {
		return nil, err
	}
	out := []libraryGrant{}
	for _, r := range rows {
		if !r.Role.IsValid() || !r.MemberRole.IsValid() || !caller.Role.IsValid() {
			continue
		}
		if !caller.Role.HasPermission(types.TenantRoleContributor) || !r.MemberRole.HasPermission(types.TenantRoleContributor) {
			r.Role = types.OrgRoleViewer
		}
		if len(out) == 0 || out[len(out)-1].Source != r.Source {
			out = append(out, libraryGrant{Source: r.Source, Name: r.Name})
		}
		g := &out[len(out)-1]
		g.Paths = append(g.Paths, libraryPath{r.OrganizationID, r.Organization, r.Role})
		if g.Role == "" || !g.Role.HasPermission(r.Role) {
			g.Role = r.Role
			g.via = r.OrganizationID
		}
	}
	return out, nil
}

var errLibraryRevoked = errors.New("文档库共享权限已变更，请刷新后重试")

func recheckLibrary(c *gin.Context, db *gorm.DB, role types.OrgMemberRole) error {
	g := sharedLibrary(c)
	if g == nil {
		return nil
	}
	rows, err := librarySources(db, types.CallerFromContext(c.Request.Context()), g.Source, true)
	if err != nil {
		return err
	}
	if len(rows) != 1 || !rows[0].Role.HasPermission(role) {
		return errLibraryRevoked
	}
	// The actual path used at commit may differ from the initial grant.
	g.via = rows[0].via
	return nil
}

type libraryEvent struct {
	ID                                      string
	TenantID, CallerTenantID                uint64
	UserID, OrganizationID, Action, Targets string
	Status                                  int
	CreatedAt                               time.Time
}

func (libraryEvent) TableName() string { return "document_library_events" }

type libraryTarget struct {
	ID      string `json:"id"`
	Version int    `json:"version,omitempty"`
}

func libraryAuditTarget(c *gin.Context, id string, n int) {
	if id != "" {
		c.Set("documentLibrary.targets", []libraryTarget{{id, n}})
	}
}
func (h *DocumentLibraryHandler) auditLibrary(c *gin.Context, caller types.Caller, owner uint64, route string) {
	if h.db == nil {
		return
	}
	org := c.GetString("documentLibrary.org")
	if g := sharedLibrary(c); g != nil {
		org = g.via
	}
	targets, _ := c.Get("documentLibrary.targets")
	raw, _ := json.Marshal(targets)
	event := libraryEvent{ID: uuid.NewString(), TenantID: owner, CallerTenantID: caller.TenantID, UserID: caller.UserID, OrganizationID: org,
		Action: c.Request.Method + " " + route + c.GetString("documentLibrary.action"), Targets: string(raw), Status: c.Writer.Status(), CreatedAt: time.Now().UTC()}
	if err := h.db.WithContext(context.WithoutCancel(c.Request.Context())).Create(&event).Error; err != nil {
		log.Printf("library audit failed: event=%s", event.ID)
	}
}

// Only these operations can target another library. New endpoints, master
// knowledge bases, agent settings and re-sharing stay local by default.
func libraryRequiredRole(method, path string) types.OrgMemberRole {
	switch method + " " + path {
	case "GET ", "GET /:id/versions", "GET /:id/versions/:version/text", "GET /:id/links":
		return types.OrgRoleViewer
	case "POST /:id/versions/:version/retry-sync", "POST /:id/versions/:version/approve":
		return types.OrgRoleAdmin
	case "POST ", "POST /manage", "POST /candidates", "POST /conflicts", "POST /pending", "GET /pending", "GET /pending/:pending/download",
		"POST /pending/:pending/check", "POST /pending/:pending/skip", "POST /pending/:pending/confirm", "POST /:id/versions",
		"POST /:id/versions/:version/reparse", "POST /:id/versions/:version/restore", "GET /:id/versions/:version/download", "POST /:id/links":
		return types.OrgRoleEditor
	}
	return ""
}

// LibraryScope treats library_id as a selector, never as a credential.
// Preserve the login session in gin and authorize the original caller.
func (h *DocumentLibraryHandler) LibraryScope(c *gin.Context) {
	_, route, ok := strings.Cut(c.FullPath(), "/document-library")
	query, err := url.ParseQuery(c.Request.URL.RawQuery)
	if !ok || err != nil {
		c.Abort()
		revisionError(c, 400, "文档库参数无效")
		return
	}
	ids, shared := query["library_id"]
	caller := types.CallerFromContext(c.Request.Context())
	owner := caller.TenantID
	if shared {
		owner = 0
		if len(ids) == 1 {
			owner, _ = strconv.ParseUint(ids[0], 10, 63)
		}
	}
	if shared || route == "/shares" || (c.Request.Method != "GET" && !strings.HasPrefix(route, "/master/") && libraryInteractive(c, caller)) {
		n, _ := strconv.Atoi(c.Param("version"))
		libraryAuditTarget(c, c.Param("id")+c.Param("pending"), n)
		defer h.auditLibrary(c, caller, owner, route)
	}
	if !shared && route != "/shares" {
		c.Next()
		return
	}
	c.Header("Cache-Control", "no-store")
	deny := func() { c.Abort(); revisionError(c, 403, errLibraryRevoked.Error()) }
	if !libraryInteractive(c, caller) {
		deny()
		return
	}
	if !shared {
		c.Next()
		return
	}
	min := libraryRequiredRole(c.Request.Method, route)
	if owner == 0 || owner == caller.TenantID || !min.IsValid() {
		deny()
		return
	}
	ctx := c.Request.Context()
	grants, err := librarySources(h.db.WithContext(ctx), caller, owner, false)
	if err != nil || len(grants) != 1 || !grants[0].Role.HasPermission(min) {
		deny()
		return
	}
	ctx = types.WithExecutionTenant(ctx, owner)
	tenant, err := h.tenantService.GetTenantByID(ctx, owner)
	if err != nil || tenant == nil || tenant.ID != owner {
		deny()
		return
	}
	c.Set(libraryScopeKey, &grants[0])
	c.Request = c.Request.WithContext(context.WithValue(ctx, types.TenantInfoContextKey, tenant))
	c.Next()
}

type libraryOrganization struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Bound bool   `json:"bound"`
}

func libraryOwner(db *gorm.DB, caller types.Caller, lock bool) bool {
	if !caller.Role.HasPermission(types.TenantRoleAdmin) {
		return false
	}
	var row struct{ Role types.TenantRole }
	q := db.Table("tenant_members m").Select("m.role").
		Joins("JOIN tenants t ON t.id=m.tenant_id AND t.status='active' AND t.deleted_at IS NULL").
		Joins("JOIN users u ON u.id=m.user_id AND u.is_active=? AND u.deleted_at IS NULL", true).
		Where("m.tenant_id=? AND m.user_id=? AND m.status='active' AND m.deleted_at IS NULL", caller.TenantID, caller.UserID)
	if lock {
		q = q.Clauses(clause.Locking{Strength: "SHARE"})
	}
	return q.Take(&row).Error == nil && row.Role.HasPermission(types.TenantRoleAdmin)
}
func (h *DocumentLibraryHandler) LibraryShares(c *gin.Context) {
	caller := types.CallerFromContext(c.Request.Context())
	db := h.db.WithContext(c.Request.Context())
	if sharedLibrary(c) != nil || !libraryInteractive(c, caller) {
		revisionError(c, 403, "无权访问共享设置")
		return
	}
	sources, err := librarySources(db, caller, 0, false)
	if err != nil {
		revisionError(c, 500, "共享来源读取失败")
		return
	}
	canShare := libraryOwner(db, caller, false)
	orgs := []libraryOrganization{}
	if canShare {
		err = db.Table("organization_tenant_members m").Select("o.id,o.name,s.source_tenant_id IS NOT NULL AS bound").
			Joins("JOIN organizations o ON o.id=m.organization_id AND o.deleted_at IS NULL").
			Joins("LEFT JOIN document_library_shares s ON s.organization_id=o.id AND s.source_tenant_id=m.tenant_id AND s.origin_member_id=m.id").
			Where("m.tenant_id=? AND (m.role IN ('admin','editor') OR s.source_tenant_id IS NOT NULL)", caller.TenantID).Order("o.name,o.id").Find(&orgs).Error
		if err != nil {
			revisionError(c, 500, "共享空间读取失败")
			return
		}
	}
	c.JSON(200, gin.H{"success": true, "data": gin.H{"sources": sources, "can_share": canShare, "organizations": orgs}})
}

func (h *DocumentLibraryHandler) SetLibraryShare(c *gin.Context) {
	caller := types.CallerFromContext(c.Request.Context())
	var req struct {
		Organization string `json:"organization_id" binding:"required,max=36"`
		Enabled      *bool  `json:"enabled" binding:"required"`
		Confirmation string `json:"confirmation"`
	}
	if sharedLibrary(c) != nil || !libraryInteractive(c, caller) || !caller.Role.HasPermission(types.TenantRoleAdmin) {
		revisionError(c, 403, "仅主空间管理员可管理共享")
		return
	}
	if c.ShouldBindJSON(&req) != nil || req.Confirmation != "WHOLE_LIBRARY" {
		revisionError(c, 400, "请确认整库共享范围")
		return
	}
	c.Set("documentLibrary.org", req.Organization)
	action := " revoke"
	if *req.Enabled {
		action = " grant"
	}
	c.Set("documentLibrary.action", action)
	err := h.db.WithContext(c.Request.Context()).Transaction(func(tx *gorm.DB) error {
		if !libraryOwner(tx, caller, true) {
			return errLibraryRevoked
		}
		if !*req.Enabled {
			return tx.Where("source_tenant_id=? AND organization_id=?", caller.TenantID, req.Organization).Delete(&libraryShare{}).Error
		}
		var member struct{ ID string }
		err := tx.Table("organization_tenant_members m").Select("m.id").
			Joins("JOIN organizations o ON o.id=m.organization_id AND o.deleted_at IS NULL").
			Where("m.tenant_id=? AND m.organization_id=? AND m.role IN ('admin','editor')", caller.TenantID, req.Organization).
			Clauses(clause.Locking{Strength: "SHARE"}).Take(&member).Error
		if err != nil {
			return errLibraryRevoked
		}
		grant := libraryShare{SourceTenantID: caller.TenantID, OrganizationID: req.Organization, OriginMemberID: member.ID, CreatedBy: caller.UserID, CreatedAt: time.Now().UTC()}
		return tx.Clauses(clause.OnConflict{Columns: []clause.Column{{Name: "source_tenant_id"}, {Name: "organization_id"}}, DoUpdates: clause.AssignmentColumns([]string{"origin_member_id", "created_by", "created_at"})}).Create(&grant).Error
	})
	if errors.Is(err, errLibraryRevoked) {
		revisionError(c, 403, err.Error())
		return
	}
	if err != nil {
		revisionError(c, 500, "更新共享失败")
		return
	}
	c.JSON(200, gin.H{"success": true})
}

// A library grant is independent of direct KB shares. Never send KB
// settings, credentials or the names of other linked targets.
type libraryKB struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Writable bool   `json:"writable"`
}

func (h *DocumentLibraryHandler) libraryKBs(c *gin.Context) map[string]libraryKB {
	g := sharedLibrary(c)
	if g == nil || h.kbShares == nil {
		return nil
	}
	ctx := c.Request.Context()
	caller := types.CallerFromContext(ctx)
	shares, err := h.kbShares.ListSharedKnowledgeBases(types.WithExecutionTenant(ctx, caller.TenantID), caller.TenantID, caller.Role)
	if err != nil {
		return nil
	}
	allowed := map[string]libraryKB{}
	for _, s := range shares {
		if s == nil || s.KnowledgeBase == nil || s.SourceTenantID != g.Source || !s.Permission.IsValid() {
			continue
		}
		kb := s.KnowledgeBase
		if kb.TenantID != g.Source || kb.Type != types.KnowledgeBaseTypeDocument {
			continue
		}
		allowed[kb.ID] = libraryKB{ID: kb.ID, Name: kb.Name, Writable: libraryEditor(c) && s.Permission.HasPermission(types.OrgRoleEditor)}
	}
	return allowed
}
