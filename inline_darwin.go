package main

import (
	"github.com/ebitengine/purego"
	"github.com/ebitengine/purego/objc"
	"time"
)

const shortcut = "Control + Option + V"

func watchFocus(t target) *automatic {
	defer pool()()
	el := focusedAX()
	if el == 0 {
		return nil
	}
	f := &macField{el, t}
	return &automatic{window: t, focused: func() bool { defer pool()(); return f.safe() }, release: f.close}
}

type macPreview struct {
	previewUI
	appTarget, hot uintptr
	register       func(uint32, uint32, uint64, uintptr, uint32, *uintptr) int32
	unregister     func(uintptr) int32
	release        time.Time
}

func (d *macDesktop) initPreview() {
	p := &d.float
	msg(cls("NSTimer"), "scheduledTimerWithTimeInterval:target:selector:userInfo:repeats:", float64(0.1), d.delegate, objc.RegisterName("draftTick:"), objc.ID(0), true)
	lib, err := purego.Dlopen("/System/Library/Frameworks/Carbon.framework/Carbon", purego.RTLD_LAZY|purego.RTLD_LOCAL)
	if err != nil {
		return
	}
	var targetFn func() uintptr
	var install func(uintptr, uintptr, uint32, *[2]uint32, uintptr, uintptr) int32
	purego.RegisterLibFunc(&targetFn, lib, "GetApplicationEventTarget")
	purego.RegisterLibFunc(&install, lib, "InstallEventHandler")
	purego.RegisterLibFunc(&p.register, lib, "RegisterEventHotKey")
	purego.RegisterLibFunc(&p.unregister, lib, "UnregisterEventHotKey")
	handler := purego.NewCallback(func(_, _, _ uintptr) int32 {
		if p.hot != 0 {
			p.release = time.Now().Add(1200 * time.Millisecond)
		}
		return 0
	})
	t := targetFn()
	if install(t, handler, 1, &[2]uint32{0x6b657962, 6}, 0, 0) == 0 {
		p.appTarget = t
	}
}
func (d *macDesktop) tickPreview() {
	p := &d.float
	if p.update(d.b) {
		p.release = time.Time{}
		if p.shown.id == "" {
			if p.hot != 0 {
				p.unregister(p.hot)
				p.hot = 0
			}
			return
		}
		if p.hot == 0 {
			var hot uintptr
			if p.appTarget != 0 && p.register(9, 0x1800, 0x0000000154564220, p.appTarget, 0, &hot) == 0 {
				p.hot = hot
			}
			if p.hot == 0 {
				d.b.shortcutStatus(p.shown, "快捷键不可用，请检查冲突")
			}
		}
	}
	if time.Now().Before(p.release) && keyFlags(1)&0x1e0000 == 0 {
		p.release = time.Time{}
		p.insert(d.b)
	}
}

type axRange struct{ location, length int64 }

var (
	systemAX    func() objc.ID
	getAX       func(objc.ID, objc.ID, *objc.ID) int32
	setAX       func(objc.ID, objc.ID, objc.ID) int32
	writableAX  func(objc.ID, objc.ID, *bool) int32
	readRange   func(objc.ID, uint32, *axRange) bool
	makeRange   func(uint32, *axRange) objc.ID
	equalCF     func(objc.ID, objc.ID) bool
	typeCF      func(objc.ID) uintptr
	typeString  func() uintptr
	typeAXValue func() uintptr
)

func initAX() {
	for name, fn := range map[string]any{
		"AXUIElementCreateSystemWide": &systemAX, "AXUIElementCopyAttributeValue": &getAX,
		"AXUIElementSetAttributeValue": &setAX, "AXUIElementIsAttributeSettable": &writableAX,
		"AXValueGetValue": &readRange, "AXValueCreate": &makeRange, "CFEqual": &equalCF,
		"CFGetTypeID": &typeCF, "CFStringGetTypeID": &typeString, "AXValueGetTypeID": &typeAXValue,
	} {
		purego.RegisterLibFunc(fn, purego.RTLD_DEFAULT, name)
	}
}
func attr(el objc.ID, key string) objc.ID {
	var out objc.ID
	if el == 0 || getAX(el, str(key), &out) != 0 {
		return 0
	}
	return out
}
func fieldString(el objc.ID, key string) (string, bool) {
	v := attr(el, key)
	if v == 0 {
		return "", false
	}
	defer releaseCF(v)
	if typeCF(v) != typeString() || msg(v, "length") > 60000 {
		return "", false
	}
	s := objc.Send[string](v, objc.RegisterName("UTF8String"))
	return s, units(s) == int(msg(v, "length"))
}
func focusedAX() objc.ID {
	sys := systemAX()
	if sys == 0 {
		return 0
	}
	defer releaseCF(sys)
	return attr(sys, "AXFocusedUIElement")
}

type macField struct {
	el    objc.ID
	owner target
}

func openField(t target) (nativeField, bool) {
	defer pool()()
	if checkMacTarget(t) != nil {
		return nil, true
	}
	el := focusedAX()
	if el == 0 {
		return nil, false
	}
	f := &macField{el, t}
	if !f.safe() {
		f.close()
		return nil, true
	}
	role, _ := fieldString(el, "AXRole")
	if role == "AXTextField" || role == "AXTextArea" {
		var sel, text bool
		writableAX(el, str("AXSelectedTextRange"), &sel)
		writableAX(el, str("AXSelectedText"), &text)
		if sel && text {
			return f, true
		}
	}
	f.close()
	return nil, false
}
func (f *macField) close() { releaseCF(f.el) }
func (f *macField) safe() bool {
	if checkMacTarget(f.owner) != nil {
		return false
	}
	el := focusedAX()
	if el == 0 {
		return false
	}
	defer releaseCF(el)
	sub, _ := fieldString(el, "AXSubrole")
	return equalCF(f.el, el) && sub != "AXSecureTextField"
}
func (f *macField) read() (fieldState, bool) {
	defer pool()()
	if !f.safe() {
		return fieldState{}, false
	}
	text, ok := fieldString(f.el, "AXValue")
	v := attr(f.el, "AXSelectedTextRange")
	if v == 0 {
		return fieldState{}, false
	}
	defer releaseCF(v)
	var r axRange
	if !ok || typeCF(v) != typeAXValue() || !readRange(v, 4, &r) {
		return fieldState{}, false
	}
	return fieldState{text, int(r.location), int(r.location + r.length)}, true
}
func (f *macField) selectRange(start, end int) bool {
	defer pool()()
	if !f.safe() {
		return false
	}
	value := makeRange(4, &axRange{int64(start), int64(end - start)})
	if value == 0 {
		return false
	}
	defer releaseCF(value)
	return setAX(f.el, str("AXSelectedTextRange"), value) == 0
}
func (f *macField) replace(s string) bool {
	defer pool()()
	return f.safe() && setAX(f.el, str("AXSelectedText"), str(s)) == 0
}
