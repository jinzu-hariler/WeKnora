package handler

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"mime/multipart"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	filesvc "github.com/Tencent/WeKnora/internal/application/service/file"
	"github.com/Tencent/WeKnora/internal/config"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

type librarySyncKnowledge struct {
	interfaces.KnowledgeService
	created     string
	replaced    []string
	fail        bool
	parseFailed bool
	reparsed    int
	deleted     []string
}

func (k *librarySyncKnowledge) CreateKnowledgeFromFile(_ context.Context, _ string, _ *multipart.FileHeader, metadata map[string]string, _ *bool, _ string, _ []string, _ string, _ *types.KnowledgeProcessOverrides) (*types.Knowledge, error) {
	k.created = metadata["document_library_version"]
	return &types.Knowledge{ID: "copy", ParseStatus: types.ParseStatusCompleted}, nil
}
func (k *librarySyncKnowledge) ReplaceKnowledgeFile(_ context.Context, _ string, _ *multipart.FileHeader, _ string, metadata map[string]string) (*types.Knowledge, error) {
	k.replaced = append(k.replaced, metadata["document_library_version"])
	if k.parseFailed {
		bad := &types.Knowledge{ID: "copy", ParseStatus: types.ParseStatusFailed}
		return bad, types.NewDuplicateFileError(bad)
	}
	if k.fail {
		return nil, fmt.Errorf("storage unavailable")
	}
	return &types.Knowledge{ID: "copy", ParseStatus: types.ParseStatusCompleted}, nil
}

func (k *librarySyncKnowledge) ReparseKnowledge(_ context.Context, id string, _ *types.KnowledgeProcessOverrides) (*types.Knowledge, error) {
	k.reparsed++
	return &types.Knowledge{ID: id, ParseStatus: types.ParseStatusCompleted}, nil
}
func (k *librarySyncKnowledge) DeleteKnowledge(_ context.Context, id string) error {
	if k.fail {
		return fmt.Errorf("storage unavailable")
	}
	k.deleted = append(k.deleted, id)
	return nil
}

func TestLibrarySimilarity(t *testing.T) {
	require.Empty(t, libraryContentHash("  \n"))
	require.Equal(t, libraryContentHash("A B"), libraryContentHash("\uFEFFA\r\n B "))
	require.NotEqual(t, libraryContentHash("50%"), libraryContentHash("5%"))
	require.Zero(t, libraryScore("营销.doc", "海外.doc", "海外市场周报月报营销推广，你需要的模板都在这-2022年必看", "在邀约海外红人时就犯了1、2大忌，大家需要熟练掌握"))
	text := strings.Repeat("Forbes Asia 每季度提供远程培训，完整服务范围详见管理细则。", 5)
	require.GreaterOrEqual(t, libraryScore("报价_V2.docx", "报价.doc", text+"100元", text+"200元"), 90)
	require.Less(t, libraryScore("报价_V2.docx", "报价.doc", "无关内容", "一份其它的稿件"), 75)
}

type libraryCatalogFiles struct{ interfaces.FileService }

func (s libraryCatalogFiles) CopyFile(ctx context.Context, src string, tenant uint64, owner string) (string, error) {
	if len([]rune(owner)) > 64 {
		return "", fmt.Errorf("resource owner exceeds varchar(64)")
	}
	return s.FileService.CopyFile(ctx, src, tenant, owner)
}

