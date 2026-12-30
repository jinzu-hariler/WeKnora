package handler

import (
	"context"
	"fmt"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"
)

type factWikiMock struct {
	interfaces.WikiPageService
	page types.WikiPage
}

func (m *factWikiMock) GetPageBySlug(context.Context, string, string) (*types.WikiPage, error) {
	return &m.page, nil
}
func (m *factWikiMock) UpdatePage(ctx context.Context, p *types.WikiPage) (*types.WikiPage, error) {
	if _, ok := types.WikiPageWriteSnapshotFromContext(ctx); !ok {
		panic("missing revision fence")
	}
	m.page = *p
	m.page.Version++
	return &m.page, nil
}

type factKBMock struct {
	interfaces.KnowledgeBaseService
}

func (factKBMock) GetKnowledgeBaseByID(context.Context, string) (*types.KnowledgeBase, error) {
	k := &types.KnowledgeBase{ID: "a", TenantID: 1}
	k.IndexingStrategy.WikiEnabled = true
	return k, nil
}
func TestWikiFactReview(t *testing.T) {
	db, e := gorm.Open(sqlite.Open(":memory:"))
	require.NoError(t, e)
	sql, e := os.ReadFile("../../migrations/sqlite/000070_wiki_fact_reviews.up.sql")
	require.NoError(t, e)
	require.NoError(t, db.Exec(string(sql)).Error)
	sql, e = os.ReadFile("../../migrations/sqlite/000071_wiki_fact_agent.up.sql")
	require.NoError(t, e)
	require.NoError(t, db.Exec(string(sql)).Error)
	sql, e = os.ReadFile("../../migrations/sqlite/000077_wiki_fact_rules.up.sql")
	require.NoError(t, e)
	require.NoError(t, db.Exec(string(sql)).Error)
	require.NoError(t, db.AutoMigrate(&routingSettings{}, &businessAgentControl{}))
	require.NoError(t, db.Create(&routingSettings{TenantID: 1, AdvisorID: "a", ModelID: "unavailable-routing-model"}).Error)
	require.NoError(t, db.Exec(`CREATE TABLE knowledges(id text,tenant_id int,knowledge_base_id text,deleted_at text,parse_status text,enable_status text,metadata text,file_name text,title text);
 CREATE TABLE chunks(id text,tenant_id int,knowledge_base_id text,knowledge_id text,deleted_at text,is_enabled bool,content text,chunk_index int,chunk_type text);
 CREATE TABLE document_library_links(tenant_id int,knowledge_base_id text,document_id text,knowledge_id text,sync_status text,synced_version int,pending_version int);
 CREATE TABLE document_library_documents(id text,tenant_id int,effective_version int,recycled_at text,purging bool);
 INSERT INTO knowledges VALUES ('k',1,'a',NULL,'completed','enabled','{}','test.pdf','');
 INSERT INTO chunks VALUES ('c',1,'a','k',NULL,true,'时限为24小时',3,'text');`).Error)
	wiki := &factWikiMock{page: types.WikiPage{ID: "p", KnowledgeBaseID: "a", TenantID: 1, Status: "published", Version: 1, Content: "时限为30天", SourceRefs: types.StringArray{"k"}, ChunkRefs: types.StringArray{"c"}}}
	chat := &routingChat{started: make(chan string, 8), respond: make(chan string, 8)}
	h := WikiPageHandler{db: db, kbService: factKBMock{}, wikiService: wiki, models: routingModels{llm: chat}}
	prev := ""
	call := func(action string, want int) {
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Set(types.TenantIDContextKey.String(), uint64(1))
		c.Set(types.UserIDContextKey.String(), "tester")
		c.Params = gin.Params{{Key: "kb_id", Value: "a"}}
		c.Request = httptest.NewRequest("POST", "/", strings.NewReader(fmt.Sprintf(`{"Action":"%s","Previous":"%s","Slug":"x","Version":%d}`, action, prev, wiki.page.Version)))
		h.FactReview(c)
		require.Equal(t, want, w.Code, w.Body.String())
		if want == 200 {
			var row wikiFactReview
			require.NoError(t, db.Order("created_at desc").Take(&row).Error)
			prev = row.ID
		}
	}
	chat.respond <- `{"State":"wiki","Subject":"服务","Metric":"时限","Scope":"当前申请","Left":"30天","Right":"24小时","Reason":"时限不符","Before":"时限为30天","After":"时限为24小时","Evidence":[{"ID":"c","Quote":"时限为24小时"}]}`
	call("check", 200)
	chat.respond <- `{"State":"uncertain","Reason":"这轮缺乏信息"}`
	call("check", 200)
	var retained wikiFactReview
	require.NoError(t, db.Where("id=?", prev).Take(&retained).Error)
	require.Equal(t, "wiki", retained.State)
	require.Contains(t, retained.Payload, "这轮缺乏信息")
	chat.respond <- ""
	call("check", 504)
	var timeout wikiFactAttempt
	require.NoError(t, db.Where("origin='manual' AND page_id='p'").Take(&timeout).Error)
	require.Contains(t, timeout.Problem, "超时")
	chat.respond <- "invalid json"
	call("check", 422)
	require.Equal(t, 1, wiki.page.Version)
	db.Exec("UPDATE chunks SET content='时限为48小时'")
	call("apply", 409)
	db.Exec("UPDATE chunks SET content='时限为24小时'")
	call("apply", 200)
	require.Equal(t, "时限为24小时", wiki.page.Content)
	call("apply", 409)
	chat.respond <- `{"State":"clear","Reason":"一致","Evidence":[{"ID":"c","Quote":"伪造引文"}]}`
	call("check", 422)
	chat.respond <- `{"State":"clear","Reason":"一致","Evidence":[{"ID":"c","Quote":"时限为24小时"}]}`
	call("check", 200)
	var row wikiFactReview
	require.NoError(t, db.Where("id=?", prev).Take(&row).Error)
	require.Equal(t, "clear", row.State)
	require.NoError(t, db.Exec(`CREATE TABLE wiki_pages(id text,slug text,title text,tenant_id int,knowledge_base_id text,status text,page_type text,version int,updated_at datetime,deleted_at datetime);
 INSERT INTO wiki_pages VALUES ('p','x','sample',1,'a','published','concept',3,datetime('now','-3 minutes'),NULL);`).Error)
	now := time.Now()
	cfg, e := factConfig(db, 1, "a")
	require.NoError(t, e)
	require.False(t, cfg.AutoCheck || cfg.Daily)
	_, kind := nextFactPage(db, cfg, now)
	require.Empty(t, kind)
	cfg.AutoCheck = true
	cfg.AutoSince = now.Unix()
	_, kind = nextFactPage(db, cfg, now)
	require.Empty(t, kind)
	cfg.AutoSince = now.Unix() - 600
	require.NoError(t, db.Create(&cfg).Error)
	q, _ := factQueue(db, cfg, now)
	var total int64
	require.NoError(t, q.Select("p.id").Count(&total).Error)
	require.EqualValues(t, 1, total)
	require.NoError(t, setBusiness(db, 1, []string{"fact"}, "paused"))
	h.factTick()
	require.NoError(t, db.Model(&wikiFactAttempt{}).Count(&total).Error)
	require.Zero(t, total)
	require.NoError(t, setBusiness(db, 1, []string{"fact"}, "running"))
	wiki.page.Version = 3
	chat.started = make(chan string, 3)
	chat.respond <- `{"State":"clear","Reason":"一致","Evidence":[{"ID":"c","Quote":"时限为24小时"}]}`
	h.factTick()
	var got wikiFactReview
	require.NoError(t, db.Where("actor='incremental'").Take(&got).Error)
	require.Equal(t, "clear", got.State)
	require.Equal(t, 3, wiki.page.Version)
	_, kind = nextFactPage(db, cfg, now)
	require.Empty(t, kind)
	cfg.AutoCheck = false
	cfg.Daily = true
	cfg.DailySince = now.Unix()
	require.Zero(t, factSweep(cfg, now))
	_, kind = nextFactPage(db, cfg, now.Add(25*time.Hour))
	require.Equal(t, "daily", kind)
	// The automatic run superseded the previously opened manual record.
	call("check", 409)
	prev = got.ID
	for _, method := range []string{"GET", "PUT", "GET"} {
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Set(types.TenantIDContextKey.String(), uint64(1))
		c.Params = gin.Params{{Key: "kb_id", Value: "a"}}
		c.Request = httptest.NewRequest(method, "/", strings.NewReader(`{"model_id":"test","hour":8,"prompt":"核实币种"}`))
		h.FactAgent(c)
		require.Equal(t, 200, w.Code, w.Body.String())
	}
	saved, e := factConfig(db, 1, "a")
	require.NoError(t, e)
	require.Equal(t, "核实币种", saved.Prompt)
	require.False(t, saved.AutoCheck || saved.Daily)
	db.Exec("UPDATE knowledges SET enable_status='disabled'")
	call("check", 422)
}
func TestWikiFactSource(t *testing.T) {
	s := factSnapshot{Parts: []factPart{{"a", "a", "A", "时限24小时", 1, 1}, {"b", "b", "B", "时限30天", 1, 1}}}
	r := factResult{State: "source", Subject: "服务", Metric: "时限", Scope: "当前申请", Left: "24小时", Right: "30天", Reason: "不同", Target: "a", Evidence: []factQuote{{"a", "时限24小时"}, {"b", "时限30天"}}}
	require.True(t, validateFact(s, r, factResult{}))
	old := factRecord(s, r)
	require.False(t, sourceUpdated(old, s))
	s.Parts[0].Version++
	require.True(t, sourceUpdated(old, s))
	s.Parts[1].KnowledgeID = "a"
	require.False(t, validateFact(s, r, factResult{}))
}
