package api

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/k1nderground/DistantGaze/core/internal/identity"
	"github.com/k1nderground/DistantGaze/core/internal/remote"
	"github.com/k1nderground/DistantGaze/core/internal/store"
	"github.com/k1nderground/DistantGaze/core/internal/workspace"
)

func TestT38T39T46E09SnapshotWire(t *testing.T) {
	if os.Getenv("DG_SSH_SNAPSHOT") != "1" {
		t.Skip("explicit synthetic only")
	}
	port, e := strconv.Atoi(os.Getenv("DG_SSH_PORT_ONE"))
	if e != nil || port < 1 || port > 65535 {
		t.Fatal("fixture port")
	}
	pA, pD := os.Getenv("DG_SSH_TEST_PASSWORD"), os.Getenv("DG_SSH_BROWSER_PASSWORD_DENIED")
	if pA == "" || pD == "" {
		t.Fatal("fixture creds")
	}
	db, e := store.Open(filepath.Join(t.TempDir(), "state.sqlite"))
	if e != nil {
		t.Fatal(e)
	}
	defer db.Close()
	ts := httptest.NewUnstartedServer(nil)
	host := ts.Listener.Addr().String()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	s := New(ctx, cancel, host, "portable", db, http.NotFoundHandler())
	defer s.remote.Stop()
	ts.Config.Handler = s
	ts.Start()
	defer ts.Close()
	cookie, a := s.authenticate(httptest.NewRequest("GET", ts.URL, nil), s.Ticket())
	otherCookie, b := s.authenticate(httptest.NewRequest("GET", ts.URL, nil), s.Ticket())
	if a == nil || b == nil || a.owner == b.owner {
		t.Fatal("auth scopes")
	}
	profile := func(id, user string) store.Profile {
		return store.Profile{ID: id, Config: store.Config{Name: "E09 synthetic snapshot", Host: "127.0.0.1", Port: port, Username: user, Auth: "password", Timeout: 10, Keep: 1}}
	}
	pa := profile(identity.ID(), "dg_e08_alice")
	alias := profile(identity.ID(), "dg_e08_alice")
	denied := profile(pa.ID, "dg_e08_denied")
	connect := func(auth *session, p store.Profile, pwd string) remote.View {
		t.Helper()
		v, e := s.remote.Start(auth.ctx, auth.owner, auth.jobs, p, remote.Secret{Password: pwd}, false, false)
		if e != nil {
			t.Fatal(e)
		}
		for until := time.Now().Add(20 * time.Second); ; time.Sleep(20 * time.Millisecond) {
			for _, w := range s.remote.List(auth.owner) {
				if w.ID != v.ID {
					continue
				}
				v = w
				if v.State == "awaitingHostKey" {
					if v.Fingerprint != os.Getenv("DG_SSH_EXTRA_FINGERPRINT") || os.Getenv("DG_SSH_EXTRA_FINGERPRINT") == "" {
						t.Fatal("fixture fingerprint")
					}
					if e = s.remote.Answer(auth.owner, v.ID, "host-key", remote.Answer{Challenge: v.Challenge, Accept: true, Fingerprint: v.Fingerprint}); e != nil {
						t.Fatal(e)
					}
				}
				if v.State == "error" {
					t.Fatal(v.Code)
				}
			}
			if v.State == "ready" {
				return v
			}
			if time.Now().After(until) {
				t.Fatal("SSH deadline")
			}
		}
	}
	va := connect(a, pa, pA)
	vb := connect(a, alias, pA)
	vd := connect(b, denied, pD)
	type response struct {
		Data  json.RawMessage
		Error string
	}
	wire := func(auth *session, c string, v remote.View, r workspace.Request) (response, error) {
		r.ID = identity.ID()
		h := http.Header{"Origin": []string{ts.URL}, "Cookie": []string{s.cookieName + "=" + c}}
		w, _, e := websocket.DefaultDialer.Dial("ws://"+host+"/api/v1/connections/"+v.ID+"/streams/"+r.ID, h)
		if e != nil {
			return response{}, e
		}
		defer w.Close()
		w.SetReadDeadline(time.Now().Add(5 * time.Second))
		if e = w.WriteJSON(obj{"csrf": auth.csrf, "generation": v.Generation, "request": r}); e != nil {
			return response{}, e
		}
		var out response
		e = w.ReadJSON(&out)
		return out, e
	}
	call := func(auth *session, c string, v remote.View, r workspace.Request) json.RawMessage {
		t.Helper()
		out, e := wire(auth, c, v, r)
		if e != nil || out.Error != "" {
			t.Fatal(r.Action, out.Error, e)
		}
		return out.Data
	}
	fail := func(auth *session, c string, v remote.View, r workspace.Request, codes ...string) {
		t.Helper()
		out, e := wire(auth, c, v, r)
		if e != nil {
			t.Fatal(e)
		}
		for _, want := range codes {
			if out.Error == want {
				return
			}
		}
		t.Fatalf("expected denial %v got %+v", codes, out.Error)
	}
	save := func(raw string) workspace.Request {
		return workspace.Request{Action: "save", Layout: json.RawMessage(raw)}
	}
	load := func(auth *session, c string, v remote.View) workspace.WorkspaceLayout {
		t.Helper()
		raw := call(auth, c, v, workspace.Request{Action: "load"})
		var l workspace.WorkspaceLayout
		if e = json.Unmarshal(raw, &l); e != nil {
			t.Fatal(e)
		}
		return l
	}
	home := "/home/dg_e08_alice/dg-e09-qa"
	doc := home + "/flat-1000/file-00000.txt"
	if l := load(a, cookie, va); l.Revision != 0 || l.Path != "" {
		t.Fatal("initial layout not empty")
	}
	legacy := fmt.Sprintf(`{"path":%q,"favorites":[%q],"view":"table","sort":"name","width":42,"height":52,"browserTabs":0}`, home, home+"/flat-1000")
	call(a, cookie, va, save(legacy))
	l := load(a, cookie, va)
	if l.SchemaVersion != 3 || l.Revision != 1 || l.Path != home || l.EditorWidth != 42 || l.EditorHeight != 52 {
		t.Fatal("legacy upgrade", l)
	}
	// Model a genuine stored v2 descriptor, preserving its revision. Loading
	// upgrades in memory; the subsequent save migrates to v3 atomically.
	v2 := l
	v2.SchemaVersion = 2
	v2.Width, v2.Height = 47, 62
	v2.EditorWidth, v2.EditorHeight = 0, 0
	legacyV2, _ := json.Marshal(v2)
	subject := s.remote.Space(a.owner, va.ID, va.Generation).DraftScope()
	if _, err := db.Exec("UPDATE explorer SET layout=? WHERE scope=? AND layout_revision=1", string(legacyV2), subject); err != nil {
		t.Fatal(err)
	}
	l = load(a, cookie, va)
	if l.SchemaVersion != 3 || l.Revision != 1 || l.EditorWidth != 47 || l.EditorHeight != 62 {
		t.Fatal("v2 migration lost original geometry", l)
	}
	browserID, dockerID, draftID := identity.ID(), identity.ID(), identity.ID()
	l.Width = 200
	l.Height = -10
	l.Focus = "terminal"
	l.Tool = "browser-" + browserID
	l.Tools = []workspace.LayoutTool{{ID: browserID, Kind: "browser", Profile: "qa-snapshot-no-spawn"}, {ID: dockerID, Kind: "docker", Context: "default", Project: "fixture"}}
	l.Editors = []workspace.LayoutEditor{{Path: doc, Line: -3, Column: 0, Draft: draftID}}
	l.ActiveEditor = doc
	l.Terminals = []workspace.LayoutTerminal{{ID: 1, Path: home, Mode: "auto"}}
	l.ActiveTerminal = 1
	l.TerminalSplit = "single"
	marshal := func(l workspace.WorkspaceLayout) string {
		b, e := json.Marshal(l)
		if e != nil {
			t.Fatal(e)
		}
		return string(b)
	}
	call(a, cookie, va, save(marshal(l)))
	l = load(a, cookie, va)
	if l.SchemaVersion != 3 || l.Revision != 2 || l.Width != 73 || l.Height != 27 || l.EditorWidth != 47 || l.EditorHeight != 62 || l.Tool != "browser-"+browserID || len(l.Tools) != 2 || len(l.Editors) != 1 || l.Editors[0].Draft != draftID || l.Editors[0].Line != 1 || l.Editors[0].Column != 1 || len(l.Terminals) != 1 || l.Terminals[0].Path != home {
		t.Fatal("typed persisted descriptors/clamps")
	}
	fail(a, cookie, va, save(legacy), "CONFLICT")
	downgrade := l
	downgrade.SchemaVersion = 2
	downgrade.EditorWidth, downgrade.EditorHeight = 0, 0
	fail(a, cookie, va, save(marshal(downgrade)), "CONFLICT")
	if after := load(a, cookie, va); after.SchemaVersion != 3 || after.Revision != l.Revision || after.EditorWidth != 47 || after.EditorHeight != 62 {
		t.Fatal("downgrade changed migrated state")
	}
	// Exact verified identity scope, even other profile same remote account or
	// same profile ID from another owner/account. No actual user files/credentials.
	if x := load(a, cookie, vb); x.Path != "" || x.Revision != 0 {
		t.Fatal("different profile saw snapshot")
	}
	if x := load(b, otherCookie, vd); x.Path != "" || x.Revision != 0 {
		t.Fatal("same profileID different account saw snapshot")
	}
	fail(b, otherCookie, va, workspace.Request{Action: "load"}, "DISCONNECTED")
	// Malformed descriptor/unknown sensitive fields; no arbitrary commands, content or grants.
	raw := marshal(l)
	add := func(key string) string { return strings.TrimSuffix(raw, "}") + "," + key + "}" }
	for _, bad := range []string{add(`"password":"SYNTHETIC-NOT-A-SECRET"`), add(`"command":"echo not-run"`), strings.Replace(raw, `"mode":"auto"`, `"mode":"sh -c echo"`, 1), strings.Replace(raw, `"kind":"browser"`, `"kind":"shell"`, 1), strings.Replace(raw, `"profile":"qa-snapshot-no-spawn"`, `"profile":"qa-snapshot-no-spawn","session":"not-allowed"`, 1), strings.Replace(raw, `"schemaVersion":3`, `"schemaVersion":999`, 1), strings.Replace(raw, doc, home+"/../outside", 1), strings.Replace(raw, `"path":"`+home+`"`, `"path":"/home/dg_e08_alice/.distantgaze-browser/profiles"`, 1)} {
		fail(a, cookie, va, save(bad), "INVALID", "UNSAFE")
	}
	fail(a, cookie, va, workspace.Request{Action: "palette-exec", Path: home, Query: "echo not-run"}, "INVALID")
	if got := load(a, cookie, va); got.Revision != 2 || got.Path != home {
		t.Fatal("invalid snapshot changed data")
	}
	// Concurrent optimistic revision guard: exactly one write may win.
	r1, r2 := l, l
	r1.Path = home + "/flat-1000"
	r2.Path = home + "/flat-10000"
	type answer struct {
		v response
		e error
	}
	done := make(chan answer, 2)
	for _, x := range []workspace.WorkspaceLayout{r1, r2} {
		go func(x workspace.WorkspaceLayout) { v, e := wire(a, cookie, va, save(marshal(x))); done <- answer{v, e} }(x)
	}
	wins, conflicts := 0, 0
	for i := 0; i < 2; i++ {
		x := <-done
		if x.e != nil {
			t.Fatal(x.e)
		}
		if x.v.Error == "" {
			wins++
		} else if x.v.Error == "CONFLICT" {
			conflicts++
		} else {
			t.Fatal(x.v.Error)
		}
	}
	if wins != 1 || conflicts != 1 {
		t.Fatal("optimistic revision race", wins, conflicts)
	}
	l = load(a, cookie, va)
	if l.Revision != 3 || l.Path != r1.Path && l.Path != r2.Path {
		t.Fatal("winner revision")
	}
	// Descriptor does not create/live-attach browser/forwards.
	var bs struct {
		Session  string
		Profiles []string
	}
	if e = json.Unmarshal(call(a, cookie, va, workspace.Request{Action: "browser", Mode: "status"}), &bs); e != nil || bs.Session != "" {
		t.Fatal("snapshot auto-spawned browser", e)
	}
	for _, n := range bs.Profiles {
		if n == "qa-snapshot-no-spawn" {
			t.Fatal("snapshot auto-created browser profile")
		}
	}
	var tunnels struct{ Items []workspace.TunnelInfo }
	if e = json.Unmarshal(call(a, cookie, va, workspace.Request{Action: "tunnel", Tunnel: &workspace.TunnelRequest{Op: "list"}}), &tunnels); e != nil || len(tunnels.Items) != 0 {
		t.Fatal("snapshot auto-spawned tunnel")
	}
	// Genuine disconnect/reconnect same profile; exact descriptor/revision persists.
	if e = s.remote.Answer(a.owner, va.ID, "disconnect", remote.Answer{}); e != nil {
		t.Fatal(e)
	}
	va = connect(a, pa, pA)
	if after := load(a, cookie, va); after.Revision != l.Revision || after.Path != l.Path || after.Editors[0].Draft != draftID || after.Tool != l.Tool {
		t.Fatal("reconnect snapshot lost")
	}
	t.Log("actual authenticated snapshot typed legacy, clamps, protected descriptors, foreign profile/account/owner, optimistic race, no auto browser/tunnel, reconnect PASS")
	// Future-version rows in isolated temporary DB must not be overwritten even
	// with matching guessed revision. Test migration failure without real DB.
	scope := s.remote.Space(a.owner, va.ID, va.Generation).DraftScope()
	future := `{"schemaVersion":999,"revision":88,"future":"must-preserve"}`
	if _, e = db.Exec("UPDATE explorer SET layout=?,layout_revision=? WHERE scope=?", future, 88, scope); e != nil {
		t.Fatal(e)
	}
	fail(a, cookie, va, workspace.Request{Action: "load"}, "INVALID", "CONFLICT")
	l.Revision = 88
	l.SchemaVersion = 2
	out, e := wire(a, cookie, va, save(marshal(l)))
	if e != nil {
		t.Fatal(e)
	}
	var got string
	var rev int64
	if e = db.QueryRow("SELECT layout,layout_revision FROM explorer WHERE scope=?", scope).Scan(&got, &rev); e != nil {
		t.Fatal(e)
	}
	if out.Error == "" || got != future || rev != 88 {
		t.Fatal("future-schema snapshot overwritten despite unsupported load")
	}
	t.Log("future-schema unsupported snapshot preserved byte-for-byte")
	// Controlled GitHub transport, no live external access. Deliver 201 and
	// uncertain 502 only after the actual SSH workspace has been torn down.
	if e = s.remote.Vault.Unlock(ctx, []byte("synthetic-e112-receipt-passphrase")); e != nil {
		t.Fatal(e)
	}
	account := githubAccount{Verified: true, Token: "gh" + "p_" + strings.Repeat("X", 36), Login: "fixture-user", Revision: identity.ID()}
	rawAccount, _ := json.Marshal(account)
	if e = s.remote.Vault.ReplaceGitHub(ctx, rawAccount); e != nil {
		t.Fatal(e)
	}
	clear(rawAccount)
	var external atomic.Int32
	for _, status := range []int{201, 502} {
		started, release := make(chan struct{}), make(chan struct{})
		s.githubHTTP = &http.Client{Transport: syntheticGitHubTransport(func(r *http.Request) (*http.Response, error) {
			if r.Method != "POST" || r.URL.Host != "api.github.com" || r.URL.Path != "/user/repos" {
				return nil, fmt.Errorf("unexpected controlled request")
			}
			external.Add(1)
			close(started)
			select {
			case <-release:
			case <-r.Context().Done():
				return nil, r.Context().Err()
			}
			payload := `{"full_name":"fixture-user/receipt-fixture","private":true,"default_branch":"main"}`
			return &http.Response{StatusCode: status, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(payload)), Request: r}, nil
		})}
		in := obj{"name": "receipt-fixture", "visibility": "private", "confirm": true, "expectedRevision": account.Revision, "expectedLogin": account.Login, "sid": va.ID, "generation": va.Generation}
		raw, _ := json.Marshal(in)
		// Generation conflict is definitive before dispatch, never a new receipt.
		in["generation"] = va.Generation + 1
		bad, _ := json.Marshal(in)
		if _, err := s.githubMutation(a, "POST", "/github/workspace-publish", bad); err == nil {
			t.Fatal("stale dispatch accepted")
		}
		before := external.Load()
		type result struct {
			data any
			err  error
		}
		finished := make(chan result, 1)
		go func() {
			v, err := s.githubMutation(a, "POST", "/github/workspace-publish", raw)
			finished <- result{v, err}
		}()
		select {
		case <-started:
		case <-time.After(5 * time.Second):
			close(release)
			t.Fatal("controlled dispatch not reached")
		}
		if pending, err := s.receiptList(a, va.ID); err != nil || pending.(obj)["items"].([]store.Receipt)[0].Result != "running" {
			close(release)
			t.Fatal("receipt missing before dispatch", err)
		}
		if err := s.remote.Answer(a.owner, va.ID, "disconnect", remote.Answer{}); err != nil {
			close(release)
			t.Fatal(err)
		}
		close(release)
		f := <-finished
		want := "succeeded"
		if status == 502 {
			want = "unknown"
			if f.err != githubUncertain {
				t.Fatal("uncertain result not reported", f.err)
			}
		} else if f.err != nil {
			t.Fatal(f.err)
		}
		if external.Load() != before+1 {
			t.Fatal("external write replayed")
		}
		if _, err := s.receiptList(a, va.ID); err == nil {
			t.Fatal("unverified disconnected scope exposed")
		}
		va = connect(a, pa, pA)
		v, err := s.receiptList(a, va.ID)
		if err != nil {
			t.Fatal(err)
		}
		rows := v.(obj)["items"].([]store.Receipt)
		if len(rows) == 0 || rows[0].Module != "github" || rows[0].Result != want {
			t.Fatal("result lost during disconnect/reconnect", want, err)
		}
		id := rows[0].ID
		if v, err = s.receiptList(a, vb.ID); err != nil || len(v.(obj)["items"].([]store.Receipt)) != 0 {
			t.Fatal("receipt exposed to different profile", err)
		}
		if _, err = s.receiptList(b, va.ID); err == nil {
			t.Fatal("receipt exposed to other owner")
		}
		if _, err = s.receiptDismiss(a, "/receipts/"+vb.ID+"/dismiss", []byte(fmt.Sprintf(`{"generation":%d,"receipt":%q}`, vb.Generation, id))); err == nil {
			t.Fatal("foreign receipt acknowledged")
		}
		// Cookie reuse simulates browser reload, not an unrelated authenticated owner.
		request := httptest.NewRequest("GET", ts.URL+"/api/v1/receipts/"+va.ID, nil)
		request.AddCookie(&http.Cookie{Name: s.cookieName, Value: cookie})
		w := httptest.NewRecorder()
		s.ServeHTTP(w, request)
		if w.Code != 200 || !strings.Contains(w.Body.String(), id) || strings.Contains(w.Body.String(), "receipt-fixture") {
			t.Fatal("reload receipt missing or raw resource leaked", w.Code)
		}
		if _, err = s.receiptDismiss(a, "/receipts/"+va.ID+"/dismiss", []byte(fmt.Sprintf(`{"generation":%d,"receipt":%q}`, va.Generation, id))); err != nil {
			t.Fatal(err)
		}
	}

}
