package handler

import (
	"context"
	"encoding/json"
	"log"
	"time"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type wikiFactAgent struct {
	TenantID        uint64 `gorm:"primaryKey;autoIncrement:false" json:"-"`
	KnowledgeBaseID string `gorm:"primaryKey" json:"-"`
	ModelID         string `json:"model_id"`
	Prompt          string `json:"prompt"`
	AutoCheck       bool   `json:"auto_check"`
	Daily           bool   `json:"daily"`
	Hour            int    `json:"hour"`
	AutoSince       int64  `json:"-"`
	DailySince      int64  `json:"-"`
	LeaseUntil      int64  `json:"-"`
}
type wikiFactAttempt struct {
	TenantID        uint64 `gorm:"primaryKey;autoIncrement:false"`
	KnowledgeBaseID string `gorm:"primaryKey"`
	PageID          string `gorm:"primaryKey"`
	Version         int
	Started         int64
	Origin, Problem string
}

func factConfig(db *gorm.DB, t uint64, k string) (wikiFactAgent, error) {
	a := wikiFactAgent{TenantID: t, KnowledgeBaseID: k, Hour: 14}
	err := db.Limit(1).Find(&a).Error
	return a, err
}
func (h *WikiPageHandler) FactAgent(c *gin.Context) {
	k, t, e := h.validateWikiKB(c)
	db := h.db.WithContext(c.Request.Context())
	var cfg routingSettings
	if e != nil || t == 0 || db.Where("tenant_id=?", t).Take(&cfg).Error != nil || (k != cfg.AdvisorID && k != cfg.MediaID) {
		revisionError(c, 403, "请先配置分流目标并启用 Wiki")
		return
	}
	a, e := factConfig(db, t, k)
	if e != nil {
		revisionError(c, 500, "读取核查配置失败")
		return
	}
	if c.Request.Method == "PUT" {
		var input wikiFactAgent
		if c.ShouldBindJSON(&input) != nil || input.Hour < 0 || input.Hour > 23 || len([]rune(input.Prompt)) > 4000 {
			revisionError(c, 400, "请检查时间和提示词")
			return
		}
		if input.ModelID != "" {
			models, err := h.models.ListModels(c.Request.Context())
			if err != nil || routingModel(models, input.ModelID) == nil {
				revisionError(c, 400, "请选择可用模型")
				return
			}
		}
		input.TenantID = t
		input.KnowledgeBaseID = k
		input.AutoSince = a.AutoSince
		input.DailySince = a.DailySince
		now := time.Now().Unix() + 1
		if input.AutoCheck && !a.AutoCheck {
			input.AutoSince = now
		}
		if input.Daily && (!a.Daily || input.Hour != a.Hour) {
			input.DailySince = now
		}
		if db.Clauses(clause.OnConflict{Columns: []clause.Column{{Name: "tenant_id"}, {Name: "knowledge_base_id"}}, DoUpdates: clause.AssignmentColumns([]string{"model_id", "prompt", "auto_check", "daily", "hour", "auto_since", "daily_since"})}).Create(&input).Error != nil {
			revisionError(c, 500, "保存失败")
			return
		}
		c.JSON(200, gin.H{"data": input})
		return
	}
	type row struct {
		Title, Slug, State, Actor string
		Version, RuleVersion      int
		CreatedAt                 time.Time
	}
	var runs []row
	var pending int64
	const latest = "NOT EXISTS (SELECT 1 FROM wiki_fact_reviews n WHERE n.tenant_id=r.tenant_id AND n.knowledge_base_id=r.knowledge_base_id AND n.page_id=r.page_id AND n.previous_id=r.id)"
	q := func() *gorm.DB {
		return db.Table("wiki_fact_reviews r").Joins("JOIN wiki_pages p ON p.id=r.page_id AND p.tenant_id=r.tenant_id AND p.knowledge_base_id=r.knowledge_base_id").Where("r.tenant_id=? AND r.knowledge_base_id=? AND p.deleted_at IS NULL AND p.status='published'", t, k)
	}
	// Count and paginate the same set. Most reviews are clear and never need
	// their page or citations loaded. Never count a stale snapshot as a conflict.
	var candidates []struct {
		types.WikiPage
		ReviewID    string
		Fingerprint string
	}
	if err := q().Where(latest).Where("r.rule_version=? AND r.version=p.version AND r.state IN ('wiki','source') AND p.page_type NOT IN ('index','log')", factRuleVersion).
		Select("p.*,r.id AS review_id,r.fingerprint").Scan(&candidates).Error; err != nil {
		revisionError(c, 500, "读取待处理事项失败")
		return
	}
	currentIDs := []string{}
	for _, item := range candidates {
		snapshot, err := factSources(db, &item.WikiPage)
		if err == nil && snapshot.fingerprint() == item.Fingerprint {
			currentIDs = append(currentIDs, item.ReviewID)
		}
	}
	pending = int64(len(currentIDs))
	query := q()
	if c.Query("pending") == "1" {
		query = query.Where("r.id IN ?", currentIDs)
	}
	offset := 0
	if c.Query("offset") != "" {
		var params struct {
			Offset int `form:"offset"`
		}
		if c.ShouldBindQuery(&params) != nil || params.Offset < 0 {
			revisionError(c, 400, "分页错误")
			return
		}
		offset = params.Offset
	}
	if query.Select("p.title,p.slug,r.version,r.rule_version,r.state,r.actor,r.created_at").Order("r.created_at DESC,r.id").Offset(offset).Limit(31).Scan(&runs).Error != nil {
		revisionError(c, 500, "读取记录失败")
		return
	}
	var failures []struct {
		Title, Slug, Problem, Origin string
		Started                      int64
	}
	if db.Table("wiki_fact_attempts a").Joins("JOIN wiki_pages p ON p.id=a.page_id AND p.tenant_id=a.tenant_id AND p.knowledge_base_id=a.knowledge_base_id").Where("a.tenant_id=? AND a.knowledge_base_id=? AND p.deleted_at IS NULL AND p.status='published' AND a.problem<>'' AND a.version=p.version", t, k).Select("p.title,p.slug,a.problem,a.origin,a.started").Order("a.started DESC").Limit(20).Scan(&failures).Error != nil {
		revisionError(c, 500, "读取异常失败")
		return
	}
	c.JSON(200, gin.H{"data": gin.H{"config": a, "runs": runs[:min(30, len(runs))], "more": len(runs) > 30, "pending": pending, "failures": failures}})
}

func factSweep(a wikiFactAgent, now time.Time) int64 {
	local := now.In(time.FixedZone("Asia/Shanghai", 8*3600))
	start := time.Date(local.Year(), local.Month(), local.Day(), a.Hour, 0, 0, 0, local.Location())
	if start.After(local) {
		start = start.AddDate(0, 0, -1)
	}
	if !a.Daily || start.Unix() < a.DailySince {
		return 0
	}
	return start.Unix()
}

type factCandidate struct {
	ID, Slug  string
	Version   int
	UpdatedAt time.Time
}

func nextFactPage(db *gorm.DB, a wikiFactAgent, now time.Time) (factCandidate, string) {
	var p factCandidate
	query, sweep := factQueue(db, a, now)
	if query == nil {
		return p, ""
	}
	if query.Order("COALESCE(a.started,0),p.updated_at,p.id").Limit(1).Scan(&p).Error != nil || p.ID == "" {
		return p, ""
	}
	if a.AutoCheck && p.UpdatedAt.Unix() >= max(a.AutoSince, sweep) {
		return p, "incremental"
	}
	return p, "daily"
}
func factQueue(db *gorm.DB, a wikiFactAgent, now time.Time) (*gorm.DB, int64) {
	sweep := factSweep(a, now)
	if sweep == 0 && !a.AutoCheck {
		return nil, 0
	}
	// Revisit the oldest eligible page first. A long daily sweep continues across days.
	query := db.Table("wiki_pages p").Select("p.id,p.slug,p.version,p.updated_at").
		Joins("LEFT JOIN wiki_fact_attempts a ON a.tenant_id=p.tenant_id AND a.knowledge_base_id=p.knowledge_base_id AND a.page_id=p.id AND a.version=p.version").
		Where("p.tenant_id=? AND p.knowledge_base_id=? AND p.deleted_at IS NULL AND p.status='published' AND p.page_type NOT IN ('index','log')", a.TenantID, a.KnowledgeBaseID).
		Where("p.updated_at<=?", now.Add(-time.Minute).UTC()).
		Where("NOT EXISTS (SELECT 1 FROM wiki_fact_reviews r WHERE r.page_id=p.id AND r.tenant_id=p.tenant_id AND r.knowledge_base_id=p.knowledge_base_id AND r.version=p.version AND (r.created_at>=? OR r.state IN ('wiki','source','applied') OR r.rule_version<?) AND NOT EXISTS (SELECT 1 FROM wiki_fact_reviews n WHERE n.previous_id=r.id AND n.tenant_id=r.tenant_id AND n.page_id=r.page_id))", time.Unix(sweep, 0).UTC(), factRuleVersion)
	if sweep == 0 {
		query = query.Where("p.updated_at>=? AND a.page_id IS NULL", time.Unix(a.AutoSince, 0).UTC())
	} else {
		query = query.Where("a.page_id IS NULL OR a.started<?", sweep)
		if !a.AutoCheck {
			query = query.Where("p.updated_at<=?", time.Unix(sweep, 0).UTC())
		} else {
			query = query.Where("p.updated_at<=? OR p.updated_at>=?", time.Unix(sweep, 0).UTC(), time.Unix(a.AutoSince, 0).UTC())
			query = query.Order(clause.OrderBy{Expression: clause.Expr{SQL: "CASE WHEN a.page_id IS NULL AND p.updated_at>=? THEN 0 ELSE 1 END,COALESCE(a.started,0),p.updated_at,p.id", Vars: []interface{}{time.Unix(a.AutoSince, 0).UTC()}}})
		}
	}
	return query, sweep
}
func (h *WikiPageHandler) factLoop() {
	for {
		time.Sleep(15 * time.Second)
		h.factTick()
	}
}
func (h *WikiPageHandler) factTick() {
	defer func() {
		if recover() != nil {
			log.Print("wiki fact check interrupted; lease will expire")
		}
	}()
	var agents []wikiFactAgent
	if h.db.Where("(auto_check OR daily) AND lease_until<=?", time.Now().Unix()).Order("lease_until").Find(&agents).Error != nil {
		return
	}
	for _, a := range agents {
		now := time.Now()
		token := now.Unix() + 240
		if h.db.Model(&a).Where("lease_until<=? AND (auto_check OR daily) AND auto_since=? AND daily_since=? AND auto_check=? AND daily=?", now.Unix(), a.AutoSince, a.DailySince, a.AutoCheck, a.Daily).Update("lease_until", token).RowsAffected != 1 {
			continue
		}
		h.runFactAgent(a, now)
		h.db.Model(&a).Where("lease_until=?", token).Update("lease_until", time.Now().Unix())
	}
}
func (h *WikiPageHandler) runFactAgent(a wikiFactAgent, now time.Time) {
	t, k := a.TenantID, a.KnowledgeBaseID
	parent, finish, ok := beginBusiness(context.Background(), h.db, t, "fact")
	if !ok {
		return
	}
	defer finish()
	ctx, cancel := context.WithTimeout(types.WithExecutionTenant(parent, t), 190*time.Second)
	defer cancel()
	db := h.db.WithContext(ctx)
	var cfg routingSettings
	if db.Where("tenant_id=?", t).Take(&cfg).Error != nil || (cfg.AdvisorID != k && cfg.MediaID != k) {
		return
	}
	kb, err := h.kbService.GetKnowledgeBaseByID(ctx, k)
	if err != nil || kb == nil || kb.TenantID != t || !kb.IsWikiEnabled() {
		return
	}
	p, kind := nextFactPage(db, a, now)
	if kind == "" {
		return
	}
	page, err := h.wikiService.GetPageBySlug(ctx, k, p.Slug)
	if err != nil || page == nil || page.ID != p.ID || page.Version != p.Version || page.TenantID != t || page.KnowledgeBaseID != k || page.Status != "published" {
		return
	}
	var last wikiFactReview
	var prior factPayload
	if db.Where("tenant_id=? AND knowledge_base_id=? AND page_id=?", t, k, p.ID).Order("created_at DESC").Limit(1).Find(&last).Error != nil || (last.ID != "" && json.Unmarshal([]byte(last.Payload), &prior) != nil) {
		return
	}
	attempt := wikiFactAttempt{t, k, p.ID, p.Version, now.Unix(), kind, ""}
	s, err := factSources(db, page)
	if err != nil {
		attempt.Problem = err.Error()
	} else {
		entry := wikiFactReview{ID: uuid.NewString(), TenantID: t, KnowledgeBaseID: k, PageID: p.ID, PreviousID: last.ID, Actor: kind, Version: p.Version, Fingerprint: s.fingerprint()}
		_, attempt.Problem = h.runFactCheck(ctx, page, a, last, prior, s, &entry)
	}
	if parent.Err() == nil {
		h.db.Clauses(clause.OnConflict{UpdateAll: true}).Create(&attempt)
	}
}
