package handler

import (
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func TestWikiFactEvidence(t *testing.T) {
	s := factSnapshot{Wiki: "平台 P 期限为 48 小时。", Parts: []factPart{{ID: "b", KnowledgeID: "b", Content: "平台 P 期限为 24 小时。"}}}
	r := factResult{State: "wiki", Reason: "期限不同", Subject: "平台 P", Metric: "期限", Scope: "本期", Left: "48", Right: "24", Before: s.Wiki, After: s.Parts[0].Content, Evidence: []factQuote{{"b", s.Parts[0].Content}}}
	require.True(t, validateFact(s, r, factResult{}))
	require.True(t, r.canApply(s.Wiki))
	require.False(t, r.canApply(s.Wiki+s.Wiki))
	require.False(t, r.canApply("|"+s.Wiki+"|"))
	require.False(t, r.canApply("```text\n"+s.Wiki+"\n```"))
	require.False(t, r.canApply("~~~\n"+s.Wiki+"\n~~~"))
	r.After += "另一项无关修改"
	require.False(t, r.canApply(s.Wiki))
	r.Evidence = append(r.Evidence, factQuote{"b", "不存在的内容"})
	require.False(t, validateFact(s, r, factResult{}))
	r.Evidence = r.Evidence[:1]
	r.Evidence[0].ID = "wrong-chunk-id"
	require.False(t, validateFact(s, r, factResult{}))
	r.Evidence[0].ID = "b"
	r.Right = "72"
	require.False(t, validateFact(s, r, factResult{}))
	r.Right = "24"
	r.Scope = ""
	require.False(t, validateFact(s, r, factResult{}))
	s.Parts = append(s.Parts, factPart{ID: "c", KnowledgeID: "b", Content: "平台 P 期限为 48 小时。"})
	r.Scope, r.State, r.Target = "本期", "source", "c"
	r.Evidence = []factQuote{{"c", s.Parts[1].Content}, {"b", s.Parts[0].Content}}
	require.False(t, validateFact(s, r, factResult{}), "two passages of one original cannot be a two-document conflict")
	s.Parts[1].KnowledgeID = "different"
	require.True(t, validateFact(s, r, factResult{}))
}

func factFixtureDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, e := gorm.Open(sqlite.Open(":memory:"))
	require.NoError(t, e)
	conn, e := db.DB()
	require.NoError(t, e)
	t.Cleanup(func() { _ = conn.Close() })
	require.NoError(t, db.AutoMigrate(&routingSettings{}, &wikiFactReview{}, &wikiFactAttempt{}, &wikiFactAgent{}, &businessAgentControl{}))
	require.NoError(t, db.Create(&routingSettings{TenantID: 1, AdvisorID: "a"}).Error)
	require.NoError(t, db.Exec(`CREATE TABLE wiki_pages (id TEXT,slug TEXT,tenant_id INTEGER,knowledge_base_id TEXT,title TEXT,content TEXT,source_refs TEXT,chunk_refs TEXT,version INTEGER,status TEXT,page_type TEXT,deleted_at DATETIME,updated_at DATETIME);
 CREATE TABLE knowledges(id text,tenant_id int,knowledge_base_id text,deleted_at text,parse_status text,enable_status text,metadata text,file_name text,title text);
 CREATE TABLE chunks(id text,tenant_id int,knowledge_base_id text,knowledge_id text,deleted_at text,is_enabled bool,content text,chunk_index int,chunk_type text);
 CREATE TABLE document_library_links(tenant_id int,knowledge_base_id text,document_id text,knowledge_id text,sync_status text,synced_version int,pending_version int);
 CREATE TABLE document_library_documents(id text,tenant_id int,effective_version int,recycled_at text,purging bool);
`).Error)
	return db
}

func TestWikiFactCurrentOnly(t *testing.T) {
	db := factFixtureDB(t)
	require.NoError(t, db.Exec(` INSERT INTO knowledges VALUES ('k',1,'a',NULL,'completed','enabled','{}','test.pdf','');
 INSERT INTO chunks VALUES ('c',1,'a','k',NULL,true,'时限为24小时',3,'text');
 INSERT INTO wiki_pages VALUES ('p','x',1,'a','示例','时限为30天','["k"]','["c"]',1,'published','concept',NULL,CURRENT_TIMESTAMP);`).Error)
	h := WikiPageHandler{db: db, kbService: factKBMock{}}
	var page types.WikiPage
	require.NoError(t, db.Take(&page).Error)
	snap, e := factSources(db, &page)
	require.NoError(t, e)
	check := func(want int) {
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Set(types.TenantIDContextKey.String(), uint64(1))
		c.Params = gin.Params{{Key: "kb_id", Value: "a"}}
		c.Request = httptest.NewRequest("GET", "/?pending=1", nil)
		h.FactAgent(c)
		require.Equal(t, 200, w.Code, w.Body.String())
		var out struct {
			Data struct {
				Pending int
				Runs    []any
			}
		}
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &out))
		require.Equal(t, want, out.Data.Pending)
		require.Len(t, out.Data.Runs, want)
	}
	row := wikiFactReview{ID: "1", TenantID: 1, KnowledgeBaseID: "a", PageID: "p", State: "source", Version: 1, RuleVersion: 1, Fingerprint: snap.fingerprint(), CreatedAt: time.Now()}
	require.NoError(t, db.Create(&row).Error)
	check(0)
	for i, state := range []string{"clear", "uncertain", "applied", "source", "wiki"} {
		row.PreviousID = row.ID
		row.ID = string(rune('a' + i))
		row.State = state
		row.RuleVersion = factRuleVersion
		require.NoError(t, db.Create(&row).Error)
		if i < 3 {
			check(0)
		} else {
			check(1)
		}
	}
	require.NoError(t, db.Exec("UPDATE chunks SET content='时限为48小时'").Error)
	check(0)
	require.NoError(t, db.Exec("UPDATE chunks SET content='时限为24小时';UPDATE wiki_pages SET version=2").Error)
	check(0)
}

