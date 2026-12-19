package main

import (
	"strings"
	"time"
)

func (b *bridge) clearDraft() {
	b.dropCandidate()
	b.stopInline()
	b.blocked, b.inlineRequest, b.hint = false, false, ""
	b.preview, b.draftID, b.requestID = "", "", ""
	b.origin, b.destination = target{}, target{}
}

type snapshot struct {
	id, text string
	origin   target
	waiting  bool
	live     bool
}

func (b *bridge) snapshot() snapshot {
	b.Lock()
	defer b.Unlock()
	if b.candidate != nil && time.Now().After(b.requestUntil) {
		b.dropCandidate()
		b.requestID = ""
	}
	if b.paused || b.active == nil || b.draftID == "" || b.blocked {
		return snapshot{}
	}
	return snapshot{b.draftID, b.preview, b.origin, b.requestID != "" && time.Now().Before(b.requestUntil), b.edit != nil}
}

// Only the desktop UI can mint an insertion request. The phone must still
// have the displayed revision, and the same window must remain in front.
func (b *bridge) request(s snapshot, t target) {
	b.Lock()
	defer b.Unlock()
	if b.active == nil || b.paused || t.ID == "" || s.id == "" || s.id != b.draftID || s.text != b.preview || b.requestID != "" && time.Now().Before(b.requestUntil) {
		return
	}
	b.dropCandidate()
	if b.inlineRequest && b.edit == nil {
		f, known := openField(t)
		if known {
			if f == nil {
				b.hint = "输入框不可安全编辑，请检查权限或密码保护"
				return
			}
			b.candidate = beginEdit(f, t)
			if b.candidate == nil {
				f.close()
				b.hint = "无法核对正文或已有选区，请检查输入框"
				return
			}
		}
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
	if s.live {
		b.Lock()
		if b.edit != nil && b.edit.window != t {
			b.interrupt()
		}
		b.Unlock()
	}
	if p.shown == s && p.target == t && (p.confirm.ID == "" || time.Now().Before(p.until)) {
		return false
	}
	p.shown, p.target, p.confirm = s, t, target{}
	b.shortcutStatus(s, "")
	return true
}
func (p *previewUI) insert(b *bridge) {
	if p.shown.id == "" || p.shown.waiting || p.target.ID == "" || foreground() != p.target {
		return
	}
	if (p.target != p.shown.origin || strings.ContainsAny(p.shown.text, "\n\t")) && (p.confirm != p.target || time.Now().After(p.until)) {
		p.confirm = p.target
		p.until = time.Now().Add(6 * time.Second)
		warning := "目标窗口已切换"
		if strings.ContainsAny(p.shown.text, "\n\t") {
			warning = "换行或制表符可能执行命令"
		}
		b.shortcutStatus(p.shown, warning+" · "+p.target.Name+" · 请再按一次快捷键")
		return
	}
	b.request(p.shown, p.target)
	p.confirm = target{}
}
