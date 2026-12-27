package api

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/k1nderground/DistantGaze/core/internal/identity"
	"github.com/k1nderground/DistantGaze/core/internal/store"
	"github.com/k1nderground/DistantGaze/core/internal/vault"
)

// GitHub API credentials are local Core vault data only. Nothing here is
// passed into SSH, Git subprocess arguments, repo configuration or logs.
const githubVaultKey = "github-account-v1"

var (
	githubUnauthorized = errors.New("GITHUB_UNAUTHORIZED")
	githubForbidden    = errors.New("GITHUB_FORBIDDEN")
	githubRateLimited  = errors.New("GITHUB_RATE_LIMITED")
	githubUnavailable  = errors.New("GITHUB_UNAVAILABLE")
	githubUncertain    = errors.New("GITHUB_UNCERTAIN")
	githubRejected     = errors.New("GITHUB_REJECTED")
)
var githubName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,99}$`)
var githubBranch = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._/-]{0,255}$`)
var githubPAT = regexp.MustCompile(`^(ghp_|github_pat_)[A-Za-z0-9_]{20,500}$`)

type githubAccount struct {
	Verified   bool     `json:"verifiedGrant"`
	UserID     int64    `json:"userID"`
	Evidence   bool     `json:"scopeEvidence"`
	Token      string   `json:"token"`
	Revision   string   `json:"revision"`
	Login      string   `json:"login"`
	Scopes     []string `json:"scopes"`
	VerifiedAt string   `json:"verifiedAt"`
}
type githubState struct {
	Connected  bool     `json:"connected"`
	Revision   string   `json:"revision"`
	Locked     bool     `json:"locked"`
	Login      string   `json:"login"`
	Scopes     []string `json:"scopes"`
	VerifiedAt string   `json:"verifiedAt"`
}
type githubRepo struct {
	FullName      string `json:"fullName"`
	Private       bool   `json:"private"`
	DefaultBranch string `json:"defaultBranch"`
	CloneURL      string `json:"cloneURL"`
	SSHURL        string `json:"sshURL"`
	HTMLURL       string `json:"htmlURL"`
}
type githubPR struct {
	Number  int    `json:"number"`
	Title   string `json:"title"`
	State   string `json:"state"`
	Head    string `json:"head"`
	Base    string `json:"base"`
	HTMLURL string `json:"htmlURL"`
}
type wireRepo struct {
	FullName      string `json:"full_name"`
	Private       bool   `json:"private"`
	DefaultBranch string `json:"default_branch"`
}
type wirePR struct {
	Number int    `json:"number"`
	Title  string `json:"title"`
	State  string `json:"state"`
	Head   struct {
		Ref string `json:"ref"`
	} `json:"head"`
	Base struct {
		Ref string `json:"ref"`
	} `json:"base"`
}

