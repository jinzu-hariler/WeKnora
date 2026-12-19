package masterversion

import (
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"os"
	"testing"
	"time"
)

func historyFixture(t *testing.T) (*gorm.DB, time.Time) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open("file::memory:?cache=private&_foreign_keys=1"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	sqlDB, _ := db.DB()
	sqlDB.SetMaxOpenConns(1)
	t.Cleanup(func() { sqlDB.Close() })
	ddl, err := os.ReadFile("../../migrations/sqlite/000060_master_revisions.up.sql")
	if err != nil {
		t.Fatal(err)
	}
	if err = db.Exec(string(ddl)).Error; err != nil {
		t.Fatal(err)
	}
	s := Scope{1, "kb", "one"}
	start := time.Now().UTC().Truncate(time.Second)
	for i, id := range []string{"one", "two", "three"} {
		r := Revision{Scope: s, KnowledgeID: id, Version: i + 1, FileName: "same.md", FileHash: "same", CreatedAt: start}
		if i > 0 {
			r.PreviousID = []string{"one", "two"}[i-1]
		}
		if err = db.Create(&r).Error; err != nil {
			t.Fatal(err)
		}
	}
	if err = db.Create(&Decision{Scope: s, Seq: 1, Version: 1, Action: "enroll", CreatedAt: start, EffectiveAt: start}).Error; err != nil {
		t.Fatal(err)
	}
	return db, start
}

func TestManualAndScheduledRelease(t *testing.T) {
	db, start := historyFixture(t)
	h, err := Load(db, 1, "kb", "two", false)
	if err != nil || h.FamilyID != "one" || h.Current != 1 || len(h.Versions) != 3 || h.Versions[2].PreviousID != "two" {
		t.Fatal(h, err)
	}
	due := start.Add(time.Hour)
	d, err := h.Decide(Command{Action: "approve", Version: 2, ExpectedSeq: 1, EffectiveAt: &due}, "editor", start)
	if err != nil {
		t.Fatal(err)
	}
	if err = db.Create(&d).Error; err != nil {
		t.Fatal(err)
	}
	h, err = Load(db, 1, "kb", "three", true)
	if err != nil || h.Current != 1 || h.Scheduled != 2 {
		t.Fatal(h, err)
	}
	if _, err = h.Decide(Command{Action: "approve", Version: 3, ExpectedSeq: 2}, "editor", start); err == nil {
		t.Fatal("overlapping schedules")
	}
	h.Resolve(due)
	if h.Current != 2 || h.Scheduled != 0 || !h.Released[1] {
		t.Fatal(h)
	}
	for _, cmd := range []Command{
		{Action: "rollback", Version: 3, ExpectedSeq: 2, Reason: "unapproved"},
		{Action: "rollback", Version: 1, ExpectedSeq: 2},
		{Action: "approve", Version: 3, ExpectedSeq: 1},
		{Action: "approve", Version: 3, ExpectedSeq: 2, EffectiveAt: &start},
	} {
		if _, err = h.Decide(cmd, "editor", due); err == nil {
			t.Fatal(cmd)
		}
	}
	back, err := h.Decide(Command{Action: "rollback", Version: 1, ExpectedSeq: 2, Reason: "correction"}, "editor", due)
	if err != nil || back.Actor != "editor" {
		t.Fatal(err)
	}
	h.Events = append(h.Events, back)
	h.Resolve(due.Add(time.Hour))
	if h.Current != 1 || !h.Released[2] || len(h.Versions) != 3 {
		t.Fatal(h)
	}
}

func TestCancelAndScope(t *testing.T) {
	db, start := historyFixture(t)
	for _, scope := range []Scope{{2, "kb", "one"}, {1, "other", "one"}} {
		h, err := Load(db, scope.TenantID, scope.KBID, scope.FamilyID, false)
		if err != nil || len(h.Versions) != 0 || len(h.Events) != 0 {
			t.Fatal("cross-scope read", err)
		}
	}
	h, _ := Load(db, 1, "kb", "one", false)
	due := start.Add(24 * time.Hour)
	h.Events = append(h.Events, Decision{Scope: h.Scope, Seq: 2, Version: 2, Action: "approve", EffectiveAt: due, CreatedAt: start})
	d, err := h.Decide(Command{Action: "cancel", ExpectedSeq: 2, Version: 1}, "owner", start.Add(time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	h.Events = append(h.Events, d)
	h.Resolve(due.Add(time.Hour))
	if h.Current != 1 || h.Scheduled != 0 || h.Released[2] {
		t.Fatal(h)
	}
	d, err = h.Decide(Command{Action: "approve", Version: 3, ExpectedSeq: 3}, "owner", due)
	if err != nil {
		t.Fatal(err)
	}
	h.Events = append(h.Events, d)
	h.Resolve(due)
	if h.Current != 3 || h.Released[2] {
		t.Fatal(h)
	}
}

func TestInitialReviewAndStatusList(t *testing.T) {
	db, start := historyFixture(t)
	if err := db.Where("family_id=?", "one").Delete(&Decision{}).Error; err != nil {
		t.Fatal(err)
	}
	check := func(now time.Time, current int, want string) History {
		t.Helper()
		h, err := Load(db, 1, "kb", "one", false)
		if err != nil {
			t.Fatal(err)
		}
		h.Resolve(now)
		result, err := Statuses(db, 1, "kb", []string{"one", "two", "absent"}, now)
		if err != nil || len(result) != 2 || result["one"].State != want || result["two"].State != "pending" || h.Current != current || h.Released[0] {
			t.Fatal(result, h, err)
		}
		return h
	}
	decide := func(h History, cmd Command, now time.Time) {
		t.Helper()
		d, err := h.Decide(cmd, "reviewer", now)
		if err != nil {
			t.Fatal(err)
		}
		if err = db.Create(&d).Error; err != nil {
			t.Fatal(err)
		}
	}
	due := start.Add(time.Hour)
	h := check(start, 0, "pending")
	decide(h, Command{Action: "approve", Version: 1, EffectiveAt: &due}, start)
	h = check(start, 0, "scheduled")
	check(due, 1, "current")
	decide(h, Command{Action: "cancel", Version: 1, ExpectedSeq: 1}, start.Add(time.Minute))
	h = check(due, 0, "pending")
	if h.Released[1] {
		t.Fatal("cancel activated initial version")
	}
	decide(h, Command{Action: "approve", Version: 1, ExpectedSeq: 2}, due)
	check(due, 1, "current")
	for _, scope := range []Scope{{2, "kb", "one"}, {1, "other", "one"}} {
		result, err := Statuses(db, scope.TenantID, scope.KBID, []string{"one"}, due)
		if err != nil || len(result) != 0 {
			t.Fatal(result, err)
		}
	}
}
