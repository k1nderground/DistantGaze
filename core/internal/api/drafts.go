package api

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"path"
	"strings"

	"github.com/k1nderground/DistantGaze/core/internal/vault"
	"github.com/k1nderground/DistantGaze/core/internal/workspace"
)

const draftLimit = 20 << 20

type draft struct {
	Path     string `json:"path"`
	Base     string `json:"base"`
	Text     string `json:"text"`
	Version  string `json:"version"`
	Encoding string `json:"encoding"`
	EOL      string `json:"eol"`
}

func (s *Server) editorDraft(c *streamSocket, space *workspace.Space, r workspace.Request) {
	v := s.remote.Vault
	key := "draft:" + space.DraftScope() + ":" + r.Token
	fail := func(code string) { c.send(obj{"error": code}) }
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
		ids, e := v.DraftList(c.ctx, space.DraftScope())
		if e != nil {
			fail("VAULT_LOCKED")
			return
		}
		result := []obj{}
		for _, id := range ids {
			if !uuid.MatchString(id) {
				continue
			}
			raw, e := v.Get(c.ctx, "draft:"+space.DraftScope()+":"+id)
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
		if !decode(raw, &d) || !strings.HasPrefix(d.Path, "/") || path.Clean(d.Path) != d.Path || strings.ContainsRune(d.Path, 0) || len(d.Path) > 4096 || len(d.Base) > workspace.EditorLimit || len(d.Text) > workspace.EditorLimit || len(d.Version) > 128 || len(d.Encoding) > 16 || len(d.EOL) > 2 {
			fail("INVALID")
			return
		}
		if e = v.DraftPut(c.ctx, space.DraftScope(), r.Token, raw); e != nil {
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
