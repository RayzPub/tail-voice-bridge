package main

import (
	"crypto/tls"
	"github.com/gorilla/websocket"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestPairAndRevoke(t *testing.T) {
	b := new(bridge)
	b.reset()
	m := message{Type: "pair", Code: b.code, SessionID: token()}
	b.deadline = time.Now().Add(-time.Second)
	if b.pair(m) {
		t.Fatal("expired")
	}
	b.reset()
	if b.pair(m) {
		t.Fatal("old credential")
	}
	m.Code = b.code
	if !b.pair(m) || !b.pair(m) {
		t.Fatal("pair or resume")
	}
	m.SessionID = token()
	if b.pair(m) {
		t.Fatal("credential reuse")
	}
}

func TestPairPIN(t *testing.T) {
	b := &bridge{serve: true}
	b.reset()
	m := message{Type: "pair", Code: "xxxxxxxx", SessionID: token()}
	for i := 0; i < 5; i++ {
		if b.pair(m) {
			t.Fatal("bad PIN")
		}
	}
	m.Code = b.pin
	if b.pair(m) {
		t.Fatal("exhausted PIN")
	}
	b.reset()
	m.Code = b.pin
	if len(m.Code) != 8 || !b.pair(m) {
		t.Fatal("valid PIN")
	}
	m.SessionID = token()
	if b.pair(m) {
		t.Fatal("PIN reused")
	}
}

func TestNetworks(t *testing.T) {
	for host, want := range map[string]bool{
		"127.0.0.1": true, "192.168.0.1": true, "100.64.0.1": true,
		"100.128.0.1": false, "203.0.113.7": false, "invalid": false,
	} {
		if localNetwork(net.ParseIP(host)) != want {
			t.Error(host)
		}
	}
}

func TestFollowAndLock(t *testing.T) {
	a, other := target{"1", "test.exe"}, target{"2", "test.exe"}
	b := bridge{session: token()}
	calls := 0
	send := func(t target, m message) error { calls++; return nil }
	check := func(kind string, window target, id string, want bool) {
		t.Helper()
		m := message{Type: kind, SessionID: b.session, Sequence: b.last + 1, Text: "测试", Key: "Tab", Target: id}
		err := b.handle(m, window, send)
		if (err == "") != want {
			t.Fatalf("%s target=%q: %q", kind, id, err)
		}
	}
	check("commit", a, a.ID, true)
	check("key", a, a.ID, true)
	check("commit", target{}, "", false)
	check("commit", other, a.ID, false)
	check("key", other, a.ID, false)
	check("bind", a, a.ID, true)
	check("commit", other, other.ID, false)
	check("key", other, other.ID, false)
	check("release", other, "", true)
	check("commit", other, other.ID, true)
	if calls != 3 {
		t.Fatalf("unexpected input count: %d", calls)
	}
}

func TestPhoneConfirmation(t *testing.T) {
	app := target{"1", "test.exe"}
	b := bridge{session: token()}
	calls := 0
	send := func(_ target, m message) error { calls++; return nil }
	check := func(m message, want bool) {
		t.Helper()
		m.SessionID, m.Sequence, m.Target = b.session, b.last+1, app.ID
		before := calls
		err := b.handlePhone(m, app, send)
		if (err == "") != want || (calls != before) != want {
			t.Fatalf("%s: %q, calls=%d", m.Type, err, calls-before)
		}
		if want && (b.handlePhone(m, app, send) == "" || calls != before+1) {
			t.Fatal("duplicate phone action")
		}
	}
	check(message{Type: "update", Auto: true, Inline: true}, false)
	check(message{Type: "commit", Text: "测试"}, false)
	check(message{Type: "commit", Text: "测试", Confirm: true, PressEnter: true}, false)
	check(message{Type: "commit", Text: "测试", Confirm: true}, true)
	check(message{Type: "key", Key: "Enter"}, false)
	check(message{Type: "key", Key: "Tab", Confirm: true}, false)
	check(message{Type: "key", Key: "Enter", Confirm: true}, true)
	b.paused = true
	check(message{Type: "key", Key: "Enter", Confirm: true}, false)
}

func TestCommit(t *testing.T) {
	app := target{"1", "test.exe"}
	b := bridge{bound: app, session: token()}
	calls := 0
	text := strings.Repeat("语", 5000) + "\nhello 🌐"
	send := func(_ target, m message) error {
		calls++
		if m.Text != text || m.PressEnter {
			t.Fatal("text or enter")
		}
		return nil
	}
	m := message{Type: "commit", Text: text, Target: app.ID, Sequence: 1, SessionID: b.session}
	if b.handle(m, app, send) == "" {
		t.Fatal("unconfirmed multiline")
	}
	m.Confirm = true
	m.Sequence++
	if b.handle(m, target{"2", "test.exe"}, send) == "" {
		t.Fatal("wrong window")
	}
	m.Sequence++
	if err := b.handle(m, app, send); err != "" {
		t.Fatal(err)
	}
	if b.handle(m, app, send) == "" {
		t.Fatal("duplicate")
	}
	m.Sequence--
	if b.handle(m, app, send) == "" {
		t.Fatal("out of order")
	}
	m.Sequence = 4
	m.Type = "key"
	m.Key = "Ctrl+R"
	if b.handle(m, app, send) == "" {
		t.Fatal("key")
	}
	m.Sequence++
	m.Type = "commit"
	m.Text = "exit\r"
	if b.handle(m, app, send) == "" || calls != 1 {
		t.Fatal("unexpected injection")
	}
}

func TestSocket(t *testing.T) {
	b := new(bridge)
	b.reset()
	mux := site("phone")
	mux.HandleFunc("GET /ws", b.socket)
	s := httptest.NewTLSServer(mux)
	defer s.Close()
	for _, path := range []string{"/", "/app.js", "/style.css", "/logo.svg", "/manifest.webmanifest"} {
		resp, err := s.Client().Get(s.URL + path)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != 200 {
			t.Fatal(path, resp.Status)
		}
	}
	dial := websocket.Dialer{TLSClientConfig: &tls.Config{RootCAs: s.Client().Transport.(*http.Transport).TLSClientConfig.RootCAs}}
	url := "wss" + strings.TrimPrefix(s.URL, "https") + "/ws"
	if conn, _, err := dial.Dial(url, http.Header{"Origin": {"https://bad.invalid"}}); err == nil {
		conn.Close()
		t.Fatal("bad origin")
	}
	connect := func() *websocket.Conn {
		conn, _, err := dial.Dial(url, http.Header{"Origin": {s.URL}})
		if err != nil {
			t.Fatal(err)
		}
		conn.SetReadDeadline(time.Now().Add(3 * time.Second))
		return conn
	}
	session := token()
	pair := message{Type: "pair", Code: b.code, SessionID: session}
	c := connect()
	c.WriteJSON(message{Type: "pair", Code: "wrong", SessionID: session})
	if _, _, err := c.ReadMessage(); !websocket.IsCloseError(err, 4003) {
		t.Fatal(err)
	}
	c.Close()
	exchange := func(m message) string {
		if err := c.WriteJSON(m); err != nil {
			t.Fatal(err)
		}
		var a struct{ Type, Error string }
		if err := c.ReadJSON(&a); err != nil || a.Type != "ack" {
			t.Fatal(err)
		}
		return a.Error
	}
	c = connect()
	update := message{Type: "update", SessionID: session, Sequence: 19, Text: strings.Repeat("中文", 2500) + "\nGo"}
	if exchange(pair) != "" || exchange(update) == "" {
		t.Fatal("legacy draft must be rejected")
	}
	if exchange(message{Type: "key", Key: "Enter", Confirm: true, SessionID: session, Sequence: 20}) == "" {
		t.Fatal("Enter requires a target")
	}
	b.Lock()
	got := b.preview
	b.Unlock()
	if got != "" {
		t.Fatal("unexpected desktop draft")
	}
	c.Close()
	c = connect()
	defer c.Close()
	pair.Code = ""
	if exchange(pair) != "" || exchange(message{Type: "commit", SessionID: session, Sequence: 20, Confirm: true, Text: "test"}) != "已忽略重复或过期消息" {
		t.Fatal("resume deduplication")
	}
	b.Lock()
	b.reset()
	b.Unlock()
	if _, _, err := c.ReadMessage(); err == nil {
		t.Fatal("not revoked")
	}
}
