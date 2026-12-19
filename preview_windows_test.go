package main

import (
	"github.com/gorilla/websocket"
	"github.com/lxn/win"
	"os"
	"runtime"
	"testing"
)

func TestPreviewWindow(t *testing.T) {
	if os.Getenv("TVB_PREVIEW_TEST") == "" {
		t.Skip("requires an interactive desktop")
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	before := foreground()
	b := &bridge{session: token(), active: new(websocket.Conn), draftID: "first", preview: "TailVoiceBridge 浮窗测试", origin: before}
	d := &desktop{b: b, dpi: 96, labels: map[win.HWND]string{}, fonts: map[int32]win.HFONT{}}
	d.initPreview()
	p := &d.float
	defer win.DestroyWindow(p.hwnd)
	d.tickPreview()
	if !win.IsWindowVisible(p.hwnd) || foreground() != before || before.ID == "" {
		t.Fatal("focus")
	}
	t.Log("hotkey", p.hot)
	win.SendMessage(p.hwnd, win.WM_COMMAND, 0, uintptr(p.button))
	if b.requestID == "" {
		t.Fatal("no request")
	}
	b.clearDraft()
	d.tickPreview()
	if win.IsWindowVisible(p.hwnd) || p.hot {
		t.Fatal("did not hide")
	}
}
