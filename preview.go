package main

import (
	"strings"
	"time"
)

func (b *bridge) clearDraft() {
	b.preview, b.draftID, b.requestID = "", "", ""
	b.origin, b.destination = target{}, target{}
}

type snapshot struct {
	id, text string
	origin   target
	waiting  bool
}

func (b *bridge) snapshot() snapshot {
	b.Lock()
	defer b.Unlock()
	if b.paused || b.active == nil || b.draftID == "" {
		return snapshot{}
	}
	return snapshot{b.draftID, b.preview, b.origin, b.requestID != "" && time.Now().Before(b.requestUntil)}
}

// Only the desktop UI can mint an insertion request. The phone must still
// have the displayed revision, and the same window must remain in front.
func (b *bridge) request(s snapshot, t target) {
	b.Lock()
	defer b.Unlock()
	if b.active == nil || b.paused || t.ID == "" || s.id == "" || s.id != b.draftID || s.text != b.preview || b.requestID != "" && time.Now().Before(b.requestUntil) {
		return
	}
	b.requestID = token()
	b.destination = t
	b.requestUntil = time.Now().Add(2 * time.Second)
}

type previewUI struct {
	shown           snapshot
	confirm, target target
	until           time.Time
}

func (p *previewUI) update(b *bridge) bool {
	s := b.snapshot()
	var t target
	if s.id != "" {
		t = foreground()
	}
	if p.shown == s && p.target == t && (p.confirm.ID == "" || time.Now().Before(p.until)) {
		return false
	}
	p.shown, p.target, p.confirm = s, t, target{}
	return true
}
func (p *previewUI) insert(b *bridge) {
	if p.shown.id == "" || p.shown.waiting || p.target.ID == "" || foreground() != p.target {
		return
	}
	if (p.target != p.shown.origin || strings.ContainsAny(p.shown.text, "\n\t")) && (p.confirm != p.target || time.Now().After(p.until)) {
		p.confirm = p.target
		p.until = time.Now().Add(6 * time.Second)
		return
	}
	b.request(p.shown, p.target)
	p.confirm = target{}
}
func (p *previewUI) labels(shortcut string) (string, string) {
	if p.target.ID == "" {
		return "请点进目标输入框", "插入"
	}
	if p.shown.waiting {
		return "正在核对手机草稿…", "等待中"
	}
	if p.confirm.ID != "" {
		warning := "目标窗口已切换"
		if strings.ContainsAny(p.shown.text, "\n\t") {
			warning = "换行或制表符可能执行命令"
		}
		return warning + " · " + p.target.Name + " · 请再次确认", "确认插入"
	}
	if shortcut != "" {
		shortcut = "   ·   " + shortcut
	}
	return "手机草稿   →   " + p.target.Name + shortcut, "插入"
}
