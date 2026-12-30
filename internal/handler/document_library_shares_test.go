package handler

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"mime/multipart"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	filesvc "github.com/Tencent/WeKnora/internal/application/service/file"
	"github.com/Tencent/WeKnora/internal/config"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/postgres"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

type libraryShareFixture struct {
	t              *testing.T
	db             *gorm.DB
	h              *DocumentLibraryHandler
	engine         *gin.Engine
	caller         types.Caller
	machine, agent bool
	source         string
}

type libraryDirectShares struct{ interfaces.KBShareService }

func (libraryDirectShares) CheckTenantKBPermission(_ context.Context, kb string, id uint64, _ types.TenantRole) (types.OrgMemberRole, bool, error) {
	return types.OrgRoleEditor, kb == "a" && id == 2, nil
}
func (libraryDirectShares) ListSharedKnowledgeBases(_ context.Context, id uint64, _ types.TenantRole) ([]*types.SharedKnowledgeBaseInfo, error) {
	if id != 2 {
		return nil, nil
	}
	return []*types.SharedKnowledgeBaseInfo{{KnowledgeBase: &types.KnowledgeBase{ID: "a", Name: "Visible KB", Type: types.KnowledgeBaseTypeDocument, TenantID: 1}, SourceTenantID: 1, Permission: types.OrgRoleEditor}}, nil
}

type librarySharedKB struct {
	interfaces.KnowledgeBaseService
}

func (librarySharedKB) GetKnowledgeBaseByID(_ context.Context, id string) (*types.KnowledgeBase, error) {
	return &types.KnowledgeBase{ID: id, TenantID: 1, Type: types.KnowledgeBaseTypeDocument}, nil
}

func newSharedFixture(t *testing.T) *libraryShareFixture {
	t.Helper()
	db := sharedLibraryTestDB(t)
	require.NoError(t, db.Exec(`CREATE TABLE users(id TEXT,username TEXT,is_active bool DEFAULT true,deleted_at TIMESTAMP);
 CREATE TABLE tenants(id INTEGER,name TEXT,status TEXT DEFAULT 'active',deleted_at TIMESTAMP);
 CREATE TABLE tenant_members(tenant_id INTEGER,user_id TEXT,role TEXT,status TEXT DEFAULT 'active',deleted_at TIMESTAMP);
 CREATE TABLE organizations(id TEXT,name TEXT,deleted_at TIMESTAMP);
 CREATE TABLE organization_tenant_members(id TEXT,organization_id TEXT,tenant_id INTEGER,role TEXT);
 CREATE TABLE knowledge_bases(id TEXT,tenant_id INTEGER,name TEXT,type text DEFAULT 'document',is_temporary bool DEFAULT false,deleted_at TIMESTAMP);
 INSERT INTO knowledge_bases(id,tenant_id,name) VALUES ('a',1,'Visible KB'),('m',1,'Hidden KB');
 INSERT INTO users(id,username) VALUES ('A','A'),('B','B'),('C','C');
 INSERT INTO tenants(id,name) VALUES (1,'Owner library'),(2,'Personal'),(3,'Unrelated');
 INSERT INTO tenant_members(tenant_id,user_id,role) VALUES (1,'A','admin'),(2,'B','owner'),(3,'C','owner');
 INSERT INTO organizations(id,name) VALUES('s','S'),('t','T');
 INSERT INTO organization_tenant_members VALUES ('a1','s',1,'editor'),('b1','s',2,'editor'),('a2','t',1,'admin'),('b2','t',2,'viewer');`).Error)
	h := &DocumentLibraryHandler{db: db, cfg: &config.Config{}, fileService: filesvc.NewLocalFileService(t.TempDir(), ""), tenantService: libraryTestTenants{}, kbShares: libraryDirectShares{}, kbService: librarySharedKB{}, knowledgeService: &librarySyncKnowledge{}}
	f := &libraryShareFixture{t: t, db: db, h: h, engine: gin.New()}
	r := f.engine.Group("/api/v1/document-library", func(c *gin.Context) {
		c.Set(types.TenantIDContextKey.String(), f.caller.TenantID)
		c.Set(types.UserIDContextKey.String(), f.caller.UserID)
		ctx := types.WithCaller(c.Request.Context(), f.caller)
		ctx = types.WithExecutionTenant(ctx, f.caller.TenantID)
		ctx = types.WithPrincipalAuthSource(ctx, types.AuthSourceWeb)
		p := types.Principal{Type: types.PrincipalWebUser, ID: f.caller.UserID}
		if f.agent {
			p.ActingVia = "automation:test"
		}
		if f.machine {
			ctx = types.WithTenantAPIKeyScope(ctx, types.TenantAPIKeyScope{FullAccess: true})
		}
		c.Request = c.Request.WithContext(types.WithPrincipal(ctx, p))
	}, h.LibraryScope)
	r.GET("", h.List)
	r.GET("/shares", h.LibraryShares)
	r.PUT("/shares", h.SetLibraryShare)
	r.GET("/routing", h.GetRoutingAgent)
	r.POST("/manage", h.ManageLibrary)
	r.GET("/:id/links", h.ListLinks)
	r.POST("/:id/links", h.AddLink)
	r.GET("/:id/versions", h.Versions)
	r.GET("/:id/versions/:version/text", h.LibraryText)
	r.GET("/:id/versions/:version/download", h.DownloadVersion)
	r.POST("/:id/versions/:version/restore", h.Restore)
	r.POST("/:id/versions/:version/approve", h.Restore)
	r.POST("/:id/versions/:version/reparse", h.ReparseDocument)
	r.POST("/:id/versions/:version/retry-sync", h.RetryLibrarySync)
	r.POST("/candidates", h.Candidates)
	r.POST("/conflicts", h.PossibleConflicts)
	r.GET("/pending", h.ListPendingUploads)
	r.GET("/pending/:pending/download", h.DownloadPendingUpload)
	r.POST("/pending", h.StageLibraryUpload)
	r.POST("/pending/:pending/confirm", h.ConfirmPendingUpload)
	r.POST("/pending/:pending/check", h.CheckPendingUpload)
	r.POST("/pending/:pending/skip", h.SkipPendingUpload)
	r.POST("", h.Upload)
	r.POST("/:id/versions", h.Upload)
	f.as(1, "")
	return f
}