func TestLibraryDirectActivationAndSync(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	pool, _ := db.DB()
	pool.SetMaxOpenConns(1)
	defer pool.Close()
	require.NoError(t, db.AutoMigrate(&pendingUpload{}, &types.DocumentLibraryDocument{}, &types.DocumentLibraryVersion{}, &types.DocumentLibraryTerm{}, &types.DocumentLibraryLink{}, &types.Knowledge{}))
	h := &DocumentLibraryHandler{db: db, fileService: libraryCatalogFiles{filesvc.NewLocalFileService(t.TempDir(), "")}, tenantService: libraryTestTenants{}}
	admin, editor := types.TenantRoleAdmin, types.TenantRoleContributor
	docID := ""
	makeContext := func(tenant uint64, role types.TenantRole, version int, payload string) (*gin.Context, *httptest.ResponseRecorder) {
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Set(types.TenantIDContextKey.String(), tenant)
		c.Set(types.UserIDContextKey.String(), "tester")
		c.Params = gin.Params{{Key: "id", Value: docID}, {Key: "version", Value: strconv.Itoa(version)}}
		c.Request = httptest.NewRequest("POST", "/", strings.NewReader(payload)).WithContext(types.WithCaller(context.Background(), types.Caller{TenantID: tenant, Role: role, UserID: "tester"}))
		return c, w
	}
	upload := func(check bool, name, text, confirm string, tenant uint64) string {
		t.Helper()
		c, w := makeContext(tenant, editor, 0, "")
		var buf bytes.Buffer
		mw := multipart.NewWriter(&buf)
		part, e := mw.CreateFormFile("file", name)
		require.NoError(t, e)
		_, e = part.Write([]byte(text))
		require.NoError(t, e)
		require.NoError(t, mw.WriteField("confirm_content", confirm))
		require.NoError(t, mw.WriteField("include_preview", "true"))
		require.NoError(t, mw.Close())
		c.Request = httptest.NewRequest("POST", "/", &buf).WithContext(c.Request.Context())
		c.Request.Header.Set("Content-Type", mw.FormDataContentType())
		if check {
			h.Candidates(c)
		} else {
			h.Upload(c)
		}
		require.Less(t, w.Code, 300, w.Body.String())
		return w.Body.String()
	}
	original := strings.Repeat("营销计划模板可参考海外市场周报月报营销推广，你需要的模板都在这。", 6) + "2022年必看"
	longName := strings.Repeat("海外营销白皮书", 8) + ".txt"
	first := upload(false, longName, original, "", 1)
	var saved struct {
		Data struct{ Document types.DocumentLibraryDocument }
	}
	require.NoError(t, json.Unmarshal([]byte(first), &saved))
	docID = saved.Data.Document.ID
	require.NotEmpty(t, docID)
	require.NotContains(t, first, "approval_status")
	require.Equal(t, 1, saved.Data.Document.EffectiveVersion)
	require.Contains(t, upload(true, "other.txt", original, "", 2), `"data":[]`)
	require.Contains(t, upload(true, "other.txt", original, "", 1), `"kind":"file"`)
	require.Contains(t, upload(false, "same.txt", original, "", 1), `"kind":"file"`)
	require.Contains(t, upload(true, "other.txt", "海外邀约红人时就犯了1、2大忌，大家需要熟练掌握。", "", 1), `"data":[]`)
	require.Contains(t, upload(true, "营销_V2.txt", original+" 新增报价", "", 1), `"kind":"version"`)
	require.Contains(t, upload(true, "other.txt", original+"  ", "", 1), `"kind":"content"`)
	require.Contains(t, upload(false, "other.txt", original+"  ", "", 1), `"kind":"content"`)
	verify := func(latest, effective int) {
		t.Helper()
		var d types.DocumentLibraryDocument
		require.NoError(t, db.First(&d, "id=?", docID).Error)
		require.Equal(t, latest, d.CurrentVersion)
		require.Equal(t, effective, d.EffectiveVersion)
	}
	verify(1, 1)
	require.Contains(t, upload(true, "copy.txt", original+"  ", "", 1), `"preview":`)
	verify(1, 1)
	kb := &librarySyncKnowledge{}
	h.cfg = &config.Config{}
	h.knowledgeService = kb
	h.kbService = documentLibraryKBLookup{kb: &types.KnowledgeBase{ID: "demo", TenantID: 1, CreatorID: "tester"}}
	c, w := makeContext(1, admin, 1, `{"knowledge_base_id":"demo"}`)
	h.AddLink(c)
	require.Equal(t, 201, w.Code, w.Body.String())
	require.Equal(t, "1", kb.created)
	require.NoError(t, db.Create(&types.Knowledge{ID: "copy", TenantID: 1, KnowledgeBaseID: "demo", Metadata: types.JSON(fmt.Sprintf(`{"document_library_id":%q,"document_library_version":"1"}`, docID))}).Error)
	require.NoError(t, db.Exec("CREATE TABLE users (id text,username text)").Error)
	require.NoError(t, db.Exec("CREATE TABLE knowledge_bases (id text,tenant_id integer,name text,deleted_at datetime)").Error)
	require.NoError(t, db.Model(&types.DocumentLibraryLink{}).Where("document_id=?", docID).Updates(map[string]any{"sync_status": "processing", "pending_version": 1, "synced_version": 0}).Error)
	require.NoError(t, db.Model(&types.Knowledge{}).Where("id='copy'").Updates(map[string]any{"parse_status": "completed", "custom_metadata": types.JSON(`{"独立字段":"保留"}`)}).Error)
	c, w = makeContext(1, admin, 1, "")
	h.List(c)
	require.Contains(t, w.Body.String(), `"synced_count":1`)
	saveFields := func(role types.TenantRole, body string, code int) {
		c, w := makeContext(1, role, 1, body)
		h.UpdateBusinessMetadata(c)
		require.Equal(t, code, w.Code, w.Body.String())
	}
	payload := `{"revision":0,"fields":{"地区":"美国","负责人":"A"}}`
	saveFields(types.TenantRoleViewer, payload, 403)
	saveFields(admin, `{"revision":0,"fields":{"document_library_id":"fake"}}`, 400)
	saveFields(admin, `{"revision":0,"fields":{"独立字段":"冲突"}}`, 409)
	saveFields(admin, payload, 200)
	saveFields(admin, payload, 409)
	var copyRow types.Knowledge
	require.NoError(t, db.First(&copyRow, "id='copy'").Error)
	require.JSONEq(t, `{"独立字段":"保留","地区":"美国","负责人":"A"}`, string(copyRow.CustomMetadata))
	saveFields(admin, `{"revision":1,"fields":{}}`, 200)
	require.NoError(t, db.First(&copyRow, "id='copy'").Error)
	require.JSONEq(t, `{"独立字段":"保留"}`, string(copyRow.CustomMetadata))
	upload(false, "营销_v2.txt", original+" 新增报价", "", 1)
	verify(2, 2)
	require.Equal(t, []string{"2"}, kb.replaced)
	kb.fail = true
	c, w = makeContext(1, editor, 1, "")
	h.Restore(c)
	require.Equal(t, 201, w.Code, w.Body.String())
	require.Contains(t, w.Body.String(), `"sync_failed":true`)
	verify(3, 3)
	require.Contains(t, w.Body.String(), longName)
	require.Equal(t, []string{"2", "3"}, kb.replaced)
	kb.fail = false
	retry := func(n int, tenant uint64, role types.TenantRole, code int) {
		t.Helper()
		c, w := makeContext(tenant, role, n, "")
		h.RetryLibrarySync(c)
		require.Equal(t, code, w.Code, w.Body.String())
	}
	retry(3, 1, editor, 403)
	retry(3, 2, admin, 404)
	retry(2, 1, admin, 404)
	retry(3, 1, admin, 200)
	retry(3, 1, admin, 200)
	require.Equal(t, []string{"2", "3", "3"}, kb.replaced)
	upload(false, "营销.txt", original+"  ", libraryContentHash(original), 1)
	verify(4, 4)
	require.Len(t, kb.replaced, 4)
	upload(false, "blank.txt", "   ", "", 1)
	verify(5, 4)
	require.Len(t, kb.replaced, 4)
	c, w = makeContext(1, editor, 5, "")
	h.Restore(c)
	require.Equal(t, 409, w.Code)
	verify(5, 4)
	require.NoError(t, db.Model(&types.DocumentLibraryVersion{}).Where("version=4").Update("file_hash", "invalid").Error)
	retry(4, 1, admin, 502)
	c, w = makeContext(1, editor, 4, "")
	h.Restore(c)
	require.Equal(t, 502, w.Code)
	verify(5, 4)
	c, w = makeContext(1, editor, 4, "")
	h.Versions(c)
	require.NotContains(t, w.Body.String(), "approval_status")
	require.Contains(t, w.Body.String(), `"effective_version":4`)
	quote := "媒体:测试站;点位:首页;地区:美国;币种:USD;计价单位:天;价格类型:刊例;生效日期:2026-01-01;截止日期:2026-12-31;报价:100"
	upload(false, "报价.txt", quote, "", 1)
	verify(6, 6)
	before := len(kb.replaced)
	result := upload(false, "报价2.txt", strings.Replace(quote, "报价:100", "报价:120", 1), "", 1)
	require.Contains(t, result, "有效期重叠")
	verify(7, 6)
	require.Len(t, kb.replaced, before)
	c, w = makeContext(1, editor, 7, "")
	h.Restore(c)
	require.Equal(t, 403, w.Code)
	c, w = makeContext(1, admin, 7, "")
	h.Restore(c)
	require.Equal(t, 201, w.Code)
	verify(8, 8)
	require.Len(t, kb.replaced, before+1)
	require.NoError(t, db.Model(&types.DocumentLibraryLink{}).Where("document_id=?", docID).Update("sync_status", "failed").Error)
	kb.parseFailed = true
	retry(8, 1, admin, 200)
	retry(8, 1, admin, 200)
	require.Equal(t, 1, kb.reparsed)
	change := func(action string, rev, code int) {
		c, w := makeContext(1, admin, 8, fmt.Sprintf(`{"action":"%s","items":[{"id":%q,"revision":%d,"version":8}],"confirmation":"DELETE"}`, action, docID, rev))
		h.ManageLibrary(c)
		require.Equal(t, code, w.Code, w.Body.String())
	}
	change("trash", 2, 200)
	require.Empty(t, kb.deleted)
	change("restore", 3, 200)
	change("trash", 4, 200)
	kb.fail = true
	change("purge", 5, 500)
	change("restore", 6, 409)
	kb.fail = false
	change("purge", 6, 200)
	require.Equal(t, []string{"copy"}, kb.deleted)
}

func TestLibraryBusinessConflicts(t *testing.T) {
	q := "媒体:测试站;点位:首页;地区:美国;币种:USD;计价单位:天;价格类型:刊例;生效日期:2026-01-01;截止日期:2026-12-31;报价:100"
	diff := strings.Replace(q, "报价:100", "报价:120", 1)
	require.NotEmpty(t, businessConflict(q, diff))
	require.Empty(t, businessConflict(q, q+".00"))
	for _, term := range []string{"美国", "首页", "USD", "刊例", "天", "测试站"} {
		require.Empty(t, businessConflict(q, strings.Replace(diff, term, "不同", 1)))
	}
	require.Empty(t, businessConflict(q, strings.ReplaceAll(diff, "2026", "2027")))
	policy := "平台:平台甲;范围:北美;行为:站外投放;生效日期:2026-03-01;截止日期:2026-12-31;政策:允许"
	deny := strings.Replace(policy, "允许", "禁止", 1)
	require.NotEmpty(t, businessConflict(policy, deny))
	require.Empty(t, businessConflict(policy, strings.Replace(deny, "北美", "欧洲", 1)))
	require.Empty(t, businessConflict(policy, strings.Replace(deny, "禁止", "建议", 1)))
}
