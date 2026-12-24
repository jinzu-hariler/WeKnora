package handler

import (
	"context"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"slices"
	"sync"
	"time"
)

type businessAgentControl struct {
	TenantID uint64 `gorm:"primaryKey;autoIncrement:false"`
	Agent    string `gorm:"primaryKey"`
	State    string
}
type businessKey struct {
	tenant uint64
	agent  string
}

var businessNames = []string{"routing", "media", "fact"}

// Local workers share cancellation handles. Only scheduling policy is durable.
var businessMu sync.Mutex
var businessJobs = map[businessKey]map[context.Context]context.CancelFunc{}

func beginBusiness(parent context.Context, db *gorm.DB, t uint64, name string) (context.Context, func(), bool) {
	businessMu.Lock()
	defer businessMu.Unlock()
	var rule businessAgentControl
	if db.WithContext(parent).Where("tenant_id=? AND agent=?", t, name).Limit(1).Find(&rule).Error != nil || (rule.State != "" && rule.State != "running") {
		return nil, nil, false
	}
	key := businessKey{t, name}
	ctx, cancel := context.WithCancel(parent)
	if businessJobs[key] == nil {
		businessJobs[key] = map[context.Context]context.CancelFunc{}
	}
	businessJobs[key][ctx] = cancel
	return ctx, func() {
		cancel()
		businessMu.Lock()
		defer businessMu.Unlock()
		delete(businessJobs[key], ctx)
		if len(businessJobs[key]) == 0 {
			delete(businessJobs, key)
		}
	}, true
}
func setBusiness(db *gorm.DB, t uint64, names []string, state string) error {
	businessMu.Lock()
	defer businessMu.Unlock()
	rows := []businessAgentControl{}
	for _, name := range names {
		rows = append(rows, businessAgentControl{t, name, state})
	}
	if err := db.Clauses(clause.OnConflict{UpdateAll: true}).Create(&rows).Error; err != nil {
		return err
	}
	if state == "stopped" {
		for _, name := range names {
			for _, cancel := range businessJobs[businessKey{t, name}] {
				cancel()
			}
		}
	}
	return nil
}

type businessStatus struct {
	State   string `json:"state"`
	Running int64  `json:"running"`
	Queued  int64  `json:"queued"`
	Failed  int64  `json:"failed"`
	Held    int64  `json:"held"`
}

func (h *DocumentLibraryHandler) BusinessAgents(c *gin.Context) {
	t := documentLibraryTenant(c)
	if t == 0 || !routingAdmin(c) {
		c.AbortWithStatus(403)
		return
	}
	c.Header("Cache-Control", "private, no-store")
	db := h.db.WithContext(c.Request.Context())
	if c.Request.Method == "PUT" {
		var req struct{ Agent, State string }
		if c.ShouldBindJSON(&req) != nil {
			c.AbortWithStatus(400)
			return
		}
		if req.Agent == "media" && req.State == "release_held" {
			mt, k := mediaScope()
			if mt != t || k == "" || h.routingSettings(c).MediaID != k {
				c.AbortWithStatus(403)
				return
			}
			live := mediaQuery(db, t, k).Select("v.id,l.knowledge_id")
			err := db.Transaction(func(tx *gorm.DB) error {
				for _, field := range []string{"retry_at", "web_until"} {
					if err := tx.Table("document_media_exports").Where("tenant_id=? AND "+field+"=? AND (version_id,knowledge_id) IN (?)", t, 253402300799, live).UpdateColumn(field, 0).Error; err != nil {
						return err
					}
				}
				return nil
			})
			if err != nil {
				c.AbortWithStatus(500)
				return
			}
			c.JSON(200, gin.H{"success": true})
			return
		}
		if (req.Agent != "all" && !slices.Contains(businessNames, req.Agent)) || !slices.Contains([]string{"running", "paused", "stopped"}, req.State) {
			c.AbortWithStatus(400)
			return
		}
		names := []string{req.Agent}
		if req.Agent == "all" {
			names = businessNames
		}
		if setBusiness(db, t, names, req.State) != nil {
			c.AbortWithStatus(500)
			return
		}
		c.JSON(200, gin.H{"success": true})
		return
	}
	out := map[string]*businessStatus{}
	var controls []businessAgentControl
	if db.Where("tenant_id=?", t).Find(&controls).Error != nil {
		c.AbortWithStatus(500)
		return
	}
	businessMu.Lock()
	for _, name := range businessNames {
		out[name] = &businessStatus{State: "running", Running: int64(len(businessJobs[businessKey{t, name}]))}
	}
	businessMu.Unlock()
	for _, r := range controls {
		if s := out[r.Agent]; s != nil {
			s.State = r.State
		}
	}
	var docs []struct{ Routing string }
	if db.Table("document_library_documents").Select("routing").Where("tenant_id=? AND recycled_at IS NULL AND current_version=effective_version AND routing<>''", t).Scan(&docs).Error != nil {
		c.AbortWithStatus(500)
		return
	}
	for _, d := range docs {
		switch decodeRoute(d.Routing).State {
		case "running":
			out["routing"].Queued++
		case "failed", "link_failed":
			out["routing"].Failed++
		}
	}
	cfg := h.routingSettings(c)
	if mt, k := mediaScope(); mt == t && k != "" && k == cfg.MediaID {
		var rows []struct {
			State, WebState   string
			RetryAt, WebUntil int64
			WebPending        bool
		}
		a, err := h.mediaConfig(t)
		if err != nil || mediaQuery(db, t, k).Select("CASE WHEN e.state='review' AND e.problem='no_records' AND e.attempts=1 THEN 'queued' ELSE COALESCE(e.state,'queued') END AS state,e.web_state,e.retry_at,e.web_until,e.payload<>'' AS web_pending").Scan(&rows).Error != nil {
			c.AbortWithStatus(500)
			return
		}
		s := out["media"]
		for _, r := range rows {
			switch r.State {
			case "queued", "running":
				if r.RetryAt == 253402300799 {
					s.Held++
				} else {
					s.Queued++
				}
			case "failed":
				s.Failed++
			}
			if a.ProviderID != "" && r.WebPending && r.State != "queued" && r.State != "running" {
				switch r.WebState {
				case "", "queued", "running":
					if r.WebUntil == 253402300799 {
						s.Held++
					} else {
						s.Queued++
					}
				case "error":
					s.Failed++
				}
			}
		}
	}
	for _, k := range []string{cfg.MediaID, cfg.AdvisorID} {
		if k == "" {
			continue
		}
		a, err := factConfig(db, t, k)
		if err != nil {
			c.AbortWithStatus(500)
			return
		}
		var n int64
		if q, _ := factQueue(db, a, time.Now()); q != nil {
			if q.Select("p.id").Count(&n).Error != nil {
				c.AbortWithStatus(500)
				return
			}
			out["fact"].Queued += n
		}
		if db.Table("wiki_fact_attempts f").Joins("JOIN wiki_pages p ON p.id=f.page_id AND p.tenant_id=f.tenant_id AND p.version=f.version AND p.deleted_at IS NULL").Where("f.tenant_id=? AND f.knowledge_base_id=? AND f.problem<>''", t, k).Count(&n).Error != nil {
			c.AbortWithStatus(500)
			return
		}
		out["fact"].Failed += n
	}
	for _, s := range out {
		s.Queued = max(0, s.Queued-s.Running)
	}
	c.JSON(200, gin.H{"success": true, "data": out})
}