func (f *libraryShareFixture) as(id uint64, source string) {
	f.caller = types.Caller{UserID: []string{"", "A", "B", "C"}[id], TenantID: id, Role: types.TenantRoleOwner}
	if id == 1 {
		f.caller.Role = types.TenantRoleAdmin
	}
	f.source = source
}

func (f *libraryShareFixture) call(method, path string, payload any, want int) string {
	f.t.Helper()
	var b bytes.Buffer
	mime := "application/json"
	switch p := payload.(type) {
	case string:
		b.WriteString(p)
	case map[string]string:
		w := multipart.NewWriter(&b)
		if name := p["name"]; name != "" {
			part, e := w.CreateFormFile("file", name)
			require.NoError(f.t, e)
			_, e = part.Write([]byte(p["body"]))
			require.NoError(f.t, e)
		}
		for k, v := range p {
			if k != "name" && k != "body" {
				require.NoError(f.t, w.WriteField(k, v))
			}
		}
		mime = w.FormDataContentType()
		require.NoError(f.t, w.Close())
	}
	if f.source != "" {
		sep := "?"
		if strings.Contains(path, "?") {
			sep = "&"
		}
		path += sep + "library_id=" + f.source
	}
	req := httptest.NewRequest(method, "/api/v1/document-library"+path, &b)
	req.Header.Set("Content-Type", mime)
	w := httptest.NewRecorder()
	f.engine.ServeHTTP(w, req)
	require.Equal(f.t, want, w.Code, "%s %s: %s", method, path, w.Body.String())
	return w.Body.String()
}
func (f *libraryShareFixture) bind(org string, enabled bool) {
	f.t.Helper()
	f.as(1, "")
	f.call("PUT", "/shares", fmt.Sprintf(`{"organization_id":%q,"enabled":%t,"confirmation":"WHOLE_LIBRARY"}`, org, enabled), 200)
	f.as(2, "1")
}
func (f *libraryShareFixture) upload(id, name, body, base string) string {
	path := ""
	if id != "" {
		path = "/" + id + "/versions"
	}
	result := f.call("POST", path, map[string]string{"name": name, "body": body, "base_version": base, "folder": "team/weekly"}, 201)
	var r struct {
		Data struct{ Document types.DocumentLibraryDocument }
	}
	require.NoError(f.t, json.Unmarshal([]byte(result), &r))
	require.NotEmpty(f.t, r.Data.Document.ID)
	return r.Data.Document.ID
}
func (f *libraryShareFixture) sql(sql string, args ...any) {
	f.t.Helper()
	require.NoError(f.t, f.db.Exec(sql, args...).Error)
}

