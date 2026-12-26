package api

import (
	"bytes"
	"context"
	"encoding/json"
	"github.com/k1nderground/DistantGaze/core/internal/identity"
	"github.com/k1nderground/DistantGaze/core/internal/store"
	"log"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
)

func TestConfigPreview(t *testing.T) {
	v := parseConfig("Include skipped\nHost demo\n HostName example.invalid\n Port 2200\n User fixture\n ProxyCommand ignored\n IdentityFile ignored\nHost *\n ForwardAgent yes")
	profiles := v["items"].([]store.Config)
	if len(profiles) != 1 || profiles[0].Port != 2200 || profiles[0].Host != "example.invalid" || len(v["warnings"].([]int)) != 5 {
		t.Fatal("unsafe or incomplete preview")
	}
}

func TestScopedAPIAndRedaction(t *testing.T) {
	db, e := store.Open(filepath.Join(t.TempDir(), "state.sqlite"))
	if e != nil {
		t.Fatal(e)
	}
	defer db.Close()
	root, cancel := context.WithCancel(t.Context())
	defer cancel()
	const host = "127.0.0.1:31001"
	s := New(root, cancel, host, "portable", db, http.NotFoundHandler())
	var logs bytes.Buffer
	before := log.Writer()
	log.SetOutput(&logs)
	defer log.SetOutput(before)
	const marker = "synthetic-secret-no-echo"
	request := func(cookie *http.Cookie, csrf, method, path string, body any, status int) (map[string]any, *http.Cookie) {
		t.Helper()
		raw, e := json.Marshal(body)
		if e != nil {
			t.Fatal(e)
		}
		r := httptest.NewRequest(method, "http://"+host+"/api/v1/"+path, bytes.NewReader(raw))
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Origin", "http://"+host)
		r.Header.Set("X-CSRF-Token", csrf)
		r.Header.Set("Idempotency-Key", identity.ID())
		if cookie != nil {
			r.AddCookie(cookie)
		}
		w := httptest.NewRecorder()
		s.ServeHTTP(w, r)
		if w.Code != status || strings.Contains(w.Body.String(), marker) || strings.Contains(logs.String(), marker) {
			t.Fatalf("status %d or secret exposure", w.Code)
		}
		var envelope struct{ Data map[string]any }
		if e = json.Unmarshal(w.Body.Bytes(), &envelope); e != nil {
			t.Fatal(e)
		}
		if cs := w.Result().Cookies(); len(cs) > 0 {
			cookie = cs[0]
		}
		return envelope.Data, cookie
	}
	first, c1 := request(nil, "", "POST", "auth/exchange", obj{"ticket": s.Ticket()}, 200)
	second, c2 := request(nil, "", "POST", "auth/exchange", obj{"ticket": s.Ticket()}, 200)
	csrf := first["csrf"].(string)
	request(c1, csrf, "POST", "vault/unlock", obj{"master": "synthetic-master"}, 200)
	l, e := net.Listen("tcp4", "127.0.0.1:0")
	if e != nil {
		t.Fatal(e)
	}
	defer l.Close()
	config := store.Config{Name: "local", Host: "127.0.0.1", Port: l.Addr().(*net.TCPAddr).Port, Username: "fixture", Auth: "password", Timeout: 5}
	p, _ := request(c1, csrf, "POST", "profiles", obj{"config": config, "credential": obj{"password": marker}, "remember": true}, 200)
	view, _ := request(c1, csrf, "POST", "profiles/"+p["id"].(string)+"/connect", obj{"expectedRevision": 1}, 200)
	path := "connections/" + view["sid"].(string)
	other := second["csrf"].(string)
	request(c2, other, "GET", path, nil, 404)
	request(c2, other, "POST", path+"/disconnect", obj{}, 404)
	request(c2, other, "POST", "jobs/"+view["jobId"].(string)+"/cancel", obj{}, 404)
	request(c1, csrf, "POST", path+"/disconnect", obj{}, 200)
	s.sessions[c1.Value].jobs.Wait()
}
