package main

import (
	"strings"
	"time"
)

// A fresh, explicit tap on the phone starts one editing session. Reconnects,
// visibility changes and drafts recovered from a previous session never arm it.
type automatic struct {
	window  target
	focused func() bool
	release func()
	due     time.Time
}

func (b *bridge) disarm() {
	if b.auto != nil && b.auto.release != nil {
		b.auto.release()
	}
	b.auto = nil
}

func (b *bridge) beginAutomatic(t target, m message) string {
	if b.paused || b.blocked || b.edit != nil || b.auto != nil || b.draftID != "" ||
		t.ID == "" || t.ID != m.Target || m.Text != "" || m.DraftID == "" || !m.Inline {
		return "请先点进电脑输入框，再重新打开手机键盘"
	}
	f, known := openField(t)
	if known {
		if f == nil {
			return "无法安全同步，请检查输入框和权限"
		}
		b.edit = beginEdit(f, t)
		if b.edit == nil {
			f.close()
			return "请取消选区并检查输入框后重试"
		}
		b.hint = "实时同步 · 收起即结束"
	} else {
		b.auto = watchFocus(t)
		if b.auto == nil {
			return "无法确认输入焦点，请手动插入"
		}
	}
	return ""
}

const autoHint = "文字稳定 2 秒后自动插入 · 不发送回车"

func (b *bridge) scheduleAutomatic(t target, now time.Time) {
	a := b.auto
	if a == nil {
		return
	}
	a.due = time.Time{}
	if t != a.window || !a.focused() {
		b.disarm()
		b.hint = "焦点已变化，自动插入已停止"
		return
	}
	b.hint = autoHint
	if strings.ContainsAny(b.preview, "\n\t\u0085\u2028\u2029") {
		b.hint = "含换行或制表符，请在电脑按两次 " + shortcut + " 确认"
	} else if strings.TrimSpace(b.preview) != "" {
		a.due = now.Add(2 * time.Second)
	}
}

// Ask the still-visible phone to verify this exact revision once. Do not
// replay an expired request after sleep, transport stalls or a lost ACK.
func (b *bridge) pollAutomatic(t target, m message, now time.Time) {
	a := b.auto
	if a == nil {
		return
	}
	if t != a.window || b.paused || b.blocked || !a.focused() {
		b.disarm()
		b.requestID = ""
		b.hint = "焦点已变化，自动插入已停止"
		return
	}
	if a.due.IsZero() || now.Before(a.due) {
		return
	}
	if now.Sub(a.due) > 2*time.Second {
		b.disarm()
		b.hint = "连接延迟，自动插入已停止"
		return
	}
	if m.DraftID != b.draftID || m.DraftID == "" || b.requestID != "" {
		return
	}
	a.due = time.Time{}
	b.requestID = token()
	b.destination = t
	b.requestUntil = now.Add(2 * time.Second)
}
