package handler

import (
	"bytes"
	"context"
	"encoding/json"
	"mime/multipart"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	filesvc "github.com/Tencent/WeKnora/internal/application/service/file"
	"github.com/Tencent/WeKnora/internal/config"
	"github.com/Tencent/WeKnora/internal/models/chat"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

type routingKB struct {
	interfaces.KnowledgeBaseService
}

func (routingKB) GetKnowledgeBaseByID(_ context.Context, id string) (*types.KnowledgeBase, error) {
	return &types.KnowledgeBase{ID: id, TenantID: 1, CreatorID: "tester"}, nil
}

type mockRoutingChat interface{ chat.Chat }
type routingChat struct {
	mockRoutingChat
	started chan string
	respond chan string
}

func (m *routingChat) Chat(ctx context.Context, msg []chat.Message, _ *chat.ChatOptions) (*types.ChatResponse, error) {
	m.started <- msg[1].Content
	select {
	case answer := <-m.respond:
		if answer == "" {
			return nil, context.DeadlineExceeded
		}
		return &types.ChatResponse{Content: answer}, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

type routingModels struct {
	interfaces.ModelService
	llm *routingChat
}

func (m routingModels) ListModels(context.Context) ([]*types.Model, error) {
	return []*types.Model{{ID: "test", Type: types.ModelTypeKnowledgeQA, Status: types.ModelStatusActive}}, nil
}
func (m routingModels) GetChatModel(context.Context, string) (chat.Chat, error) { return m.llm, nil }

const bothRoutes = `{"advisor":97,"media":92,"reason":"教程与点位","advisor_line":1,"media_line":1}`

func TestDocumentRoutingScores(t *testing.T) {
	text := []string{"营销操作方法案例和平台首页广告位报价"}
	r, err := parseRoute(bothRoutes, text)
	require.NoError(t, err)
	require.True(t, r.automaticAt(90))
	require.False(t, r.automaticAt(95))
	require.Len(t, r.targets(routingSettings{}), 2)
	for _, bad := range []string{`{"advisor":94}`, "hello", strings.Replace(bothRoutes, "97", "101", 1), strings.Replace(bothRoutes, ":1", ":4", 1)} {
		_, err := parseRoute(bad, text)
		require.Error(t, err)
	}
	for _, n := range []int{31, 60, 75, 89} {
		r.Media = n
		require.False(t, r.automaticAt(90))
	}
	r.Media = 15
	require.True(t, r.automaticAt(90))
	require.Len(t, r.targets(routingSettings{}), 1)
	r.Advisor = 0
	require.False(t, r.automaticAt(90))
	require.Empty(t, r.targets(routingSettings{}))
	require.Equal(t, "failed", decodeRoute(routeResult{State: "running", Started: 1}.encode()).State)
}

func TestDocumentRoutingQueueDeadline(t *testing.T) {
	pending := routeResult{State: "running", Queued: true, Started: time.Now().Add(-2 * routeDeadline).Unix()}
	require.Equal(t, "running", decodeRoute(pending.encode()).State)
	pending.Queued = false
	require.Equal(t, "failed", decodeRoute(pending.encode()).State)
	pending.Queued = true
	pending.Started = time.Now().Add(-routeQueueDeadline - time.Minute).Unix()
	require.Equal(t, "failed", decodeRoute(pending.encode()).State)
}

func TestDocumentRoutingOnUpload(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	pool, _ := db.DB()
	pool.SetMaxOpenConns(1)
	defer pool.Close()
	require.NoError(t, db.AutoMigrate(&businessAgentControl{}, &pendingUpload{}, &types.DocumentLibraryDocument{}, &types.DocumentLibraryVersion{}, &types.DocumentLibraryTerm{}, &types.DocumentLibraryLink{}, &routingSettings{}, &RoutingRun{}))
	require.NoError(t, db.Exec("CREATE TABLE knowledge_bases (id text, tenant_id integer, name text, type text DEFAULT 'document', is_temporary bool DEFAULT false, deleted_at datetime)").Error)
	require.NoError(t, db.Exec("INSERT INTO knowledge_bases(id,tenant_id,name) VALUES ('a',1,'Advisor 知识库'),('m',1,'媒体信息点位库'),('old',1,'advisor_RAG知识库'),('other',2,'Advisor 知识库')").Error)
	llm := &routingChat{started: make(chan string, 8), respond: make(chan string, 8)}
	h := &DocumentLibraryHandler{db: db, cfg: &config.Config{}, models: routingModels{llm: llm}, routingSlots: make(chan struct{}, 2), fileService: filesvc.NewLocalFileService(t.TempDir(), ""), tenantService: libraryTestTenants{}, kbService: routingKB{}, knowledgeService: &librarySyncKnowledge{}}
	request := func(id, body string) (*gin.Context, *httptest.ResponseRecorder) {
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Set(types.TenantIDContextKey.String(), uint64(1))
		c.Set(types.UserIDContextKey.String(), "tester")
		c.Params = gin.Params{{Key: "id", Value: id}}
		c.Request = httptest.NewRequest("POST", "/", strings.NewReader(body)).WithContext(types.WithCaller(context.Background(), types.Caller{TenantID: 1, Role: types.TenantRoleAdmin, UserID: "tester"}))
		return c, w
	}
	upload := func(id, text string) string {
		t.Helper()
		c, w := request(id, "")
		var buf bytes.Buffer
		mw := multipart.NewWriter(&buf)
		p, _ := mw.CreateFormFile("file", "test.txt")
		_, _ = p.Write([]byte("营销操作方法案例和平台首页广告位报价 " + text))
		require.NoError(t, mw.Close())
		ctx, cancel := context.WithCancel(c.Request.Context())
		c.Request = httptest.NewRequest("POST", "/", &buf).WithContext(ctx)
		c.Request.Header.Set("Content-Type", mw.FormDataContentType())
		h.Upload(c)
		cancel()
		if w.Code == 200 {
			require.Contains(t, w.Body.String(), "duplicate")
			return ""
		}
		require.Equal(t, 201, w.Code, w.Body.String())
		var data struct {
			Data struct{ Document types.DocumentLibraryDocument }
		}
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &data))
		return data.Data.Document.ID
	}
	wait := func(id, state string) {
		t.Helper()
		require.Eventually(t, func() bool {
			var d types.DocumentLibraryDocument
			return db.Where("id=?", id).Take(&d).Error == nil && decodeRoute(d.Routing).State == state
		}, 3*time.Second, 10*time.Millisecond)
	}
	links := func(id string) []string {
		var ids []string
		require.NoError(t, db.Model(&types.DocumentLibraryLink{}).Where("document_id=?", id).Order("knowledge_base_id").Pluck("knowledge_base_id", &ids).Error)
		return ids
	}
	expectInput := func(text string) {
		t.Helper()
		select {
		case s := <-llm.started:
			require.Contains(t, s, text)
		case <-time.After(3 * time.Second):
			t.Fatal("no classification")
		}
	}
	id := upload("", "v1")
	expectInput("v1")
	wait(id, "running")
	require.Empty(t, upload("", "v1"))
	llm.respond <- bothRoutes
	wait(id, "ready")
	require.Empty(t, links(id))
	var manualIDForQueue string
	for _, mode := range []string{"manual", "auto"} {
		c, w := request("", `{"advisor_id":"a","media_id":"m","mode":"`+mode+`"}`)
		h.SetRouting(c)
		require.Equal(t, 200, w.Code, w.Body.String())
		if mode == "manual" {
			manual := upload("", "manual")
			manualIDForQueue = manual
			wait(manual, "")
			require.NoError(t, db.Model(&types.DocumentLibraryVersion{}).Where("document_id=?", manual).Updates(map[string]any{"parse_status": "parse_failed", "effective_at": nil, "search_text_path": "", "content_hash": ""}).Error)
			require.NoError(t, db.Model(&types.DocumentLibraryDocument{}).Where("id=?", manual).Update("effective_version", 0).Error)
			for _, status := range []int{200, 409} {
				ctx, rec := request(manual, "")
				ctx.Params = append(ctx.Params, gin.Param{Key: "version", Value: "1"})
				h.ReparseDocument(ctx)
				require.Equal(t, status, rec.Code, rec.Body.String())
			}
			var repaired types.DocumentLibraryDocument
			require.NoError(t, db.Where("id=?", manual).Take(&repaired).Error)
			require.Equal(t, 1, repaired.CurrentVersion)
			require.Equal(t, 1, repaired.EffectiveVersion)
			require.Empty(t, llm.started)
		}
	}
	// Saturate both slots. Simulate a fresh worker using only persisted state.
	require.NoError(t, db.Exec("CREATE TABLE users(id TEXT,is_active BOOLEAN,deleted_at DATETIME)").Error)
	require.NoError(t, db.Exec("CREATE TABLE tenant_members(tenant_id INTEGER,user_id TEXT,role TEXT,status TEXT,deleted_at DATETIME)").Error)
	require.NoError(t, db.Exec("INSERT INTO users VALUES ('tester',true,NULL)").Error)
	require.NoError(t, db.Exec("INSERT INTO tenant_members VALUES (1,'tester','admin','active',NULL)").Error)
	h.routingSlots <- struct{}{}
	h.routingSlots <- struct{}{}
	held := upload("", "durable")
	<-h.routingSlots
	<-h.routingSlots
	var resumed RoutingRun
	require.NoError(t, db.Where("document_id=?", held).Take(&resumed).Error)
	require.Equal(t, "tester", resumed.Actor)
	require.True(t, resumed.AutoLink)
	require.Empty(t, llm.started)
	llm.respond <- ""
	h.resumeRoute(resumed)
	expectInput("durable")
	require.NoError(t, db.Where("document_id=?", held).Take(&resumed).Error)
	require.True(t, decodeRoute(resumed.Result).Queued)
	require.Greater(t, resumed.DueAt, time.Now().Unix())
	h.resumeRoute(resumed)
	require.Empty(t, llm.started)
	require.NoError(t, db.Model(&resumed).UpdateColumn("due_at", time.Now().Unix()).Error)
	llm.respond <- bothRoutes
	h.resumeRoute(resumed)
	expectInput("durable")
	wait(held, "ready")
	require.Equal(t, []string{"a", "m"}, links(held))
	h.resumeRoute(resumed)
	require.Empty(t, llm.started)
	// An interrupted batch only recommends, even when the space is in auto mode.
	h.routingSlots <- struct{}{}
	h.routingSlots <- struct{}{}
	batchCtx, batchResp := request(manualIDForQueue, `{"version":1}`)
	h.ClassifyDocument(batchCtx)
	<-h.routingSlots
	<-h.routingSlots
	require.Equal(t, 202, batchResp.Code)
	var batchRun RoutingRun
	require.NoError(t, db.Where("document_id=?", manualIDForQueue).Take(&batchRun).Error)
	require.False(t, batchRun.AutoLink)
	done := make(chan struct{})
	go func() { h.resumeRoute(batchRun); close(done) }()
	expectInput("manual")
	h.resumeRoute(batchRun)
	require.Empty(t, llm.started)
	llm.respond <- bothRoutes
	<-done
	wait(manualIDForQueue, "ready")
	require.Empty(t, links(manualIDForQueue))
	h.routingSlots <- struct{}{}
	h.routingSlots <- struct{}{}
	revoked := upload("", "revoked")
	<-h.routingSlots
	<-h.routingSlots
	var revokedJob RoutingRun
	require.NoError(t, db.Where("document_id=?", revoked).Take(&revokedJob).Error)
	require.NoError(t, db.Exec("UPDATE tenant_members SET role='viewer'").Error)
	h.resumeRoute(revokedJob)
	wait(revoked, "cancelled")
	require.Empty(t, llm.started)
	require.NoError(t, db.Exec("UPDATE tenant_members SET role='admin'").Error)
	auto := upload("", "automatic")
	expectInput("automatic")
	llm.respond <- bothRoutes
	wait(auto, "ready")
	require.Equal(t, []string{"a", "m"}, links(auto))
	low := upload("", "low")
	expectInput("low")
	llm.respond <- strings.Replace(bothRoutes, "92", "65", 1)
	wait(low, "ready")
	require.Empty(t, links(low))
	exhausted := upload("", "exhausted")
	expectInput("exhausted")
	llm.respond <- ""
	for attempt := 1; attempt <= 2; attempt++ {
		var next RoutingRun
		require.Eventually(t, func() bool {
			return db.Where("document_id=?", exhausted).Take(&next).Error == nil && decodeRoute(next.Result).Queued
		}, 3*time.Second, 10*time.Millisecond)
		require.NoError(t, db.Model(&next).UpdateColumn("due_at", time.Now().Unix()).Error)
		llm.respond <- ""
		h.resumeRoute(next)
		expectInput("exhausted")
	}
	wait(exhausted, "failed")
	var terminal RoutingRun
	require.NoError(t, db.Where("document_id=?", exhausted).Take(&terminal).Error)
	require.Equal(t, int64(-1), terminal.DueAt)
	require.Equal(t, 3, decodeRoute(terminal.Result).Attempt)
	require.Equal(t, "timeout", decodeRoute(terminal.Result).Error)
	require.Empty(t, links(exhausted))
	failed := upload("", "timeout")
	expectInput("timeout")
	llm.respond <- "bad JSON"
	wait(failed, "failed")
	require.Empty(t, links(failed))
	retry := upload("", "retry")
	expectInput("retry")
	llm.respond <- "bad JSON"
	wait(retry, "failed")
	for _, status := range []int{202, 409} {
		ctx, rec := request(retry, `{"version":1,"retry":true}`)
		h.ClassifyDocument(ctx)
		require.Equal(t, status, rec.Code, rec.Body.String())
		if status == 202 {
			expectInput("retry")
			llm.respond <- bothRoutes
			wait(retry, "ready")
			require.Equal(t, []string{"a", "m"}, links(retry))
		}
	}
	stale := upload("", "stale")
	expectInput("stale")
	require.NoError(t, db.Model(&types.DocumentLibraryDocument{}).Where("id=?", stale).Updates(map[string]any{"recycled_at": time.Now(), "routing": ""}).Error)
	llm.respond <- bothRoutes
	require.Eventually(t, func() bool { return len(h.routingSlots) == 0 }, 3*time.Second, 10*time.Millisecond)
	require.Empty(t, links(stale))
	c, w := request(id, `{"version":1}`)
	h.ClassifyDocument(c)
	require.Equal(t, 200, w.Code, w.Body.String())
	require.Contains(t, w.Body.String(), "skipped")
	require.Empty(t, llm.started)
	c, w = request(failed, `{"version":1,"test":true}`)
	h.ClassifyDocument(c)
	require.Equal(t, 202, w.Code, w.Body.String())
	expectInput("timeout")
	llm.respond <- bothRoutes
	wait(failed, "ready")
	require.Empty(t, links(failed))
	c, w = request("", "")
	h.GetRoutingAgent(c)
	require.Equal(t, 200, w.Code, w.Body.String())
	require.Contains(t, w.Body.String(), `"error":"format"`)
	require.Contains(t, w.Body.String(), `"kind":"test"`)
	require.Empty(t, links(id))
	c, w = request(id, `{"knowledge_base_id":"m","expected_version":1,"recommendation":"old-job"}`)
	h.AddLink(c)
	require.Equal(t, 409, w.Code)
	var current types.DocumentLibraryDocument
	require.NoError(t, db.Where("id=?", id).Take(&current).Error)
	job := decodeRoute(current.Routing).Job
	c, w = request(id, `{"knowledge_base_id":"m","expected_version":1,"recommendation":"`+job+`"}`)
	h.AddLink(c)
	require.Equal(t, 201, w.Code, w.Body.String())
	upload(id, "v2")
	expectInput("v2")
	llm.respond <- bothRoutes
	wait(id, "ready")
	require.Equal(t, []string{"m"}, links(id))
	c, w = request(id, `{"knowledge_base_id":"m","expected_version":1}`)
	h.AddLink(c)
	require.Equal(t, 409, w.Code)
	c, w = request(id, "")
	c.Params = append(c.Params, gin.Param{Key: "version", Value: "1"})
	h.Restore(c)
	require.Equal(t, 201, w.Code, w.Body.String())
	wait(id, "ready")
	require.Empty(t, llm.started)
	var restored types.DocumentLibraryDocument
	require.NoError(t, db.Where("id=?", id).Take(&restored).Error)
	require.Equal(t, 3, restored.CurrentVersion)
	c, w = request(id, `{"version":3,"dismiss":"`+decodeRoute(restored.Routing).Job+`"}`)
	h.ClassifyDocument(c)
	require.Equal(t, 200, w.Code)
	wait(id, "dismissed")
	c, w = request(id, `{"version":3,"test":true}`)
	h.ClassifyDocument(c)
	require.Contains(t, w.Body.String(), "skipped")
	require.Empty(t, llm.started)
	for _, payload := range []string{
		`{"advisor_id":"a","media_id":"m","threshold":55,"mode":"auto"}`,
		`{"advisor_id":"a","media_id":"other","mode":"recommend"}`,
		`{"advisor_id":"a","media_id":"m","mode":"auto","model_id":"unknown"}`,
	} {
		c, w = request("", payload)
		h.SetRouting(c)
		require.GreaterOrEqual(t, w.Code, 400)
	}
	c, w = request("", `{"advisor_id":"a","media_id":"old","mode":"recommend","model_id":"test","threshold":85,"prompt":"分类测试","advisor_rule":"教程","media_rule":"广告"}`)
	h.SetRouting(c)
	require.Equal(t, 200, w.Code, w.Body.String())
	require.Equal(t, 85, h.routingSettings(c).Threshold)
	require.Equal(t, "old", h.routingSettings(c).MediaID)
	require.Contains(t, h.routingSettings(c).instructions(), "分类测试")
	require.NoError(t, db.Exec("UPDATE knowledge_bases SET id='different' WHERE id='old'").Error)
	require.Empty(t, h.routingSettings(c).Mode)
}
