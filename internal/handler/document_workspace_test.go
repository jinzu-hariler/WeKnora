package handler

import (
	"context"
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"

	filesvc "github.com/Tencent/WeKnora/internal/application/service/file"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

type libraryTestTenants struct{ interfaces.TenantService }

func (libraryTestTenants) GetTenantByID(context.Context, uint64) (*types.Tenant, error) {
	return &types.Tenant{ID: 1}, nil
}

func TestDocumentWorkspaceLifecycle(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	pool, _ := db.DB()
	pool.SetMaxOpenConns(1)
	defer pool.Close()
	require.NoError(t, db.AutoMigrate(&types.DocumentLibraryDocument{}, &types.DocumentLibraryVersion{}, &types.DocumentLibraryTerm{}, &types.DocumentLibraryLink{}, &types.Knowledge{}))
	require.NoError(t, db.Exec("CREATE TABLE users (id text,username text)").Error)
	service := filesvc.NewLocalFileService(t.TempDir(), "")
	h := &DocumentLibraryHandler{db: db, fileService: service, tenantService: libraryTestTenants{}}
	path, err := service.SaveBytes(context.Background(), []byte("test text"), 1, "library.txt", false)
	require.NoError(t, err)
	require.NoError(t, db.Create(&types.DocumentLibraryDocument{ID: "doc", TenantID: 1, Title: "demo", CurrentVersion: 1}).Error)
	require.NoError(t, db.Create(&types.DocumentLibraryVersion{ID: "v", DocumentID: "doc", TenantID: 1, Version: 1, ObjectPath: path, SearchTextPath: path}).Error)
	require.NoError(t, db.Create(&types.Knowledge{ID: "copy", TenantID: 1, KnowledgeBaseID: "other"}).Error)
	require.NoError(t, db.Create(&types.DocumentLibraryLink{ID: "link", DocumentID: "doc", TenantID: 1, KnowledgeBaseID: "other", KnowledgeID: "copy"}).Error)
	ctx := func(role types.TenantRole, tenant uint64, uri, body string) (*gin.Context, *httptest.ResponseRecorder) {
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Set(types.TenantIDContextKey.String(), tenant)
		c.Request = httptest.NewRequest("POST", uri, strings.NewReader(body)).WithContext(types.WithCaller(context.Background(), types.Caller{TenantID: tenant, Role: role, UserID: "tester"}))
		c.Params = gin.Params{{Key: "id", Value: "doc"}, {Key: "version", Value: "1"}}
		return c, w
	}
	require.NoError(t, db.Exec("CREATE TABLE knowledge_bases (id text, tenant_id integer, name text, deleted_at datetime)").Error)
	require.NoError(t, db.Exec("INSERT INTO knowledge_bases VALUES ('other',1,'Advisor',NULL),('other',2,'Wrong workspace',NULL),('other',1,'Removed',CURRENT_TIMESTAMP)").Error)
	listCtx, listResp := ctx(types.TenantRoleViewer, 1, "/", "")
	h.List(listCtx)
	require.Equal(t, 200, listResp.Code)
	require.Contains(t, listResp.Body.String(), `"link_names":["Advisor"]`)
	require.NotContains(t, listResp.Body.String(), "Wrong workspace")
	require.NotContains(t, listResp.Body.String(), "Removed")
	admin, editor := types.TenantRoleAdmin, types.TenantRoleContributor
	call := func(action string, rev int, role types.TenantRole, tenant uint64, confirmation string, want int) {
		t.Helper()
		c, w := ctx(role, tenant, "/", fmt.Sprintf(`{"items":[{"id":"doc","version":1,"revision":%d}],"action":"%s","confirmation":"%s","folder":"A/B"}`, rev, action, confirmation))
		h.ManageLibrary(c)
		require.Equal(t, want, w.Code, w.Body.String())
	}
	call("move", 0, types.TenantRoleViewer, 1, "", 403)
	call("move", 0, editor, 1, "", 200)
	call("trash", 1, admin, 2, "", 409)
	call("trash", 0, admin, 1, "", 409)
	c, w := ctx(editor, 1, "/", "")
	h.LibraryText(c)
	require.Contains(t, w.Body.String(), "test text")
	call("trash", 1, editor, 1, "", 200)
	c, w = ctx(editor, 1, "/", "")
	h.List(c)
	require.Equal(t, 200, w.Code)
	require.NotContains(t, w.Body.String(), "demo")
	c, w = ctx(editor, 1, "/?view=trash", "")
	h.List(c)
	require.Contains(t, w.Body.String(), "A/B")
	c, w = ctx(editor, 1, "/", "")
	h.LibraryText(c)
	require.Equal(t, 404, w.Code)
	call("restore", 2, editor, 1, "", 200)
	call("purge", 3, admin, 1, "DELETE", 409)
	call("trash", 3, editor, 1, "", 200)
	call("purge", 4, editor, 1, "DELETE", 403)
	call("purge", 4, admin, 1, "", 403)
	call("purge", 4, admin, 1, "DELETE", 200)
	_, err = service.GetFile(context.Background(), path)
	require.Error(t, err)
	var n int64
	require.NoError(t, db.Model(&types.Knowledge{}).Count(&n).Error)
	require.EqualValues(t, 1, n)
	require.NoError(t, db.Model(&types.DocumentLibraryDocument{}).Count(&n).Error)
	require.Zero(t, n)
	for _, bad := range []string{"..", "team/../doc", "a//b", "a\\b"} {
		_, ok := libraryFolder(bad)
		require.False(t, ok)
	}
}
