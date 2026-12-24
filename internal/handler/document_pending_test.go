package handler

import (
	"bytes"
	"context"
	"encoding/json"
	"mime/multipart"
	"net/http/httptest"
	"strings"
	"testing"

	filesvc "github.com/Tencent/WeKnora/internal/application/service/file"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func TestPendingUploadLifecycle(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	pool, _ := db.DB()
	pool.SetMaxOpenConns(1)
	defer pool.Close()
	require.NoError(t, db.AutoMigrate(&pendingUpload{}, &types.DocumentLibraryDocument{}, &types.DocumentLibraryVersion{}, &types.DocumentLibraryLink{}, &types.DocumentLibraryTerm{}))
	h := &DocumentLibraryHandler{db: db, fileService: filesvc.NewLocalFileService(t.TempDir(), ""), tenantService: libraryTestTenants{}}
	tenant := uint64(1)
	role := types.TenantRoleContributor
	text := strings.Repeat("海外市场周报以及季度计划，完整服务范围详见管理细则。", 8)
	id := ""
	call := func(fn func(*gin.Context), status int, fields map[string]string) string {
		t.Helper()
		var b bytes.Buffer
		mw := multipart.NewWriter(&b)
		if fields == nil {
			part, e := mw.CreateFormFile("file", "周报.txt")
			require.NoError(t, e)
			_, e = part.Write([]byte(text))
			require.NoError(t, e)
			require.NoError(t, mw.WriteField("folder", "A/B"))
		}
		for key, val := range fields {
			require.NoError(t, mw.WriteField(key, val))
		}
		require.NoError(t, mw.Close())
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Set(types.TenantIDContextKey.String(), tenant)
		c.Set(types.UserIDContextKey.String(), "tester")
		c.Request = httptest.NewRequest("POST", "/", &b).WithContext(types.WithCaller(context.Background(), types.Caller{UserID: "tester", TenantID: tenant, Role: role}))
		c.Request.Header.Set("Content-Type", mw.FormDataContentType())
		c.Params = gin.Params{{Key: "pending", Value: id}}
		fn(c)
		require.Equal(t, status, w.Code, w.Body.String())
		require.NotContains(t, w.Body.String(), "local://")
		return w.Body.String()
	}
	stage := func() {
		var resp struct{ Data pendingUpload }
		require.NoError(t, json.Unmarshal([]byte(call(h.StageLibraryUpload, 200, nil)), &resp))
		id = resp.Data.ID
		require.NotEmpty(t, id)
	}
	empty := map[string]string{}
	create := map[string]string{"action": "new"}
	stage()
	first := id
	list := call(h.ListPendingUploads, 200, empty)
	require.Contains(t, list, `"status":"unmatched"`)
	require.NotContains(t, list, "海外市场周报")
	require.NoError(t, db.Model(&pendingUpload{}).Where("id=?", id).UpdateColumn("comparison", nil).Error)
	h.backfillPendingComparisons()
	require.Contains(t, call(h.ListPendingUploads, 200, empty), `"status":"unmatched"`)
	stage()
	require.Equal(t, first, id)
	require.Equal(t, 1, strings.Count(call(h.ListPendingUploads, 200, empty), first))
	tenant = 2
	require.NotContains(t, call(h.ListPendingUploads, 200, empty), first)
	call(h.ConfirmPendingUpload, 404, create)
	call(h.SkipPendingUpload, 409, empty)
	tenant = 1
	role = types.TenantRoleViewer
	call(h.CheckPendingUpload, 403, empty)
	call(h.StageLibraryUpload, 403, nil)
	role = types.TenantRoleContributor
	call(h.SkipPendingUpload, 200, empty)
	require.NotContains(t, call(h.ListPendingUploads, 200, empty), first)
	call(h.ConfirmPendingUpload, 404, create)
	stage()
	call(h.Upload, 409, nil)
	require.Equal(t, text, call(h.DownloadPendingUpload, 200, empty))
	call(h.ConfirmPendingUpload, 400, empty)
	require.Contains(t, call(h.CheckPendingUpload, 200, empty), "海外市场周报")
	for _, model := range []any{&types.DocumentLibraryDocument{}, &types.DocumentLibraryVersion{}, &types.DocumentLibraryTerm{}, &types.DocumentLibraryLink{}} {
		var n int64
		require.NoError(t, db.Model(model).Count(&n).Error)
		require.Zero(t, n)
	}
	call(h.ConfirmPendingUpload, 201, create)
	call(h.ConfirmPendingUpload, 404, create)
	var doc types.DocumentLibraryDocument
	require.NoError(t, db.First(&doc).Error)
	require.Equal(t, "A/B", doc.FolderPath)
	text += "新增计划"
	stage()
	require.Contains(t, call(h.CheckPendingUpload, 200, empty), doc.ID)
	list = call(h.ListPendingUploads, 200, empty)
	require.Contains(t, list, `"status":"matched"`)
	require.Contains(t, list, doc.ID)
	require.Contains(t, list, "match_percent")
	version := map[string]string{"action": "version", "document_id": doc.ID, "base_version": "2"}
	call(h.ConfirmPendingUpload, 409, version)
	require.Contains(t, call(h.ListPendingUploads, 200, empty), id)
	version["base_version"] = "1"
	call(h.ConfirmPendingUpload, 201, version)
	require.Contains(t, call(h.ListPendingUploads, 200, empty), `"data":[]`)
	require.NoError(t, db.First(&doc).Error)
	require.Equal(t, 2, doc.CurrentVersion)
}
