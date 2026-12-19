package main

import (
	"github.com/lxn/win"
	"os"
	"runtime"
	"testing"
)

func TestNativeEdit(t *testing.T) {
	if os.Getenv("TVB_NATIVE_TEST") == "" {
		t.Skip("requires an interactive desktop")
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	w := win.CreateWindowEx(win.WS_EX_TOOLWINDOW, wide("STATIC"), wide("TailVoiceBridge test"), win.WS_POPUP, 30, 30, 330, 60, 0, 0, 0, nil)
	if w == 0 {
		t.Fatal("test fixture")
	}
	defer win.DestroyWindow(w)
	ed := win.CreateWindowEx(0, wide("EDIT"), wide("开头🌐尾"), win.WS_CHILD|win.WS_VISIBLE|win.ES_AUTOHSCROLL, 0, 0, 330, 60, w, 0, 0, nil)
	if ed == 0 {
		t.Fatal("edit")
	}
	// Keep the native edit hidden. Never target a real user's window.
	dst := target{"test", "EDIT"}
	focused := true
	f, ok := bindWinField(uintptr(ed), func() bool { return focused })
	if !ok || f == nil || f.(*winField).hwnd != uintptr(ed) {
		t.Fatal("did not bind test field")
	}
	if !f.selectRange(4, 4) {
		t.Fatal("caret")
	}
	e := beginEdit(f, dst)
	if e == nil {
		t.Fatal("cannot read edit")
	}
	for _, text := range []string{"明天好", "明天早上好", "今天🌐好", "今天好", "", "继续"} {
		if !e.sync(dst, text) {
			s, _ := f.read()
			t.Fatalf("sync %q: %v", text, s)
		}
		s, _ := f.read()
		if s.text != "开头🌐"+text+"尾" {
			t.Fatal(s)
		}
	}
	f.selectRange(0, 0)
	if e.sync(dst, "覆盖") {
		t.Fatal("moved cursor accepted")
	}
	f.selectRange(0, 2)
	if beginEdit(f, dst) != nil {
		t.Fatal("existing selection")
	}
	focused = false
	if f.replace("误写") {
		t.Fatal("lost focus")
	}
}
