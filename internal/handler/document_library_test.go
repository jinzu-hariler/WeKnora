package handler

import (
	"context"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Tencent/WeKnora/internal/application/access"
	"github.com/Tencent/WeKnora/internal/config"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/gin-gonic/gin"
)

func TestDocumentLibraryTermsIndexesChineseBigramsAndWords(t *testing.T) {
	terms := documentLibraryTerms("差旅管理 Travel Policy Travel Policy")
	seen := make(map[string]int, len(terms))
	for _, term := range terms {
		seen[term]++
	}
	for _, expected := range []string{"差旅", "旅管", "管理", "travel", "policy"} {
		if seen[expected] != 1 {
			t.Errorf("term %q count = %d, want 1; got %v", expected, seen[expected], terms)
		}
	}
}

func TestDocumentLibraryExcerptUsesRunes(t *testing.T) {
	got := excerpt(strings.Repeat("中文", 3), 4)
	if got != "中文中文…" {
		t.Fatalf("excerpt = %q, want %q", got, "中文中文…")
	}
}

func TestDocumentRuleConflictRequiresRelatedTextAndDifferentValues(t *testing.T) {
	if !clausesMayConflict("普通城市住宿标准不超过500元/晚", "普通城市住宿费用上限600元/晚") {
		t.Fatal("related clauses with different values should be flagged for review")
	}
	if clausesMayConflict("普通城市住宿标准不超过500元/晚", "普通城市住宿标准不超过500元/晚") {
		t.Fatal("identical values should not be flagged")
	}
	if clausesMayConflict("普通城市住宿标准不超过500元/晚", "培训课程时长不少于600小时") {
		t.Fatal("unrelated topics should not be flagged")
	}
}

func TestDocumentLibraryReadsTextWithoutRemoteParser(t *testing.T) {
	h := &DocumentLibraryHandler{}
	c := &gin.Context{Request: httptest.NewRequest("POST", "/", nil)}
	const content = "普通城市住宿标准不超过500元/晚"
	for _, name := range []string{"policy.TXT", "policy.md", "policy.markdown"} {
		got, err := h.readDocument(c, name, []byte(content))
		if err != nil || got != content {
			t.Errorf("readDocument(%s) = %q, %v", name, got, err)
		}
	}
	if _, err := h.readDocument(c, "policy.pdf", nil); err == nil {
		t.Fatal("PDF should require the remote parser")
	}
}

type documentLibraryKBLookup struct {
	interfaces.KnowledgeBaseService
	kb *types.KnowledgeBase
}

func (s documentLibraryKBLookup) GetKnowledgeBaseByID(context.Context, string) (*types.KnowledgeBase, error) {
	return s.kb, nil
}

func TestDocumentLibraryLinkWriteScope(t *testing.T) {
	kb := &types.KnowledgeBase{ID: "travel", TenantID: 11, CreatorID: "owner"}
	h := &DocumentLibraryHandler{cfg: &config.Config{}, kbService: documentLibraryKBLookup{kb: kb}}
	for _, tc := range []struct {
		name   string
		caller types.Caller
		allow  bool
	}{
		{"creator", types.Caller{TenantID: 11, UserID: "owner", Role: types.TenantRoleContributor}, true},
		{"other contributor", types.Caller{TenantID: 11, UserID: "other", Role: types.TenantRoleContributor}, false},
		{"admin", types.Caller{TenantID: 11, UserID: "admin", Role: types.TenantRoleAdmin}, true},
		{"other workspace", types.Caller{TenantID: 22, UserID: "owner", Role: types.TenantRoleAdmin}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := types.WithCaller(context.Background(), tc.caller)
			c := &gin.Context{Request: httptest.NewRequest("POST", "/", nil).WithContext(ctx)}
			c.Set(types.TenantIDContextKey.String(), tc.caller.TenantID)
			scoped, err := h.linkWriteContext(c, kb.ID)
			if (err == nil) != tc.allow || (access.RequireKBWrite(scoped, kb) == nil) != tc.allow {
				t.Fatalf("expected write permission %t, got %v", tc.allow, err)
			}
			if access.HasKBGrant(scoped, "other", kb.TenantID, types.OrgRoleEditor) ||
				access.HasKBGrant(c.Request.Context(), kb.ID, kb.TenantID, types.OrgRoleEditor) {
				t.Fatal("grant escaped the linked KB operation")
			}
		})
	}
}
