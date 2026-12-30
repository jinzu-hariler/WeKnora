package handler

import (
	"context"
	"encoding/json"
	"net/http"
	"time"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/gin-gonic/gin"
)

// Never retain an upload request while waiting for a slot. The run and
// document must still agree on the exact task and the effective version.
func (h *DocumentLibraryHandler) routeLoop() {
	for {
		if len(h.routingSlots) < cap(h.routingSlots) {
			var runs []RoutingRun
			err := h.db.Table("document_library_route_runs r").Select("r.*").
				Joins("JOIN document_library_documents d ON d.id=r.document_id AND d.tenant_id=r.tenant_id AND d.routing=r.result AND d.current_version=r.version AND d.effective_version=r.version AND d.recycled_at IS NULL").
				Where("NOT EXISTS (SELECT 1 FROM business_agent_controls c WHERE c.tenant_id=r.tenant_id AND c.agent='routing' AND c.state<>'running')").
				Where("r.due_at>=0 AND r.due_at<=?", time.Now().Unix()).Order("r.due_at,r.started,r.id").Limit(cap(h.routingSlots)).Scan(&runs).Error
			if err == nil {
				for _, run := range runs {
					select {
					case h.routingSlots <- struct{}{}:
						go func(run RoutingRun) { defer func() { <-h.routingSlots }(); h.resumeRoute(run) }(run)
					default:
					}
				}
			}
		}
		time.Sleep(2 * time.Second)
	}
}

func (h *DocumentLibraryHandler) resumeRoute(run RoutingRun) {
	var pending routeResult
	if json.Unmarshal([]byte(run.Result), &pending) != nil || pending.State != "running" || pending.Job != run.ID {
		return
	}
	ctx, cancel := context.WithTimeout(types.WithExecutionTenant(context.Background(), run.TenantID), routeDeadline)
	defer cancel()
	db := h.db.WithContext(ctx)
	var v types.DocumentLibraryVersion
	if db.Where("tenant_id=? AND document_id=? AND version=?", run.TenantID, run.DocumentID, run.Version).Take(&v).Error != nil {
		return
	}
	actorTenant := run.TenantID
	if run.CallerTenantID != 0 {
		actorTenant = run.CallerTenantID
	}
	var member struct{ Role types.TenantRole }
	q := db.Table("tenant_members m").Select("m.role").Joins("JOIN users u ON u.id=m.user_id AND u.is_active=? AND u.deleted_at IS NULL", true).
		Where("m.tenant_id=? AND m.user_id=? AND m.status=? AND m.deleted_at IS NULL", actorTenant, run.Actor, types.TenantMemberStatusActive).Limit(1).Scan(&member)
	if q.Error != nil {
		return
	}
	caller := types.Caller{TenantID: actorTenant, UserID: run.Actor, Role: member.Role}
	var grant *libraryGrant
	if run.CallerTenantID != 0 {
		grants, err := librarySources(db, caller, run.TenantID, false)
		if err != nil {
			return
		}
		if len(grants) == 1 && grants[0].Role.HasPermission(types.OrgRoleEditor) && run.Kind == "upload" {
			grant = &grants[0]
		}
	}
	if (run.CallerTenantID != 0 && grant == nil) || !member.Role.HasPermission(types.TenantRoleContributor) || v.ParseStatus != "ready" || v.EffectiveAt == nil || (run.Kind == "test" && !member.Role.HasPermission(types.TenantRoleAdmin)) {
		pending.Queued = false
		pending.State = "cancelled"
		pending.Error = "stale"
		h.finishRoute(v, run.Result, pending, "")
		return
	}
	tenant, err := h.tenantService.GetTenantByID(ctx, run.TenantID)
	if err != nil || tenant == nil {
		return
	}
	ctx = types.WithCaller(ctx, caller)
	ctx = context.WithValue(ctx, types.UserIDContextKey, run.Actor)
	ctx = context.WithValue(ctx, types.TenantRoleContextKey, member.Role)
	ctx = context.WithValue(ctx, types.TenantInfoContextKey, tenant)
	req, _ := http.NewRequestWithContext(ctx, http.MethodPost, "/document-library/routing", nil)
	task := &gin.Context{Request: req}
	task.Set(types.UserIDContextKey.String(), run.Actor)
	task.Set(types.TenantIDContextKey.String(), actorTenant)
	if grant != nil {
		task.Set(libraryScopeKey, grant)
	}
	h.executeRoute(task, run, h.routingSettings(task), v)
}