// Optional replay of isolated responses to the synthetic fixtures. No model is called by tests.
func TestWikiFactCases(t *testing.T) {
	raw, err := os.ReadFile("testdata/wiki_fact_cases.json")
	require.NoError(t, err)
	var cases []struct{ ID, A, B, Want string }
	require.NoError(t, json.Unmarshal(raw, &cases))
	require.Len(t, cases, 18)
	for _, tc := range cases {
		t.Run(tc.ID, func(t *testing.T) {
			s := factSnapshot{Wiki: "以下为参考资料。", Parts: []factPart{{ID: "a", KnowledgeID: "a", Content: tc.A}, {ID: "b", KnowledgeID: "b", Content: tc.B}}}
			r := factResult{State: tc.Want, Reason: "核实适用范围", Evidence: []factQuote{{"a", tc.A}, {"b", tc.B}}}
			switch tc.ID {
			case "a":
				r.Left, r.Right = "第 1", "第 3"
			case "k":
				r.Left, r.Right = "允许", "禁止"
			case "n":
				r.Left, r.Right = "100", "120"
			case "r":
				r.Left, r.Right = "48", "24"
				r.Before, r.After = tc.A, tc.B
				s.Wiki = tc.A
				s.Parts = s.Parts[1:]
				r.Evidence = r.Evidence[1:]
			}
			if r.conflict() {
				r.Subject = "主体"
				r.Metric = "指标"
				r.Scope = "同一期"
				r.Target = "a"
			}
			if dir := os.Getenv("WEKNORA_FACT_FIXTURES"); dir != "" {
				response, e := os.ReadFile(filepath.Join(dir, tc.ID+".json"))
				require.NoError(t, e)
				r = factResult{}
				require.NoError(t, json.Unmarshal(response, &r))
			}
			require.Equal(t, tc.Want, r.State)
			require.True(t, validateFact(s, r, factResult{}), "%+v", r)
			if r.State == "wiki" {
				require.True(t, r.canApply(s.Wiki))
			}
			testFactPaths(t, s, r)
		})
	}
}

// Replay identical evidence through the real request and both background paths.
// No worker is started. The only model response is the fixture under test.
func testFactPaths(t *testing.T, s factSnapshot, r factResult) {
	t.Helper()
	db := factFixtureDB(t)
	now := time.Date(2026, 12, 30, 8, 0, 0, 0, time.UTC)
	wiki := &factWikiMock{page: types.WikiPage{ID: "p", Slug: "x", TenantID: 1, KnowledgeBaseID: "a", PageType: "concept", Status: "published", Version: 1, Content: s.Wiki}}
	for _, part := range s.Parts {
		wiki.page.SourceRefs = append(wiki.page.SourceRefs, part.KnowledgeID)
		wiki.page.ChunkRefs = append(wiki.page.ChunkRefs, part.ID)
		require.NoError(t, db.Exec("INSERT INTO knowledges VALUES (?,1,'a',NULL,'completed','enabled','{}',?,'')", part.KnowledgeID, part.KnowledgeID+".pdf").Error)
		require.NoError(t, db.Exec("INSERT INTO chunks VALUES (?,1,'a',?,NULL,true,?,3,'text')", part.ID, part.KnowledgeID, part.Content).Error)
	}
	require.NoError(t, db.Exec("INSERT INTO wiki_pages VALUES ('p','x',1,'a','test',?,'[]','[]',1,'published','concept',NULL,?)", s.Wiki, now.Add(-48*time.Hour)).Error)
	chat := &routingChat{started: make(chan string, 4), respond: make(chan string, 4)}
	h := WikiPageHandler{db: db, kbService: factKBMock{}, wikiService: wiki, models: routingModels{llm: chat}}
	cfg := wikiFactAgent{TenantID: 1, KnowledgeBaseID: "a", AutoSince: now.Add(-72 * time.Hour).Unix(), DailySince: 1}
	reply, e := json.Marshal(r)
	require.NoError(t, e)
	for _, actor := range []string{"reviewer", "incremental", "daily"} {
		require.NoError(t, db.Exec("DELETE FROM wiki_fact_reviews;DELETE FROM wiki_fact_attempts").Error)
		chat.respond <- string(reply)
		if actor == "reviewer" {
			w := manualFactRequest(&h, "check", "")
			require.Equal(t, 200, w.Code, w.Body.String())
		} else {
			cfg.AutoCheck, cfg.Daily = actor == "incremental", actor == "daily"
			h.runFactAgent(cfg, now)
		}
		var result wikiFactReview
		require.NoError(t, db.Take(&result).Error, actor)
		require.Equal(t, actor, result.Actor)
		require.Equal(t, factRuleVersion, result.RuleVersion)
		require.Equal(t, r.State, result.State)
	}
	require.Len(t, chat.started, 3)
}