func TestLibrarySharingAuthorization(t *testing.T) {
	f := newSharedFixture(t)
	const grant = `{"organization_id":"s","enabled":true,"confirmation":"WHOLE_LIBRARY"}`
	f.call("PUT", "/shares", `{"organization_id":"s","enabled":true}`, 400)
	f.as(2, "")
	require.Contains(t, f.call("GET", "/shares", nil, 200), `"sources":[]`)
	_, accessible, err := f.h.kbShares.CheckTenantKBPermission(context.Background(), "a", 2, types.TenantRoleOwner)
	require.True(t, accessible)
	require.NoError(t, err)
	f.as(2, "1")
	f.call("GET", "", nil, 403)
	f.bind("s", true)
	f.bind("s", true)
	f.bind("t", true)
	f.as(2, "")
	result := f.call("GET", "/shares", nil, 200)
	require.Equal(t, 1, strings.Count(result, "Owner library"))
	require.Contains(t, result, `"organization":"S"`)
	require.Contains(t, result, `"organization":"T"`)
	f.as(2, "1")
	require.Contains(t, f.call("GET", "", nil, 200), `"can_manage":true`)
	for _, path := range []string{"/routing", "/shares", "?library_id=1"} {
		f.call("GET", path, nil, 403)
	}
	f.call("PUT", "/shares", grant, 403)
	f.machine = true
	f.call("GET", "", nil, 403)
	f.machine = false
	f.agent = true
	f.call("GET", "", nil, 403)
	f.agent = false
	f.caller.Role = types.TenantRoleViewer
	f.call("POST", "/pending", nil, 403)
	f.as(2, "1")
	f.sql("UPDATE tenant_members SET role='viewer' WHERE tenant_id=2")
	f.call("POST", "/manage", nil, 403)
	f.sql("UPDATE tenant_members SET role='owner' WHERE tenant_id=2")
	f.bind("s", false)
	require.Contains(t, f.call("GET", "", nil, 200), `"can_manage":false`)
	f.call("POST", "/manage", nil, 403)
	f.bind("t", false)
	f.call("GET", "", nil, 403)
	f.bind("s", true)
	for _, cmd := range []string{
		"DELETE FROM organization_tenant_members WHERE id='a1'",
		"DELETE FROM organization_tenant_members WHERE id='b1'",
		"UPDATE organization_tenant_members SET role='viewer' WHERE id='a1'",
		"UPDATE organizations SET deleted_at=CURRENT_TIMESTAMP",
		"UPDATE users SET is_active=false WHERE id='B'",
		"UPDATE tenant_members SET status='suspended' WHERE tenant_id=2",
		"UPDATE tenants SET status='inactive' WHERE id=1",
		"UPDATE organization_tenant_members SET id='new' WHERE id='a1'",
	} {
		f.sql("SAVEPOINT state")
		f.sql(cmd)
		f.call("GET", "", nil, 403)
		f.sql("ROLLBACK TO state")
		f.sql("RELEASE state")
	}
	f.as(3, "1")
	f.call("GET", "", nil, 403)
	f.as(2, "3")
	f.call("GET", "", nil, 403)
	f.as(1, "1")
	f.call("GET", "", nil, 403)
	f.as(1, "")
	f.caller.Role = types.TenantRoleContributor
	f.call("PUT", "/shares", grant, 403)
	f.as(1, "")
	f.sql("UPDATE organization_tenant_members SET role='viewer' WHERE id='a1'")
	f.call("PUT", "/shares", grant, 403)
	require.Contains(t, f.call("GET", "/shares", nil, 200), `"bound":true`, "a downgraded origin must still be able to revoke a previous binding")
	f.bind("s", false)
}

