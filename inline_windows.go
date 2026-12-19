package main

import (
	"golang.org/x/sys/windows"
	"runtime"
	"strings"
	"time"
	"unsafe"
)

const shortcut = "Ctrl + Alt + V"

func watchFocus(t target) *automatic {
	h := focusedControl()
	if h == 0 || foreground() != t {
		return nil
	}
	return &automatic{window: t, focused: func() bool { return focusedControl() == h }}
}

type winPreview struct {
	previewUI
	hot     bool
	release time.Time
}

func (d *desktop) tickPreview() {
	p := &d.float
	if p.update(d.b) {
		p.release = time.Time{}
		if p.shown.id == "" {
			if p.hot {
				user.NewProc("UnregisterHotKey").Call(uintptr(d.hwnd), 1)
				p.hot = false
			}
			return
		}
		if !p.hot {
			ok, _, _ := user.NewProc("RegisterHotKey").Call(uintptr(d.hwnd), 1, 0x4003, 'V')
			p.hot = ok != 0
			if !p.hot {
				d.b.shortcutStatus(p.shown, "快捷键已占用，请关闭冲突的应用")
			}
		}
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
	}
}

type winField struct {
	hwnd    uintptr
	focused func() bool
	rich    bool
}

func focusedControl() uintptr {
	var info struct {
		size, flags                               uint32
		active, focus, capture, menu, move, caret uintptr
		rect                                      [4]int32
	}
	info.size = uint32(unsafe.Sizeof(info))
	ok, _, _ := user.NewProc("GetGUIThreadInfo").Call(0, uintptr(unsafe.Pointer(&info)))
	if ok == 0 {
		return 0
	}
	return info.focus
}

func openField(t target) (nativeField, bool) {
	h := focusedControl()
	if foreground() != t {
		return nil, true
	}
	if h == 0 {
		return nil, false
	}
	return bindWinField(h, func() bool { return foreground() == t && focusedControl() == h })
}
func bindWinField(h uintptr, focused func() bool) (nativeField, bool) {
	var name [128]uint16
	n, _, _ := user.NewProc("GetClassNameW").Call(h, uintptr(unsafe.Pointer(&name[0])), 128)
	if n == 0 {
		return nil, true
	}
	class := strings.ToLower(windows.UTF16ToString(name[:]))
	switch class {
	case "edit", "richedit20w", "richedit50w", "richeditd2dpt", "richeditd2d":
		f := &winField{h, focused, class != "edit"}
		if !f.valid() {
			return nil, true
		}
		return f, true
	}
	return nil, false
}
func (f *winField) close() {}
func (f *winField) valid() bool {
	if !f.focused() {
		return false
	}
	style, _, _ := user.NewProc("GetWindowLongW").Call(f.hwnd, uintptr(0xfffffff0))
	// ES_PASSWORD, ES_READONLY, ES_NUMBER, WS_DISABLED
	if style == 0 || style&0x08002820 != 0 {
		return false
	}
	mask, ok := f.send(0xd2, 0, 0)
	return ok && mask == 0
}

// Only system messages below WM_USER are marshalled across process boundaries.
func (f *winField) send(m, w, l uintptr) (uintptr, bool) {
	var out uintptr
	ok, _, _ := user.NewProc("SendMessageTimeoutW").Call(f.hwnd, m, w, l, 0x22, 150, uintptr(unsafe.Pointer(&out)))
	return out, ok != 0
}
func (f *winField) read() (fieldState, bool) {
	if !f.valid() {
		return fieldState{}, false
	}
	n, ok := f.send(14, 0, 0)
	if !ok || n > 60000 {
		return fieldState{}, false
	}
	buf := make([]uint16, n+2)
	got, ok := f.send(13, uintptr(len(buf)), uintptr(unsafe.Pointer(&buf[0])))
	if !ok || got != n {
		return fieldState{}, false
	}
	text := windows.UTF16ToString(buf)
	// RichEdit's CRLF expansion can make WM_GETTEXT offsets differ from EM_GETSEL.
	if !sameUnits(buf[:n], text) || f.rich && strings.ContainsAny(text, "\r\n") {
		return fieldState{}, false
	}
	sel, ok := f.send(0xb0, 0, 0)
	start, end := int(sel&65535), int(sel>>16&65535)
	return fieldState{text, start, end}, ok && start <= end && end <= int(n) && f.valid()
}
func (f *winField) selectRange(start, end int) bool {
	if !f.valid() {
		return false
	}
	_, ok := f.send(0xb1, uintptr(start), uintptr(end))
	return ok
}
func (f *winField) replace(s string) bool {
	if !f.valid() {
		return false
	}
	data, err := windows.UTF16FromString(s)
	if err != nil {
		return false
	}
	_, ok := f.send(0xc2, 1, uintptr(unsafe.Pointer(&data[0])))
	runtime.KeepAlive(data)
	return ok
}
