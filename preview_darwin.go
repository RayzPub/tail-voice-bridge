package main

import (
	"github.com/ebitengine/purego"
	"github.com/ebitengine/purego/objc"
	"time"
)

type macPreview struct {
	previewUI
	panel, header, body, button objc.ID
	appTarget, hot              uintptr
	register                    func(uint32, uint32, uint64, uintptr, uint32, *uintptr) int32
	unregister                  func(uintptr) int32
	release                     time.Time
}

func (d *macDesktop) initPreview() {
	p := &d.float
	// Borderless nonactivating panel, independent of the management window.
	p.panel = msg(msg(cls("NSPanel"), "alloc"), "initWithContentRect:styleMask:backing:defer:", frame(0, 0, 540, 148), 1<<7, 2, false)
	msg(p.panel, "setHidesOnDeactivate:", false)
	msg(p.panel, "setLevel:", 3)
	msg(p.panel, "setBecomesKeyOnlyIfNeeded:", true)
	msg(p.panel, "setCollectionBehavior:", 1|256)
	view := msg(p.panel, "contentView")
	p.header = msg(cls("NSTextField"), "labelWithString:", str(""))
	msg(p.header, "setFrame:", frame(16, 106, 398, 26))
	p.button = msg(cls("NSButton"), "buttonWithTitle:target:action:", str("插入"), d.delegate, objc.RegisterName("insertDraft:"))
	msg(p.button, "setFrame:", frame(418, 103, 106, 36))
	msg(p.button, "setRefusesFirstResponder:", true)
	scroll := msg(cls("NSTextView"), "scrollableTextView")
	msg(scroll, "setFrame:", frame(16, 14, 508, 84))
	p.body = msg(scroll, "documentView")
	msg(p.body, "setEditable:", false)
	msg(p.body, "setSelectable:", false)
	msg(p.body, "setFont:", msg(cls("NSFont"), "systemFontOfSize:", float64(18)))
	for _, c := range []objc.ID{p.header, p.button, scroll} {
		msg(view, "addSubview:", c)
	}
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
	// kEventClassKeyboard / kEventHotKeyReleased. Wait for modifiers to lift.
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
			msg(p.panel, "orderOut:", objc.ID(0))
			msg(p.body, "setString:", str(""))
			return
		}
		if msg(p.panel, "isVisible") == 0 {
			if p.appTarget != 0 {
				// EventHotKeyID contains two 32-bit words on both Mac architectures.
				var hot uintptr
				if p.register(9, 0x1800, 0x0000000154564220, p.appTarget, 0, &hot) == 0 {
					p.hot = hot
				}
			}
			screen := objc.Send[rect](msg(cls("NSScreen"), "mainScreen"), objc.RegisterName("visibleFrame"))
			msg(p.panel, "setFrame:display:", frame(screen.X+(screen.W-540)/2, screen.Y+24, 540, 148), true)
			msg(p.panel, "orderFrontRegardless")
		}
		d.paintPreview()
	}
	if time.Now().Before(p.release) && keyFlags(1)&0x1e0000 == 0 {
		p.release = time.Time{}
		p.insert(d.b)
		d.paintPreview()
	}
}
func (d *macDesktop) paintPreview() {
	p := &d.float
	shortcut := ""
	if p.hot != 0 {
		shortcut = "⌃ ⌥ V"
	}
	header, button := p.labels(shortcut)
	msg(p.header, "setStringValue:", str(header))
	msg(p.button, "setTitle:", str(button))
	msg(p.button, "setEnabled:", !p.shown.waiting && p.target.ID != "")
	msg(p.body, "setString:", str(p.shown.text))
	msg(p.body, "scrollToEndOfDocument:", objc.ID(0))
}
