package handler

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestKnowledgeWordCopy(t *testing.T) {
	const fixtures = "../infrastructure/docparser/anydoc/testdata/upstream/"
	doc, err := os.ReadFile(fixtures + "doc/text.doc")
	require.NoError(t, err)
	docx, err := os.ReadFile(fixtures + "docx/text.docx")
	require.NoError(t, err)
	ctx := context.Background()
	t.Setenv("WEKNORA_WORD_CONVERTER", "")
	name, data, err := knowledgeWordCopy(ctx, "测试.DOCX", doc)
	require.NoError(t, err)
	require.Equal(t, "测试.doc", name)
	require.Equal(t, doc, data)
	name, _, err = knowledgeWordCopy(ctx, "normal.docx", docx)
	require.NoError(t, err)
	require.Equal(t, "normal.docx", name)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/bad" {
			w.Write(docx)
			return
		}
		w.Write(doc)
	}))
	defer server.Close()
	t.Setenv("WEKNORA_WORD_CONVERTER", server.URL)
	name, data, err = knowledgeWordCopy(ctx, "normal.docx", docx)
	require.NoError(t, err)
	require.Equal(t, "normal.doc", name)
	require.Equal(t, doc, data)
	t.Setenv("WEKNORA_WORD_CONVERTER", server.URL+"/bad")
	_, _, err = knowledgeWordCopy(ctx, "normal.docx", docx)
	require.Error(t, err)
}
