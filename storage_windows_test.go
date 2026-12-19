package main

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

func TestDurablePairing(t *testing.T) {
	path := filepath.Join(t.TempDir(), "private.dat")
	restart := func() *bridge {
		b := &bridge{store: path, serve: true}
		b.reset()
		if err := b.restore(); err != nil {
			t.Fatal(err)
		}
		return b
	}
	b := restart()
	id := token()
	if !b.pair(message{Type: "pair", Code: b.pin, SessionID: id}) {
		t.Fatal(b.storageErr)
	}
	data, err := os.ReadFile(path)
	if err != nil || bytes.Contains(data, []byte(id)) {
		t.Fatal("expected DPAPI record", err)
	}
	app := target{"1", "test"}
	calls := 0
	send := func(target, message) error { calls++; return nil }
	m := message{SessionID: id, Type: "commit", Sequence: 3, Target: app.ID, Text: "你好"}
	if msg := b.handle(m, app, send); msg != "" {
		t.Fatal(msg)
	}
	b = restart()
	resume := message{Type: "pair", SessionID: id}
	if !b.pair(resume) || b.pair(message{Type: "pair", SessionID: token()}) || b.handle(m, app, send) == "" {
		t.Fatal("resume/replay")
	}
	if err := b.save(id, b.last, true); err != nil {
		t.Fatal(err)
	}
	b = restart()
	m.Sequence++
	if !b.paused || b.handle(m, app, send) == "" || calls != 1 {
		t.Fatal("pause not enforced")
	}
	if err := b.revoke(); err != nil {
		t.Fatal(err)
	}
	if restart().pair(resume) {
		t.Fatal("revocation lost")
	}
}

func TestStorageFailure(t *testing.T) {
	b := &bridge{store: t.TempDir()}
	b.reset()
	if b.pair(message{Type: "pair", SessionID: token(), Code: b.code}) || b.storageErr == nil || b.session != "" {
		t.Fatal("authorization must fail closed")
	}
}

func TestServeRoute(t *testing.T) {
	cfg := `{"Web":{"pc.example.ts.net:9445":{"Handlers":{"/":{"Proxy":"http://127.0.0.1:18765"}}}},"AllowFunnel":{"pc.example.ts.net:9445":false}}`
	if d, e := serveDomain([]byte(cfg)); d != "pc.example.ts.net" || e != nil {
		t.Fatal(d, e)
	}
	if _, e := serveDomain(bytes.ReplaceAll([]byte(cfg), []byte("false"), []byte("true"))); e == nil {
		t.Fatal("public route")
	}
}
