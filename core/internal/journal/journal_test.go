package journal_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/k1nderground/DistantGaze/core/internal/journal"
	"github.com/k1nderground/DistantGaze/core/internal/store"
)

func TestT31T32SessionRecovery(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "state.sqlite")
	db, e := store.Open(file)
	if e != nil {
		t.Fatal(e)
	}
	defer func() { db.Close() }()
	log := journal.Log{DB: db.DB, Scope: "fixture", User: "synthetic"}
	now := time.Now().Local()
	t0 := time.Date(now.Year(), now.Month(), now.Day(), 23, 30, 0, 0, time.Local)
	begin := func(at time.Time, passive bool) journal.Span {
		s, err := log.Begin(at, "Git", "fetch", passive)
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	job := begin(t0, false)
	for _, n := range []int{60, 179, 240, 299} {
		at := t0.Add(time.Duration(n) * time.Minute)
		if e = begin(at, n == 240).End(at, "OK"); e != nil {
			t.Fatal(e)
		}
	}
	var sessions int
	if e = db.QueryRow("SELECT count(*) FROM log_sessions").Scan(&sessions); e != nil || sessions != 2 {
		t.Fatal(sessions, e)
	}
	day := t0.Format(time.DateOnly)
	first := filepath.Join(dir, "logs", "fixture", "activity", day+".jsonl")
	if e = journal.Maintain(db.DB, t0.Add(16*24*time.Hour), false); e != nil {
		t.Fatal(e)
	}
	if _, e = os.Stat(first); e != nil {
		t.Fatal("pending file removed", e)
	}
	later := t0.Add(17 * 24 * time.Hour)
	if e = job.End(later, "FAILED"); e != nil {
		t.Fatal(e)
	}
	if e = job.End(later, "FAILED"); e != nil {
		t.Fatal(e)
	}
	if e = journal.Maintain(db.DB, later, false); e != nil {
		t.Fatal(e)
	}
	content, e := os.ReadFile(first)
	if e != nil || strings.Count(string(content), "FAILED") != 1 {
		t.Fatal("late completion", e)
	}
	begin(later, false)
	db.Close()
	if e = os.WriteFile(first, []byte("truncated"), 0600); e != nil {
		t.Fatal(e)
	}
	db, e = store.Open(file)
	if e != nil {
		t.Fatal(e)
	}
	content, e = os.ReadFile(first)
	if e != nil || !strings.Contains(string(content), "FAILED") {
		t.Fatal("recovery", e)
	}
	var n int
	if e = db.QueryRow("SELECT count(*) FROM log_events WHERE line LIKE '%UNKNOWN%'").Scan(&n); e != nil || n != 1 {
		t.Fatal("interrupted span", n, e)
	}
	if e = journal.Maintain(db.DB, later.Add(14*24*time.Hour), false); e != nil {
		t.Fatal(e)
	}
	if _, e = os.Stat(first); !os.IsNotExist(e) {
		t.Fatal("retention", e)
	}
}
