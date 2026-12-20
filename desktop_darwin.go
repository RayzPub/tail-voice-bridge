package main

import (
	"fmt"
	"structs"
	"time"
	"unsafe"

	"github.com/ebitengine/purego/objc"
	"github.com/skip2/go-qrcode"
)

type rect struct {
	_          structs.HostLayout
	X, Y, W, H float64
}

func frame(x, y, w, h float64) rect { return rect{X: x, Y: y, W: w, H: h} }

type macDesktop struct {
	float                                                                         macPreview
	b                                                                             *bridge
	hosts                                                                         []string
	host, port                                                                    int
	fingerprint, qrText                                                           string
	app, window, view, delegate, statusItem                                       objc.ID
	status, image, code, address, detail, access, pause, reset, login, background objc.ID
	audioLabel, audioHint                                                         objc.ID
	menuPause                                                                     objc.ID
}

func alert(title, detail, primary, secondary string) bool {
	a := msg(cls("NSAlert"), "new")
	defer msg(a, "release")
	msg(a, "setMessageText:", str(title))
	msg(a, "setInformativeText:", str(detail))
	msg(a, "addButtonWithTitle:", str(primary))
	if secondary != "" {
		msg(a, "addButtonWithTitle:", str(secondary))
	}
	return msg(a, "runModal") == 1000
}

