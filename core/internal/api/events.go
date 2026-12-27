package api

import (
	"context"
	"net/http"
	"sync"
	"time"

	"github.com/gorilla/websocket"
)

type ownedJob struct {
	owner string
	job   any
}
type event struct {
	seq  int64
	at   time.Time
	kind string
	data any
}
type stream struct {
	sync.Mutex
	epoch   string
	seq     int64
	buffer  []event
	changed chan struct{}
}

func (b *stream) publish(kind string, data any) {
	b.Lock()
	defer b.Unlock()
	b.seq++
	b.buffer = append(b.buffer, event{b.seq, time.Now().UTC(), kind, data})
	if len(b.buffer) > 1000 {
		b.buffer = b.buffer[1:]
	}
	close(b.changed)
	b.changed = make(chan struct{})
}

type cursor struct {
	Epoch string `json:"epoch"`
	Seq   int64  `json:"seq"`
}
type control struct {
	Type   string   `json:"type"`
	CSRF   string   `json:"csrf"`
	ID     string   `json:"subscriptionId"`
	SID    *string  `json:"sid"`
	Topics []string `json:"topics"`
	Cursor *cursor  `json:"cursor"`
}

func (b *stream) since(c *cursor) ([]event, <-chan struct{}) {
	b.Lock()
	defer b.Unlock()
	now := time.Now().UTC()
	reason := ""
	switch {
	case c.Epoch != b.epoch:
		reason = "epochChanged"
	case c.Seq < 0 || c.Seq > b.seq:
		reason = "gap"
	case b.seq-c.Seq > int64(len(b.buffer)):
		reason = "overflow"
	}
	var items []event
	if reason == "" {
		items = b.buffer[len(b.buffer)-int(b.seq-c.Seq):]
		if len(items) > 0 && now.Sub(items[0].at) > 5*time.Minute {
			reason = "cursorExpired"
		}
	}
	*c = cursor{b.epoch, b.seq}
	if reason != "" {
		// A new stream needs a positive sequence even before its first mutation.
		if b.seq == 0 {
			b.seq = 1
			c.Seq = 1
			b.buffer = []event{{1, now, "heartbeat", obj{}}}
		}
		return []event{{b.seq, now, "resync.required", obj{"reason": reason}}}, b.changed
	}
	return items, b.changed
}
func (s *Server) socket(w http.ResponseWriter, r *http.Request, a *session) {
	lease := s.sockets.begin(a)
	if lease == nil {
		http.Error(w, "busy", 429)
		return
	}
	defer lease.release()
	deadline := time.Now().Add(helloTimeout)
	up := websocket.Upgrader{HandshakeTimeout: helloTimeout}
	ws, err := up.Upgrade(w, r, nil)
	if err != nil {
		return
	}
	defer ws.Close()
	stop := context.AfterFunc(a.ctx, func() { ws.Close() })
	defer stop()
	ws.SetReadLimit(4096)
	read := func() (control, bool) {
		kind, raw, err := ws.ReadMessage()
		var m control
		ok := err == nil && kind == websocket.TextMessage && decode(raw, &m) && m.SID == nil
		return m, ok
	}
	send := func(data any) bool {
		ws.SetWriteDeadline(time.Now().Add(5 * time.Second))
		return ws.WriteJSON(data) == nil
	}
	ws.SetReadDeadline(deadline)
	hello, ok := read()
	if !ok || hello.Type != "hello" || hello.CSRF != a.csrf || !send(obj{"type": "ack"}) {
		return
	}
	ws.SetReadDeadline(deadline)
	sub, ok := read()
	if !ok || sub.Type != "subscribe" || len(sub.ID) == 0 || len(sub.ID) > 128 || len(sub.Topics) == 0 {
		return
	}
	allowed := map[string]bool{}
	for _, topic := range sub.Topics {
		switch topic {
		case "jobs":
			allowed["job.updated"] = true
		case "notifications":
			allowed["notification.created"] = true
		default:
			return
		}
	}
	if time.Now().After(deadline) || !lease.promote(streamLane) {
		send(obj{"error": "QUOTA_EXCEEDED"})
		return
	}
	b := &s.events
	b.Lock()
	c := cursor{b.epoch, b.seq}
	b.Unlock()
	if sub.Cursor != nil {
		c = *sub.Cursor
	}
	if !send(obj{"type": "ack", "subscriptionId": sub.ID, "cursor": c}) {
		return
	}
	ws.SetReadDeadline(time.Now().Add(time.Minute))
	ws.SetPongHandler(func(string) error { return ws.SetReadDeadline(time.Now().Add(time.Minute)) })
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			msg, ok := read()
			if !ok {
				return
			}
			if msg.Type == "unsubscribe" && msg.ID == sub.ID {
				return
			}
			if msg.Type != "ack" || msg.ID != sub.ID {
				return
			}
		}
	}()
	ping := time.NewTicker(20 * time.Second)
	defer ping.Stop()
	for {
		batch, changed := b.since(&c)
		for _, e := range batch {
			kind, data := e.kind, e.data
			if v, ok := data.(ownedJob); ok {
				if v.owner == a.owner {
					data = v.job
				} else {
					kind, data = "heartbeat", obj{}
				}
			}
			if !allowed[kind] && kind != "resync.required" {
				kind, data = "heartbeat", obj{}
			}
			if !send(obj{"v": 1, "seq": e.seq, "epoch": b.epoch, "subscriptionId": sub.ID, "type": kind, "payload": data, "resource": nil, "sid": nil, "observedAt": e.at}) {
				return
			}
		}
		select {
		case <-done:
			return
		case <-a.ctx.Done():
			return
		case <-changed:
		case <-ping.C:
			if ws.WriteControl(websocket.PingMessage, nil, time.Now().Add(3*time.Second)) != nil {
				return
			}
		}
	}
}
