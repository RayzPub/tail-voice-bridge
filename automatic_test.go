package main

import (
	"testing"
	"time"
)

func TestTimedDelivery(t *testing.T) {
	dst := target{"window", "terminal"}
	focused := true
	b := &bridge{session: token(), auto: &automatic{window: dst, focused: func() bool { return focused }}}
	sends := 0
	call := func(m message) string {
		m.Sequence = b.last + 1
		m.SessionID = b.session
		return b.handle(m, dst, func(_ target, p message) error {
			if p.Text != "已润色" || p.PressEnter || p.Type != "commit" {
				t.Fatal(p)
			}
			sends++
			return nil
		})
	}
	update := func(text, id string) {
		if err := call(message{Type: "update", DraftID: id, Text: text, Inline: true}); err != "" {
			t.Fatal(err)
		}
	}
	update("第一版", "1")
	first := b.auto.due
	if time.Until(first) < 1900*time.Millisecond {
		t.Fatal("short delay")
	}
	b.pollAutomatic(dst, message{DraftID: "1"}, first.Add(-time.Millisecond))
	if b.requestID != "" {
		t.Fatal("premature insert")
	}
	update("已润色", "2")
	b.pollAutomatic(dst, message{DraftID: "1"}, b.auto.due)
	if b.requestID != "" {
		t.Fatal("old phone revision")
	}
	b.pollAutomatic(dst, message{DraftID: "2"}, b.auto.due)
	m := message{Type: "approve", RequestID: b.requestID, DraftID: "2"}
	if m.RequestID == "" || call(m) != "" || call(m) == "" || sends != 1 || b.auto == nil {
		t.Fatal("must insert once")
	}
	for _, s := range []string{"\n命令", "制\t表", "  ", ""} {
		update(s, "3")
		if !b.auto.due.IsZero() {
			t.Fatal("unsafe text scheduled")
		}
	}
	update("已润色", "4")
	b.pollAutomatic(dst, message{DraftID: "4"}, b.auto.due)
	focused = false
	if call(message{Type: "approve", RequestID: b.requestID, DraftID: "4"}) == "" || sends != 1 || b.auto != nil {
		t.Fatal("focus loss")
	}
}

func TestAutoCancellation(t *testing.T) {
	dst := target{"w", "app"}
	for _, mode := range []string{"cancel", "window", "stall", "paused"} {
		b := &bridge{session: token(), auto: &automatic{window: dst, focused: func() bool { return true }}, preview: "草稿", draftID: "id"}
		b.scheduleAutomatic(dst, time.Now())
		now := b.auto.due
		current := dst
		switch mode {
		case "cancel":
			b.clearDraft()
		case "window":
			current.ID = "other"
		case "stall":
			now = now.Add(3 * time.Second)
		case "paused":
			b.paused = true
		}
		b.pollAutomatic(current, message{DraftID: "id"}, now)
		if b.requestID != "" || b.auto != nil {
			t.Fatal(mode)
		}
	}
}
