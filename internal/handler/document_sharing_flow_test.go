package handler

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/Tencent/WeKnora/internal/application/access"
	"github.com/Tencent/WeKnora/internal/masterversion"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

// Only the parser/model boundaries are substituted. Persist the bytes
// delivered by the real distribution path as chunks and query them through
// the production published-version filter and Wiki snapshot reader.
type sharedTestCopies struct {
	interfaces.KnowledgeService
	f      *libraryShareFixture
	failKB string
	writes map[string]int
}

func (k *sharedTestCopies) install(ctx context.Context, kb, id, name string, file *multipart.FileHeader, meta map[string]string) (*types.Knowledge, error) {
	t := k.f.t
	require.NoError(t, access.RequireKBWrite(ctx, &types.KnowledgeBase{ID: kb, TenantID: 1}))
	require.Equal(t, uint64(2), types.CallerFromContext(ctx).TenantID)
	require.Equal(t, "B", types.CallerFromContext(ctx).UserID)
	owner, _ := types.TenantIDFromContext(ctx)
	require.Equal(t, uint64(1), owner)
	k.writes[kb]++
	if k.failKB == kb {
		return nil, errors.New("synthetic sync failure")
	}
	reader, err := file.Open()
	require.NoError(t, err)
	defer reader.Close()
	body, err := io.ReadAll(reader)
	require.NoError(t, err)
	md, err := json.Marshal(meta)
	require.NoError(t, err)
	row := &types.Knowledge{ID: id, KnowledgeBaseID: kb, TenantID: 1, FileName: name, Metadata: md, CustomMetadata: types.JSON("{}"), ParseStatus: "completed", EnableStatus: "enabled"}
	require.NoError(t, k.f.db.Save(row).Error)
	k.f.sql("DELETE FROM chunks WHERE knowledge_id=?", id)
	k.f.sql("INSERT INTO chunks VALUES (?,?,?,1,NULL,true,?,0,'text')", id+"-chunk", kb, id, string(body))
	return row, nil
}
func (k *sharedTestCopies) CreateKnowledgeFromFile(ctx context.Context, kb string, file *multipart.FileHeader, meta map[string]string, _ *bool, name string, _ []string, _ string, _ *types.KnowledgeProcessOverrides) (*types.Knowledge, error) {
	return k.install(ctx, kb, kb+"-"+strings.ReplaceAll(meta["document_library_id"], "-", ""), name, file, meta)
}
func (k *sharedTestCopies) ReplaceKnowledgeFile(ctx context.Context, id string, file *multipart.FileHeader, name string, meta map[string]string) (*types.Knowledge, error) {
	return k.install(ctx, id[:1], id, name, file, meta)
}

