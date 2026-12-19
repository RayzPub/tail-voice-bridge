package main

import (
	"errors"
	"fmt"
	"os"
	"runtime"
	"time"
	"unicode/utf16"

	"github.com/ebitengine/purego"
	"github.com/ebitengine/purego/objc"
)

var keys = map[string]uint16{"Enter": 36, "Esc": 53, "Tab": 48, "↑": 126, "↓": 125, "Ctrl+C": 8}
var (
	accessibilityTrusted func() bool
	listWindows          func(uint32, uint32) objc.ID
	releaseCF            func(objc.ID)
	createKey            func(uintptr, uint16, bool) objc.ID
	setUnicode           func(objc.ID, uintptr, *uint16)
	setFlags             func(objc.ID, uint64)
	postKey              func(uint32, objc.ID)
	keyFlags             func(int32) uint64
)

func init() {
	runtime.LockOSThread()
	for _, name := range []string{"Cocoa", "ApplicationServices", "ServiceManagement"} {
		_, err := purego.Dlopen("/System/Library/Frameworks/"+name+".framework/"+name, purego.RTLD_LAZY|purego.RTLD_GLOBAL)
		if err != nil {
			panic(err)
		}
	}
	for name, fn := range map[string]any{
		"AXIsProcessTrusted":              &accessibilityTrusted,
		"CGWindowListCopyWindowInfo":      &listWindows,
		"CFRelease":                       &releaseCF,
		"CGEventCreateKeyboardEvent":      &createKey,
		"CGEventKeyboardSetUnicodeString": &setUnicode,
		"CGEventSetFlags":                 &setFlags,
		"CGEventPost":                     &postKey,
		"CGEventSourceFlagsState":         &keyFlags,
	} {
		purego.RegisterLibFunc(fn, purego.RTLD_DEFAULT, name)
	}
	initAX()
}

func cls(name string) objc.ID { return objc.ID(objc.GetClass(name)) }
func msg(obj objc.ID, sel string, args ...any) objc.ID {
	return obj.Send(objc.RegisterName(sel), args...)
}
func str(value string) objc.ID { return msg(cls("NSString"), "stringWithUTF8String:", value) }
func pool() func() {
	runtime.LockOSThread()
	p := msg(cls("NSAutoreleasePool"), "new")
	return func() { msg(p, "drain"); runtime.UnlockOSThread() }
}

// Match the frontmost application to its frontmost normal on-screen window.
// Only window metadata is requested, never the screen contents or title.
func foreground() target {
	defer pool()()
	app := msg(msg(cls("NSWorkspace"), "sharedWorkspace"), "frontmostApplication")
	pid := uint32(msg(app, "processIdentifier"))
	if pid == 0 || pid == uint32(os.Getpid()) {
		return target{}
	}
	list := listWindows(1|16, 0)
	if list == 0 {
		return target{}
	}
	defer releaseCF(list)
	owner, layer, number := str("kCGWindowOwnerPID"), str("kCGWindowLayer"), str("kCGWindowNumber")
	n := int(msg(list, "count"))
	for i := 0; i < n; i++ {
		w := msg(list, "objectAtIndex:", i)
		if uint32(msg(msg(w, "objectForKey:", owner), "unsignedIntValue")) != pid || msg(msg(w, "objectForKey:", layer), "intValue") != 0 {
			continue
		}
		id := msg(msg(w, "objectForKey:", number), "unsignedIntValue")
		if id == 0 {
			return target{}
		}
		name := objc.Send[string](msg(app, "localizedName"), objc.RegisterName("UTF8String"))
		return target{fmt.Sprintf("%d-%d", pid, id), name}
	}
	return target{}
}

func checkMacTarget(t target) error {
	if !accessibilityTrusted() {
		return errors.New("请在 Mac 系统设置 → 隐私与安全性 → 辅助功能中允许 TailVoiceBridge")
	}
	if keyFlags(1)&0x1e0000 != 0 {
		return errors.New("请松开 Mac 上的修饰键")
	}
	if t.ID == "" || foreground() != t {
		return errors.New("窗口已切换，已停止输入")
	}
	return nil
}

func macKey(t target, key uint16, flags uint64) error {
	down, up := createKey(0, key, true), createKey(0, key, false)
	if down != 0 {
		defer releaseCF(down)
	}
	if up != 0 {
		defer releaseCF(up)
	}
	if down == 0 || up == 0 {
		return errors.New("无法创建键盘事件")
	}
	setFlags(down, flags)
	setFlags(up, flags)
	if err := checkMacTarget(t); err != nil {
		return err
	}
	postKey(0, down)
	postKey(0, up)
	return nil
}

func inject(t target, m message) error {
	defer pool()()
	if m.Type == "stream" {
		// Keep each event short and never split a surrogate pair.
		units := utf16.Encode([]rune(m.Text))
		for len(units) > 0 {
			n := min(20, len(units))
			if n < len(units) && units[n]&0xfc00 == 0xdc00 {
				n--
			}
			if err := postUnicode(t, units[:n]); err != nil {
				return err
			}
			units = units[n:]
		}
		return nil
	}
	if m.Type == "key" {
		var flags uint64
		if m.Key == "Ctrl+C" {
			flags = 1 << 18
		}
		return macKey(t, keys[m.Key], flags)
	}
	if err := checkMacTarget(t); err != nil {
		return err
	}
	pb := msg(cls("NSPasteboard"), "generalPasteboard")
	msg(pb, "clearContents")
	if msg(pb, "setString:forType:", str(m.Text), str("public.utf8-plain-text")) == 0 {
		return errors.New("无法写入 Mac 剪贴板")
	}
	if err := macKey(t, 9, 1<<20); err != nil {
		return err
	}
	if m.PressEnter {
		time.Sleep(120 * time.Millisecond)
		return macKey(t, 36, 0)
	}
	return nil
}

func postUnicode(t target, data []uint16) error {
	down, up := createKey(0, 0, true), createKey(0, 0, false)
	if down != 0 {
		defer releaseCF(down)
	}
	if up != 0 {
		defer releaseCF(up)
	}
	if down == 0 || up == 0 {
		return errors.New("无法创建文字事件")
	}
	for _, ev := range []objc.ID{down, up} {
		setFlags(ev, 0)
		setUnicode(ev, uintptr(len(data)), &data[0])
	}
	if err := checkMacTarget(t); err != nil {
		return err
	}
	postKey(0, down)
	postKey(0, up)
	return nil
}
