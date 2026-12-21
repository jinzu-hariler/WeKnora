package masterversion

import (
	"context"
	"errors"
	"sort"
	"time"

	"gorm.io/gorm"
)

var ErrScheduled = errors.New("请先取消定时生效安排")

func (h History) trashed() bool {
	if len(h.Events) == 0 {
		return false
	}
	a := h.Events[len(h.Events)-1].Action
	return a == "trash" || a == "purge"
}

// Reuse the append-only log. The latest action determines whether the whole
// family is in the bin; no knowledge, storage, tag or index rows are deleted.
const inBin = `EXISTS (SELECT 1 FROM master_decisions d
 WHERE d.tenant_id=r.tenant_id AND d.kb_id=r.kb_id AND d.family_id=r.family_id
 AND d.action IN ('trash','purge') AND NOT EXISTS (SELECT 1 FROM master_decisions n
 WHERE n.tenant_id=d.tenant_id AND n.kb_id=d.kb_id AND n.family_id=d.family_id AND n.seq>d.seq))`

func OutsideTrash(q *gorm.DB) *gorm.DB {
	return q.Where(`NOT EXISTS (SELECT 1 FROM master_revisions r WHERE r.knowledge_id=knowledges.id
 AND r.tenant_id=knowledges.tenant_id AND r.kb_id=knowledges.knowledge_base_id AND ` + inBin + ")")
}

type BinVersion struct {
	FamilyID   string    `json:"-"`
	Version    int       `json:"version"`
	FileName   string    `json:"file_name"`
	FileSize   int64     `json:"file_size"`
	CreatedAt  time.Time `json:"created_at"`
	FolderPath string    `json:"folder_path"`
}
type BinEntry struct {
	DeletedBy string       `json:"deleted_by,omitempty"`
	Purging   bool         `json:"purging,omitempty"`
	Details   []BinVersion `json:"details,omitempty" gorm:"-"`
	FamilyID  string       `json:"family_id" binding:"required,max=36"`
	FileName  string       `json:"file_name"`
	Versions  int          `json:"versions" binding:"min=1"`
	Seq       int          `json:"seq" binding:"min=0"`
	DeletedAt *time.Time   `json:"deleted_at,omitempty"`
}

// With IDs return a confirmation preview, without IDs return the recycle bin.
func BinEntries(db *gorm.DB, tenant uint64, kb string, ids []string) ([]BinEntry, error) {
	q := db.Table("master_revisions AS r").Where("r.tenant_id=? AND r.kb_id=? AND r.version=1", tenant, kb)
	if len(ids) > 0 {
		var selected []Revision
		if err := db.Where("tenant_id=? AND kb_id=? AND knowledge_id IN ?", tenant, kb, ids).Find(&selected).Error; err != nil {
			return nil, err
		}
		if len(selected) != len(ids) {
			return nil, ErrConflict
		}
		families := make([]string, 0, len(ids))
		for _, row := range selected {
			families = append(families, row.FamilyID)
		}
		q = q.Where("r.family_id IN ?", families)
	} else {
		q = q.Where(inBin).Where(`EXISTS (SELECT 1 FROM master_revisions v JOIN knowledges k ON k.id=v.knowledge_id AND k.tenant_id=v.tenant_id AND k.knowledge_base_id=v.kb_id WHERE v.tenant_id=r.tenant_id AND v.kb_id=r.kb_id AND v.family_id=r.family_id AND k.deleted_at IS NULL)`)
	}
	var out []BinEntry
	err := q.Joins(`LEFT JOIN master_decisions d ON d.tenant_id=r.tenant_id AND d.kb_id=r.kb_id AND d.family_id=r.family_id AND d.seq=(SELECT MAX(s.seq) FROM master_decisions s WHERE s.tenant_id=r.tenant_id AND s.kb_id=r.kb_id AND s.family_id=r.family_id)`).
		Select(`r.family_id,r.file_name,COALESCE(d.seq,0) AS seq,d.created_at AS deleted_at,d.actor AS deleted_by,(COALESCE(d.action,'')='purge') AS purging,
 (SELECT COUNT(*) FROM master_revisions v WHERE v.tenant_id=r.tenant_id AND v.kb_id=r.kb_id AND v.family_id=r.family_id) AS versions`).
		Order("d.created_at DESC,r.family_id").Scan(&out).Error
	if len(ids) > 0 {
		for i := range out {
			out[i].DeletedAt = nil
		}
	}
	if err != nil || len(out) == 0 || len(ids) > 0 {
		return out, err
	}
	var versions []BinVersion
	err = db.Table("master_revisions AS r").Select("r.family_id,r.version,r.file_name,r.file_size,r.created_at,k.folder_path").
		Joins("JOIN knowledges k ON k.id=r.knowledge_id AND k.tenant_id=r.tenant_id AND k.knowledge_base_id=r.kb_id").
		Where("r.tenant_id=? AND r.kb_id=? AND "+inBin, tenant, kb).Order("r.version DESC").Scan(&versions).Error
	byID := make(map[string][]BinVersion)
	for _, v := range versions {
		byID[v.FamilyID] = append(byID[v.FamilyID], v)
	}
	for i := range out {
		out[i].Details = byID[out[i].FamilyID]
	}
	return out, err
}

