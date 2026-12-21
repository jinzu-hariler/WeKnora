// Package masterversion keeps the archive and its manual release log separate
// from ingestion. A scheduled decision is evaluated at read time, even after a restart.
package masterversion

import (
	"errors"
	"strings"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type Scope struct {
	TenantID uint64 `json:"-"`
	KBID     string `json:"-"`
	FamilyID string `json:"family_id"`
}

type Revision struct {
	Scope       `gorm:"embedded"`
	KnowledgeID string    `json:"knowledge_id" gorm:"primaryKey"`
	Version     int       `json:"version"`
	PreviousID  string    `json:"previous_id"`
	FileName    string    `json:"file_name"`
	FileHash    string    `json:"file_hash"`
	FileSize    int64     `json:"file_size"`
	Actor       string    `json:"actor"`
	Note        string    `json:"note"`
	CreatedAt   time.Time `json:"created_at"`
}

func (Revision) TableName() string { return "master_revisions" }

type Decision struct {
	Scope       `gorm:"embedded"`
	Seq         int       `json:"seq"`
	Version     int       `json:"version"`
	Action      string    `json:"action"`
	Actor       string    `json:"actor"`
	Reason      string    `json:"reason"`
	CreatedAt   time.Time `json:"created_at"`
	EffectiveAt time.Time `json:"effective_at"`
}

func (Decision) TableName() string { return "master_decisions" }

type History struct {
	Scope
	Versions  []Revision   `json:"versions"`
	Events    []Decision   `json:"events"`
	Current   int          `json:"current"`
	Scheduled int          `json:"scheduled"`
	Released  map[int]bool `json:"released"`
}

var ErrConflict = errors.New("版本记录已变化，请刷新后重试")

func (s Scope) query(db *gorm.DB) *gorm.DB {
	return db.Where("tenant_id = ? AND kb_id = ? AND family_id = ?", s.TenantID, s.KBID, s.FamilyID)
}

// Only the latest scheduled action can be pending. A cancellation appends an
// immediate reaffirmation of the current release, preserving the audit trail.
func (h *History) Resolve(now time.Time) {
	h.Current, h.Scheduled = 0, 0
	h.Released = make(map[int]bool)
	for i, d := range h.Events {
		if i+1 < len(h.Events) && h.Events[i+1].CreatedAt.Before(d.EffectiveAt) {
			continue
		}
		// A cancellation supersedes the scheduled event, even if V1
		// has never been released. It cannot itself release a version.
		if d.Action == "cancel" || d.Action == "trash" || d.Action == "purge" || d.Action == "restore" {
			continue
		}
		if d.EffectiveAt.After(now) {
			h.Scheduled = d.Version
			continue
		}
		h.Current = d.Version
		h.Released[d.Version] = true
	}
}

func Load(db *gorm.DB, tenant uint64, kb, id string, lock bool) (History, error) {
	h, err := loadHistory(db, tenant, kb, id, lock)
	if err == nil && h.trashed() {
		return History{}, ErrConflict
	}
	return h, err
}

func loadHistory(db *gorm.DB, tenant uint64, kb, id string, lock bool) (History, error) {
	h := History{Scope: Scope{tenant, kb, id}}
	var rev Revision
	q := db.Where("tenant_id=? AND kb_id=? AND knowledge_id=?", tenant, kb, id).Limit(1).Find(&rev)
	if q.Error != nil {
		return h, q.Error
	}
	if q.RowsAffected > 0 {
		h.FamilyID = rev.FamilyID
	}
	if lock {
		var root Revision
		if err := h.query(db).Clauses(clause.Locking{Strength: "UPDATE"}).Where("version=1").Take(&root).Error; err != nil {
			return h, err
		}
	}
	if err := h.query(db).Order("version").Find(&h.Versions).Error; err != nil {
		return h, err
	}
	if err := h.query(db).Order("seq").Find(&h.Events).Error; err != nil {
		return h, err
	}
	h.Resolve(time.Now())
	return h, nil
}

type Command struct {
	Action      string     `json:"action"`
	Version     int        `json:"version"`
	ExpectedSeq int        `json:"expected_seq"`
	Reason      string     `json:"reason"`
	EffectiveAt *time.Time `json:"effective_at"`
}

func (h History) Decide(cmd Command, actor string, now time.Time) (Decision, error) {
	h.Resolve(now)
	d := Decision{Scope: h.Scope, Seq: len(h.Events) + 1, Version: cmd.Version, Action: cmd.Action, Actor: actor,
		Reason: strings.TrimSpace(cmd.Reason), CreatedAt: now, EffectiveAt: now}
	if actor == "" || cmd.ExpectedSeq != len(h.Events) || cmd.Version < 1 || cmd.Version > len(h.Versions) {
		return d, ErrConflict
	}
	if len([]rune(d.Reason)) > 500 {
		return d, errors.New("说明最多 500 字")
	}
	if cmd.Action == "cancel" {
		target := h.Current
		if target == 0 {
			target = h.Scheduled
		}
		if h.Scheduled == 0 || cmd.Version != target {
			return d, ErrConflict
		}
		return d, nil
	}
	if h.Scheduled != 0 {
		return d, errors.New("请先取消已有的定时生效安排")
	}
	if cmd.Version == h.Current {
		return d, ErrConflict
	}
	switch cmd.Action {
	case "approve":
		if h.Released[cmd.Version] {
			return d, ErrConflict
		}
		if cmd.EffectiveAt != nil {
			if !cmd.EffectiveAt.After(now) {
				return d, errors.New("定时生效时间必须晚于当前时间")
			}
			d.EffectiveAt = cmd.EffectiveAt.UTC()
		}
	case "rollback":
		if !h.Released[cmd.Version] || cmd.EffectiveAt != nil || d.Reason == "" {
			return d, errors.New("仅可恢复已生效过的版本，请填写回滚原因")
		}
	default:
		return d, ErrConflict
	}
	return d, nil
}

type Status struct {
	Version     int        `json:"version"`
	State       string     `json:"state"`
	EffectiveAt *time.Time `json:"effective_at,omitempty"`
}

// Statuses returns only requested rows. Resolve the log once per family, not per file.
func Statuses(db *gorm.DB, tenant uint64, kb string, ids []string, now time.Time) (map[string]Status, error) {
	out := make(map[string]Status)
	var rows []Revision
	if err := db.Select("knowledge_id", "family_id", "version").Where("tenant_id=? AND kb_id=? AND knowledge_id IN ?", tenant, kb, ids).Find(&rows).Error; err != nil || len(rows) == 0 {
		return out, err
	}
	families := make(map[string]*History)
	var keys []string
	for _, r := range rows {
		if families[r.FamilyID] == nil {
			families[r.FamilyID] = &History{}
			keys = append(keys, r.FamilyID)
		}
	}
	var events []Decision
	if err := db.Select("family_id", "version", "action", "created_at", "effective_at").Where("tenant_id=? AND kb_id=? AND family_id IN ?", tenant, kb, keys).Order("seq").Find(&events).Error; err != nil {
		return nil, err
	}
	for _, e := range events {
		h := families[e.FamilyID]
		h.Events = append(h.Events, e)
	}
	for _, h := range families {
		h.Resolve(now)
	}
	for _, r := range rows {
		h := families[r.FamilyID]
		st := Status{Version: r.Version, State: "pending"}
		switch {
		case h.Current == r.Version:
			st.State = "current"
		case h.Scheduled == r.Version:
			st.State = "scheduled"
		case h.Released[r.Version]:
			st.State = "past"
		}
		if h.Scheduled != 0 {
			st.EffectiveAt = &h.Events[len(h.Events)-1].EffectiveAt
		}
		out[r.KnowledgeID] = st
	}
	return out, nil
}
