package main

import (
	"github.com/gorilla/websocket"
	"testing"
	"time"
	"unicode/utf16"
)

func TestInlineLifecycle(t *testing.T) {
	dst := target{"1", "test"}
	b := &bridge{session: token(), active: new(websocket.Conn)}
	call := func(m message) {
		m.Sequence = b.last + 1
		m.SessionID = b.session
		m.Inline = true
		if result := b.handle(m, dst, func(target, message) error { t.Fatal("unexpected paste"); return nil }); result != "" {
			t.Fatal(result)
		}
	}
	f := &testField{fieldState: fieldState{"已有内容", 2, 2}}
	call(message{Type: "update", DraftID: "empty"})
	b.candidate = beginEdit(f, dst)
	b.destination = dst
	b.requestID = "start"
	b.requestUntil = time.Now().Add(time.Second)
	call(message{Type: "approve", DraftID: "empty", RequestID: "start"})
	call(message{Type: "update", DraftID: "a", Text: "中文"})
	call(message{Type: "update", DraftID: "b", Text: "中文润色"})
	b.request(b.snapshot(), dst)
	call(message{Type: "approve", DraftID: "b", RequestID: b.requestID})
	if !f.closed || f.text != "已有中文润色内容" || f.writes != 2 || b.edit != nil {
		t.Fatal("finalization must not duplicate text")
	}
}

type testField struct {
	fieldState
	fail, closed bool
	writes       int
}

func (f *testField) read() (fieldState, bool)        { return f.fieldState, !f.fail }
func (f *testField) selectRange(start, end int) bool { f.start, f.end = start, end; return true }
func (f *testField) close()                          { f.closed = true }
func (f *testField) replace(s string) bool {
	v := utf16.Encode([]rune(f.text))
	f.text = string(utf16.Decode(v[:f.start])) + s + string(utf16.Decode(v[f.end:]))
	f.start += units(s)
	f.end = f.start
	f.writes++
	return true
}
func TestInlineProtection(t *testing.T) {
	dst := target{"1", "test"}
	for _, issue := range []string{"cursor", "selection", "prefix", "body", "suffix", "unreadable", "window", "newline", "tab"} {
		f := &testField{fieldState: fieldState{"前后", 1, 1}}
		b := &bridge{edit: beginEdit(f, dst)}
		for _, s := range []string{"好", "你好", "你🌐好", "你🦊好", "语音输入", "语音", ""} {
			if b.syncInline(dst, s) != "" || f.text != "前"+s+"后" {
				t.Fatal(s, f.text)
			}
		}
		b.syncInline(dst, "草稿")
		next, to := "修改", dst
		switch issue {
		case "cursor":
			f.start, f.end = 0, 0
		case "selection":
			f.start = 0
		case "prefix":
			f.text = "先草稿后"
		case "body":
			f.text = "前正文后"
		case "suffix":
			f.text = "前草稿新"
		case "unreadable":
			f.fail = true
		case "window":
			to.ID = "2"
		case "newline":
			next += "\n"
		case "tab":
			next += "\t"
		}
		prior := *f
		if b.syncInline(to, next) == "" || !b.blocked || !f.closed || f.writes != prior.writes || f.fieldState != prior.fieldState {
			t.Fatal(issue)
		}
	}
}
