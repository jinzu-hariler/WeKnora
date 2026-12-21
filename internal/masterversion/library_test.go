package masterversion

import (
	"github.com/stretchr/testify/require"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"testing"
)

func TestLibraryPublicationIsolation(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	pool, _ := db.DB()
	defer pool.Close()
	exec := func(s string) { t.Helper(); require.NoError(t, db.Exec(s).Error) }
	exec(`CREATE TABLE knowledges(id text,tenant_id integer,knowledge_base_id text,metadata text,parse_status text,enable_status text);
 CREATE TABLE document_library_documents(id text,tenant_id integer,effective_version integer,recycled_at text,purging boolean);
 CREATE TABLE document_library_links(document_id text,tenant_id integer,knowledge_id text,knowledge_base_id text,synced_version int,pending_version int,sync_status text);
 INSERT INTO document_library_documents VALUES('doc',1,1,NULL,false);
 INSERT INTO document_library_links VALUES ('doc',1,'a','advisor',1,0,'synced'),('doc',1,'b','media',1,0,'synced');
 INSERT INTO knowledges VALUES ('a',1,'advisor','{"document_library_id":"doc","document_library_version":"1"}','completed','enabled'),
 ('b',1,'media','{"document_library_id":"doc","document_library_version":"1"}','completed','enabled'),
 ('a',2,'advisor','{"document_library_id":"doc","document_library_version":"1"}','completed','enabled'),
 ('independent',1,'media',NULL,'completed','enabled');`)
	check := func(ids ...string) {
		t.Helper()
		var rows []string
		require.NoError(t, PublishedLibrary(db.Table("knowledges")).Order("id").Pluck("id", &rows).Error)
		require.Equal(t, append(ids, "independent"), rows)
	}
	check("a", "b")
	exec("UPDATE document_library_documents SET effective_version=2")
	check()
	exec(`UPDATE knowledges SET metadata='{"document_library_id":"doc","document_library_version":"2"}' WHERE id='a';
 UPDATE document_library_links SET pending_version=2,sync_status='processing' WHERE knowledge_id='a';
 UPDATE document_library_links SET sync_status='failed' WHERE knowledge_id='b'`)
	check("a")
	exec(`UPDATE document_library_documents SET effective_version=3;
 UPDATE document_library_links SET synced_version=3,sync_status='synced'`)
	check()
	exec(`UPDATE knowledges SET metadata='{"document_library_id":"doc","document_library_version":"3"}' WHERE id IN ('a','b')`)
	check("a", "b")
	exec("UPDATE document_library_documents SET recycled_at='today'")
	check()
	exec("UPDATE knowledges SET enable_status='disabled' WHERE id='b'; UPDATE document_library_documents SET recycled_at=NULL")
	check("a")
	exec("DELETE FROM document_library_links")
	check()
}
