package handler

import (
	"context"
	"encoding/json"
	"log"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"gorm.io/gorm/clause"
)

type mediaAgent struct {
	TenantID   uint64 `json:"-" gorm:"primaryKey"`
	Enabled    bool   `json:"enabled"`
	ModelID    string `json:"model_id"`
	Prompt     string `json:"prompt"`
	ProviderID string `json:"provider_id"`
}

func (mediaAgent) TableName() string { return "document_media_agents" }
func (h *DocumentLibraryHandler) mediaConfig(t uint64) (mediaAgent, error) {
	a := mediaAgent{Enabled: true}
	err := h.db.Where("tenant_id=?", t).Limit(1).Find(&a).Error
	return a, err
}
func (h *DocumentLibraryHandler) agentAccess(c *gin.Context) bool {
	t, k := mediaScope()
	if !routingAdmin(c) || t == 0 || k == "" || documentLibraryTenant(c) != t || c.Param("kb") != k || h.routingSettings(c).MediaID != k {
		c.AbortWithStatus(403)
		return false
	}
	c.Header("Cache-Control", "private, no-store")
	return true
}

type mediaRun struct {
	ID          string `json:"id"`
	TenantID    uint64 `json:"-"`
	KnowledgeID string `json:"-"`
	VersionID   string `json:"-"`
	Started     int64  `json:"started"`
	ElapsedMS   int64  `json:"elapsed_ms"`
	ModelID     string `json:"model_id"`
	Kind        string `json:"kind"`
	Problem     string `json:"problem"`
	SearchState string `json:"search_state"`
}

func (mediaRun) TableName() string { return "document_media_runs" }
func (h *DocumentLibraryHandler) GetMediaAgent(c *gin.Context) {
	if !h.agentAccess(c) {
		return
	}
	t := documentLibraryTenant(c)
	a, err := h.mediaConfig(t)
	var providers []struct {
		ID   string `json:"id"`
		Name string `json:"name"`
	}
	var runs []struct {
		MediaRunFields mediaRun `gorm:"embedded" json:"run"`
		FileName       string   `json:"file_name"`
		Version        int      `json:"version"`
	}
	db := h.db.WithContext(c.Request.Context())
	if err != nil || db.Table("web_search_providers").Select("id,name").Where("tenant_id=? AND deleted_at IS NULL", t).Order("name").Scan(&providers).Error != nil ||
		mediaQuery(db, t, c.Param("kb")).Joins("JOIN document_media_runs mr ON mr.tenant_id=v.tenant_id AND mr.version_id=v.id AND mr.knowledge_id=l.knowledge_id").Select("mr.*,v.file_name,v.version").Order("mr.started desc").Limit(50).Scan(&runs).Error != nil {
		revisionError(c, 500, "媒体配置或日志读取失败")
		return
	}
	c.JSON(200, gin.H{"success": true, "data": gin.H{"config": a, "providers": providers, "runs": runs}})
}

func (h *DocumentLibraryHandler) SetMediaAgent(c *gin.Context) {
	if !h.agentAccess(c) {
		return
	}
	var a mediaAgent
	if c.ShouldBindJSON(&a) != nil || len([]rune(a.Prompt)) > 4000 {
		revisionError(c, 400, "请检查配置长度")
		return
	}
	a.TenantID = documentLibraryTenant(c)
	a.ProviderID = strings.TrimSpace(a.ProviderID)
	ctx := c.Request.Context()
	if a.Enabled && a.ModelID != "" {
		models, err := h.models.ListModels(ctx)
		if err != nil || routingModel(models, a.ModelID) == nil {
			revisionError(c, 400, "模型不可用")
			return
		}
	}
	if a.ProviderID != "" && a.Enabled {
		var count int64
		if h.db.Table("web_search_providers").Where("tenant_id=? AND id=? AND deleted_at IS NULL", a.TenantID, a.ProviderID).Count(&count).Error != nil || count != 1 {
			revisionError(c, 400, "请选择本空间有效的搜索服务")
			return
		}
	}
	if h.db.Clauses(clause.OnConflict{UpdateAll: true}).Create(&a).Error != nil {
		revisionError(c, 500, "配置保存失败")
		return
	}
	c.JSON(200, gin.H{"success": true, "data": a})
}
func (h *DocumentLibraryHandler) TestMediaAgent(c *gin.Context) {
	if !h.agentAccess(c) {
		return
	}
	q := mediaRequest(c, h.db)
	if q == nil {
		return
	}
	var v mediaSource
	if q.Select(mediaFields).Take(&v).Error != nil {
		c.Status(404)
		return
	}
	cfg, err := h.mediaConfig(v.TenantID)
	if err != nil {
		c.Status(500)
		return
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 4*time.Minute)
	defer cancel()
	payload, problem := h.runMedia(mediaContext(ctx, v.TenantID), v, cfg, "test")
	var data map[string]any
	if payload != "" {
		_ = json.Unmarshal([]byte(payload), &data)
	}
	c.JSON(200, gin.H{"success": true, "data": gin.H{"preview": deliveryPreview(mediaDeliveries(data, mediaDirectory(v.TenantID))), "problem": problem}})
}

func (h *DocumentLibraryHandler) runMedia(c *gin.Context, v mediaSource, a mediaAgent, kind string) (string, string) {
	v.ModelID = a.ModelID
	start := time.Now()
	payload, problem := h.extractMedia(c, v, a, kind == "test")
	search := "off"
	if a.ProviderID != "" && payload != "" {
		if kind == "test" {
			v.Payload = payload
			payload, search = h.enrichMedia(c, v, a)
		} else {
			search = "queued"
		}
	}
	if c.Request.Context().Err() == context.Canceled {
		return "", "cancelled"
	}
	run := mediaRun{uuid.NewString(), v.TenantID, v.KnowledgeID, v.ID, start.Unix(), time.Since(start).Milliseconds(), v.ModelID, kind, problem, search}
	if h.db.Create(&run).Error != nil {
		log.Print("media agent log write failed")
	}
	return payload, problem
}