func validGitHubRepo(owner, repo string) bool {
	return githubName.MatchString(owner) && githubName.MatchString(repo) && owner != "." && repo != "." && repo != ".."
}
func repoView(r wireRepo) (githubRepo, bool) {
	owner, name, ok := strings.Cut(r.FullName, "/")
	if !ok || !validGitHubRepo(owner, name) {
		return githubRepo{}, false
	}
	return githubRepo{r.FullName, r.Private, r.DefaultBranch, "https://github.com/" + r.FullName + ".git", "git@github.com:" + r.FullName + ".git", "https://github.com/" + r.FullName}, true
}
func pullView(full string, v wirePR) (githubPR, bool) {
	if v.Number < 1 || len(v.Title) > 500 || len(v.Head.Ref) > 500 || len(v.Base.Ref) > 500 {
		return githubPR{}, false
	}
	return githubPR{v.Number, v.Title, v.State, v.Head.Ref, v.Base.Ref, "https://github.com/" + full + "/pull/" + strconv.Itoa(v.Number)}, true
}
func newGitHubHTTP() *http.Client {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = nil
	return &http.Client{Transport: transport, Timeout: 10 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
}
func (s *Server) githubRequest(ctx context.Context, token, method, endpoint string, body, out any) (http.Header, error) {
	if !githubPAT.MatchString(token) || !strings.HasPrefix(endpoint, "/") || strings.HasPrefix(endpoint, "//") {
		return nil, store.ErrInput
	}
	target := "https://api.github.com" + endpoint
	u, e := url.Parse(target)
	if e != nil || u.Host != "api.github.com" || u.Scheme != "https" || u.User != nil {
		return nil, store.ErrInput
	}
	var payload []byte
	if body != nil {
		payload, e = json.Marshal(body)
		if e != nil {
			return nil, store.ErrInput
		}
		defer clear(payload)
	}
	req, e := http.NewRequestWithContext(ctx, method, target, bytes.NewReader(payload))
	if e != nil {
		return nil, store.ErrInput
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	req.Header.Set("User-Agent", "DistantGaze")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	client := s.githubHTTP
	if client == nil {
		client = newGitHubHTTP()
	}
	resp, e := client.Do(req)
	if e != nil {
		if method != "GET" {
			return nil, githubUncertain
		}
		return nil, githubUnavailable
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case 200, 201:
	case 401:
		return nil, githubUnauthorized
	case 403:
		if resp.Header.Get("X-RateLimit-Remaining") == "0" {
			return nil, githubRateLimited
		}
		return nil, githubForbidden
	case 429:
		return nil, githubRateLimited
	case 404, 409, 422:
		return nil, githubRejected
	default:
		if method != "GET" {
			return nil, githubUncertain
		}
		return nil, githubUnavailable
	}
	raw, e := io.ReadAll(io.LimitReader(resp.Body, (1<<20)+1))
	if e != nil || len(raw) > 1<<20 {
		if method != "GET" {
			return nil, githubUncertain
		}
		return nil, githubUnavailable
	}
	defer clear(raw)
	if bytes.Contains(raw, []byte(token)) || json.Unmarshal(raw, out) != nil {
		if method != "GET" {
			return nil, githubUncertain
		}
		return nil, githubUnavailable
	}
	// The typed decode normalizes JSON escapes; a malicious or unexpected
	// escaped credential echo must not reach public fields or replay records.
	parsed, e := json.Marshal(out)
	defer clear(parsed)
	if e != nil || bytes.Contains(parsed, []byte(token)) {
		if method != "GET" {
			return nil, githubUncertain
		}
		return nil, githubUnavailable
	}
	return resp.Header, nil
}
func (s *Server) githubCredential(ctx context.Context) (githubAccount, error) {
	if !s.remote.Vault.Ready() {
		return githubAccount{}, vault.Locked
	}
	raw, e := s.remote.Vault.Get(ctx, githubVaultKey)
	if e != nil {
		return githubAccount{}, e
	}
	defer clear(raw)
	var account githubAccount
	if json.Unmarshal(raw, &account) != nil || !githubPAT.MatchString(account.Token) || !githubName.MatchString(account.Login) || !uuid.MatchString(account.Revision) {
		return githubAccount{}, githubUnauthorized
	}
	return account, nil
}
func (s *Server) githubReplayIdentity(ctx context.Context) (string, error) {
	a, err := s.githubCredential(ctx)
	if err == sql.ErrNoRows {
		return "", nil // unlocked, no linked account
	}
	return a.Revision, err
}
func githubPublic(a githubAccount) githubState {
	if a.Scopes == nil {
		a.Scopes = []string{}
	}
	return githubState{Connected: true, Revision: a.Revision, Login: a.Login, Scopes: a.Scopes, VerifiedAt: a.VerifiedAt}
}
func (s *Server) githubState(ctx context.Context) (any, error) {
	account, e := s.githubCredential(ctx)
	if e == vault.Locked {
		return githubState{Locked: true, Scopes: []string{}}, nil
	}
	if e == sql.ErrNoRows {
		return githubState{Scopes: []string{}}, nil
	}
	if e != nil {
		return nil, e
	}
	return githubPublic(account), nil
}

var githubScope = regexp.MustCompile(`^[a-z][a-z0-9_-]*(:[a-z0-9_-]+)*$`)

func githubScopes(h http.Header, token string) ([]string, error) {
	scopes := []string{}
	for _, line := range h.Values("X-OAuth-Scopes") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		for _, part := range strings.Split(line, ",") {
			scope := strings.TrimSpace(part)
			if len(scope) >= 100 || !githubScope.MatchString(scope) || strings.Contains(scope, token) {
				return nil, githubUnavailable
			}
			scopes = append(scopes, scope)
		}
	}
	slices.Sort(scopes)
	return slices.Compact(scopes), nil
}

func (s *Server) githubVerify(ctx context.Context, token string, previous githubAccount) (githubState, error) {
	if !s.remote.Vault.Ready() {
		return githubState{}, vault.Locked
	}
	if !githubPAT.MatchString(token) {
		return githubState{}, store.ErrInput
	}
	var user struct {
		ID    json.RawMessage `json:"id"`
		Login string          `json:"login"`
	}
	headers, e := s.githubRequest(ctx, token, "GET", "/user", nil, &user)
	if e != nil {
		return githubState{}, e
	}
	if !githubName.MatchString(user.Login) {
		return githubState{}, githubUnavailable
	}
	var userID int64
	if user.ID != nil && (json.Unmarshal(user.ID, &userID) != nil || userID <= 0) {
		return githubState{}, githubUnavailable
	}
	scopes, e := githubScopes(headers, token)
	if e != nil {
		return githubState{}, e
	}
	// /user cannot establish complete fine-grained permissions. With no
	// comparable evidence, mint a fresh grant even on successful refresh.
	evidence := userID > 0 && len(scopes) > 0 && strings.HasPrefix(token, "ghp_")
	revision := previous.Revision
	if !previous.Verified || !previous.Evidence || !evidence || previous.UserID != userID ||
		previous.Login != user.Login || previous.Token != token || !slices.Equal(previous.Scopes, scopes) {
		revision = identity.ID()
	}
	account := githubAccount{Verified: true, Evidence: evidence, UserID: userID, Token: token, Revision: revision, Login: user.Login, Scopes: scopes, VerifiedAt: time.Now().UTC().Format(time.RFC3339)}
	raw, e := json.Marshal(account)
	if e != nil {
		return githubState{}, e
	}
	defer clear(raw)
	if e = s.remote.Vault.ReplaceGitHub(ctx, raw); e != nil {
		return githubState{}, e
	}
	return githubPublic(account), nil
}
func githubNext(h http.Header, page int) int {
	if page < 100 && strings.Contains(h.Get("Link"), `rel="next"`) {
		return page + 1
	}
	return 0
}

type githubExpected struct {
	ExpectedRevision string `json:"expectedRevision"`
	ExpectedLogin    string `json:"expectedLogin"`
}

func (g githubExpected) matches(account githubAccount) bool {
	return g.ExpectedRevision != "" && g.ExpectedRevision == account.Revision && g.ExpectedLogin == account.Login
}
func (s *Server) githubMutation(a *session, method, p string, raw []byte) (result any, failure error) {
	if method != "POST" {
		return nil, store.ErrInput
	}
	ctx, cancel := context.WithTimeout(a.ctx, 12*time.Second)
	defer cancel()
	// ServeHTTP's mutation lock serializes account replacements, refresh,
	// forget and external writes. Recheck the exact opaque verified revision
	// before any action, so a stale pane cannot use a newly linked account.
	if p == "/github/connect" {
		var in struct {
			githubExpected
			Token string `json:"token"`
		}
		if !decode(raw, &in) {
			return nil, store.ErrInput
		}
		existing, e := s.githubCredential(ctx)
		if e == sql.ErrNoRows {
			if in.ExpectedRevision != "" || in.ExpectedLogin != "" {
				return nil, store.ErrConflict
			}
		} else if e != nil {
			return nil, e
		} else if !in.matches(existing) {
			return nil, store.ErrConflict
		}
		return s.githubVerify(ctx, in.Token, existing)
	}
	account, e := s.githubCredential(ctx)
	if e != nil {
		return nil, e
	}
	// Legacy encrypted records can be replaced, verified or removed only.
	if !account.Verified && p != "/github/logout" && p != "/github/refresh" {
		return nil, store.ErrConflict
	}
	switch p {
	case "/github/logout", "/github/refresh":
		var expected githubExpected
		if !decode(raw, &expected) {
			return nil, store.ErrInput
		}
		if !expected.matches(account) {
			return nil, store.ErrConflict
		}
		if p == "/github/logout" {
			return obj{}, s.remote.Vault.Delete(ctx, githubVaultKey)
		}
		return s.githubVerify(ctx, account.Token, account)
	case "/github/repos":
		var in struct {
			githubExpected
			Page int `json:"page"`
		}
		if !decode(raw, &in) || in.Page < 1 || in.Page > 100 {
			return nil, store.ErrInput
		}
		if !in.matches(account) {
			return nil, store.ErrConflict
		}
		var data []wireRepo
		headers, e := s.githubRequest(ctx, account.Token, "GET", "/user/repos?per_page=50&sort=updated&page="+strconv.Itoa(in.Page), nil, &data)
		if e != nil {
			return nil, e
		}
		items := []githubRepo{}
		for _, r := range data[:min(50, len(data))] {
			if v, ok := repoView(r); ok {
				items = append(items, v)
			}
		}
		return obj{"items": items, "nextPage": githubNext(headers, in.Page)}, nil
	case "/github/publish", "/github/workspace-publish":
		var in struct {
			githubExpected
			receiptConnection
			Name       string `json:"name"`
			Visibility string `json:"visibility"`
			Confirm    bool   `json:"confirm"`
		}
		if !decode(raw, &in) || !in.Confirm || !validGitHubRepo(account.Login, in.Name) || (in.Visibility != "private" && in.Visibility != "public") {
			return nil, store.ErrInput
		}
		if !in.matches(account) {
			return nil, store.ErrConflict
		}
		if p == "/github/workspace-publish" {
			finish, err := s.beginGitHubReceipt(a, account, in.receiptConnection, "publish")
			if err != nil {
				return nil, err
			}
			defer func() { finish(failure) }()
		} else if in.SID != "" || in.Generation != 0 {
			return nil, store.ErrInput
		}
		var data wireRepo
		_, e = s.githubRequest(ctx, account.Token, "POST", "/user/repos", obj{"name": in.Name, "private": in.Visibility == "private", "auto_init": false}, &data)
		if e != nil {
			return nil, e
		}
		v, ok := repoView(data)
		if !ok || !strings.EqualFold(v.FullName, account.Login+"/"+in.Name) || v.Private != (in.Visibility == "private") {
			return nil, githubUncertain
		}
		return v, nil
	case "/github/pulls":
		var in struct {
			githubExpected
			Owner string `json:"owner"`
			Repo  string `json:"repo"`
			Page  int    `json:"page"`
		}
		if !decode(raw, &in) || !validGitHubRepo(in.Owner, in.Repo) || in.Page < 1 || in.Page > 100 {
			return nil, store.ErrInput
		}
		if !in.matches(account) {
			return nil, store.ErrConflict
		}
		full := in.Owner + "/" + in.Repo
		var data []wirePR
		headers, e := s.githubRequest(ctx, account.Token, "GET", "/repos/"+full+"/pulls?state=open&per_page=50&page="+strconv.Itoa(in.Page), nil, &data)
		if e != nil {
			return nil, e
		}
		items := []githubPR{}
		for _, pr := range data[:min(50, len(data))] {
			if v, ok := pullView(full, pr); ok {
				items = append(items, v)
			}
		}
		return obj{"items": items, "nextPage": githubNext(headers, in.Page)}, nil
	case "/github/pull-create", "/github/workspace-pull-create":
		var in struct {
			githubExpected
			Owner string `json:"owner"`
			Repo  string `json:"repo"`
			Head  string `json:"head"`
			Base  string `json:"base"`
			receiptConnection
			Title   string `json:"title"`
			Body    string `json:"body"`
			Confirm bool   `json:"confirm"`
		}
		if !decode(raw, &in) || !in.Confirm || !validGitHubRepo(in.Owner, in.Repo) || !githubBranch.MatchString(in.Base) || !validGitHubHead(in.Head) || in.Head == in.Base || strings.TrimSpace(in.Title) == "" || len(in.Title) > 250 || len(in.Body) > 12000 {
			return nil, store.ErrInput
		}
		if !in.matches(account) {
			return nil, store.ErrConflict
		}
		full := in.Owner + "/" + in.Repo
		if p == "/github/workspace-pull-create" {
			finish, err := s.beginGitHubReceipt(a, account, in.receiptConnection, "pull-create")
			if err != nil {
				return nil, err
			}
			defer func() { finish(failure) }()
		} else if in.SID != "" || in.Generation != 0 {
			return nil, store.ErrInput
		}
		var data wirePR
		_, e := s.githubRequest(ctx, account.Token, "POST", "/repos/"+full+"/pulls", obj{"title": in.Title, "body": in.Body, "head": in.Head, "base": in.Base}, &data)
		if e != nil {
			return nil, e
		}
		v, ok := pullView(full, data)
		if !ok {
			return nil, githubUncertain
		}
		return v, nil
	default:
		return nil, sql.ErrNoRows
	}
}
func validGitHubHead(v string) bool {
	if strings.Contains(v, ":") {
		owner, branch, ok := strings.Cut(v, ":")
		return ok && githubName.MatchString(owner) && githubBranch.MatchString(branch)
	}
	return githubBranch.MatchString(v)
}
