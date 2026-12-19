package main

import (
	"github.com/lxn/win"
	"golang.org/x/sys/windows"
	"strings"
	"time"
	"unsafe"
)

type winPreview struct {
	previewUI
	hwnd, header, body, button win.HWND
	hot                        bool
	release                    time.Time
}

func (d *desktop) initPreview() {
	p := &d.float
	wc := win.WNDCLASSEX{HInstance: win.GetModuleHandle(nil), LpszClassName: wide("TailVoiceBridge.Preview"), LpfnWndProc: windows.NewCallback(d.previewProc), HCursor: win.LoadCursor(0, win.MAKEINTRESOURCE(32512)), HbrBackground: win.GetSysColorBrush(win.COLOR_BTNFACE)}
	wc.CbSize = uint32(unsafe.Sizeof(wc))
	if win.RegisterClassEx(&wc) == 0 {
		fatal(windows.GetLastError())
	}
	var area win.RECT
	user.NewProc("SystemParametersInfoW").Call(48, 0, uintptr(unsafe.Pointer(&area)), 0)
	width, height := d.px(540), d.px(148)
	p.hwnd = win.CreateWindowEx(0x08000088, wc.LpszClassName, wide("TailVoiceBridge · 手机草稿"), win.WS_POPUP|win.WS_BORDER, (area.Left+area.Right-width)/2, area.Bottom-height-d.px(24), width, height, 0, 0, wc.HInstance, nil)
	if p.hwnd == 0 {
		fatal(windows.GetLastError())
	}
	child := func(class string, style uint32, x, y, w, h, size int32) win.HWND {
		c := win.CreateWindowEx(0, wide(class), wide(""), win.WS_CHILD|win.WS_VISIBLE|style, d.px(x), d.px(y), d.px(w), d.px(h), p.hwnd, 0, wc.HInstance, nil)
		if c == 0 {
			fatal(windows.GetLastError())
		}
		win.SendMessage(c, win.WM_SETFONT, uintptr(d.font(size)), 1)
		return c
	}
	p.header = child("STATIC", win.SS_NOPREFIX, 16, 17, 392, 26, 14)
	p.button = child("BUTTON", 0, 412, 8, 110, 36, 15)
	p.body = child("EDIT", win.ES_MULTILINE|win.ES_READONLY|win.WS_VSCROLL, 16, 52, 506, 82, 18)
	win.SetTimer(d.hwnd, 2, 60, 0)
}
func (d *desktop) previewProc(h win.HWND, m uint32, w, l uintptr) uintptr {
	p := &d.float
	switch m {
	case 0x21:
		return 3 // WM_MOUSEACTIVATE: MA_NOACTIVATE
	case 0x312: // WM_HOTKEY
		if w == 1 && p.hot {
			p.release = time.Now().Add(1200 * time.Millisecond)
		}
		return 0
	case win.WM_COMMAND:
		if win.HWND(l) == p.button && w>>16 == 0 && l != 0 {
			p.release = time.Time{}
			p.insert(d.b)
			d.paintPreview()
		}
		return 0
	case win.WM_CLOSE:
		return 0
	}
	return win.DefWindowProc(h, m, w, l)
}
func (d *desktop) tickPreview() {
	p := &d.float
	if p.update(d.b) {
		p.release = time.Time{}
		if p.shown.id == "" {
			win.ShowWindow(p.hwnd, win.SW_HIDE)
			if p.hot {
				user.NewProc("UnregisterHotKey").Call(uintptr(p.hwnd), 1)
				p.hot = false
			}
			d.text(p.body, "")
			return
		}
		if !win.IsWindowVisible(p.hwnd) {
			ok, _, _ := user.NewProc("RegisterHotKey").Call(uintptr(p.hwnd), 1, 0x4003, 'V')
			p.hot = ok != 0
			win.ShowWindow(p.hwnd, win.SW_SHOWNOACTIVATE)
		}
		d.paintPreview()
	}
	if time.Now().Before(p.release) {
		for _, k := range []uintptr{17, 18, 'V'} {
			state, _, _ := user.NewProc("GetAsyncKeyState").Call(k)
			if state&0x8000 != 0 {
				return
			}
		}
		p.release = time.Time{}
		p.insert(d.b)
		d.paintPreview()
	}
}
func (d *desktop) paintPreview() {
	p := &d.float
	shortcut := ""
	if p.hot {
		shortcut = "Ctrl + Alt + V"
	}
	header, button := p.labels(shortcut)
	d.text(p.header, header)
	d.text(p.button, button)
	win.EnableWindow(p.button, !p.shown.waiting && p.target.ID != "")
	text := strings.ReplaceAll(p.shown.text, "\n", "\r\n")
	if d.labels[p.body] != text {
		d.text(p.body, text)
		win.SendMessage(p.body, win.EM_LINESCROLL, 0, 100000)
	}
}
