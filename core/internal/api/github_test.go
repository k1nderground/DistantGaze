package api

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/k1nderground/DistantGaze/core/internal/identity"
	"github.com/k1nderground/DistantGaze/core/internal/store"
)

type syntheticGitHubTransport func(*http.Request) (*http.Response, error)

func (f syntheticGitHubTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// Controlled API fixture only: never calls a real GitHub account or network.
func TestT25GitHubPATControlledAPI(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "state.sqlite")
	db, e := store.Open(dbPath)
	if e != nil {
		t.Fatal(e)
	}
	defer db.Close()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	const host = "127.0.0.1:32123"
	s := New(ctx, cancel, host, "portable", db, http.NotFoundHandler())
	defer s.remote.Stop()
	token := "gh" + "p_" + strings.Repeat("X", 36)
	tokenB := "gh" + "p_" + strings.Repeat("Y", 36)
	calls := 0
	failMutation := false
	malformedMutation := false
	sharedLogin := false
	scopes := "repo, read:user"
	userID := "101"
	missingID := false
	escapedEcho := false
	s.githubHTTP = &http.Client{Transport: syntheticGitHubTransport(func(r *http.Request) (*http.Response, error) {
		calls++
		authorization := r.Header.Get("Authorization")
		if r.URL.Host != "api.github.com" || r.URL.Scheme != "https" || (authorization != "Bearer "+token && authorization != "Bearer "+tokenB) || strings.Contains(r.URL.String(), token) || strings.Contains(r.URL.String(), tokenB) {
			t.Fatal("token destination or envelope incorrect")
		}
		var body map[string]any
		if r.Body != nil {
			raw, e := io.ReadAll(r.Body)
			if e != nil {
				t.Fatal(e)
			}
			if bytes.Contains(raw, []byte(token)) || bytes.Contains(raw, []byte(tokenB)) {
				t.Fatal("credential in GitHub payload")
			}
			if len(raw) > 0 && json.Unmarshal(raw, &body) != nil {
				t.Fatal("invalid body")
			}
		}
		header := http.Header{"Content-Type": []string{"application/json"}}
		status, response := 200, ""
		switch r.Method + " " + r.URL.Path {
		case "GET /user":
			header.Set("X-OAuth-Scopes", scopes)
			response = `{"login":"fixture-user","id":` + userID + `}`
			if missingID {
				response = `{"login":"fixture-user"}`
			}
			if !sharedLogin && authorization == "Bearer "+tokenB {
				response = `{"login":"fixture-user-b"}`
			}
		case "GET /user/repos":
			if r.URL.Query().Get("page") != "2" {
				t.Fatal("repo pagination")
			}
			header.Set("Link", `<https://api.github.com/user/repos?page=3>; rel="next"`)
			response = `[{"full_name":"fixture-user/demo","private":true,"default_branch":"main"}]`
			if escapedEcho {
				response = `[{"full_name":"fixture-user/demo","private":true,"default_branch":"\u0067` + token[1:] + `"}]`
			}
		case "POST /user/repos":
			if body["private"] != true || body["name"] != "new-demo" {
				t.Fatal("publish not private")
			}
			if failMutation {
				return nil, fmt.Errorf("synthetic transport failure")
			}
			status = 201
			response = `{"full_name":"fixture-user/new-demo","private":true,"default_branch":"main"}`
			if malformedMutation {
				response = "malformed successful response"
			}
		case "GET /repos/fixture-user/demo/pulls":
			response = `[{"number":7,"title":"Fixture","state":"open","head":{"ref":"feature"},"base":{"ref":"main"}}]`
		case "POST /repos/fixture-user/demo/pulls":
			if body["head"] != "feature" || body["base"] != "main" || body["title"] != "Synthetic PR" || body["body"] != "Synthetic preview" {
				t.Fatal("PR parameters changed")
			}
			status = 201
			response = `{"number":8,"title":"Synthetic PR","state":"open","head":{"ref":"feature"},"base":{"ref":"main"}}`
		default:
			t.Fatal("unexpected external action", r.Method, r.URL.Path)
		}
		return &http.Response{StatusCode: status, Header: header, Body: io.NopCloser(strings.NewReader(response)), Request: r}, nil
	})}
	master := []byte("synthetic-fixture-passphrase")
	if e = s.remote.Vault.Unlock(ctx, master); e != nil {
		t.Fatal(e)
	}
	cookie, a := s.authenticate(httptest.NewRequest("GET", "http://"+host, nil), s.Ticket())
	if a == nil {
		t.Fatal("auth")
	}
	expected := githubExpected{}
	call := func(method, p, body string, authenticated, csrf bool, status int, keys ...string) map[string]any {
		t.Helper()
		if method == "POST" {
			var fields map[string]any
			if json.Unmarshal([]byte(body), &fields) != nil {
				t.Fatal("bad fixture request")
			}
			if _, ok := fields["expectedRevision"]; !ok {
				fields["expectedRevision"] = expected.ExpectedRevision
			}
			if _, ok := fields["expectedLogin"]; !ok {
				fields["expectedLogin"] = expected.ExpectedLogin
			}
			raw, _ := json.Marshal(fields)
			body = string(raw)
		}
		req := httptest.NewRequest(method, "http://"+host+"/api/v1/github/"+p, strings.NewReader(body))
		if method == "POST" {
			req.Header.Set("Origin", "http://"+host)
			req.Header.Set("Content-Type", "application/json")
			key := identity.ID()
			if len(keys) == 1 {
				key = keys[0]
			}
			req.Header.Set("Idempotency-Key", key)
		}
		if authenticated {
			req.AddCookie(&http.Cookie{Name: s.cookieName, Value: cookie})
		}
		if csrf {
			req.Header.Set("X-CSRF-Token", a.csrf)
		}
		w := httptest.NewRecorder()
		s.ServeHTTP(w, req)
		if w.Code != status {
			t.Fatalf("%s expected %d got %d", p, status, w.Code)
		}
		if strings.Contains(w.Body.String(), token) || strings.Contains(w.Body.String(), tokenB) {
			t.Fatal("token leaked in answer")
		}
		var out map[string]any
		if json.Unmarshal(w.Body.Bytes(), &out) != nil {
			t.Fatal("non-JSON response")
		}
		return out
	}
	input := `{"token":"` + token + `"}`
	call("POST", "connect", input, false, false, 401)
	call("POST", "connect", input, true, false, 403)
	if calls != 0 {
		t.Fatal("unauthenticated GitHub network operation")
	}
	connectKey, listKey, uncertainKey := identity.ID(), identity.ID(), identity.ID()
	state := call("POST", "connect", input, true, true, 200, connectKey)["data"].(map[string]any)
	if state["login"] != "fixture-user" || state["connected"] != true || len(state["scopes"].([]any)) != 2 || state["revision"] == "" {
		t.Fatal("identity/scope not verified")
	}
	expected = githubExpected{ExpectedRevision: state["revision"].(string), ExpectedLogin: "fixture-user"}
	scope := store.ReceiptScope{Owner: a.owner, Profile: "fixture", Subject: "verified-demo"}
	receiptID := identity.ID()
	if err := db.BeginReceipt(s.accountScope(a, scope), receiptID, "fixture-sid", 1, "github", "publish"); err != nil {
		t.Fatal(err)
	}
	if err := db.FinishReceipt(a.owner, receiptID, "unknown"); err != nil {
		t.Fatal(err)
	}
	visible := func(want int) {
		t.Helper()
		rows, err := db.Receipts(s.accountScope(a, scope))
		if err != nil || len(rows) != want || want == 1 && (rows[0].ID != receiptID || rows[0].Result != "unknown") {
			t.Fatal("wrong receipt visibility after grant transition", err)
		}
	}
	scopes = "read:user, repo, repo"
	for _, action := range []string{"refresh", "refresh", "connect"} {
		body := "{}"
		if action == "connect" {
			body = input
		}
		verified := call("POST", action, body, true, true, 200)["data"].(map[string]any)
		visible(1)
		if verified["revision"] != expected.ExpectedRevision {
			t.Fatal("same credential lost receipt grant")
		}
	}
	before := calls
	call("GET", "account", "", true, false, 200)
	if calls != before {
		t.Fatal("local state unexpectedly made a network request")
	}
	data := call("POST", "repos", `{"page":2}`, true, true, 200, listKey)["data"].(map[string]any)
	if data["nextPage"] != float64(3) || len(data["items"].([]any)) != 1 {
		t.Fatal("repo pagination")
	}
	before = calls
	call("POST", "repos", `{"page":2}`, true, true, 200, listKey)
	if calls != before {
		t.Fatal("same-account replay unexpectedly made a network request")
	}
	escapedEcho = true
	resultEcho := call("POST", "repos", `{"page":2}`, true, true, 502)["error"].(map[string]any)
	if resultEcho["code"] != "GITHUB_UNAVAILABLE" || calls != before+1 {
		t.Fatal("escaped token echo reached typed public result")
	}
	escapedEcho = false
	before = calls
	call("POST", "publish", `{"name":"new-demo","visibility":"private","confirm":false}`, true, true, 400)
	call("POST", "publish", `{"name":"new-demo","confirm":true}`, true, true, 400)
	call("POST", "pull-create", `{"owner":"../outside","repo":"demo","head":"feature","base":"main","title":"Synthetic PR","body":"Synthetic preview","confirm":true}`, true, true, 400)
	if calls != before {
		t.Fatal("unconfirmed or unsafe GitHub action contacted API")
	}
	publish := `{"name":"new-demo","visibility":"private","confirm":true}`
	r := call("POST", "publish", publish, true, true, 200)["data"].(map[string]any)
	if r["private"] != true || r["sshURL"] != "git@github.com:fixture-user/new-demo.git" {
		t.Fatal("publish result")
	}
	call("POST", "pulls", `{"owner":"fixture-user","repo":"demo","page":1}`, true, true, 200)
	pr := call("POST", "pull-create", `{"owner":"fixture-user","repo":"demo","head":"feature","base":"main","title":"Synthetic PR","body":"Synthetic preview","confirm":true}`, true, true, 200)["data"].(map[string]any)
	if pr["number"] != float64(8) {
		t.Fatal("PR result")
	}
	failMutation = true
	before = calls
	result := call("POST", "publish", publish, true, true, 502, uncertainKey)["error"].(map[string]any)
	if result["code"] != "GITHUB_UNCERTAIN" || calls != before+1 {
		t.Fatal("mutation replay or uncertain state lost")
	}
	failMutation = false
	result = call("POST", "publish", publish, true, true, 502, uncertainKey)["error"].(map[string]any)
	if result["code"] != "GITHUB_UNCERTAIN" || calls != before+1 {
		t.Fatal("same-key uncertain mutation replayed externally")
	}
	malformedMutation = true
	before = calls
	result = call("POST", "publish", publish, true, true, 502)["error"].(map[string]any)
	if result["code"] != "GITHUB_UNCERTAIN" || calls != before+1 {
		t.Fatal("successful but malformed write response not uncertain")
	}
	malformedMutation = false
	// A second authenticated pane replaces the linked account while the first
	// retains its old visible revision. None of its later actions may use B.
	old := expected
	rotate := func() {
		t.Helper()
		prior := expected
		next := call("POST", "refresh", "{}", true, true, 200)["data"].(map[string]any)
		if next["revision"] == prior.ExpectedRevision {
			t.Fatal("grant reused across evidence boundary")
		}
		visible(0)
		call("POST", "refresh", "{}", true, true, 409)
		expected.ExpectedRevision = next["revision"].(string)
	}
	scopes = "read:user"
	rotate()
	userID = "202"
	rotate()
	scopes = ""
	rotate()
	rotate()
	scopes = "repo"
	rotate()
	missingID = true
	rotate()
	rotate()
	missingID = false
	rotate()
	previousPAT := expected.ExpectedRevision
	sharedLogin = true
	sameLogin := call("POST", "connect", `{"token":"`+tokenB+`"}`, true, true, 200)["data"].(map[string]any)
	if sameLogin["login"] != old.ExpectedLogin || sameLogin["revision"] == previousPAT {
		t.Fatal("new PAT inherited the old receipt grant")
	}
	visible(0)
	expected.ExpectedRevision = sameLogin["revision"].(string)
	sharedLogin = false
	stateB := call("POST", "connect", `{"token":"`+tokenB+`"}`, true, true, 200)["data"].(map[string]any)
	if stateB["login"] != "fixture-user-b" || stateB["revision"] == old.ExpectedRevision {
		t.Fatal("replacement revision")
	}
	expected = githubExpected{ExpectedRevision: stateB["revision"].(string), ExpectedLogin: "fixture-user-b"}
	before = calls
	staleBody := func(value string) string {
		var fields map[string]any
		json.Unmarshal([]byte(value), &fields)
		fields["expectedRevision"] = old.ExpectedRevision
		fields["expectedLogin"] = old.ExpectedLogin
		raw, _ := json.Marshal(fields)
		return string(raw)
	}
	call("POST", "connect", `{"token":"`+token+`","expectedRevision":"","expectedLogin":""}`, true, true, 409, connectKey)
	call("POST", "repos", staleBody(`{"page":2}`), true, true, 409, listKey)
	call("POST", "publish", staleBody(publish), true, true, 409, uncertainKey)
	call("POST", "publish", staleBody(publish), true, true, 409)
	call("POST", "repos", staleBody(`{"page":2}`), true, true, 409)
	call("POST", "pull-create", staleBody(`{"owner":"fixture-user","repo":"demo","head":"feature","base":"main","title":"Synthetic PR","body":"Synthetic preview","confirm":true}`), true, true, 409)
	call("POST", "refresh", staleBody("{}"), true, true, 409)
	call("POST", "logout", staleBody("{}"), true, true, 409)
	if calls != before {
		t.Fatal("old account operation used replacement token")
	}
	files, _ := filepath.Glob(dbPath + "*")
	for _, file := range files {
		raw, e := os.ReadFile(file)
		if e != nil {
			t.Fatal(e)
		}
		if bytes.Contains(raw, []byte(token)) || bytes.Contains(raw, []byte(tokenB)) {
			t.Fatal("plaintext GitHub token in SQLite")
		}
	}
	s.remote.Vault.Lock()
	before = calls
	data = call("GET", "account", "", true, false, 200)["data"].(map[string]any)
	if data["locked"] != true || data["connected"] != false {
		t.Fatal("locked state")
	}
	call("POST", "repos", `{"page":2}`, true, true, 403)
	if calls != before {
		t.Fatal("locked token still used")
	}
	if e = s.remote.Vault.Unlock(ctx, master); e != nil {
		t.Fatal(e)
	}
	if restored := call("GET", "account", "", true, false, 200)["data"].(map[string]any); restored["connected"] != true || restored["login"] != "fixture-user-b" {
		t.Fatal("encrypted account not restored")
	}
	call("POST", "logout", "{}", true, true, 200)
	visible(0)
	if after := call("GET", "account", "", true, false, 200)["data"].(map[string]any); after["connected"] != false {
		t.Fatal("local token not removed")
	}
	if calls != before {
		t.Fatal("local logout contacted external API")
	}
	prior := expected
	expected = githubExpected{}
	again := call("POST", "connect", `{"token":"`+tokenB+`"}`, true, true, 200)["data"].(map[string]any)
	if again["revision"] == prior.ExpectedRevision {
		t.Fatal("logout reused grant")
	}
}