func TestLibrarySharingPublishedHistory(t *testing.T) {
	f := newSharedFixture(t)
	id := f.upload("", "report.txt", "公开正文", "")
	f.upload(id, "draft.txt", "草稿正文", "1")
	p := "/" + id + "/versions"
	f.sql("UPDATE document_library_versions SET effective_at=NULL,approval_status='review',review_note='草稿信息' WHERE version=2")
	f.sql("UPDATE document_library_documents SET effective_version=1,title='草稿标题',source_info='credentials',business_metadata='secret'")
	f.sql("INSERT INTO document_library_links (id,tenant_id,document_id,knowledge_id,knowledge_base_id,sync_status,synced_version) VALUES ('l',1,?,'hidden-copy','m','synced',1)", id)
	f.bind("t", true)
	out := f.call("GET", "", nil, 200) + f.call("GET", p, nil, 200) + f.call("GET", "/"+id+"/links", nil, 200)
	for _, s := range []string{"draft", "草稿", "secret", "Hidden KB", "hidden-copy", "credentials", "object-url"} {
		require.NotContains(t, out, s)
	}
	require.Contains(t, out, "report.txt")
	require.Contains(t, out, `"current_version":1`)
	require.Contains(t, f.call("GET", p+"/1/text", nil, 200), "公开正文")
	f.call("GET", p+"/2/text", nil, 404)
	require.Contains(t, f.call("GET", "?query=draft", nil, 200), `"data":[]`)
	for _, path := range []string{p + "/1/download", "/pending", "?view=trash"} {
		f.call("GET", path, nil, 403)
	}
	for _, path := range []string{"", p, p + "/2/approve", p + "/1/restore", p + "/1/retry-sync", p + "/2/reparse", "/manage", "/pending", "/conflicts", "/candidates", "/" + id + "/links"} {
		f.call("POST", path, nil, 403)
	}
	f.bind("s", true)
	require.Contains(t, f.call("GET", p, nil, 200), "draft.txt")
	require.Equal(t, "公开正文", f.call("GET", p+"/1/download", nil, 200))
	f.call("POST", p+"/2/approve", nil, 403)
	f.call("POST", p+"/2/restore?base_version=2", nil, 403)
	f.call("POST", p+"/2/reparse", nil, 409)
	f.call("POST", p+"/1/retry-sync", nil, 403)
	f.call("POST", "/"+id+"/links", `{"knowledge_base_id":"m","expected_version":2}`, 409)
	f.sql("DELETE FROM document_library_links")
	f.sql("UPDATE organization_tenant_members SET role='admin' WHERE id='b1'")
	f.call("POST", p+"/2/approve", nil, 200)
	f.call("POST", p+"/2/approve", nil, 409)
	f.call("POST", p+"/2/retry-sync", nil, 200)
	f.call("PUT", "/shares", `{"organization_id":"s","enabled":false,"confirmation":"WHOLE_LIBRARY"}`, 403)
	f.bind("s", false)
	require.Contains(t, f.call("GET", p, nil, 200), `"current_version":2`)
	require.Contains(t, f.call("GET", p+"/2/text", nil, 200), "草稿正文")
	f.bind("s", true)
	f.call("POST", p+"/1/restore?base_version=1", nil, 409)
	f.call("POST", p+"/1/restore?base_version=2", nil, 201)
	require.Contains(t, f.call("GET", p+"/3/text", nil, 200), "公开正文")
	f.call("POST", p, map[string]string{"name": "late.txt", "body": "another", "base_version": "2"}, 409)
	f.call("POST", "/"+id+"/links", `{"knowledge_base_id":"m","expected_version":3}`, 403)
	f.sql("UPDATE document_library_documents SET business_metadata='{}' WHERE id=?", id)
	f.call("POST", "/"+id+"/links", `{"knowledge_base_id":"a","expected_version":3}`, 201)
	var doc types.DocumentLibraryDocument
	require.NoError(t, f.db.First(&doc, "id=?", id).Error)
	require.Equal(t, 3, doc.CurrentVersion)
	require.Equal(t, 3, doc.EffectiveVersion)
	var e libraryEvent
	require.NoError(t, f.db.Where("action LIKE '%/approve' AND status=200").Take(&e).Error)
	require.Equal(t, "s", e.OrganizationID)
	require.Equal(t, uint64(2), e.CallerTenantID)
	require.Equal(t, "B", e.UserID)
	require.Equal(t, uint64(1), e.TenantID)
	require.Contains(t, e.Targets, id)
}

