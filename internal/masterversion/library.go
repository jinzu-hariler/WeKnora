package masterversion

import (
	"context"
	"gorm.io/gorm"
)

type libraryReadKey struct{}

// WithLibraryRead leaves management, repair and reparse lookups unrestricted.
func WithLibraryRead(ctx context.Context) context.Context {
	return context.WithValue(ctx, libraryReadKey{}, true)
}
func IsLibraryRead(ctx context.Context) bool { return ctx.Value(libraryReadKey{}) == true }

// PublishedLibrary scopes a knowledges query. Match the actual parsed copy,
// not just the last successful link counter. Missing links must fail closed
// for managed copies (including a create racing a recycle or purge).
func PublishedLibrary(db *gorm.DB) *gorm.DB {
	return libraryCopies(db, true)
}

// ManagedLibrary shows the current linked copy throughout parsing and retry.
// A recycled document, a stale version or an unrelated copy stays hidden.
func ManagedLibrary(db *gorm.DB) *gorm.DB {
	return libraryCopies(db, false)
}

func libraryCopies(db *gorm.DB, publishedOnly bool) *gorm.DB {
	if db.Dialector.Name() == "sqlite" && !db.Session(&gorm.Session{NewDB: true}).Migrator().HasTable("document_library_links") {
		return db
	}
	id := "knowledges.metadata->>'document_library_id'"
	ver := "knowledges.metadata->>'document_library_version'"
	if db.Dialector.Name() == "sqlite" {
		id = "json_extract(NULLIF(knowledges.metadata,''),'$.document_library_id')"
		ver = "json_extract(NULLIF(knowledges.metadata,''),'$.document_library_version')"
	}
	publication := ""
	if publishedOnly {
		publication = ` AND knowledges.parse_status='completed' AND knowledges.enable_status='enabled'
 AND ((dl.sync_status='synced' AND dl.synced_version=dd.effective_version)
 OR (dl.sync_status='processing' AND dl.pending_version=dd.effective_version))`
	}
	return db.Where(`(COALESCE(` + id + `,'')='' OR
 EXISTS (
 SELECT 1 FROM document_library_links dl
 JOIN document_library_documents dd ON dd.tenant_id=dl.tenant_id AND dd.id=dl.document_id
 WHERE dl.tenant_id=knowledges.tenant_id AND dl.knowledge_id=knowledges.id
 AND dl.knowledge_base_id=knowledges.knowledge_base_id AND dl.document_id=` + id + `
 AND dd.recycled_at IS NULL AND NOT dd.purging AND dd.effective_version>0
 AND CAST(dd.effective_version AS TEXT)=` + ver + publication + `))`)
}
