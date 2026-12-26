package jobs

import (
	"context"
	"github.com/k1nderground/DistantGaze/core/internal/store"
	"path/filepath"
	"testing"
	"time"
)

func TestCancel(t *testing.T) {
	db, err := store.Open(filepath.Join(t.TempDir(), "state.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	events := make(chan Job, 3)
	m := New(t.Context(), db, func(j Job) { events <- j })
	j, err := m.Start("fixture", time.Second, func(c context.Context) error { <-c.Done(); return c.Err() })
	if err != nil {
		t.Fatal(err)
	}
	if _, err = m.Cancel(j.ID); err != nil {
		t.Fatal(err)
	}
	m.Wait()
	for _, want := range []string{"running", "cancel_requested", "canceled"} {
		if got := <-events; got.Status != want {
			t.Fatal(got)
		}
	}
}