func TestLibrarySharedPendingAndRevoke(t *testing.T) {
	f := newSharedFixture(t)
	f.as(2, "")
	mine := f.upload("", "same.txt", "private body", "")
	f.as(3, "")
	foreign := f.upload("", "same.txt", "unrelated body", "")
	f.bind("s", true)
	id := f.upload("", "same.txt", "shared body", "")
	f.as(1, "")
	added := f.upload("", "later.txt", "new document", "")
	f.as(2, "1")
	listed := f.call("GET", "", nil, 200)
	require.Contains(t, listed, added)
	require.Contains(t, listed, id)
	require.Contains(t, listed, "team/weekly")
	for _, other := range []string{mine, foreign} {
		require.NotContains(t, listed, other)
		for _, suffix := range []string{"/versions", "/versions/1/text", "/links", "/versions/1/download"} {
			f.call("GET", "/"+other+suffix, nil, 404)
		}
		f.call("POST", "/"+other+"/versions", map[string]string{"name": "bad.txt", "body": "no", "base_version": "1"}, 404)
		f.call("POST", "/manage", fmt.Sprintf(`{"action":"trash","items":[{"id":%q,"version":1},{"id":%q,"version":1}]}`, id, other), 409)
	}
	require.Contains(t, f.call("POST", "/candidates", map[string]string{"name": "same.txt", "body": "unrelated body"}, 200), `"data":[]`)
	pending := f.call("POST", "/pending", map[string]string{"name": "check.txt", "body": "pending original", "folder": "weekly"}, 200)
	var row struct{ Data pendingUpload }
	require.NoError(t, json.Unmarshal([]byte(pending), &row))
	require.NotEmpty(t, row.Data.ID)
	pp := "/pending/" + row.Data.ID
	require.Contains(t, f.call("GET", "/pending", nil, 200), "check.txt")
	require.Contains(t, f.call("POST", pp+"/check", nil, 200), "pending original")
	require.NotContains(t, f.call("GET", "", nil, 200), "check.txt")
	f.call("POST", pp+"/confirm", map[string]string{"action": "new"}, 201)
	require.Contains(t, f.call("GET", "", nil, 200), "check.txt")
	change := func(action string, rev, want int) {
		f.call("POST", "/manage", fmt.Sprintf(`{"action":%q,"folder":"new","items":[{"id":%q,"revision":%d,"version":1}],"confirmation":"DELETE"}`, action, id, rev), want)
	}
	change("move", 0, 200)
	change("move", 0, 409)
	change("trash", 1, 200)
	require.Contains(t, f.call("GET", "?view=trash", nil, 200), id)
	f.sql("UPDATE organization_tenant_members SET role='admin' WHERE id='b1'")
	change("purge", 2, 403)
	change("restore", 2, 200)
	f.bind("s", false)
	for _, path := range []string{"", "?view=trash", "/pending", pp + "/download", "/" + id + "/versions", "/" + id + "/versions/1/download"} {
		f.call("GET", path, nil, 403)
	}
	change("move", 3, 403)
	f.as(2, "")
	private := f.call("GET", "", nil, 200)
	require.Contains(t, private, mine)
	require.NotContains(t, private, id)
	f.as(1, "")
	require.Contains(t, f.call("GET", "", nil, 200), id)
	change("trash", 3, 200)
	f.call("POST", "/manage", fmt.Sprintf(`{"action":"purge","items":[{"id":%q,"revision":4,"version":1}]}`, id), 403)
	change("purge", 4, 200)
	require.Contains(t, f.call("GET", "", nil, 200), added)
	var count int64
	require.NoError(t, f.db.Model(&types.DocumentLibraryDocument{}).Where("id IN ?", []string{mine, foreign}).Count(&count).Error)
	require.Equal(t, int64(2), count)
}

type librarySaveHook struct {
	interfaces.FileService
	afterSave func()
	paths     []string
}

func (s *librarySaveHook) SaveBytes(ctx context.Context, body []byte, tenant uint64, name string, temp bool) (string, error) {
	path, err := s.FileService.SaveBytes(ctx, body, tenant, name, temp)
	if err == nil {
		s.paths = append(s.paths, path)
		if len(s.paths) == 1 {
			s.afterSave()
		}
	}
	return path, err
}
func TestLibrarySharingRevokedBeforeCommit(t *testing.T) {
	for _, route := range []string{"", "/pending"} {
		t.Run("upload"+route, func(t *testing.T) {
			f := newSharedFixture(t)
			f.bind("s", true)
			storage := &librarySaveHook{FileService: f.h.fileService, afterSave: func() {
				f.sql("UPDATE organization_tenant_members SET role='viewer' WHERE id='b1'")
			}}
			f.h.fileService = storage
			f.call("POST", route, map[string]string{"name": "late.txt", "body": "revoked before commit"}, 403)
			require.NotEmpty(t, storage.paths)
			for _, path := range storage.paths {
				_, err := storage.GetFile(context.Background(), path)
				require.Error(t, err, "temporary bytes must be cleaned up")
			}
			var total int64
			for _, model := range []any{&types.DocumentLibraryDocument{}, &types.DocumentLibraryVersion{}, &pendingUpload{}, &RoutingRun{}} {
				require.NoError(t, f.db.Model(model).Count(&total).Error)
				require.Zero(t, total)
			}
		})
	}
}