func TestWikiFactOldRuleRecheckAndScope(t *testing.T) {
	db := factFixtureDB(t)
	now := time.Now().UTC()
	require.NoError(t, db.Exec(`INSERT INTO knowledges VALUES ('k',1,'a',NULL,'completed','enabled','{}','test.pdf','');
 INSERT INTO chunks VALUES ('c',1,'a','k',NULL,true,'时限为24小时',3,'text');
 INSERT INTO chunks VALUES ('not-cited',1,'a','k',NULL,true,'不在本页引用范围内',4,'text');
 INSERT INTO wiki_pages VALUES ('p','x',1,'a','示例','时限为24小时','["k"]','["c"]',1,'published','concept',NULL,datetime('now','-48 hours'));`).Error)
	wiki := &factWikiMock{}
	require.NoError(t, db.Take(&wiki.page).Error)
	chat := &routingChat{started: make(chan string, 4), respond: make(chan string, 4)}
	h := WikiPageHandler{db: db, kbService: factKBMock{}, wikiService: wiki, models: routingModels{llm: chat}}
	cfg := wikiFactAgent{TenantID: 1, KnowledgeBaseID: "a", AutoCheck: true, AutoSince: 1, Daily: true, DailySince: 1}
	for _, p := range [][2]string{{"draft", "concept"}, {"published", "index"}, {"published", "log"}} {
		wiki.page.Status, wiki.page.PageType = p[0], p[1]
		require.NoError(t, db.Exec("UPDATE wiki_pages SET status=?,page_type=?", p[0], p[1]).Error)
		_, kind := nextFactPage(db, cfg, now)
		require.Empty(t, kind)
		require.Equal(t, 404, manualFactRequest(&h, "check", "").Code)
	}
	wiki.page.Status, wiki.page.PageType = "published", "concept"
	require.NoError(t, db.Exec("UPDATE wiki_pages SET status='published',page_type='concept'").Error)
	_, kind := nextFactPage(db, cfg, now)
	require.Equal(t, "daily", kind)
	old := wikiFactReview{ID: "old", Version: 1, PageID: "p", KnowledgeBaseID: "a", TenantID: 1, State: "source", RuleVersion: 1, CreatedAt: now.Add(-72 * time.Hour), Payload: `{"Result":{"State":"source","Reason":"旧规则误报"}}`}
	require.NoError(t, db.Create(&old).Error)
	_, kind = nextFactPage(db, cfg, now)
	require.Empty(t, kind, "no automatic sweep of legacy alerts")
	require.Equal(t, 409, manualFactRequest(&h, "apply", old.ID).Code)
	require.Empty(t, chat.started)
	chat.respond <- `{"State":"clear","Reason":"现有事实一致","Evidence":[{"ID":"c","Quote":"时限为24小时"}]}`
	got := manualFactRequest(&h, "check", old.ID)
	require.Equal(t, 200, got.Code, got.Body.String())
	require.Contains(t, got.Body.String(), `"state":"clear"`)
	prompt := <-chat.started
	require.NotContains(t, prompt, "旧规则误报")
	require.NotContains(t, prompt, "不在本页引用范围内")
	var latest wikiFactReview
	require.NoError(t, db.Where("previous_id=?", old.ID).Take(&latest).Error)
	require.Equal(t, factRuleVersion, latest.RuleVersion)
	require.NoError(t, db.Exec("UPDATE chunks SET is_enabled=false WHERE id='c'").Error)
	require.Equal(t, 422, manualFactRequest(&h, "check", latest.ID).Code)
	require.Empty(t, chat.started)
}

func manualFactRequest(h *WikiPageHandler, action, previous string) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Set(types.TenantIDContextKey.String(), uint64(1))
	c.Set(types.UserIDContextKey.String(), "reviewer")
	c.Params = gin.Params{{Key: "kb_id", Value: "a"}}
	body, _ := json.Marshal(gin.H{"Action": action, "Slug": "x", "Version": 1, "Previous": previous})
	c.Request = httptest.NewRequest("POST", "/", strings.NewReader(string(body)))
	h.FactReview(c)
	return w
}