func TestLibrarySharedToWiki(t *testing.T) {
	f := newSharedFixture(t)
	f.bind("s", true)
	f.sql("CREATE TABLE chunks (id TEXT, knowledge_base_id TEXT, knowledge_id TEXT,tenant_id INT,deleted_at TIMESTAMP,is_enabled BOOL,content TEXT,chunk_index INT,chunk_type TEXT)")
	f.sql("CREATE TABLE wiki_pages(id TEXT,slug TEXT,tenant_id INTEGER,knowledge_base_id TEXT,title TEXT,content TEXT,source_refs TEXT,chunk_refs TEXT,version INTEGER,status TEXT,page_type TEXT,deleted_at TIMESTAMP,updated_at TIMESTAMP)")

	require.NoError(t, f.db.Create(&routingSettings{TenantID: 1, AdvisorID: "a", MediaID: "m", Mode: "auto", Threshold: 90}).Error)
	require.NoError(t, f.db.Create(&routingSettings{TenantID: 2, Mode: "manual"}).Error)
	if f.db.Dialector.Name() == "sqlite" {
		require.NoError(t, f.db.AutoMigrate(&wikiFactReview{}, &wikiFactAttempt{}, &wikiFactAgent{}))
		for _, name := range []string{"000067_media_json", "000068_media_agent", "000069_media_web"} {
			migration, err := os.ReadFile("../../migrations/sqlite/" + name + ".up.sql")
			require.NoError(t, err)
			f.sql(string(migration))
		}
	}
	copies := &sharedTestCopies{f: f, writes: map[string]int{}}
	chat := &routingChat{started: make(chan string, 20), respond: make(chan string, 20)}
	f.h.models = routingModels{llm: chat}
	f.h.knowledgeService = copies
	// No worker goroutine. Run exactly the jobs that the shared uploads committed.
	resume := func(id string, answer string) {
		t.Helper()
		var run RoutingRun
		require.NoError(t, f.db.Where("document_id=? AND due_at>=0", id).Take(&run).Error)
		require.Equal(t, uint64(2), run.CallerTenantID)
		require.Equal(t, uint64(1), run.TenantID)
		if answer != "" {
			chat.respond <- answer
		}
		f.h.resumeRoute(run)
	}
	const left = "媒体 M 在甲榜 2026 Q4 全球排名第 1。"
	const right = "媒体 M 在甲榜 2026 Q4 全球排名第 3。"
	const quote = "媒体:测试站;点位:首页;地区:美国;币种:USD;计价单位:天;价格类型:刊例;生效日期:2026-01-01;截止日期:2026-12-31;报价:100"
	a := f.upload("", "a.txt", left, "")
	b := f.upload("", "b.txt", right+"\n"+quote, "")
	f.sql(`INSERT INTO document_media_exports (tenant_id,knowledge_id,version_id,state,web_state) SELECT 1,'A',id,'queued','' FROM document_library_versions WHERE document_id=?`, a)
	f.sql(`INSERT INTO document_media_exports (tenant_id,knowledge_id,version_id,state,web_state) SELECT 1,'B',id,'done','held' FROM document_library_versions WHERE document_id=?`, b)
	f.sql(`INSERT INTO document_media_exports (tenant_id,knowledge_id,version_id,state,web_state) SELECT 1,'C',id,'done','complete' FROM document_library_versions WHERE document_id=?`, b)
	require.NoError(t, setBusiness(f.db, 1, businessNames, "stopped"))
	require.NoError(t, setBusiness(f.db, 1, businessNames, "running"))
	resume(a, bothRoutes)
	resume(b, bothRoutes)
	require.Equal(t, map[string]int{"a": 2, "m": 2}, copies.writes)
	listing := f.call("GET", "", nil, 200)
	require.Contains(t, listing, "Visible KB")
	require.NotContains(t, listing, "Hidden KB")
	require.NotContains(t, listing, `"link_count":2`)
	count := func(kb string, n int64) {
		t.Helper()
		var found int64
		require.NoError(t, masterversion.PublishedLibrary(f.db.Model(&types.Knowledge{}).Where("tenant_id=1 AND knowledge_base_id=?", kb)).Count(&found).Error)
		require.Equal(t, n, found)
	}
	count("a", 2)
	count("m", 2)
	x, y := "a-"+strings.ReplaceAll(a, "-", ""), "a-"+strings.ReplaceAll(b, "-", "")
	page := types.WikiPage{ID: "p", Slug: "m", TenantID: 1, KnowledgeBaseID: "a", Version: 1, PageType: "concept", Status: "published", Title: "媒体 M", Content: "本页汇总媒体排名。", SourceRefs: types.StringArray{x, y}, ChunkRefs: types.StringArray{x + "-chunk", y + "-chunk"}}
	wiki := &factWikiMock{page: page}
	f.sql("INSERT INTO wiki_pages VALUES ('p','m',1,'a',?,?,?,?,1,'published','concept',NULL,CURRENT_TIMESTAMP)", page.Title, page.Content, page.SourceRefs, page.ChunkRefs)
	h := WikiPageHandler{db: f.db, kbService: factKBMock{}, wikiService: wiki, models: f.h.models}
	prev := ""
	check := func(answer string, code int, state string) {
		t.Helper()
		if answer != "" {
			chat.respond <- answer
		}
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Set(types.TenantIDContextKey.String(), uint64(1))
		c.Set(types.UserIDContextKey.String(), "A")
		c.Params = gin.Params{{Key: "kb_id", Value: "a"}}
		c.Request = httptest.NewRequest("POST", "/", strings.NewReader(fmt.Sprintf(`{"Action":"check","Slug":"m","Version":1,"Previous":%q}`, prev)))
		h.FactReview(c)
		require.Equal(t, code, w.Code, w.Body.String())
		var row wikiFactReview
		require.NoError(t, f.db.Order("created_at DESC").Take(&row).Error)
		require.Equal(t, state, row.State)
		if code != 200 {
			require.Equal(t, prev, row.ID)
		}
		prev = row.ID
	}
	review := factResult{State: "source", Reason: "排名冲突", Subject: "媒体 M", Scope: "甲榜 2026 Q4 全球", Metric: "排名", Left: "第 1", Right: "第 3", Target: y + "-chunk", Evidence: []factQuote{{x + "-chunk", left}, {y + "-chunk", right}}}
	raw, _ := json.Marshal(review)
	check(string(raw), 200, "source")
	check("", 409, "source")
	// The pending inbox, comparison and release must work from a fresh request.
	revised := left + "\n" + strings.Replace(quote, "报价:100", "报价:120", 1)
	staged := f.call("POST", "/pending", map[string]string{"name": "b-v2.txt", "folder": "team/weekly", "body": revised}, 200)
	var pending struct{ Data pendingUpload }
	require.NoError(t, json.Unmarshal([]byte(staged), &pending))
	require.NotEmpty(t, pending.Data.ID)
	inbox := f.call("GET", "/pending", nil, 200)
	require.Contains(t, inbox, `"status":"matched"`)
	require.Contains(t, inbox, b)
	pp := "/pending/" + pending.Data.ID
	require.Contains(t, f.call("POST", pp+"/check", nil, 200), "报价:120")
	require.Contains(t, f.call("GET", "/"+b+"/versions/1/text", nil, 200), "报价:100")
	require.Equal(t, map[string]int{"a": 2, "m": 2}, copies.writes)
	f.call("POST", pp+"/confirm", map[string]string{"action": "version", "document_id": b, "base_version": "1"}, 201)
	require.NotContains(t, f.call("GET", "/pending", nil, 200), pending.Data.ID)
	var d types.DocumentLibraryDocument
	require.NoError(t, f.db.Where("id=?", b).Take(&d).Error)
	require.Equal(t, 2, d.CurrentVersion)
	require.Equal(t, 1, d.EffectiveVersion)
	check("", 409, "source")
	count("a", 2)
	count("m", 2)
	snap, err := factSources(f.db, &page)
	require.NoError(t, err)
	require.Contains(t, fmt.Sprint(snap.Parts), right)
	api := "/" + b + "/versions/2/"
	f.call("POST", api+"approve", nil, 403)
	f.sql("UPDATE organization_tenant_members SET role='admin' WHERE id='b1'")
	copies.failKB = "m"
	require.Contains(t, f.call("POST", api+"approve", nil, 200), `"sync_failed":true`)
	count("a", 2)
	count("m", 1)
	rows := f.call("GET", "", nil, 200)
	require.Contains(t, rows, `"needs_sync_retry":true`)
	require.NotContains(t, rows, "Hidden KB")
	require.Equal(t, map[string]int{"a": 3, "m": 3}, copies.writes)
	copies.failKB = ""
	f.call("POST", api+"retry-sync", nil, 200)
	f.call("POST", api+"retry-sync", nil, 200)
	require.Equal(t, map[string]int{"a": 3, "m": 4}, copies.writes)
	count("m", 2)
	snap, err = factSources(f.db, &page)
	require.NoError(t, err)
	require.NotContains(t, fmt.Sprint(snap.Parts), right)
	review.State = "clear"
	review.Reason = "更正后排名一致"
	review.Evidence[1].Quote = left
	raw, _ = json.Marshal(review)
	check(string(raw), 200, "clear")
	f.call("POST", "/manage", fmt.Sprintf(`{"action":"trash","items":[{"id":%q,"version":2,"revision":1}]}`, b), 200)
	count("a", 1)
	count("m", 1)
	_, err = factSources(f.db, &page)
	require.Error(t, err)
	f.call("POST", "/manage", fmt.Sprintf(`{"action":"restore","items":[{"id":%q,"version":2,"revision":2}]}`, b), 200)
	count("a", 2)
	count("m", 2)
	later := f.upload("", "later.txt", "later file", "")
	f.bind("s", false)
	resume(later, "")
	require.Len(t, chat.started, 4, "two routing calls and two Wiki checks only")
	var states []string
	require.NoError(t, f.db.Table("document_media_exports").Order("knowledge_id").Select("state || web_state AS state").Scan(&states).Error)
	require.Equal(t, []string{"queued", "doneheld", "donecomplete"}, states)
	f.call("GET", "", nil, 403)
	f.as(1, "")
	require.Contains(t, f.call("GET", "", nil, 200), later)
	_, stillShared, err := f.h.kbShares.CheckTenantKBPermission(context.Background(), "a", 2, types.TenantRoleOwner)
	require.NoError(t, err)
	require.True(t, stillShared)
}