// Lock families in a stable order, and reject the entire batch if anything
// changed between preview and confirmation (including a new draft).
func ChangeBin(db *gorm.DB, tenant uint64, kb, actor string, items []BinEntry, restore bool) error {
	if len(items) == 0 || len(items) > 200 || actor == "" {
		return ErrConflict
	}
	sort.Slice(items, func(i, j int) bool { return items[i].FamilyID < items[j].FamilyID })
	return db.Transaction(func(tx *gorm.DB) error {
		for _, item := range items {
			h, err := loadHistory(tx, tenant, kb, item.FamilyID, true)
			if err != nil {
				return err
			}
			if h.FamilyID != item.FamilyID || len(h.Versions) == 0 || len(h.Events) != item.Seq || len(h.Versions) != item.Versions || h.trashed() != restore {
				return ErrConflict
			}
			if restore && h.Events[len(h.Events)-1].Action != "trash" {
				return ErrConflict
			}
			if h.Scheduled != 0 {
				return ErrScheduled
			}
			var found int64
			if err := tx.Table("knowledges AS k").Joins("JOIN master_revisions r ON r.knowledge_id=k.id AND r.tenant_id=k.tenant_id AND r.kb_id=k.knowledge_base_id AND r.file_hash=k.file_hash").
				Where("r.tenant_id=? AND r.kb_id=? AND r.family_id=? AND k.deleted_at IS NULL AND k.parse_status <> 'deleting'", tenant, kb, h.FamilyID).Count(&found).Error; err != nil {
				return err
			}
			if found != int64(item.Versions) {
				return ErrConflict
			}
			action := "trash"
			if restore {
				action = "restore"
			}
			now := time.Now().UTC()
			event := Decision{Scope: h.Scope, Seq: item.Seq + 1, Version: max(1, h.Current), Action: action, Actor: actor, CreatedAt: now, EffectiveAt: now}
			if err := tx.Create(&event).Error; err != nil {
				return err
			}
		}
		return nil
	})
}

// DeletedIDs is scoped to the page, never to a name or a file hash.
func DeletedIDs(db *gorm.DB, ids []string) (map[string]bool, error) {
	result := map[string]bool{}
	if len(ids) == 0 {
		return result, nil
	}
	var matches []string
	err := db.Table("master_revisions AS r").Joins("JOIN knowledges k ON k.id=r.knowledge_id AND k.tenant_id=r.tenant_id AND k.knowledge_base_id=r.kb_id").Where("r.knowledge_id IN ? AND "+inBin, ids).Pluck("r.knowledge_id", &matches).Error
	for _, id := range matches {
		result[id] = true
	}
	return result, err
}

type purgeKey struct{}

func IsPurge(ctx context.Context, id, kb string) bool {
	allowed, _ := ctx.Value(purgeKey{}).(map[string]string)
	return kb != "" && allowed[id] == kb
}

// Reserve the exact snapshot before invoking the normal knowledge cleanup.
// A failed or interrupted cleanup stays non-restorable and can be retried.
func Purge(ctx context.Context, db *gorm.DB, tenant uint64, kb, actor string, items []BinEntry, remove func(context.Context, []string) error) error {
	if len(items) == 0 || len(items) > 200 || actor == "" {
		return ErrConflict
	}
	sort.Slice(items, func(i, j int) bool { return items[i].FamilyID < items[j].FamilyID })
	allowed := map[string]string{}
	var ids []string
	err := db.Transaction(func(tx *gorm.DB) error {
		for _, item := range items {
			h, err := loadHistory(tx, tenant, kb, item.FamilyID, true)
			if err != nil {
				return err
			}
			if h.FamilyID != item.FamilyID || !h.trashed() || len(h.Events) != item.Seq || len(h.Versions) != item.Versions {
				return ErrConflict
			}
			last := h.Events[item.Seq-1]
			retry := last.Action == "purge"
			if retry && time.Since(last.CreatedAt) < 15*time.Minute {
				return ErrConflict
			}
			var rows []string
			if err := tx.Table("knowledges AS k").Joins("JOIN master_revisions r ON r.knowledge_id=k.id AND r.tenant_id=k.tenant_id AND r.kb_id=k.knowledge_base_id AND r.file_hash=k.file_hash").
				Where("r.tenant_id=? AND r.kb_id=? AND r.family_id=? AND k.deleted_at IS NULL AND k.type='file'", tenant, kb, h.FamilyID).Pluck("k.id", &rows).Error; err != nil {
				return err
			}
			if len(rows) != item.Versions {
				return ErrConflict
			}
			for _, id := range rows {
				allowed[id] = kb
				ids = append(ids, id)
			}
			now := time.Now().UTC()
			if err := tx.Create(&Decision{Scope: h.Scope, Seq: item.Seq + 1, Version: last.Version, Action: "purge", Actor: actor, CreatedAt: now, EffectiveAt: now}).Error; err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	return remove(context.WithValue(ctx, purgeKey{}, allowed), ids)
}
