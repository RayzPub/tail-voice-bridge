package main

import (
	"github.com/gorilla/websocket"
	"testing"
	"time"
)

func TestDesktopApproval(t *testing.T) {
	a := target{"1", "A"}
	b := &bridge{session: token(), active: new(websocket.Conn)}
	count := 0
	send := func(dst target, m message) error {
		if dst != a || m.Type != "commit" || m.Text != "内容" || m.PressEnter {
			t.Fatal("unexpected injection")
		}
		count++
		return nil
	}
	call := func(m message, dst target) string {
		m.Sequence = b.last + 1
		m.SessionID = b.session
		return b.handle(m, dst, send)
	}
	update := message{Type: "update", Text: "内容", DraftID: "first"}
	if call(update, a) != "" {
		t.Fatal("update")
	}
	approve := message{Type: "approve", DraftID: "first"}
	if call(approve, a) == "" {
		t.Fatal("unsolicited approval")
	}
	b.request(b.snapshot(), a)
	approve.RequestID = b.requestID
	if call(approve, target{"2", "B"}) == "" {
		t.Fatal("focus change")
	}
	b.request(b.snapshot(), a)
	approve.RequestID = b.requestID
	b.requestUntil = time.Now().Add(-time.Second)
	if call(approve, a) == "" {
		t.Fatal("expired approval")
	}
	old := b.snapshot()
	b.request(old, a)
	approve.RequestID = b.requestID
	update.DraftID = "second"
	call(update, a)
	b.request(old, a)
	if b.requestID != "" || call(approve, a) == "" || count != 0 {
		t.Fatal("stale preview")
	}
	b.request(b.snapshot(), a)
	approve.RequestID = b.requestID
	approve.DraftID = "second"
	if call(approve, a) != "" || call(approve, a) == "" || count != 1 || b.preview != "" {
		t.Fatal("expected exactly one insertion")
	}
	call(update, a)
	b.request(b.snapshot(), a)
	approve.RequestID = b.requestID
	call(message{Type: "cancel"}, a)
	if call(approve, a) == "" || count != 1 {
		t.Fatal("cancelled draft")
	}
}
