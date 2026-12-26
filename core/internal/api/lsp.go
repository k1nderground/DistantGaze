package api

import (
	"encoding/json"
	"github.com/gorilla/websocket"
	"github.com/k1nderground/DistantGaze/core/internal/workspace"
	"math"
	"sync"
	"time"
)

var lspClientMethods = map[string]bool{
	"initialize": true, "initialized": true, "shutdown": true, "exit": true,
	"textDocument/didOpen": true, "textDocument/didChange": true, "textDocument/didSave": true, "textDocument/didClose": true,
	"textDocument/completion": true, "completionItem/resolve": true, "textDocument/hover": true,
	"textDocument/definition": true, "textDocument/references": true, "textDocument/signatureHelp": true,
	"textDocument/formatting": true, "textDocument/rename": true, "textDocument/prepareRename": true, "$/cancelRequest": true,
}

func rpcError(id any, message string) map[string]any {
	return obj{"jsonrpc": "2.0", "id": id, "error": obj{"code": -32602, "message": message}}
}

// A cancelled or expired RPC ID is retired immediately. Monotonic numeric
// client IDs prevent a late response from being mistaken for a new request.
type lspRequests struct {
	mu      sync.Mutex
	high    float64
	pending map[float64]time.Time
}

func (r *lspRequests) start(id any, now time.Time) bool {
	n, ok := id.(float64)
	if !ok || n <= 0 || n > 9007199254740991 || math.Trunc(n) != n {
		return false
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if n <= r.high {
		return false
	}
	r.high = n
	if r.pending == nil {
		r.pending = map[float64]time.Time{}
	}
	for k, deadline := range r.pending {
		if !deadline.After(now) {
			delete(r.pending, k)
		}
	}
	if len(r.pending) >= 64 {
		return false
	}
	r.pending[n] = now.Add(30 * time.Second)
	return true
}
func (r *lspRequests) retire(id any, now time.Time) bool {
	n, ok := id.(float64)
	if !ok {
		return false
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	deadline, ok := r.pending[n]
	delete(r.pending, n)
	return ok && deadline.After(now)
}
func (c *streamSocket) lsp(space *workspace.Space, r workspace.Request) {
	proc, e := space.LSP(c.ctx, r)
	if e != nil {
		c.send(obj{"error": workspace.Code(e)})
		return
	}
	defer proc.Close()
	if c.send(obj{"type": "ready", "version": proc.Version(), "root": proc.Root()}) != nil {
		return
	}
	c.ws.SetReadLimit(workspace.LSPMessageLimit)
	var outstanding lspRequests
	go func() {
		defer c.ws.Close()
		for {
			raw, e := proc.Read()
			if e != nil {
				return
			}
			var msg map[string]any
			if json.Unmarshal(raw, &msg) != nil || msg["jsonrpc"] != "2.0" {
				return
			}
			if method, ok := msg["method"].(string); ok {
				if id, has := msg["id"]; has {
					// Never execute server requests. Configuration returns neutral values
					// so a legitimate server can initialize. External edits are explicitly refused.
					var result any
					if method == "workspace/configuration" {
						if params, ok := msg["params"].(map[string]any); ok {
							if items, ok := params["items"].([]any); ok && len(items) <= 128 {
								result = make([]any, len(items))
							}
						}
					} else if method == "workspace/applyEdit" {
						result = obj{"applied": false, "failureReason": "User review required"}
					}
					reply, _ := json.Marshal(obj{"jsonrpc": "2.0", "id": id, "result": result})
					if proc.Write(reply) != nil {
						return
					}
					continue
				}
				if method != "textDocument/publishDiagnostics" {
					continue
				}
			} else {
				if !outstanding.retire(msg["id"], time.Now()) {
					continue
				}
			}
			if !space.CheckLSPPaths(c.ctx, proc.Root(), msg) {
				if id, ok := msg["id"]; ok {
					if c.send(rpcError(id, "Outside authorized workspace")) != nil {
						return
					}
				}
				continue
			}
			if c.write(websocket.TextMessage, raw) != nil {
				return
			}
		}
	}()
	initialized := false
	for {
		c.ws.SetReadDeadline(time.Now().Add(10 * time.Minute))
		kind, raw, e := c.ws.ReadMessage()
		if e != nil || kind != websocket.TextMessage {
			return
		}
		var msg map[string]any
		if json.Unmarshal(raw, &msg) != nil || msg["jsonrpc"] != "2.0" {
			return
		}
		method, ok := msg["method"].(string)
		if !ok || !lspClientMethods[method] || !space.CheckLSPPaths(c.ctx, proc.Root(), msg) {
			if id, ok := msg["id"]; ok {
				c.send(rpcError(id, "Unsupported or outside workspace"))
			}
			continue
		}
		if !initialized {
			if method != "initialize" {
				return
			}
			p, ok := msg["params"].(map[string]any)
			if !ok || p["rootUri"] == nil || p["initializationOptions"] != nil {
				return
			}
			root, ok := p["rootUri"].(string)
			if !ok || !workspace.LSPURI(proc.Root(), root) {
				return
			}
			initialized = true
		} else if method == "initialize" {
			return
		}
		if method == "$/cancelRequest" {
			if p, ok := msg["params"].(map[string]any); ok {
				outstanding.retire(p["id"], time.Now())
			}
		}
		if id, has := msg["id"]; has {
			if !outstanding.start(id, time.Now()) {
				c.send(rpcError(id, "Invalid or too many requests"))
				continue
			}
		}
		if proc.Write(raw) != nil {
			return
		}
		if method == "exit" {
			return
		}
	}
}