// The PostgreSQL variant uses the checked-in migrations in an isolated schema.
// All fixtures, role updates and DDL are scoped to one rolled-back transaction.
func sharedLibraryTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	if dsn := os.Getenv("WEKNORA_TEST_LIBRARY_POSTGRES"); dsn != "" {
		db, err := gorm.Open(postgres.Open(dsn))
		require.NoError(t, err)
		sql, err := db.DB()
		require.NoError(t, err)
		t.Cleanup(func() { _ = sql.Close() })
		tx := db.Begin()
		require.NoError(t, tx.Error)
		t.Cleanup(func() { require.NoError(t, tx.Rollback().Error) })
		name := "test_library_" + strings.ReplaceAll(uuid.NewString(), "-", "")
		require.NoError(t, tx.Exec("CREATE SCHEMA "+name+"; SET LOCAL search_path TO "+name).Error)
		var schema string
		require.NoError(t, tx.Raw("SELECT current_schema()").Scan(&schema).Error)
		require.Equal(t, name, schema)
		require.NoError(t, tx.Exec("CREATE TABLE data_sources(id TEXT)").Error)
		for n := 145; n <= 164; n++ {
			files, err := filepath.Glob(fmt.Sprintf("../../migrations/versioned/%06d_*.up.sql", n))
			require.NoError(t, err)
			require.Len(t, files, 1)
			sql, err := os.ReadFile(files[0])
			require.NoError(t, err)
			require.NoError(t, tx.Exec(string(sql)).Error)
		}
		require.NoError(t, tx.Migrator().CreateTable(&types.Knowledge{}))
		return tx
	}
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	pool, _ := db.DB()
	pool.SetMaxOpenConns(1)
	t.Cleanup(func() { pool.Close() })
	require.NoError(t, db.AutoMigrate(&pendingUpload{}, &types.DocumentLibraryDocument{}, &types.DocumentLibraryVersion{}, &types.DocumentLibraryLink{}, &types.DocumentLibraryTerm{}, &types.Knowledge{}, &businessAgentControl{}, &routingSettings{}, &RoutingRun{}))
	require.NoError(t, db.Exec(`
 ALTER TABLE document_library_route_runs DROP COLUMN caller_tenant_id;
 ALTER TABLE document_library_versions ADD COLUMN reviewed_by TEXT;
 ALTER TABLE document_library_versions ADD COLUMN reviewed_at DATETIME;
 ALTER TABLE document_library_versions ADD COLUMN activated_by TEXT;`).Error)
	sql, err := os.ReadFile("../../migrations/sqlite/000078_document_library_shares.up.sql")
	require.NoError(t, err)
	require.NoError(t, db.Exec(string(sql)).Error)
	return db
}

func TestLibrarySharedRollbackNeedsApproval(t *testing.T) {
	f := newSharedFixture(t)
	f.bind("s", true)
	const quote = "媒体:测试站;点位:首页;地区:美国;币种:USD;计价单位:天;价格类型:刊例;生效日期:2026-01-01;截止日期:2026-12-31;报价:100"
	id := f.upload("", "rate.txt", quote, "")
	f.upload(id, "new.txt", strings.Replace(quote, "报价:100", "报价:120", 1), "1")
	f.sql("UPDATE organization_tenant_members SET role='admin' WHERE id='b1'")
	p := "/" + id + "/versions"
	f.call("POST", p+"/2/approve", nil, 200)
	f.sql("UPDATE organization_tenant_members SET role='editor' WHERE id='b1'")
	result := f.call("POST", p+"/1/restore?base_version=2", nil, 201)
	require.Contains(t, result, "有效期重叠")
	got := f.call("GET", p, nil, 200)
	require.Contains(t, got, `"effective_version":2`)
	require.Contains(t, got, `"current_version":3`)
	f.call("POST", p+"/3/approve", nil, 403)
	f.sql("UPDATE organization_tenant_members SET role='admin' WHERE id='b1'")
	f.call("POST", p+"/3/approve", nil, 200)
	require.Contains(t, f.call("GET", p, nil, 200), `"effective_version":3`)
}

