package handler

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const (
	defaultPrompt      = "分别独立判断两种用途，允许同时属于两类或均不属于。不能判断时保守打分。"
	defaultAdvisorRule = "可复用的行业事实、市场研究、方法、标准、案例、营销教程、趋势。纯产品报价表不属于此类。"
	defaultMediaRule   = "某一明确媒体、平台或资源可提供的具体广告点位、产品、受众流量、报价套餐或商业合作条件。泛泛讲定价、举例、仅提到媒体名称不算。"
)

func (cfg routingSettings) defaults() routingSettings {
	if cfg.Prompt == "" {
		cfg.Prompt = defaultPrompt
	}
	if cfg.AdvisorRule == "" {
		cfg.AdvisorRule = defaultAdvisorRule
	}
	if cfg.MediaRule == "" {
		cfg.MediaRule = defaultMediaRule
	}
	if cfg.Threshold == 0 {
		cfg.Threshold = 90
	}
	return cfg
}

func routingAdmin(c *gin.Context) bool {
	return sharedLibrary(c) == nil && libraryEditor(c) && types.CallerFromContext(c.Request.Context()).Role.HasPermission(types.TenantRoleAdmin)
}

func (h *DocumentLibraryHandler) routingSettings(c *gin.Context) routingSettings {
	tenant := documentLibraryTenant(c)
	if h.models == nil || tenant == 0 {
		return routingSettings{}
	}
	db := h.db.WithContext(c.Request.Context())
	var cfg routingSettings
	if db.Where("tenant_id=?", tenant).Limit(1).Find(&cfg).Error != nil {
		return routingSettings{}
	}
	var bases []struct{ ID, Name string }
	q := db.Table("knowledge_bases").Select("id,name").Where("tenant_id=? AND type='document' AND is_temporary=false AND deleted_at IS NULL", tenant)
	if cfg.Mode == "" {
		q = q.Where("name IN ?", []string{"Advisor 知识库", "媒体信息点位库"})
	} else {
		q = q.Where("id IN ?", []string{cfg.AdvisorID, cfg.MediaID})
	}
	if q.Scan(&bases).Error != nil || len(bases) != 2 {
		return routingSettings{}
	}
	if cfg.Mode == "" {
		cfg.Mode = "recommend"
		cfg.TenantID = tenant
		for _, kb := range bases {
			if kb.Name == "Advisor 知识库" {
				cfg.AdvisorID = kb.ID
			}
			if kb.Name == "媒体信息点位库" {
				cfg.MediaID = kb.ID
			}
		}
	}
	if cfg.AdvisorID == "" || cfg.MediaID == "" || cfg.AdvisorID == cfg.MediaID {
		return routingSettings{}
	}
	return cfg.defaults()
}