func (d *macDesktop) add(control objc.ID, r rect) objc.ID {
	msg(control, "setFrame:", r)
	msg(d.view, "addSubview:", control)
	return control
}
func (d *macDesktop) label(text string, y, h, size float64) objc.ID {
	l := msg(cls("NSTextField"), "labelWithString:", str(text))
	msg(l, "setAlignment:", 2)
	msg(l, "setFont:", msg(cls("NSFont"), "systemFontOfSize:", size))
	return d.add(l, frame(14, y, 452, h))
}
func (d *macDesktop) button(text, action string, r rect, check bool) objc.ID {
	factory := "buttonWithTitle:target:action:"
	if check {
		factory = "checkboxWithTitle:target:action:"
	}
	c := msg(cls("NSButton"), factory, str(text), d.delegate, objc.RegisterName(action+":"))
	return d.add(c, r)
}
func (d *macDesktop) show() {
	msg(d.app, "activateIgnoringOtherApps:", true)
	msg(d.window, "makeKeyAndOrderFront:", objc.ID(0))
}
func (d *macDesktop) action(name string) {
	switch name {
	case "draftTick":
		d.tickPreview()
		return
	case "show":
		d.show()
	case "quit":
		d.b.stopAudio()
		msg(d.app, "terminate:", objc.ID(0))
	case "background":
		msg(msg(cls("NSUserDefaults"), "standardUserDefaults"), "setBool:forKey:", msg(d.background, "state") == 0, str("QuitOnClose"))
	case "next":
		d.host = (d.host + 1) % len(d.hosts)
	case "access":
		url := msg(cls("NSURL"), "URLWithString:", str("x-apple.systempreferences:com.apple.preference.security?Privacy_Accessibility"))
		msg(msg(cls("NSWorkspace"), "sharedWorkspace"), "openURL:", url)
	case "login":
		op := "unregisterAndReturnError:"
		if msg(d.login, "state") == 1 {
			op = "registerAndReturnError:"
		}
		if msg(loginService(), op, uintptr(0)) == 0 {
			alert("登录项设置失败", "请把应用移至「应用程序」，并检查「系统设置 → 通用 → 登录项」。", "好", "")
		}
	case "pause":
		d.b.Lock()
		var err error
		if d.b.session != "" {
			err = d.b.save(d.b.session, d.b.last, !d.b.paused)
			if err == nil {
				d.b.paused = !d.b.paused
				d.b.clearDraft()
				if d.b.paused {
					d.b.stopAudio()
				}
				d.b.storageErr = nil
			}
		}
		d.b.Unlock()
		if err != nil {
			alert("无法保存设置", err.Error(), "好", "")
		}
	case "reset":
		d.b.Lock()
		before := d.b.session
		d.b.Unlock()
		if before != "" && alert("撤销手机授权？", "原设备将立即断开，下次需要重新配对。", "取消", "撤销授权") {
			return
		}
		d.b.Lock()
		var err error
		if before == d.b.session {
			err = d.b.revoke()
		}
		d.b.Unlock()
		if err != nil {
			alert("无法撤销授权", err.Error(), "好", "")
		}
	}
	d.refresh()
}
func (d *macDesktop) register() {
	var methods []objc.MethodDef
	for _, name := range []string{"tick", "show", "quit", "next", "login", "pause", "reset", "access", "background", "draftTick"} {
		methods = append(methods, objc.MethodDef{Cmd: objc.RegisterName(name + ":"), Fn: func(_ objc.ID, _ objc.SEL, _ objc.ID) { d.action(name) }})
	}
	methods = append(methods, objc.MethodDef{Cmd: objc.RegisterName("applicationShouldHandleReopen:hasVisibleWindows:"), Fn: func(_ objc.ID, _ objc.SEL, _ objc.ID, _ bool) bool { d.show(); return true }})
	methods = append(methods, objc.MethodDef{Cmd: objc.RegisterName("windowWillClose:"), Fn: func(_ objc.ID, _ objc.SEL, _ objc.ID) {
		if msg(d.background, "state") == 0 {
			msg(d.app, "terminate:", objc.ID(0))
		}
	}})
	c, err := objc.RegisterClass("TVBDesktopDelegate", objc.GetClass("NSObject"), nil, nil, methods)
	must(err)
	d.delegate = msg(objc.ID(c), "new")
	msg(d.app, "setDelegate:", d.delegate)
}
func (d *macDesktop) menu() {
	menu := msg(cls("NSMenu"), "new")
	msg(menu, "setAutoenablesItems:", false)
	add := func(name, action string) objc.ID {
		item := msg(menu, "addItemWithTitle:action:keyEquivalent:", str(name), objc.RegisterName(action+":"), str(""))
		msg(item, "setTarget:", d.delegate)
		return item
	}
	add("打开 TailVoiceBridge", "show")
	d.menuPause = add("暂停输入", "pause")
	add("退出 TailVoiceBridge", "quit")
	d.statusItem = msg(msg(cls("NSStatusBar"), "systemStatusBar"), "statusItemWithLength:", float64(-1))
	msg(d.statusItem, "retain")
	button := msg(d.statusItem, "button")
	img := msg(cls("NSImage"), "imageWithSystemSymbolName:accessibilityDescription:", str("waveform"), str(appName))
	if img != 0 {
		msg(button, "setImage:", img)
	} else {
		msg(button, "setTitle:", str("TVB"))
	}
	msg(button, "setToolTip:", str(appName))
	msg(d.statusItem, "setMenu:", menu)
}
func (d *macDesktop) controls() {
	d.window = msg(msg(cls("NSWindow"), "alloc"), "initWithContentRect:styleMask:backing:defer:", frame(0, 0, 480, 628), 7, 2, false)
	msg(d.window, "setTitle:", str(appName))
	msg(d.window, "setReleasedWhenClosed:", false)
	msg(d.window, "setDelegate:", d.delegate)
	msg(d.window, "center")
	d.view = msg(d.window, "contentView")
	d.label(appName, 580, 34, 24)
	d.status = d.label("", 552, 24, 15)
	d.image = d.add(msg(cls("NSImageView"), "new"), frame(120, 306, 240, 240))
	d.code = d.label("", 266, 32, 21)
	d.address = d.label("", 236, 26, 14)
	msg(d.address, "setSelectable:", true)
	d.detail = d.label("", 194, 40, 12)
	msg(d.detail, "setMaximumNumberOfLines:", 2)
	d.pause = d.button("暂停输入", "pause", frame(20, 151, 136, 36), false)
	d.reset = d.button("刷新配对码", "reset", frame(168, 151, 144, 36), false)
	d.access = d.button("辅助功能授权", "access", frame(324, 151, 136, 36), false)
	d.background = d.button("关闭窗口后在菜单栏继续运行", "background", frame(28, 112, 295, 24), true)
	if msg(msg(cls("NSUserDefaults"), "standardUserDefaults"), "boolForKey:", str("QuitOnClose")) == 0 {
		msg(d.background, "setState:", 1)
	}
	if len(d.hosts) > 1 {
		d.button("切换地址", "next", frame(330, 105, 130, 34), false)
	}
	d.login = d.button("登录 Mac 时自动启动", "login", frame(28, 74, 300, 24), true)
	msg(d.login, "setEnabled:", loginService() != 0)
	d.audioLabel = d.label("", 44, 22, 13)
	d.audioHint = d.label("", 14, 28, 12)
	msg(d.audioHint, "setMaximumNumberOfLines:", 2)
}
func (d *macDesktop) refresh() {
	b := d.b
	b.Lock()
	paired, online, paused := b.session != "", b.active != nil, b.paused
	code, pin, deadline, storageErr := b.code, b.pin, b.deadline, b.storageErr
	audioSt := b.audioState()
	if b.attempts == 0 {
		pin = ""
	}
	b.Unlock()
	mode := "局域网"
	if b.serve {
		mode = "Tailscale"
	}
	url := fmt.Sprintf("https://%s:%d/", d.hosts[d.host], d.port)
	info, detail, qr := "扫码配对", "", ""
	resetTitle := "刷新配对码"
	switch {
	case paired:
		resetTitle = "撤销授权"
		info = "已授权，等待手机连接"
		if online {
			info = "手机已连接"
			if audioSt.Active {
				info = "手机已连接 · 语音串流中"
			}
		}
		if paused {
			info = "输入已暂停"
		}
		detail = "授权已保存，重启后可自动重连"
	case time.Now().After(deadline):
		info = "配对码已过期，请刷新"
	default:
		qr = url + "#" + code
		if pin != "" {
			info = "配对码   " + pin
		}
		detail = fmt.Sprintf("剩余 %d 秒", int(time.Until(deadline).Seconds()))
		if d.fingerprint != "" {
			detail = "SHA-256: " + d.fingerprint[:32] + "\n" + d.fingerprint[32:]
		}
	}
	if storageErr != nil {
		detail = "授权保存失败，请检查钥匙串和存储权限"
	}
	if qr != d.qrText {
		d.qrText = qr
		if qr != "" {
			png, err := qrcode.Encode(qr, qrcode.Medium, 480)
			must(err)
			data := msg(cls("NSData"), "dataWithBytes:length:", unsafe.Pointer(&png[0]), len(png))
			img := msg(msg(cls("NSImage"), "alloc"), "initWithData:", data)
			msg(d.image, "setImage:", img)
			msg(img, "release")
		}
	}
	if qr == "" {
		msg(d.image, "setImage:", msg(d.app, "applicationIconImage"))
	}
	permission := "请允许辅助功能"
	if accessibilityTrusted() {
		permission = "辅助功能已授权"
	}
	msg(d.status, "setStringValue:", str(mode+"   ·   "+permission))
	msg(d.code, "setStringValue:", str(info))
	msg(d.detail, "setStringValue:", str(detail))
	msg(d.address, "setStringValue:", str(url))
	msg(d.reset, "setTitle:", str(resetTitle))
	audioTitle := "虚拟麦克风：未检测到虚拟声卡"
	if audioSt.Active {
		audioTitle = fmt.Sprintf("虚拟麦克风：● 串流中 %dkHz（%s）", audioSt.SampleRate/1000, audioSt.Device)
	} else if audioSt.Virtual && audioSt.Device != "" {
		audioTitle = "虚拟麦克风：已就绪（" + audioSt.Device + "）"
	}
	msg(d.audioLabel, "setStringValue:", str(audioTitle))
	msg(d.audioHint, "setStringValue:", str(audioSt.Hint))
	pause := "暂停输入"
	if paused {
		pause = "恢复输入"
	}
	for _, item := range []objc.ID{d.pause, d.menuPause} {
		msg(item, "setTitle:", str(pause))
		msg(item, "setEnabled:", paired)
	}
	state := msg(loginService(), "status")
	if state == 1 || state == 2 {
		msg(d.login, "setState:", 1)
	} else {
		msg(d.login, "setState:", 0)
	}
}
func runDesktop(b *bridge, hosts []string, port int, fingerprint string, background bool, _ []string) {
	defer pool()()
	d := &macDesktop{b: b, hosts: hosts, port: port, fingerprint: fingerprint}
	d.app = msg(cls("NSApplication"), "sharedApplication")
	msg(d.app, "setActivationPolicy:", 0)
	d.register()
	d.menu()
	d.controls()
	d.initPreview()
	d.refresh()
	msg(cls("NSTimer"), "scheduledTimerWithTimeInterval:target:selector:userInfo:repeats:", float64(1), d.delegate, objc.RegisterName("tick:"), objc.ID(0), true)
	b.Lock()
	paired := b.session != ""
	b.Unlock()
	if !background || !paired {
		d.show()
	}
	msg(d.app, "run")
}
