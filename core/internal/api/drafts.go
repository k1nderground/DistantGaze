package api

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"github.com/gorilla/websocket"
	"path"
	"strings"
	"sync"
	"time"

	"github.com/k1nderground/DistantGaze/core/internal/vault"
	"github.com/k1nderground/DistantGaze/core/internal/workspace"
)

// The grant is browser-session memory only, bound to a workspace that Core
// previously verified over SSH. A disconnected browser can still save its
// local drafts; it cannot claim another profile, host key or account.
type draftGrantKey struct {
	sid        string
	generation int
}
type draftGrants struct {
	mu     sync.Mutex
	scopes map[draftGrantKey]string
}

func (g *draftGrants) scope(key draftGrantKey, space *workspace.Space) string {
	g.mu.Lock()
	defer g.mu.Unlock()
	if space != nil {
		if !space.VerifiedIdentity() {
			return ""
		}
		if g.scopes == nil {
			g.scopes = map[draftGrantKey]string{}
		}
		if len(g.scopes) >= 64 && g.scopes[key] == "" {
			return ""
		}
		if prior := g.scopes[key]; prior != "" && prior != space.DraftScope() {
			return ""
		}
		g.scopes[key] = space.DraftScope()
	}
	return g.scopes[key]
}
func (s *Server) draftStream(a *session, ws *websocket.Conn, key draftGrantKey, r workspace.Request) {
	verified := s.remote.Space(a.owner, key.sid, key.generation)
	scope := a.draftGrants.scope(key, verified)
	if scope == "" {
		ws.WriteJSON(obj{"error": "DISCONNECTED"})
		return
	}
	ctx, cancel := context.WithTimeout(a.ctx, 3*time.Minute)
	defer cancel()
	stop := context.AfterFunc(ctx, func() { ws.Close() })
	defer stop()
	c := &streamSocket{ws: ws, ctx: ctx, incoming: make(chan []byte, 1)}
	ws.SetReadDeadline(time.Time{})
	go c.readChunks(cancel)
	s.editorDraft(c, scope, r)
}

const draftLimit = 20 << 20

type draft struct {
	Path          string `json:"path"`
	Base          string `json:"base"`
	Text          string `json:"text"`
	Version       string `json:"version"`
	Encoding      string `json:"encoding"`
	EOL           string `json:"eol"`
	FormatChanged bool   `json:"formatChanged"`
}

func validDraftEncoding(v string) bool {
	return v == "UTF-8" || v == "UTF-8 BOM" || v == "UTF-16 LE" || v == "UTF-16 BE"
}
func validDraftEOL(v string) bool { return v == "LF" || v == "CRLF" || v == "CR" || v == "mixed" }
func (s *Server) editorDraft(c *streamSocket, scope string, r workspace.Request) {
	v := s.remote.Vault
	key := "draft:" + scope + ":" + r.Token
	fail := func(code string) { c.send(obj{"error": code}) }
	if r.Action == "draft-grant" {
		c.send(obj{"data": obj{}})
		return
	}
	if !v.Ready() {
		fail("VAULT_LOCKED")
		return
	}
	if r.Action != "draft-list" && !uuid.MatchString(r.Token) {
		fail("INVALID")
		return
	}
	switch r.Action {
	case "draft-list":
		ids, e := v.DraftList(c.ctx, scope)
		if e != nil {
			fail("VAULT_LOCKED")
			return
		}
		result := []obj{}
		for _, id := range ids {
			if !uuid.MatchString(id) {
				continue
			}
			raw, e := v.Get(c.ctx, "draft:"+scope+":"+id)
			if e != nil {
				continue
			}
			var d draft
			if json.Unmarshal(raw, &d) == nil {
				result = append(result, obj{"id": id, "path": d.Path})
			}
			clear(raw)
		}
		c.send(obj{"data": result})
	case "draft-open":
		raw, e := v.Get(c.ctx, key)
		if e != nil || len(raw) > draftLimit {
			fail("MISSING")
			return
		}
		defer clear(raw)
		for pos := 0; pos < len(raw); pos += 262144 {
			if c.SendChunk(raw[pos:min(pos+262144, len(raw))]) != nil {
				return
			}
		}
		c.send(obj{"data": obj{"sha256": fmt.Sprintf("%x", sha256.Sum256(raw))}})
	case "draft-put":
		if r.Size <= 0 || r.Size > draftLimit {
			fail("LIMIT")
			return
		}
		raw := make([]byte, 0, int(r.Size))
		defer func() { clear(raw) }()
		for len(raw) < int(r.Size) {
			b, e := c.ReadChunk()
			if e != nil || len(b) == 0 || len(b) > 262144 || len(raw)+len(b) > int(r.Size) {
				fail("IO_ERROR")
				return
			}
			raw = append(raw, b...)
		}
		sum, e := c.ReadChunk()
		digest := fmt.Sprintf("%x", sha256.Sum256(raw))
		if e != nil || string(sum) != digest {
			fail("INTEGRITY")
			return
		}
		var d draft
		if !decode(raw, &d) || !strings.HasPrefix(d.Path, "/") || path.Clean(d.Path) != d.Path || strings.ContainsRune(d.Path, 0) || len(d.Path) > 4096 || len(d.Base) > workspace.EditorLimit || len(d.Text) > workspace.EditorLimit || len(d.Version) > 128 || !validDraftEncoding(d.Encoding) || !validDraftEOL(d.EOL) {
			fail("INVALID")
			return
		}
		if e = v.DraftPut(c.ctx, scope, r.Token, raw); e != nil {
			if e == vault.ErrDraftQuota {
				fail("LIMIT")
			} else {
				fail("VAULT_LOCKED")
			}
			return
		}
		c.send(obj{"data": obj{"sha256": digest}})
	case "draft-delete":
		if e := v.Delete(c.ctx, key); e != nil {
			fail("IO_ERROR")
			return
		}
		c.send(obj{"data": obj{}})
	default:
		fail("INVALID")
	}
}