func routingModel(models []*types.Model, id string) *types.Model {
	if id == "" {
		return types.PickUtilityModel(models)
	}
	for _, m := range models {
		if m != nil && m.ID == id && m.Type == types.ModelTypeKnowledgeQA && m.Status == types.ModelStatusActive {
			return m
		}
	}
	return nil
}
func (h *DocumentLibraryHandler) SetRouting(c *gin.Context) {
	if !routingAdmin(c) {
		revisionError(c, 403, "仅管理员可设置智能分类")
		return
	}
	var req routingSettings
	if c.ShouldBindJSON(&req) != nil || (req.Mode != "manual" && req.Mode != "recommend" && req.Mode != "auto") {
		revisionError(c, 400, "请选择分类模式")
		return
	}
	req.TenantID = documentLibraryTenant(c)
	req.Prompt = strings.TrimSpace(req.Prompt)
	req.AdvisorRule = strings.TrimSpace(req.AdvisorRule)
	req.MediaRule = strings.TrimSpace(req.MediaRule)
	req = req.defaults()
	if req.Threshold < 70 || req.Threshold > 100 || len([]rune(req.Prompt)) > 4000 || len([]rune(req.AdvisorRule)) > 2000 || len([]rune(req.MediaRule)) > 2000 {
		revisionError(c, 400, "请检查提示词长度和自动关联阈值")
		return
	}
	db := h.db.WithContext(c.Request.Context())
	ids := []string{req.AdvisorID, req.MediaID}
	var count int64
	if req.AdvisorID == req.MediaID || db.Table("knowledge_bases").Where("tenant_id=? AND type='document' AND is_temporary=false AND deleted_at IS NULL AND id IN ?", req.TenantID, ids).Count(&count).Error != nil || count != 2 {
		revisionError(c, 409, "请选择当前空间两个不同的文档知识库")
		return
	}
	for _, id := range ids {
		if _, err := h.linkWriteContext(c, id); err != nil {
			revisionError(c, 403, "无权使用目标知识库")
			return
		}
	}
	if req.ModelID != "" && req.Mode != "manual" {
		models, err := h.models.ListModels(c.Request.Context())
		if err != nil || routingModel(models, req.ModelID) == nil {
			revisionError(c, 400, "请选择可用的对话模型")
			return
		}
	}
	if err := db.Clauses(clause.OnConflict{Columns: []clause.Column{{Name: "tenant_id"}}, UpdateAll: true}).Create(&req).Error; err != nil {
		revisionError(c, 500, "分类设置保存失败")
		return
	}
	c.JSON(200, gin.H{"success": true, "data": req})
}

type RoutingRun struct {
	DueAt          int64  `json:"-" gorm:"default:-1"`
	CallerTenantID uint64 `json:"-"`
	Actor          string `json:"-"`
	AutoLink       bool   `json:"-"`
	ID             string `json:"id" gorm:"primaryKey"`
	TenantID       uint64 `json:"-"`
	DocumentID     string `json:"document_id"`
	Version        int    `json:"version"`
	Kind           string `json:"kind"`
	Model          string `json:"model"`
	Started        int64  `json:"started"`
	Result         string `json:"-"`
}

func (RoutingRun) TableName() string { return "document_library_route_runs" }

func (h *DocumentLibraryHandler) GetRoutingAgent(c *gin.Context) {
	if !routingAdmin(c) {
		revisionError(c, 403, "仅管理员可查看分流配置")
		return
	}
	tenant := documentLibraryTenant(c)
	ctx := c.Request.Context()
	db := h.db.WithContext(ctx)
	cfg := h.routingSettings(c)
	if cfg.Mode == "" {
		cfg = routingSettings{TenantID: tenant, Mode: "manual"}.defaults()
	}
	type choice struct {
		ID   string `json:"id"`
		Name string `json:"name"`
	}
	var bases []choice
	if db.Table("knowledge_bases").Select("id,name").Where("tenant_id=? AND type='document' AND is_temporary=false AND deleted_at IS NULL", tenant).Order("name").Scan(&bases).Error != nil {
		revisionError(c, 500, "知识库读取失败")
		return
	}
	models, err := h.models.ListModels(ctx)
	if err != nil {
		revisionError(c, 500, "模型读取失败")
		return
	}
	options := []choice{}
	for _, m := range models {
		if m != nil && m.Type == types.ModelTypeKnowledgeQA && m.Status == types.ModelStatusActive {
			name := m.DisplayName
			if name == "" {
				name = m.Name
			}
			options = append(options, choice{m.ID, name})
		}
	}
	fallback := ""
	if m := types.PickUtilityModel(models); m != nil {
		fallback = m.Name
	}
	type entry struct {
		RoutingRun
		Title   string      `json:"title"`
		Outcome routeResult `json:"outcome" gorm:"-"`
	}
	offset, _ := strconv.Atoi(c.Query("offset"))
	if offset < 0 {
		offset = 0
	}
	var rows []entry
	if db.Table("document_library_route_runs AS r").Select("r.*, d.title").Joins("JOIN document_library_documents d ON d.id=r.document_id AND d.tenant_id=r.tenant_id").Where("r.tenant_id=? AND d.recycled_at IS NULL", tenant).Order("r.started DESC,r.id DESC").Offset(offset).Limit(31).Scan(&rows).Error != nil {
		revisionError(c, 500, "执行记录读取失败")
		return
	}
	more := len(rows) > 30
	if more {
		rows = rows[:30]
	}
	for i := range rows {
		rows[i].Outcome = decodeRoute(rows[i].Result)
	}
	var counts []struct{ Routing string }
	if db.Model(&types.DocumentLibraryDocument{}).Select("routing").Where("tenant_id=? AND recycled_at IS NULL AND routing<>'' AND current_version=effective_version", tenant).Scan(&counts).Error != nil {
		revisionError(c, 500, "分类进度读取失败")
		return
	}
	progress := map[string]int{"queued": 0, "running": 0, "ready": 0, "failed": 0}
	for _, row := range counts {
		r := decodeRoute(row.Routing)
		switch {
		case r.State == "running" && r.Queued:
			progress["queued"]++
		case r.State == "running":
			progress["running"]++
		case r.State == "failed":
			progress["failed"]++
		case r.classified():
			progress["ready"]++
		}
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "data": gin.H{"progress": progress, "config": cfg, "models": options, "fallback": fallback, "bases": bases, "runs": rows, "more": more}})
}

