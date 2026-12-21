package masterversion

import (
	"gorm.io/gorm"
	"sort"
	"strings"
	"testing"
	"time"
)

type viewRow struct {
	ID                                string
	TenantID                          uint64
	KnowledgeBaseID, Source, FileHash string
	UpdatedAt                         time.Time
	DeletedAt                         *time.Time
}

func TestReleaseQueue(t *testing.T) {
	db, start := historyFixture(t)
	if err := db.Table("knowledges").AutoMigrate(&viewRow{}); err != nil {
		t.Fatal(err)
	}
	for _, sql := range []string{"CREATE TABLE knowledge_bases(id text, tenant_id integer,name text)", "INSERT INTO knowledge_bases VALUES('kb',1,'总库'),('target',1,'other')"} {
		if err := db.Exec(sql).Error; err != nil {
			t.Fatal(err)
		}
	}
	for _, id := range []string{"one", "two", "three", "unapproved", "copy-one", "copy-two", "other"} {
		r := viewRow{ID: id, TenantID: 1, KnowledgeBaseID: "kb", FileHash: "same", UpdatedAt: start.Add(-time.Hour)}
		if strings.HasPrefix(id, "copy-") {
			r.KnowledgeBaseID = "target"
			r.Source = "master-release:" + id[5:]
		}
		if id == "other" {
			r.KnowledgeBaseID = "target"
		}
		if err := db.Table("knowledges").Create(&r).Error; err != nil {
			t.Fatal(err)
		}
	}
	check := func(now time.Time, want string, at time.Time) {
		t.Helper()
		var rows []viewRow
		view := AutomationView(db, &viewRow{}, "kb", now)
		var count int64
		if err := view.Session(&gorm.Session{}).Model(&viewRow{}).Count(&count).Error; err != nil || count != 3 {
			t.Fatal(err, count)
		}
		if err := view.Order("id").Find(&rows).Error; err != nil {
			t.Fatal(err)
		}
		var ids []string
		for _, r := range rows {
			ids = append(ids, r.ID)
			if r.ID == want && !r.UpdatedAt.Equal(at) {
				t.Fatalf("release time %v want %v", r.UpdatedAt, at)
			}
		}
		if strings.Join(ids, ",") != "copy-"+want+","+strings.Join(sortedIDs(want), ",") {
			t.Fatal(ids)
		}
		var window []string
		if err := AutomationView(db, &viewRow{}, "", now).Where("knowledge_base_id=? AND updated_at>=? AND updated_at<?", "kb", at, at.Add(time.Second)).Limit(1).Pluck("id", &window).Error; err != nil || len(window) != 1 || window[0] != want {
			t.Fatal(err, window)
		}
	}
	check(start, "one", start)
	due := start.Add(time.Hour)
	add := func(seq, v int, action string, created, effective time.Time) {
		if err := db.Create(&Decision{Scope: Scope{1, "kb", "one"}, Seq: seq, Version: v, Action: action, CreatedAt: created, EffectiveAt: effective}).Error; err != nil {
			t.Fatal(err)
		}
	}
	add(2, 2, "approve", start, due)
	check(start, "one", start)
	check(due, "two", due)
	add(3, 1, "rollback", due.Add(time.Hour), due.Add(time.Hour))
	check(due.Add(time.Hour), "one", due.Add(time.Hour))
	add(4, 3, "approve", due.Add(2*time.Hour), due.Add(4*time.Hour))
	add(5, 1, "cancel", due.Add(3*time.Hour), due.Add(3*time.Hour))
	check(due.Add(5*time.Hour), "one", due.Add(time.Hour))
}
func sortedIDs(id string) []string { ids := []string{"other", id}; sort.Strings(ids); return ids }
