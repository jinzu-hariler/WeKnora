package handler

import (
	"archive/zip"
	"bytes"
	"context"
	filesvc "github.com/Tencent/WeKnora/internal/application/service/file"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"io"
	"testing"
)

func TestMediaEvidence(t *testing.T) {
	rows := newMediaRows()
	lines := []mediaLine{{page: 8, text: "News Guide Bundle USD 5000, 30 days"}}
	partial, err := mergeMedia(rows, `{"media":[{"line":1,"media_name":"News","country":"Spain"}],"packages":[{"line":1,"package_name":"Guide Bundle"}],"prices":[{"line":1,"package_name":"Guide Bundle","price":"5000","currency":"USD"},{"line":1,"price":"8700"}],"placements":[{"line":42,"placement_name":"Absent"}]}`, lines)
	require.NoError(t, err)
	require.True(t, partial)
	require.Len(t, rows["media"], 1)
	require.NotContains(t, rows["media"][0], "country")
	require.Len(t, rows["prices"], 1)
	require.Equal(t, 8, rows["prices"][0]["evidence"].(mediaPage).Page)
	require.Empty(t, rows["placements"])
	require.Len(t, rows["packages"], 1)
	_, err = mergeMedia(rows, "bad", lines)
	require.Error(t, err)
}
func TestMediaZip(t *testing.T) {
	var buf bytes.Buffer
	body := []byte("original")
	v := mediaSource{DocumentLibraryVersion: types.DocumentLibraryVersion{FileName: "../../报价.pdf"}, Payload: "{}", Manifest: []byte(`{"source":{}}`)}
	require.NoError(t, writeMediaZip(zip.NewWriter(&buf), v, body))
	r, err := zip.NewReader(bytes.NewReader(buf.Bytes()), int64(buf.Len()))
	require.NoError(t, err)
	require.Len(t, r.File, 3)
	for name, want := range map[string]string{"original/报价.pdf": "original", "media.json": "{}", "manifest.json": `{"source":{}}`} {
		file, err := r.Open(name)
		require.NoError(t, err)
		b, err := io.ReadAll(file)
		require.NoError(t, err)
		require.Equal(t, want, string(b))
		file.Close()
	}
}
func TestMediaScope(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	pool, _ := db.DB()
	defer pool.Close()
	for _, q := range []string{
		"create table document_library_documents(id text, tenant_id int, effective_version int,recycled_at text)",
		"create table document_library_versions(id text, tenant_id int,document_id text,version int,parse_status text)",
		"create table document_library_links(document_id text,tenant_id int,knowledge_id text,knowledge_base_id text,synced_version int,pending_version int)",
		"create table knowledges(id text,tenant_id int,knowledge_base_id text,deleted_at text,file_hash text,parse_status text)",
		"create table knowledge_bases(id text,tenant_id int,deleted_at text)",
		"create table document_library_routing(tenant_id int,media_id text,model_id text)",
		"create table document_media_exports(tenant_id int,version_id text,knowledge_id text,state text,attempts int,problem text,payload text)",
		"insert into document_library_documents values('d',1,1,NULL)",
		"insert into document_library_versions values('v1',1,'d',1,'ready'),('v2',1,'d',2,'ready')",
		"insert into document_library_links values('d',1,'k','b',1,2)",
		"insert into knowledges values('k',1,'b',NULL,'hash','processing')",
		"insert into knowledge_bases values('b',1,NULL)",
		"insert into document_library_routing values(1,'b','routing-only')",
	} {
		require.NoError(t, db.Exec(q).Error)
	}
	check := func(tenant uint64, kb, want string) {
		var list []mediaSource
		require.NoError(t, mediaQuery(db, tenant, kb).Select(mediaFields).Scan(&list).Error)
		if want == "" {
			require.Empty(t, list)
			return
		}
		require.Len(t, list, 1)
		require.Equal(t, want, list[0].ID)
		require.Equal(t, kb, list[0].KB)
		require.Empty(t, list[0].ModelID)
	}
	check(1, "b", "v1")
	check(2, "b", "")
	check(1, "other", "")
	require.NoError(t, db.Exec("update document_library_documents set effective_version=2").Error)
	check(1, "b", "v2")
	require.NoError(t, db.Exec("update document_library_documents set recycled_at='now'").Error)
	check(1, "b", "")
}

func TestMediaDraft(t *testing.T) {
	pages := []mediaPage{{Page: 8, Text: "Homepage Banner 970x250 USD 5,000 30 days"}}
	matches := mediaCandidates(pages)
	require.Len(t, matches, 1)
	require.Equal(t, 8, matches[0]["evidence"].(mediaPage).Page)
	for _, key := range []string{"amount", "duration", "dimensions", "placement"} {
		require.Contains(t, matches[0], key)
	}
	draft := makeMediaJSON(mediaSource{}, pages, newMediaRows(), "", "pending_model")
	require.Contains(t, draft, `"stage": "source_only"`)
	require.Contains(t, draft, `"prices": []`)
}

func TestMediaSpacedRate(t *testing.T) {
	require.Equal(t, "Display", mediaNormalize("D i s p l a y"))
	require.Equal(t, "DISPLAY & VIDEO", mediaNormalize("D I S P L A Y  &  V I D E O"))
	raw := "P R I C E D A T $ 1 0 C P M"
	require.Equal(t, "P R I C E D A T $10 CPM", rateText(raw))
	require.Equal(t, "$ 1 0 per row", rateText("$ 1 0 per row"))
	require.Equal(t, "x y", mediaNormalize("x\x00y"))
	rows := newMediaRows()
	_, err := mergeMedia(rows, `{"prices":[{"line":1,"price":"$10","pricing_model":"CPM"}]}`, []mediaLine{{page: 1, text: raw}})
	require.NoError(t, err)
	require.Equal(t, raw, rows["prices"][0]["evidence"].(mediaPage).Text)
}

func TestMediaUniqueEvidence(t *testing.T) {
	item := map[string]any{"placement_name": "Home Banner"}
	lines := []mediaLine{{page: 1, text: "Home Banner"}}
	require.Equal(t, 1, uniqueMediaEvidence("placements", item, lines))
	require.Zero(t, uniqueMediaEvidence("placements", item, append(lines, lines...)))
}

func TestMediaReadsVerifiedOriginal(t *testing.T) {
	ctx := context.Background()
	svc := filesvc.NewLocalFileService(t.TempDir(), "")
	h := &DocumentLibraryHandler{fileService: svc, tenantService: libraryTestTenants{}}
	original := []byte("Original publisher inventory")
	path, err := svc.SaveBytes(ctx, original, 1, "original.txt", false)
	require.NoError(t, err)
	cache, err := svc.SaveBytes(ctx, []byte("stale"), 1, "cache.txt", false)
	require.NoError(t, err)
	v := mediaSource{DocumentLibraryVersion: types.DocumentLibraryVersion{TenantID: 1, FileName: "original.txt", FileType: "txt", ObjectPath: path, SearchTextPath: cache, FileHash: libraryHash(original)}}
	pages, missing := h.mediaText(mediaContext(ctx, 1), v)
	require.False(t, missing)
	require.Len(t, pages, 1)
	require.Equal(t, string(original), pages[0].Text)
	v.FileHash = "wrong"
	pages, missing = h.mediaText(mediaContext(ctx, 1), v)
	require.True(t, missing)
	require.Empty(t, pages)
}
