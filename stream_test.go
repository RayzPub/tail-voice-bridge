package main

import (
	"errors"
	"reflect"
	"testing"
)

func TestStreamingInput(t *testing.T) {
	dst := target{"1", "terminal"}
	for _, stop := range []string{"rewrite", "delete", "newline", "tab", "window", "control", "error", "cancel", "pause"} {
		t.Run(stop, func(t *testing.T) {
			focused, closed, fail := true, false, false
			b := &bridge{session: token(), auto: &automatic{window: dst, stream: true, focused: func() bool { return focused }, release: func() { closed = true }}}
			var sent []string
			send := func(to target, m message) error {
				if to != dst || m.Type != "stream" || m.PressEnter || m.Key != "" {
					t.Fatal("unexpected event", m)
				}
				if fail {
					return errors.New("input failed")
				}
				sent = append(sent, m.Text)
				return nil
			}
			current := dst
			update := func(text string) string {
				return b.handle(message{Type: "update", Inline: true, DraftID: token(), Text: text, Sequence: b.last + 1, SessionID: b.session}, current, send)
			}
			for _, s := range []string{"", "帮我", "帮我", "帮我看", "帮我看一下🌐"} {
				if err := update(s); err != "" {
					t.Fatal(err)
				}
			}
			want := []string{"帮我", "看", "一下🌐"}
			if !reflect.DeepEqual(sent, want) || !b.auto.due.IsZero() || b.requestID != "" {
				t.Fatal(sent)
			}
			next := "帮我看一下🌐。"
			switch stop {
			case "rewrite":
				next = "请帮我看一下🌐"
			case "delete":
				next = ""
			case "newline":
				next += "\n"
			case "tab":
				next += "\t"
			case "window":
				current.ID = "other"
			case "control":
				focused = false
			case "error":
				fail = true
			case "cancel":
				b.clearDraft()
			case "pause":
				b.paused = true
			}
			update(next)
			update("帮我看一下🌐继续")
			if !closed || b.auto != nil || !reflect.DeepEqual(sent, want) {
				t.Fatal("stream continued after interruption", sent)
			}
		})
	}
}

func TestStreamMultilineNeedsReview(t *testing.T) {
	dst := target{"1", "terminal"}
	b := &bridge{session: token(), auto: &automatic{window: dst, stream: true, focused: func() bool { return true }}}
	m := message{Type: "update", SessionID: b.session, Sequence: 1, Text: "a\nb", DraftID: "1"}
	b.handle(m, dst, func(target, message) error { t.Fatal("automatic multiline"); return nil })
	if b.auto != nil || b.preview != m.Text || b.requestID != "" {
		t.Fatal("missing review")
	}
}
