package main

import (
	"errors"
	"fmt"
	"path/filepath"
	"runtime"
	"strings"
	"time"
	"unicode/utf16"
	"unsafe"

	"golang.org/x/sys/windows"
)

var user = windows.NewLazySystemDLL("user32.dll")
var kernel = windows.NewLazySystemDLL("kernel32.dll")
var keys = map[string]uint16{"Esc": 27, "Tab": 9, "↑": 38, "↓": 40, "Enter": 13, "Ctrl+C": 67}

func foreground() target {
	hwnd, _, _ := user.NewProc("GetForegroundWindow").Call()
	var pid uint32
	user.NewProc("GetWindowThreadProcessId").Call(hwnd, uintptr(unsafe.Pointer(&pid)))
	if hwnd == 0 || pid == 0 {
		return target{}
	}
	p, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	if err != nil {
		return target{}
	}
	defer windows.CloseHandle(p)
	var path [1024]uint16
	n := uint32(len(path))
	if windows.QueryFullProcessImageName(p, 0, &path[0], &n) != nil {
		return target{}
	}
	return target{fmt.Sprintf("%x-%x", hwnd, pid), filepath.Base(windows.UTF16ToString(path[:n]))}
}

// INPUT union is sized for MOUSEINPUT on Win64.
type input struct {
	Kind, Pad          uint32
	Key, Scan          uint16
	Flags, Time, Align uint32
	Extra, Reserve     uint64
}

func chord(keys ...uint16) []input {
	var events []input
	for _, k := range keys {
		events = append(events, input{Kind: 1, Key: k})
	}
	for i := len(keys) - 1; i >= 0; i-- {
		events = append(events, input{Kind: 1, Key: keys[i], Flags: 2})
	}
	return events
}
func unicodeInput(text string) []input {
	var events []input
	for _, u := range utf16.Encode([]rune(text)) {
		events = append(events, input{Kind: 1, Scan: u, Flags: 4}, input{Kind: 1, Scan: u, Flags: 6})
	}
	return events
}
func dispatch(t target, events []input) error {
	for _, key := range []uintptr{16, 17, 18, 91, 92} {
		state, _, _ := user.NewProc("GetAsyncKeyState").Call(key)
		if state&0x8000 != 0 {
			return errors.New("请松开电脑上的修饰键")
		}
	}
	if foreground() != t {
		return errors.New("窗口已切换，操作已停止")
	}
	n, _, _ := user.NewProc("SendInput").Call(uintptr(len(events)), uintptr(unsafe.Pointer(&events[0])), unsafe.Sizeof(input{}))
	if n != uintptr(len(events)) {
		return errors.New("输入可能不完整，请检查目标窗口及权限")
	}
	return nil
}
func inject(t target, m message) error {
	// Avoid racing the clipboard on closely spaced dictation fragments.
	if m.Type == "stream" {
		return dispatch(t, unicodeInput(m.Text))
	}
	if m.Type == "key" {
		if m.Key == "Ctrl+C" {
			return dispatch(t, chord(17, 67))
		}
		return dispatch(t, chord(keys[m.Key]))
	}
	terminal := strings.EqualFold(t.Name, "WindowsTerminal.exe")
	paste := terminal || strings.EqualFold(t.Name, "conhost.exe") || len(m.Text) > 384 || strings.ContainsAny(m.Text, "\n\t")
	var events []input
	if paste {
		if err := clipboard(m.Text); err != nil {
			return err
		}
		events = chord(17, 86)
		if terminal {
			events = chord(17, 16, 86)
		}
	} else {
		events = unicodeInput(m.Text)
	}
	if err := dispatch(t, events); err != nil {
		return err
	}
	if m.PressEnter {
		time.Sleep(120 * time.Millisecond)
		return dispatch(t, chord(13))
	}
	return nil
}

func clipboard(text string) error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	fail := errors.New("无法写入剪贴板，请重试")
	data, err := windows.UTF16FromString(strings.ReplaceAll(text, "\n", "\r\n"))
	if err != nil {
		return fail
	}
	size := uintptr(len(data) * 2)
	h, _, _ := kernel.NewProc("GlobalAlloc").Call(2, size)
	if h == 0 {
		return fail
	}
	defer func() {
		if h != 0 {
			kernel.NewProc("GlobalFree").Call(h)
		}
	}()
	ptr, _, _ := kernel.NewProc("GlobalLock").Call(h)
	if ptr == 0 {
		return fail
	}
	kernel.NewProc("RtlMoveMemory").Call(ptr, uintptr(unsafe.Pointer(&data[0])), size)
	kernel.NewProc("GlobalUnlock").Call(h)
	class, _ := windows.UTF16PtrFromString("STATIC")
	owner, _, _ := user.NewProc("CreateWindowExW").Call(0, uintptr(unsafe.Pointer(class)), 0, 0, 0, 0, 0, 0, 0, 0, 0, 0)
	if owner == 0 {
		return fail
	}
	defer user.NewProc("DestroyWindow").Call(owner)
	for i := 0; ; i++ {
		ok, _, _ := user.NewProc("OpenClipboard").Call(owner)
		if ok != 0 {
			break
		}
		if i == 5 {
			return fail
		}
		time.Sleep(10 * time.Millisecond)
	}
	defer user.NewProc("CloseClipboard").Call()
	if ok, _, _ := user.NewProc("EmptyClipboard").Call(); ok == 0 {
		return fail
	}
	if ok, _, _ := user.NewProc("SetClipboardData").Call(13, h); ok == 0 {
		return fail
	}
	h = 0
	return nil
}
