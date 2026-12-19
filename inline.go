package main

import (
	"slices"
	"strings"
	"unicode/utf16"
)

// Native selection offsets on both platforms are UTF-16 code units.
type fieldState struct {
	text       string
	start, end int
}

type nativeField interface {
	read() (fieldState, bool)
	selectRange(int, int) bool
	replace(string) bool
	close()
}

type inlineEdit struct {
	field                nativeField
	window               target
	before, after, owned string
}

func units(s string) int { return len(utf16.Encode([]rune(s))) }

func beginEdit(f nativeField, t target) *inlineEdit {
	s, ok := f.read()
	if !ok || s.start != s.end || s.start < 0 || strings.ContainsRune(s.text, 0) {
		return nil
	}
	v := utf16.Encode([]rune(s.text))
	if s.start > len(v) || s.start < len(v) && v[s.start]&0xfc00 == 0xdc00 {
		return nil
	}
	return &inlineEdit{field: f, window: t, before: string(utf16.Decode(v[:s.start])), after: string(utf16.Decode(v[s.start:]))}
}

func (e *inlineEdit) matches(s fieldState) bool {
	got, ok := e.field.read()
	return ok && got == s
}

// Never infer a deletion count from keystrokes. The entire field, caret and
// selected range must still match, including text outside the managed span.
func (e *inlineEdit) sync(t target, next string) bool {
	if t != e.window || strings.ContainsAny(next, "\r\n\t\x00") {
		return false
	}
	base := units(e.before)
	caret := base + units(e.owned)
	state := fieldState{e.before + e.owned + e.after, caret, caret}
	if !e.matches(state) {
		return false
	}
	if next == e.owned {
		return true
	}
	a, b := []rune(e.owned), []rune(next)
	left := 0
	for left < len(a) && left < len(b) && a[left] == b[left] {
		left++
	}
	i, j := len(a), len(b)
	for i > left && j > left && a[i-1] == b[j-1] {
		i--
		j--
	}
	start, end := base+units(string(a[:left])), base+units(string(a[:i]))
	if start != caret || end != caret {
		if !e.field.selectRange(start, end) {
			return false
		}
	}
	state.start, state.end = start, end
	if !e.matches(state) || !e.field.replace(string(b[left:j])) {
		return false
	}
	after := base + units(string(b[:j]))
	state = fieldState{e.before + next + e.after, after, after}
	if !e.matches(state) {
		return false
	}
	final := base + units(next)
	if after != final {
		state.start, state.end = final, final
		if !e.field.selectRange(final, final) || !e.matches(state) {
			return false
		}
	}
	e.owned = next
	return true
}

func (b *bridge) stopInline() {
	if b.edit != nil {
		b.edit.field.close()
		b.edit = nil
	}
}
func (b *bridge) dropCandidate() {
	if b.candidate != nil {
		b.candidate.field.close()
		b.candidate = nil
	}
}

const conflict = "同步已停止，请核对电脑内容并清空手机草稿后重试"

func (b *bridge) interrupt() string {
	b.disarm()
	b.stopInline()
	b.blocked = true
	b.hint = conflict
	b.requestID = ""
	return conflict
}

func (b *bridge) syncInline(t target, text string) string {
	if b.edit == nil || !b.edit.sync(t, text) {
		return b.interrupt()
	}
	b.hint = "实时同步 · 收起即结束"
	return ""
}

func (b *bridge) shortcutStatus(s snapshot, hint string) {
	b.Lock()
	defer b.Unlock()
	if s.id == b.draftID && !b.blocked && b.edit == nil && (b.auto == nil || hint != "") {
		b.hint = hint
	}
}

func sameUnits(a []uint16, s string) bool {
	return slices.Equal(a, utf16.Encode([]rune(s)))
}