// Never re-send an already classified revision to the model, even on rollback.
func cachedRoute(db *gorm.DB, v types.DocumentLibraryVersion) (routeResult, error) {
	var results []string
	q := db.Table("document_library_route_runs AS r").Joins("JOIN document_library_versions v ON v.document_id=r.document_id AND v.version=r.version AND v.tenant_id=r.tenant_id").
		Where("r.tenant_id=? AND r.document_id=? AND (r.version=? OR (?<>'' AND v.content_hash=?) OR (?<>'' AND v.file_hash=?))", v.TenantID, v.DocumentID, v.Version, v.ContentHash, v.ContentHash, v.FileHash, v.FileHash)
	if err := q.Order("r.started DESC").Pluck("r.result", &results).Error; err != nil {
		return routeResult{}, err
	}
	for _, s := range results {
		r := decodeRoute(s)
		if r.classified() {
			return r, nil
		}
	}
	return routeResult{}, nil
}
func (r routeResult) classified() bool {
	return r.State == "ready" || r.State == "link_failed" || r.State == "dismissed"
}
func routeFailure(err error) string {
	if errors.Is(err, context.DeadlineExceeded) {
		return "timeout"
	}
	var failure *routingError
	if errors.As(err, &failure) {
		return failure.code
	}
	return "model_request"
}

type routingError struct{ code string }

func (e *routingError) Error() string { return e.code }

func (h *DocumentLibraryHandler) finishRoute(v types.DocumentLibraryVersion, token string, result routeResult, model string) {
	now := time.Now().Unix()
	due := int64(-1)
	var active routeResult
	_ = json.Unmarshal([]byte(token), &active)
	result.Attempt = active.Attempt
	result.Finished = now
	if result.Error == "timeout" && active.Attempt > 0 && active.Attempt < 3 {
		result = active
		result.Queued = true
		result.Started = now
		due = now + int64(15*active.Attempt)
	}
	_ = h.db.Transaction(func(tx *gorm.DB) error {
		update := routeDoc(tx, v, token).UpdateColumn("routing", result.encode())
		if update.Error != nil {
			return update.Error
		}
		if update.RowsAffected == 0 {
			due = -1
			result.Queued = false
			result.State = "cancelled"
			result.Error = "stale"
		}
		return tx.Model(&RoutingRun{}).Where("tenant_id=? AND id=? AND result=?", v.TenantID, result.Job, token).Updates(map[string]any{"due_at": due, "result": result.encode(), "model": model}).Error
	})
}
