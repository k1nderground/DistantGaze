package main

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/cookiejar"
	"strings"
	"testing"
	"time"

	"github.com/k1nderground/DistantGaze/core/internal/identity"
)

// T01: only the OS opener is replaced. Use the real embedded UI, listener,
// database, ticket exchange, instance mailbox and graceful shutdown.
func TestNativeLaunch(t *testing.T) {
	dir := t.TempDir()
	opened := make(chan string, 2)
	done := make(chan error, 1)
	opener := func(ctx context.Context, url string) error { opened <- url; return nil }
	go func() { done <- launch(dir, "portable", opener) }()
	next := func() string {
		t.Helper()
		select {
		case url := <-opened:
			return url
		case err := <-done:
			t.Fatal("unexpected shutdown", err)
		case <-time.After(15 * time.Second):
			t.Fatal("launch timeout")
		}
		return ""
	}
	base, ticket, _ := strings.Cut(next(), "/#")
	if !strings.HasPrefix(base, "http://127.0.0.1:") || ticket == "" {
		t.Fatal("not loopback bootstrap")
	}
	jar, _ := cookiejar.New(nil)
	client := http.Client{Jar: jar, Timeout: 3 * time.Second, Transport: &http.Transport{}}
	defer client.CloseIdleConnections()
	page, err := client.Get(base + "/")
	if err != nil {
		t.Fatal(err)
	}
	html, err := io.ReadAll(page.Body)
	page.Body.Close()
	if err != nil || !strings.Contains(string(html), "DistantGaze") || strings.Contains(string(html), ticket) {
		t.Fatal("embedded page")
	}
	csrf := ""
	post := func(path, raw string) {
		t.Helper()
		req, err := http.NewRequest("POST", base+"/api/v1/"+path, strings.NewReader(raw))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Origin", base)
		req.Header.Set("X-CSRF-Token", csrf)
		req.Header.Set("Idempotency-Key", identity.ID())
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != 200 {
			t.Fatal(resp.StatusCode)
		}
		var v struct{ Data struct{ CSRF string } }
		if err = json.NewDecoder(resp.Body).Decode(&v); err != nil {
			t.Fatal(err)
		}
		csrf = v.Data.CSRF
	}
	post("auth/exchange", `{"ticket":"`+ticket+`"}`)
	if err = launch(dir, "portable", opener); err != nil {
		t.Fatal(err)
	}
	other, fresh, _ := strings.Cut(next(), "/#")
	if other != base || ticket == fresh || fresh == "" {
		t.Fatal("second core or stale ticket")
	}
	post("shutdown", "{}")
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(7 * time.Second):
		t.Fatal("shutdown timeout")
	}
}
