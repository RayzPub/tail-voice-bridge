package main

import (
	"github.com/lxn/win"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
	"unsafe"
)

func TestWin64(t *testing.T) {
	if unsafe.Sizeof(input{}) != 40 || len(unicodeInput("A🌐中")) != 8 {
		t.Fatal("input layout")
	}
	if err := kernel.NewProc("RtlMoveMemory").Find(); err != nil {
		t.Fatal(err)
	}
}

// Optional smoke test. Run with no other desktop instance, using a loopback
// listener, isolated credentials, and no real keyboard input.
func TestDesktopLifecycle(t *testing.T) {
	exe := os.Getenv("TVB_GUI_TEST")
	if exe == "" {
		t.Skip("set TVB_GUI_TEST to the Windows GUI executable")
	}
	if win.FindWindow(wide(className), nil) != 0 {
		t.Fatal("close the existing desktop app before this test")
	}
	root := t.TempDir()
	t.Setenv("LocalAppData", root)
	if filepath.Dir(filepath.Dir(privatePath("test"))) != root {
		t.Fatal("storage not isolated")
	}
	waitFor := func(f func() bool) {
		t.Helper()
		deadline := time.Now().Add(6 * time.Second)
		for !f() {
			if time.Now().After(deadline) {
				t.Fatal("window state timeout")
			}
			time.Sleep(40 * time.Millisecond)
		}
	}
	launch := func(background bool) (*exec.Cmd, win.HWND) {
		t.Helper()
		args := []string{"-listen", "127.0.0.1:0", "-host", "test.example.ts.net", "-serve-port", "19445"}
		if background {
			args = append(args, "-background")
		}
		cmd := exec.Command(exe, args...)
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			if cmd.ProcessState == nil {
				cmd.Process.Kill()
				cmd.Wait()
			}
		})
		var hwnd win.HWND
		waitFor(func() bool { hwnd = win.FindWindow(wide(className), nil); return hwnd != 0 })
		return cmd, hwnd
	}
	waitExit := func(cmd *exec.Cmd) {
		done := make(chan error, 1)
		go func() { done <- cmd.Wait() }()
		select {
		case err := <-done:
			if err != nil {
				t.Fatal(err)
			}
		case <-time.After(5 * time.Second):
			cmd.Process.Kill()
			<-done
			t.Fatal("exit timeout")
		}
	}
	cmd, h := launch(false)
	waitFor(func() bool { return win.IsWindowVisible(h) })
	box := win.GetDlgItem(h, trayCheckID)
	if box == 0 || win.SendMessage(box, win.BM_GETCHECK, 0, 0) != 1 {
		t.Fatal("tray checkbox should default to checked")
	}
	win.PostMessage(h, win.WM_CLOSE, 0, 0)
	waitFor(func() bool { return !win.IsWindowVisible(h) })
	if err := exec.Command(exe).Run(); err != nil {
		t.Fatal(err)
	}
	waitFor(func() bool { return win.IsWindowVisible(h) })
	win.SendMessage(box, win.BM_CLICK, 0, 0)
	win.PostMessage(h, win.WM_SYSCOMMAND, win.SC_MINIMIZE, 0)
	waitFor(func() bool { return win.IsIconic(h) && win.IsWindowVisible(h) })
	win.PostMessage(h, win.WM_CLOSE, 0, 0)
	waitExit(cmd)
	cmd, h = launch(false)
	waitFor(func() bool { return win.IsWindowVisible(h) })
	box = win.GetDlgItem(h, trayCheckID)
	if box == 0 || win.SendMessage(box, win.BM_GETCHECK, 0, 0) != 0 {
		t.Fatal("tray preference was not saved")
	}
	win.PostMessage(h, win.WM_CLOSE, 0, 0)
	waitExit(cmd)
	b := &bridge{store: privatePath("test.example.ts.net-19445")}
	if err := b.save(token(), 0, false); err != nil {
		t.Fatal(err)
	}
	cmd, h = launch(true)
	win.PostMessage(h, win.WM_COMMAND, pauseID, 0)
	waitFor(func() bool { return b.restore() == nil && b.paused })
	if win.IsWindowVisible(h) {
		t.Fatal("background window should be hidden")
	}
	win.PostMessage(h, win.WM_COMMAND, exitID, 0)
	waitExit(cmd)
}
