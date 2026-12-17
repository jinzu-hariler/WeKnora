package handler

import (
	"net/http/httptest"
	"strings"
	"testing"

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
