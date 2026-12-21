package masterversion

import (
	"strings"
	"time"

	"gorm.io/gorm"
)

// AutomationView projects the event log at a single instant, before filtering,
// counting or pagination. Enrollment uses its recorded effective time.
// Approval and rollback use the decision time even for an old original.
// Tag edits must not requeue an already released revision.
func AutomationView(db *gorm.DB, model any, pinned string, now time.Time) *gorm.DB {
	stmt := &gorm.Statement{DB: db}
	if err := stmt.Parse(model); err != nil {
		db.AddError(err)
		return db
	}
	fields := make([]string, 0, len(stmt.Schema.DBNames))
	for _, name := range stmt.Schema.DBNames {
		if name == "updated_at" {
			fields = append(fields, "CASE WHEN k.source LIKE 'master-release:%' THEN k.updated_at ELSE COALESCE(rel.release_time, k.updated_at) END AS updated_at")
		} else {
			fields = append(fields, "k."+stmt.Quote(name))
		}
	}
	// LEAD must see cancellations and future decisions before filtering.
	const releases = `SELECT tenant_id AS tid,kb_id AS kid,family_id AS fid,version AS ver,
 CASE WHEN restored_at > effective_at THEN restored_at ELSE effective_at END AS release_time
 FROM (SELECT *, ROW_NUMBER() OVER (PARTITION BY tenant_id,kb_id,family_id ORDER BY seq DESC) AS pos
 FROM (SELECT *,
 FIRST_VALUE(action) OVER (PARTITION BY tenant_id,kb_id,family_id ORDER BY seq DESC) AS last_action,
 MAX(CASE WHEN action='restore' THEN effective_at END) OVER (PARTITION BY tenant_id,kb_id,family_id) AS restored_at,
 LEAD(created_at) OVER (PARTITION BY tenant_id,kb_id,family_id ORDER BY seq) AS superseded
 FROM master_decisions) events
 WHERE last_action NOT IN ('trash','purge') AND action IN ('enroll','approve','rollback') AND effective_at <= ?
 AND (superseded IS NULL OR superseded >= effective_at)) active WHERE pos=1`
	master := "b.name = ?"
	value := "总库"
	if strings.TrimSpace(pinned) != "" {
		master = "b.id = ?"
		value = strings.TrimSpace(pinned)
	}
	source := db.Session(&gorm.Session{NewDB: true}).Table("knowledges AS k").Select(strings.Join(fields, ", ")).
		Joins("LEFT JOIN master_revisions r ON r.tenant_id=k.tenant_id AND r.knowledge_id=CASE WHEN k.source LIKE 'master-release:%' THEN substr(k.source,16) ELSE k.id END").
		Joins("LEFT JOIN ("+releases+") rel ON rel.tid=r.tenant_id AND rel.kid=r.kb_id AND rel.fid=r.family_id AND rel.ver=r.version", now.UTC()).
		Where(`(rel.ver IS NOT NULL AND ((r.kb_id=k.knowledge_base_id AND k.file_hash=r.file_hash)
 OR (k.source LIKE 'master-release:%' AND EXISTS (SELECT 1 FROM knowledges orig WHERE orig.id=r.knowledge_id AND orig.tenant_id=r.tenant_id AND orig.knowledge_base_id=r.kb_id AND orig.deleted_at IS NULL AND orig.file_hash=r.file_hash)))) OR
 (r.knowledge_id IS NULL AND COALESCE(k.source,'') NOT LIKE 'master-release:%' AND NOT EXISTS (SELECT 1 FROM knowledge_bases b WHERE b.id=k.knowledge_base_id AND b.tenant_id=k.tenant_id AND `+master+"))", value)
	// Preserve SQLite datetime metadata with an empty, typed UNION branch.
	if db.Dialector.Name() == "sqlite" {
		base := db.Session(&gorm.Session{NewDB: true}).Table("knowledges").Select(stmt.Schema.DBNames).Where("1=0")
		return db.Table("(? UNION ALL ?) AS knowledges", source, base)
	}
	return db.Table("(?) AS knowledges", source)
}
