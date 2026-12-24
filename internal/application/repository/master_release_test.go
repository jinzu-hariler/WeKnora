package repository

import (
	"context"
	"errors"
	"github.com/Tencent/WeKnora/internal/masterversion"
	"github.com/Tencent/WeKnora/internal/types"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"testing"
	"time"
)

func TestMasterReleaseAccess(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(err)
	pool, err := db.DB()
	must(err)
	pool.SetMaxOpenConns(1)
	defer pool.Close()
	must(db.AutoMigrate(&types.Knowledge{}, &masterversion.Revision{}, &masterversion.Decision{}, &types.DocumentLibraryDocument{}, &types.DocumentLibraryLink{}))
	must(db.Exec("CREATE TABLE knowledge_bases(id text,tenant_id integer,name text,type text)").Error)
	must(db.Exec("INSERT INTO knowledge_bases VALUES ('kb',1,'总库','document')").Error)
	t.Setenv("MASTER_KB_ID", "kb")
	r := NewKnowledgeRepository(db)
	user := context.Background()
	auto := types.WithAutomationRead(user)
	must(db.Create(&types.DocumentLibraryDocument{ID: "d", TenantID: 1, EffectiveVersion: 1, CurrentVersion: 1}).Error)
	must(db.Create(&types.DocumentLibraryLink{ID: "link", TenantID: 1, DocumentID: "d", KnowledgeID: "managed", KnowledgeBaseID: "target", SyncedVersion: 1, SyncStatus: "synced"}).Error)
	must(r.CreateKnowledge(user, &types.Knowledge{ID: "managed", TenantID: 1, KnowledgeBaseID: "target", Type: "file", EnableStatus: "enabled", ParseStatus: "completed", Metadata: types.JSON(`{"document_library_id":"d","document_library_version":"1"}`)}))
	checkManaged := func(want int) {
		t.Helper()
		for _, ctx := range []context.Context{auto, masterversion.WithLibraryRead(user)} {
			found, e := r.GetKnowledgeBatch(ctx, 1, []string{"managed"})
			must(e)
			if len(found) != want {
				t.Fatalf("managed batch got %d, want %d", len(found), want)
			}
			shared, e := r.GetKnowledgeBatchByIDOnly(ctx, []string{"managed"})
			must(e)
			if len(shared) != want {
				t.Fatalf("shared batch got %d, want %d", len(shared), want)
			}
		}
	}
	checkManaged(1)
	checkList := func(ctx context.Context, manage bool, status string, want int64) {
		t.Helper()
		filter := types.KnowledgeListFilter{ManageLibraryCopies: manage, ParseStatus: status}
		rows, total, err := r.ListPagedKnowledgeByKnowledgeBaseID(ctx, 1, "target", &types.Pagination{Page: 1, PageSize: 10}, filter)
		must(err)
		if total != want || int64(len(rows)) != want {
			t.Fatalf("manage=%t status=%q got total=%d rows=%d, want %d", manage, status, total, len(rows), want)
		}
	}
	must(db.Exec("UPDATE document_library_links SET sync_status='processing', pending_version=1, synced_version=0").Error)
	for _, state := range []string{"pending", "processing", "finalizing", "failed", "cancelled"} {
		must(db.Exec("UPDATE knowledges SET parse_status=? WHERE id='managed'", state).Error)
		checkList(user, true, "", 1)
		checkList(user, true, state, 1)
		checkList(user, true, "completed", 0)
		checkList(user, false, "", 0)
		checkList(auto, true, "", 0)
		checkList(masterversion.WithLibraryRead(user), true, "", 0)
		checkManaged(0)
	}
	must(db.Exec("UPDATE document_library_links SET sync_status='failed', pending_version=0").Error)
	checkList(user, true, "cancelled", 1)
	must(db.Exec("UPDATE knowledges SET parse_status='completed' WHERE id='managed'").Error)
	must(db.Exec("UPDATE document_library_links SET sync_status='synced', synced_version=1").Error)
	checkList(user, true, "completed", 1)
	must(db.Model(&types.DocumentLibraryDocument{}).Where("id='d'").Update("recycled_at", time.Now()).Error)
	checkList(user, true, "", 0)
	checkManaged(0)
	must(db.Model(&types.DocumentLibraryDocument{}).Where("id='d'").Update("recycled_at", nil).Error)
	checkManaged(1)
	must(db.Model(&types.DocumentLibraryDocument{}).Where("id='d'").Update("effective_version", 2).Error)
	checkManaged(0)
	checkList(user, true, "", 0)
	start := time.Now().UTC().Add(-time.Hour)
	scope := masterversion.Scope{TenantID: 1, KBID: "kb", FamilyID: "one"}
	for i, id := range []string{"one", "two"} {
		must(r.CreateKnowledge(user, &types.Knowledge{ID: id, Type: "file", TenantID: 1, KnowledgeBaseID: "kb", ParseStatus: "draft", FileHash: id}))
		must(db.Create(&masterversion.Revision{Scope: scope, Version: i + 1, KnowledgeID: id, FileHash: id}).Error)
	}
	decide := func(n, v int, action string) {
		at := start.Add(time.Duration(n) * time.Minute)
		must(db.Create(&masterversion.Decision{Scope: scope, Version: v, Seq: n, Action: action, CreatedAt: at, EffectiveAt: at}).Error)
	}
	list := func(ctx context.Context, want int64, id string) {
		t.Helper()
		rows, total, e := r.ListPagedKnowledgeByKnowledgeBaseID(ctx, 1, "kb", &types.Pagination{Page: 1, PageSize: 1}, types.KnowledgeListFilter{SortBy: types.KnowledgeListSortByUpdatedAt})
		must(e)
		if total != want || len(rows) > 1 || (id != "" && (len(rows) != 1 || rows[0].ID != id)) {
			t.Fatal(want, total, rows)
		}
	}
	list(user, 2, "")
	list(auto, 0, "")
	decide(1, 1, "approve")
	list(auto, 1, "one")
	publish := func(id string) error {
		return r.CreateKnowledge(auto, &types.Knowledge{ID: "copy-" + id, TenantID: 1, KnowledgeBaseID: "target", Source: "master-release:" + id})
	}
	must(publish("one"))
	if publish("one") == nil {
		t.Fatal("duplicate accepted")
	}
	decide(2, 2, "approve")
	list(auto, 1, "two")
	if !errors.Is(publish("one"), masterversion.ErrConflict) {
		t.Fatal("stale publish")
	}
	must(publish("two"))
	if _, e := r.GetKnowledgeByID(auto, 1, "copy-one"); !errors.Is(e, ErrKnowledgeNotFound) {
		t.Fatal("old copy", e)
	}
	decide(3, 1, "rollback")
	list(auto, 1, "one")
	rows, e := r.GetKnowledgeBatchByIDOnly(auto, []string{"copy-one", "copy-two"})
	must(e)
	if len(rows) != 1 || rows[0].ID != "copy-one" {
		t.Fatal("rollback", rows)
	}
	list(user, 2, "")
	preview, err := masterversion.BinEntries(db, 1, "kb", []string{"one", "two"})
	must(err)
	if len(preview) != 1 || preview[0].Versions != 2 || preview[0].Seq != 3 {
		t.Fatal(preview)
	}
	change := func(rows []masterversion.BinEntry, restore bool) error {
		return masterversion.ChangeBin(db, 1, "kb", "tester", rows, restore)
	}
	if change(append(preview, masterversion.BinEntry{FamilyID: "zzz", Versions: 1}), false) == nil {
		t.Fatal("partial batch")
	}
	list(auto, 1, "one")
	must(change(preview, false))
	if change(preview, false) == nil {
		t.Fatal("stale request")
	}
	list(auto, 0, "")
	list(user, 2, "")
	_, total, e := r.ListPagedKnowledgeByKnowledgeBaseID(user, 1, "kb", &types.Pagination{Page: 1, PageSize: 5}, types.KnowledgeListFilter{MasterLibrary: true})
	must(e)
	if total != 0 {
		t.Fatal(total)
	}
	if _, e := r.GetKnowledgeByID(auto, 1, "copy-one"); !errors.Is(e, ErrKnowledgeNotFound) {
		t.Fatal("copy still visible", e)
	}
	if !errors.Is(publish("one"), masterversion.ErrConflict) {
		t.Fatal("published while deleted")
	}
	bin, e := masterversion.BinEntries(db, 1, "kb", nil)
	must(e)
	if len(bin) != 1 || len(bin[0].Details) != 2 || bin[0].DeletedBy != "tester" {
		t.Fatal(bin)
	}
	original, _, e := r.ListPagedKnowledgeByKnowledgeBaseID(user, 1, "kb", &types.Pagination{Page: 1, PageSize: 5}, types.KnowledgeListFilter{})
	must(e)
	if len(original) != 2 || !original[0].MasterTrashed || !original[1].MasterTrashed {
		t.Fatal("missing badge")
	}
	_, _, hits, err := r.SearchKnowledgeInScopes(auto, []types.KnowledgeSearchScope{{TenantID: 1, KBID: "kb"}}, "", 0, 10, nil)
	must(err)
	if hits != 0 {
		t.Fatal("automation found trashed originals", hits)
	}
	if len(bin) != 1 || bin[0].DeletedAt == nil || bin[0].Seq != 4 {
		t.Fatal(bin)
	}
	if e := masterversion.ChangeBin(db, 2, "kb", "tester", bin, true); e == nil {
		t.Fatal("tenant leak")
	}
	must(change(bin, true))
	list(auto, 1, "one")
	_, e = r.GetKnowledgeByID(auto, 1, "copy-one")
	must(e)
	bin, e = masterversion.BinEntries(db, 1, "kb", nil)
	must(e)
	if len(bin) != 0 {
		t.Fatal(bin)
	}
	history, e := masterversion.Load(db, 1, "kb", "one", false)
	must(e)
	if history.Current != 1 || len(history.Events) != 5 || !history.Released[2] {
		t.Fatal(history)
	}
	must(db.Create(&masterversion.Decision{Scope: scope, Seq: 6, Version: 2, Action: "approve", CreatedAt: time.Now().UTC(), EffectiveAt: time.Now().UTC().Add(time.Hour)}).Error)
	preview, e = masterversion.BinEntries(db, 1, "kb", []string{"one"})
	must(e)
	if !errors.Is(change(preview, false), masterversion.ErrScheduled) {
		t.Fatal("schedule not protected")
	}

	pending := masterversion.Scope{TenantID: 1, KBID: "kb", FamilyID: "draft"}
	must(r.CreateKnowledge(user, &types.Knowledge{ID: "draft", TenantID: 1, KnowledgeBaseID: "kb", ParseStatus: "draft", FileHash: "draft"}))
	must(db.Create(&masterversion.Revision{Scope: pending, Version: 1, KnowledgeID: "draft", FileHash: "draft"}).Error)
	preview, e = masterversion.BinEntries(db, 1, "kb", []string{"draft"})
	must(e)
	must(change(preview, false))
	bin, e = masterversion.BinEntries(db, 1, "kb", nil)
	must(e)
	must(change(bin, true))
	history, e = masterversion.Load(db, 1, "kb", "draft", false)
	must(e)
	if history.Current != 0 || history.Released[1] {
		t.Fatal("restore approved a draft")
	}
	list(auto, 1, "one")
	// Cancel the scheduled release, then simulate cleanup with isolated rows only.
	must(db.Create(&masterversion.Decision{Scope: scope, Seq: 7, Version: 2, Action: "cancel", CreatedAt: time.Now().UTC(), EffectiveAt: time.Now().UTC()}).Error)
	preview, e = masterversion.BinEntries(db, 1, "kb", []string{"two"})
	must(e)
	must(change(preview, false))
	bin, e = masterversion.BinEntries(db, 1, "kb", nil)
	must(e)
	called := 0
	remove := func(ctx context.Context, ids []string) error {
		called++
		if len(ids) != 2 || !masterversion.IsPurge(ctx, "one", "kb") || masterversion.IsPurge(ctx, "draft", "kb") || masterversion.IsPurge(ctx, "one", "wrong") {
			t.Fatal(ids)
		}
		if change(bin, true) == nil {
			t.Fatal("restore during purge")
		}
		list(auto, 0, "")
		return r.DeleteKnowledgeList(ctx, 1, ids)
	}
	if masterversion.Purge(user, db, 1, "kb", "admin", preview, remove) == nil || called != 0 {
		t.Fatal("stale purge")
	}
	if masterversion.Purge(user, db, 1, "wrong", "admin", bin, remove) == nil || called != 0 {
		t.Fatal("cross kb purge")
	}
	must(masterversion.Purge(user, db, 1, "kb", "admin", bin, remove))
	if called != 1 {
		t.Fatal(called)
	}
	list(user, 1, "draft")
	bin, e = masterversion.BinEntries(db, 1, "kb", nil)
	must(e)
	if len(bin) != 0 {
		t.Fatal(bin)
	}
}