// Interleave both writes deterministically. B has read the old revision and
// saved its bytes when A commits a new version, before B obtains the row lock.
func TestLibrarySharedConcurrentVersions(t *testing.T) {
	f := newSharedFixture(t)
	f.bind("s", true)
	id := f.upload("", "V1.txt", "初始版本", "")
	storage := &librarySaveHook{FileService: f.h.fileService, afterSave: func() {
		f.as(1, "")
		f.upload(id, "A.txt", "主空间已经生效的第二版", "1")
		f.as(2, "1")
	}}
	f.h.fileService = storage
	p := "/" + id + "/versions"
	f.call("POST", p, map[string]string{"name": "B.txt", "body": "来自成员的迟到提交", "base_version": "1"}, 409)
	require.Contains(t, f.call("GET", p+"/2/text", nil, 200), "主空间已经生效的第二版")
	var count int64
	require.NoError(t, f.db.Model(&types.DocumentLibraryVersion{}).Where("document_id=?", id).Count(&count).Error)
	require.EqualValues(t, 2, count)
	var audit libraryEvent
	require.NoError(t, f.db.Where("status=409 AND user_id='B' AND caller_tenant_id=2 AND organization_id='s' AND tenant_id=1").Take(&audit).Error)
	require.Contains(t, audit.Targets, id)
	require.Contains(t, audit.Targets, `"version":2`)
}

// The clear-bin button uses the same endpoint as a single purge, with every
// selected revision. An independent KB file must survive even a stale link.
func TestLibrarySharedClearBin(t *testing.T) {
	f := newSharedFixture(t)
	managed := f.upload("", "one.txt", "managed body", "")
	independent := f.upload("", "two.txt", "independent body", "")
	kept := f.upload("", "kept.txt", "keep body", "")
	for k, doc := range map[string]string{"managed": managed, "independent": independent} {
		md := types.JSON("{}")
		if k == "managed" {
			md = types.JSON(fmt.Sprintf(`{"document_library_id":%q}`, doc))
		}
		row := &types.Knowledge{ID: k, KnowledgeBaseID: "a", TenantID: 1, FileName: k + ".txt", Metadata: md, CustomMetadata: types.JSON("{}"), ParseStatus: "completed", EnableStatus: "enabled"}
		require.NoError(t, f.db.Create(row).Error)
		f.sql("INSERT INTO document_library_links (id,tenant_id,document_id,knowledge_id,knowledge_base_id,sync_status,synced_version) VALUES (?,1,?,?,'a','synced',1)", k, doc, k)
	}
	f.bind("s", true)
	f.sql("UPDATE organization_tenant_members SET role='admin' WHERE id='b1'")
	request := func(action, confirm string, rev, code int) {
		t.Helper()
		f.call("POST", "/manage", fmt.Sprintf(`{"action":%q,"confirmation":%q,"items":[{"id":%q,"version":1,"revision":%d},{"id":%q,"version":1,"revision":%d}]}`, action, confirm, managed, rev, independent, rev), code)
	}
	request("trash", "", 0, 200)
	request("purge", "DELETE", 1, 403)
	f.as(1, "")
	request("purge", "", 1, 403)
	require.Empty(t, f.h.knowledgeService.(*librarySyncKnowledge).deleted)
	inBin := f.call("GET", "?view=trash", nil, 200)
	require.Contains(t, inBin, managed)
	require.Contains(t, inBin, independent)
	request("purge", "DELETE", 1, 200)
	require.Equal(t, []string{"managed"}, f.h.knowledgeService.(*librarySyncKnowledge).deleted)
	require.Contains(t, f.call("GET", "?view=trash", nil, 200), `"data":[]`)
	require.Contains(t, f.call("GET", "/"+kept+"/versions/1/text", nil, 200), "keep body")
	for _, id := range []string{managed, independent} {
		f.call("GET", "/"+id+"/versions/1/download", nil, 404)
	}
}
