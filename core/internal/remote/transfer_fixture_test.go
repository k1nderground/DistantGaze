package remote

import (
	"context"
	"crypto/sha256"
	"fmt"
	"hash"
	"io"
	"os"
	"path"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/k1nderground/DistantGaze/core/internal/identity"
	"github.com/k1nderground/DistantGaze/core/internal/store"
	"github.com/k1nderground/DistantGaze/core/internal/workspace"
	"github.com/pkg/sftp"
)

type qaTransferSink struct {
	h                hash.Hash
	n                int64
	blocks           bool
	started, release chan struct{}
	once             sync.Once
}

func qaSink(block bool) *qaTransferSink {
	return &qaTransferSink{h: sha256.New(), blocks: block, started: make(chan struct{}), release: make(chan struct{})}
}
func (s *qaTransferSink) ReadChunk() ([]byte, error) { return nil, io.EOF }
func (s *qaTransferSink) SendChunk(b []byte) error {
	if s.blocks && s.n > 0 {
		<-s.release
	}
	s.h.Write(b)
	s.n += int64(len(b))
	s.once.Do(func() { close(s.started) })
	return nil
}

type qaUploadSource struct {
	data             []byte
	off              int
	blocks           bool
	started, release chan struct{}
	once             sync.Once
}

func qaSource(data []byte, block bool) *qaUploadSource {
	return &qaUploadSource{data: data, blocks: block, started: make(chan struct{}), release: make(chan struct{})}
}
func (s *qaUploadSource) SendChunk([]byte) error { return nil }
func (s *qaUploadSource) ReadChunk() ([]byte, error) {
	if s.blocks && s.off > 0 {
		<-s.release
	}
	if s.off == len(s.data) {
		return []byte(fmt.Sprintf("%x", sha256.Sum256(s.data))), nil
	}
	n := min(65536, len(s.data)-s.off)
	b := s.data[s.off : s.off+n]
	s.off += n
	s.once.Do(func() { close(s.started) })
	return b, nil
}
func TestT36T39T48E09TransferFixture(t *testing.T) {
	if os.Getenv("DG_SSH_TRANSFER") != "1" {
		t.Skip("explicit synthetic only")
	}
	port, e := strconv.Atoi(os.Getenv("DG_SSH_PORT_ONE"))
	if e != nil || port < 1 || port > 65535 {
		t.Fatal("fixture port")
	}
	m, j := fixture(t)
	userA, userB := "dg_e08_alice", "dg_e08_bob"
	pa := profile("transfer-a-"+identity.ID(), userA, "password", port)
	pb := profile("transfer-b-"+identity.ID(), userB, "password", port)
	passA, passB := os.Getenv("DG_SSH_TEST_PASSWORD"), os.Getenv("DG_SSH_BROWSER_PASSWORD_TWO")
	start := func(p store.Profile, pwd string, first bool) (*workspace.Space, View) {
		t.Helper()
		if pwd == "" {
			t.Fatal("fixture creds")
		}
		v, e := m.Start(t.Context(), "fixture", j, p, Secret{Password: pwd}, false, false)
		if e != nil {
			t.Fatal(e)
		}
		if first {
			h := await(t, m, v.ID, "awaitingHostKey")
			if h.Fingerprint != os.Getenv("DG_SSH_EXTRA_FINGERPRINT") || os.Getenv("DG_SSH_EXTRA_FINGERPRINT") == "" {
				t.Fatal("fixture host")
			}
			if e = m.Answer("fixture", v.ID, "host-key", Answer{Challenge: h.Challenge, Accept: true, Fingerprint: h.Fingerprint}); e != nil {
				t.Fatal(e)
			}
		}
		v = await(t, m, v.ID, "ready")
		return m.Space("fixture", v.ID, v.Generation), v
	}
	a, av := start(pa, passA, true)
	b, _ := start(pb, passB, false)
	if av.Caps["home"] != "/home/"+userA {
		t.Fatal("fixture home")
	}
	home := "/home/" + userA + "/dg-e09-qa"
	up := home + "/uploads"
	m.mu.Lock()
	conn := m.sessions[av.ID].client
	m.mu.Unlock()
	f, e := sftp.NewClient(conn)
	if e != nil {
		t.Fatal(e)
	}
	defer f.Close()
	call := func(s *workspace.Space, g workspace.TransferRequest) (any, error) {
		return s.Run(t.Context(), workspace.Request{Action: "transfer", Transfer: &g, ID: identity.ID()}, nil)
	}
	must := func(s *workspace.Space, g workspace.TransferRequest) any {
		t.Helper()
		v, e := call(s, g)
		if e != nil {
			t.Fatal(g.Op, e, workspace.Code(e))
		}
		return v
	}
	list := func(s *workspace.Space) ([]workspace.TransferInfo, int) {
		v := must(s, workspace.TransferRequest{Op: "list"}).(workspace.Object)
		return v["items"].([]workspace.TransferInfo), v["parallel"].(int)
	}
	row := func(s *workspace.Space, id string) workspace.TransferInfo {
		t.Helper()
		items, _ := list(s)
		for _, v := range items {
			if v.ID == id {
				return v
			}
		}
		t.Fatal("queue row absent")
		return workspace.TransferInfo{}
	}
	waitState := func(s *workspace.Space, id, want string) workspace.TransferInfo {
		t.Helper()
		for until := time.Now().Add(5 * time.Second); ; time.Sleep(20 * time.Millisecond) {
			v := row(s, id)
			if v.State == want {
				return v
			}
			if time.Now().After(until) {
				t.Fatalf("queue row %s want %s got %s (%s)", id, want, v.State, v.Code)
			}
		}
	}
	fileEntry := func(s *workspace.Space, p string) workspace.Entry {
		t.Helper()
		v, e := s.Run(t.Context(), workspace.Request{Action: "list", Path: path.Dir(p), ID: identity.ID()}, nil)
		if e != nil {
			t.Fatal(e)
		}
		for _, it := range v.(workspace.Object)["items"].([]workspace.Entry) {
			if it.Path == p {
				return it
			}
		}
		t.Fatal("fixture entry missing", p)
		return workspace.Entry{}
	}
	enqueue := func(s *workspace.Space, p, dir string, size int64) workspace.TransferInfo {
		t.Helper()
		version := ""
		if dir == "download" {
			version = fileEntry(s, p).Version
		}
		return must(s, workspace.TransferRequest{Op: "enqueue", Direction: dir, Path: p, Version: version, Size: size}).(workspace.TransferInfo)
	}
	begin := func(s *workspace.Space, x workspace.TransferInfo, stream workspace.Stream) <-chan error {
		done := make(chan error, 1)
		go func() {
			_, e := s.Run(t.Context(), workspace.Request{Action: x.Direction, Path: x.Path, Version: x.Version, Size: x.Size, TransferID: x.ID, ID: identity.ID()}, stream)
			done <- e
		}()
		return done
	}
	waitStart := func(ch <-chan struct{}) {
		t.Helper()
		select {
		case <-ch:
		case <-time.After(5 * time.Second):
			t.Fatal("no real stream start")
		}
	}
	result := func(done <-chan error, wantSuccess bool) {
		t.Helper()
		select {
		case e := <-done:
			if wantSuccess && e != nil || !wantSuccess && e == nil {
				t.Fatal("unexpected transfer completion", e)
			}
		case <-time.After(8 * time.Second):
			t.Fatal("transfer didn't complete")
		}
	}
	items, parallel := list(a)
	if len(items) != 0 || parallel != 2 {
		t.Fatal("initial default queue")
	}
	// Two real concurrent downloads occupy default slots; 3rd+4th queued.
	x := enqueue(a, home+"/send-32m.bin", "download", 33554432)
	y := enqueue(a, home+"/send-8m.bin", "download", 8388608)
	z := enqueue(a, home+"/send-1m.bin", "download", 1048576)
	q := enqueue(a, home+"/send-1m.bin", "download", 1048576)
	sx, sy, sz, sq := qaSink(true), qaSink(true), qaSink(false), qaSink(false)
	dx := begin(a, x, sx)
	waitStart(sx.started)
	dy := begin(a, y, sy)
	waitStart(sy.started)
	waitState(a, x.ID, "running")
	waitState(a, y.ID, "running")
	dz := begin(a, z, sz)
	time.Sleep(100 * time.Millisecond)
	dq := begin(a, q, sq)
	time.Sleep(200 * time.Millisecond)
	if row(a, z.ID).State != "queued" || row(a, q.ID).State != "queued" {
		t.Fatal("default gate admitted >2")
	}
	if row(a, x.ID).Bytes <= 0 || row(a, y.ID).Bytes <= 0 {
		t.Fatal("actual stream progress missing")
	}
	if visible, _ := list(b); len(visible) != 0 {
		t.Fatal("cross-account transfer list leak")
	}
	if _, e = call(b, workspace.TransferRequest{Op: "cancel", ID: x.ID}); e == nil {
		t.Fatal("foreign transfer cancel accepted")
	}
	must(a, workspace.TransferRequest{Op: "cancel", ID: z.ID})
	waitState(a, z.ID, "canceled")
	close(sx.release)
	result(dx, true)
	result(dz, false)
	waitStart(sq.started)
	result(dq, true)
	close(sy.release)
	result(dy, true)
	for _, v := range []struct {
		x    workspace.TransferInfo
		s    *qaTransferSink
		want string
	}{{x, sx, "6651f3a67100bb1c009b2d9d122252352e5b533cd8f4aba5b08ba94ce11822c5"}, {y, sy, "14c50ea9f3ea481d08a0d7225a7608137de294468520124ae5d8a841dab83ae0"}, {q, sq, "96bd29251bf9020bdd2bf208320097923036ba5fb9445f64721cfa5eae9eeb24"}} {
		st := waitState(a, v.x.ID, "succeeded")
		if st.Bytes != v.x.Size || st.SHA256 != v.want || fmt.Sprintf("%x", v.s.h.Sum(nil)) != v.want || v.s.n != v.x.Size {
			t.Fatal("actual stream SHA or byte count mismatch")
		}
	}
	if sz.n != 0 {
		t.Fatal("queued canceled task sent bytes")
	}
	t.Log("actual 4-job queue max2, progress, queued cancellation, FIFO fourth and 32/8/1MiB SHA")
	// Mid-download cancellation returns without committing a success state.
	cancelD := enqueue(a, home+"/send-8m.bin", "download", 8388608)
	sc := qaSink(true)
	dc := begin(a, cancelD, sc)
	waitStart(sc.started)
	must(a, workspace.TransferRequest{Op: "cancel", ID: cancelD.ID})
	result(dc, false)
	close(sc.release)
	waitState(a, cancelD.ID, "canceled")
	// Actual native 32MiB attachment under same queue, independent digest.
	native := enqueue(a, home+"/send-32m.bin", "download", 33554432)
	h := sha256.New()
	e = a.DownloadTask(t.Context(), native.ID, native.Path, native.Version, native.Size, func(_ context.Context, sum string, r io.Reader) error {
		if sum != "6651f3a67100bb1c009b2d9d122252352e5b533cd8f4aba5b08ba94ce11822c5" {
			return fmt.Errorf("wrong digest")
		}
		n, e := io.Copy(h, r)
		if n != native.Size || e != nil {
			return fmt.Errorf("wrong bytes")
		}
		return nil
	})
	if e != nil {
		t.Fatal(e)
	}
	st := waitState(a, native.ID, "succeeded")
	if st.Code != "DELIVERED" || st.SHA256 != fmt.Sprintf("%x", h.Sum(nil)) || st.Bytes != native.Size {
		t.Fatal("native state/hash")
	}
	// Only exact own synthetic temporary files; no baseline overwritten.
	prefix := up + "/qa-" + identity.ID()[:12]
	files := []string{prefix + "-cancel.bin", prefix + "-collision.bin", prefix + "-rename.bin", prefix + "-stale.bin"}
	defer func() {
		for _, p := range files {
			if e := f.Remove(p); e != nil && !os.IsNotExist(e) {
				t.Log("fixture cleanup", path.Base(p), e)
			}
		}
	}()
	write := func(p, data string) {
		t.Helper()
		o, e := f.OpenFile(p, os.O_WRONLY|os.O_CREATE|os.O_TRUNC)
		if e != nil {
			t.Fatal(e)
		}
		_, e = io.WriteString(o, data)
		o.Close()
		if e != nil {
			t.Fatal(e)
		}
	}
	// Cancel mid-upload after first chunk reaches stage; no published final.
	data := make([]byte, 2<<20)
	for i := range data {
		data[i] = byte(i % 251)
	}
	u := enqueue(a, files[0], "upload", int64(len(data)))
	su := qaSource(data, true)
	du := begin(a, u, su)
	waitStart(su.started)
	for until := time.Now().Add(3 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		if row(a, u.ID).Bytes > 0 {
			break
		}
		if time.Now().After(until) {
			t.Fatal("upload progress absent")
		}
	}
	must(a, workspace.TransferRequest{Op: "cancel", ID: u.ID})
	result(du, false)
	close(su.release)
	v := row(a, u.ID)
	if v.State != "unknown" && v.State != "canceled" {
		t.Fatal("canceled upload false success", v.State)
	}
	if _, e = f.Lstat(files[0]); !os.IsNotExist(e) {
		t.Fatal("canceled upload published final")
	}
	// Existing reconciler may sweep own staged files after a canceled SFTP context.
	_, e = a.Run(t.Context(), workspace.Request{Action: "history", ID: identity.ID()}, nil)
	if e != nil {
		t.Fatal(e)
	}
	rows, e := f.ReadDir(up)
	if e != nil {
		t.Fatal(e)
	}
	for _, r := range rows {
		if strings.HasPrefix(r.Name(), ".dg-stage-") {
			t.Fatal("partial staging remained after authorized sweep")
		}
	}
	t.Log("actual mid-upload cancel no final/partial after sweep", v.State)
	// Collision requires explicit user choice; retry new name, original unchanged.
	write(files[1], "ORIGINAL")
	u = enqueue(a, files[1], "upload", int64(len(data)))
	result(begin(a, u, qaSource(data, false)), false)
	waitState(a, u.ID, "failed")
	if _, e = call(a, workspace.TransferRequest{Op: "retry", ID: u.ID, Direction: "upload", Path: files[2], Size: int64(len(data)), Expected: "failed"}); e == nil {
		t.Fatal("unconfirmed retry accepted")
	}
	must(a, workspace.TransferRequest{Op: "retry", ID: u.ID, Direction: "upload", Path: files[2], Size: int64(len(data)), Expected: "failed", Confirm: true})
	u = row(a, u.ID)
	result(begin(a, u, qaSource(data, false)), true)
	st = waitState(a, u.ID, "succeeded")
	if st.SHA256 != fmt.Sprintf("%x", sha256.Sum256(data)) {
		t.Fatal("upload retry SHA")
	}
	r, e := f.Open(files[1])
	if e != nil {
		t.Fatal(e)
	}
	old, e := io.ReadAll(r)
	r.Close()
	if e != nil || string(old) != "ORIGINAL" {
		t.Fatal("collision overwrote original")
	}
	t.Log("collision retry new destination, original preserved")
	// Authoritative current source version needed after a real external change.
	write(files[3], "old")
	z = enqueue(a, files[3], "download", 3)
	write(files[3], "new source bytes")
	result(begin(a, z, qaSink(false)), false)
	waitState(a, z.ID, "failed")
	if _, e = call(a, workspace.TransferRequest{Op: "retry", ID: z.ID, Direction: "download", Path: z.Path, Version: z.Version, Size: z.Size, Expected: "failed", Confirm: true}); e == nil {
		t.Fatal("stale source retry accepted")
	}
	current := fileEntry(a, files[3])
	must(a, workspace.TransferRequest{Op: "retry", ID: z.ID, Direction: "download", Path: z.Path, Version: current.Version, Size: int64(len("new source bytes")), Expected: "failed", Confirm: true})
	z = row(a, z.ID)
	ss := qaSink(false)
	result(begin(a, z, ss), true)
	if waitState(a, z.ID, "succeeded").SHA256 != fmt.Sprintf("%x", sha256.Sum256([]byte("new source bytes"))) {
		t.Fatal("fresh source retry mismatch")
	}
	if _, e = call(a, workspace.TransferRequest{Op: "resume", ID: z.ID, Confirm: true}); e == nil {
		t.Error("unverified resume accepted")
	}
	t.Log("stale source version rejected, explicit fresh retry and unsupported resume safe")
	// Remove only test-created remote names before disconnect; preserve baseline.
	for _, p := range files {
		if e = f.Remove(p); e != nil && !os.IsNotExist(e) {
			t.Fatal(e)
		}
	}
	paused := enqueue(a, home+"/send-1m.bin", "download", 1048576)
	must(a, workspace.TransferRequest{Op: "configure", Parallel: 3})
	if e = m.Answer("fixture", av.ID, "disconnect", Answer{}); e != nil {
		t.Fatal(e)
	}
	a2, _ := start(pa, passA, false)
	state := waitState(a2, paused.ID, "paused")
	_, parallel = list(a2)
	if state.Bytes != 0 || parallel != 3 {
		t.Fatal("queue recovery state/parallel")
	}
	t.Log("same profile reconnect persisted queued→paused, no auto replay, configuration restored")
}
