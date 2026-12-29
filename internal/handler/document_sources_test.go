package handler

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/Tencent/WeKnora/internal/application/service"
	filesvc "github.com/Tencent/WeKnora/internal/application/service/file"
	"github.com/Tencent/WeKnora/internal/datasource"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/gin-gonic/gin"
	"github.com/hibiken/asynq"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

type librarySourceConnector struct {
	datasource.Connector
	items []types.FetchedItem
}

func (*librarySourceConnector) Type() string                                            { return types.ConnectorTypeRSS }
func (*librarySourceConnector) Validate(context.Context, *types.DataSourceConfig) error { return nil }
func (c *librarySourceConnector) FetchIncremental(context.Context, *types.DataSourceConfig, *types.SyncCursor) ([]types.FetchedItem, *types.SyncCursor, error) {
	return c.items, nil, nil
}

type libraryTenantRepo struct{ interfaces.TenantRepository }

func (libraryTenantRepo) GetTenantByID(_ context.Context, t uint64) (*types.Tenant, error) {
	return &types.Tenant{ID: t}, nil
}

func TestLibrarySourceImportAndIsolation(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	pool, _ := db.DB()
	pool.SetMaxOpenConns(1)
	defer pool.Close()
	require.NoError(t, db.AutoMigrate(&types.DataSource{}, &types.SyncLog{}, &pendingUpload{}, &types.DocumentLibraryDocument{}, &types.DocumentLibraryVersion{}, &types.DocumentLibraryTerm{}, &types.DocumentLibraryLink{}))
	require.NoError(t, db.Exec("CREATE TABLE users(id text, username text, is_active boolean, deleted_at datetime); INSERT INTO users VALUES('owner','owner',1,NULL); CREATE TABLE tenant_members(tenant_id integer,user_id text,status text,role text,deleted_at datetime); INSERT INTO tenant_members VALUES(1,'owner','active','admin',NULL)").Error)
	lib := &DocumentLibraryHandler{db: db, fileService: filesvc.NewLocalFileService(t.TempDir(), ""), tenantService: libraryTestTenants{}}
	dsRepo, logs := repository.NewDataSourceRepository(db), repository.NewSyncLogRepository(db)
	connector := &librarySourceConnector{}
	registry := datasource.NewConnectorRegistry()
	require.NoError(t, registry.Register(connector))
	svc := service.NewDataSourceService(dsRepo, logs, nil, nil, nil, registry, datasource.NewScheduler(dsRepo, logs, nil), libraryTenantRepo{}, nil, nil, lib)
	handler := NewDataSourceHandler(svc, nil)
	admin := types.Caller{TenantID: 1, UserID: "owner", Role: types.TenantRoleAdmin}
	request := func(actor types.Caller, method, path, body string, fn func(*gin.Context)) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Set(types.TenantIDContextKey.String(), actor.TenantID)
		c.Request = httptest.NewRequest(method, path, strings.NewReader(body)).WithContext(types.WithCaller(context.Background(), actor))
		fn(c)
		return w
	}
	const url = "/datasource?target=document_library"
	const body = `{"type":"rss","name":"市场资讯","config":{"type":"rss"},"sync_deletions":true}`
	outsider := types.Caller{TenantID: 2, UserID: "other", Role: types.TenantRoleAdmin}
	require.Equal(t, 403, request(types.Caller{TenantID: 1, UserID: "viewer", Role: types.TenantRoleViewer}, "POST", url, body, handler.CreateDataSource).Code)
	w := request(admin, "POST", url, body, handler.CreateDataSource)
	require.Equal(t, 201, w.Code, w.Body.String())
	var ds types.DataSource
	require.NoError(t, db.First(&ds).Error)
	require.True(t, ds.IsLibrarySource())
	require.False(t, ds.SyncDeletions)
	require.NoError(t, dsRepo.Create(context.Background(), &types.DataSource{TenantID: 1, Name: "直接入库", KnowledgeBaseID: "kb", Type: "rss"}))
	require.Equal(t, "[]", request(outsider, "GET", url, "", handler.ListDataSources).Body.String())
	_, status, _ := handler.getOwnedDataSource(types.WithCaller(context.Background(), outsider), 2, ds.ID)
	require.Equal(t, 404, status)
	listed := request(admin, "GET", url, "", handler.ListDataSources).Body.String()
	require.Contains(t, listed, "市场资讯")
	require.NotContains(t, listed, "直接入库")
	require.NotContains(t, listed, "library_owner_id")
	sync := func(items ...types.FetchedItem) *types.SyncLog {
		t.Helper()
		connector.items = items
		log := &types.SyncLog{TenantID: 1, DataSourceID: ds.ID, Status: types.SyncLogStatusRunning, StartedAt: time.Now()}
		require.NoError(t, logs.Create(context.Background(), log))
		payload, _ := json.Marshal(types.DataSourceSyncPayload{TenantID: 1, DataSourceID: ds.ID, SyncLogID: log.ID})
		require.NoError(t, svc.ProcessSync(context.Background(), asynq.NewTask(types.TypeDataSourceSync, payload)))
		out, e := logs.FindByID(context.Background(), log.ID)
		require.NoError(t, e)
		return out
	}
	item := types.FetchedItem{ExternalID: "article-1", Title: "月报", FileName: "市场/报告.md", Content: []byte("市场预测的原始版本"), URL: "https://example.org/feed?token=private"}
	require.Equal(t, 1, sync(item).ItemsCreated)
	item.FileName = "归档/新名称.md"
	require.Equal(t, 1, sync(item).ItemsSkipped)
	var first types.DocumentLibraryDocument
	require.NoError(t, db.First(&first).Error)
	require.Equal(t, "市场", first.FolderPath)
	require.Contains(t, first.SourceInfo, "新名称")
	require.NotContains(t, first.SourceInfo, "private")
	item.Content = []byte("另一份市场数据，价格发生变化。")
	require.Equal(t, 1, sync(item).ItemsUpdated)
	var current types.DocumentLibraryDocument
	require.NoError(t, db.First(&current, "id=?", first.ID).Error)
	require.Equal(t, 2, current.EffectiveVersion)
	copy := item
	copy.ExternalID = "article-2"
	copy.Content = append(copy.Content, ' ')
	require.JSONEq(t, `{"total":1,"created":0,"updated":0,"skipped":0,"deleted":0,"failed":0,"awaiting_review":1}`, string(sync(copy).Result))
	var held pendingUpload
	require.NoError(t, db.First(&held).Error)
	require.NotEmpty(t, held.SourceKey)
	require.Equal(t, 0, sync(types.FetchedItem{ExternalID: item.ExternalID, IsDeleted: true}).ItemsDeleted)
	list := request(admin, "GET", "/document-library", "", lib.List)
	require.Equal(t, 200, list.Code, list.Body.String())
	require.Contains(t, list.Body.String(), `"removed":true`)
	require.Contains(t, list.Body.String(), `"current_version":2`)
	// Restoring the same original clears the removal marker without a new version.
	require.Equal(t, 1, sync(item).ItemsSkipped)
	require.NotContains(t, request(admin, "GET", "/document-library", "", lib.List).Body.String(), `"removed":true`)

	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Set(types.TenantIDContextKey.String(), admin.TenantID)
	c.Set(types.UserIDContextKey.String(), admin.UserID)
	c.Request = httptest.NewRequest("POST", "/document-library", nil).WithContext(types.WithCaller(context.Background(), admin))
	manual, _, err := lib.writeLibraryVersion(c, "人工修改.md", []byte("已人工核对过的文档正文"), nil, libraryWrite{documentID: first.ID, baseVersion: "2"})
	require.NoError(t, err)
	require.Equal(t, 3, manual.Version.Version)
	item.Content = []byte("外部提供的下一版，需核验人工改动")
	var result types.SyncResult
	require.NoError(t, json.Unmarshal(sync(item).Result, &result))
	require.Equal(t, 1, result.AwaitingReview)
	require.Equal(t, 1, sync(item).ItemsSkipped)
	var update pendingUpload
	require.NoError(t, db.First(&update, "source_key=?", first.SourceKey).Error)
	saved, _, err := lib.writeLibraryVersion(c, update.FileName, item.Content, &update, libraryWrite{})
	require.NoError(t, err)
	require.NotEqual(t, first.ID, saved.Document.ID)
	require.Empty(t, saved.Document.SourceKey)
	require.Contains(t, saved.Document.SourceInfo, "市场资讯")
	require.NoError(t, db.First(&current, "id=?", first.ID).Error)
	require.Equal(t, first.SourceKey, current.SourceKey)
	require.Equal(t, 3, current.EffectiveVersion)

	require.NoError(t, db.Exec("UPDATE tenant_members SET role='viewer'").Error)
	require.Equal(t, types.SyncLogStatusCanceled, sync(item).Status)
}
