package main

import (
	"bytes"
	"fmt"
	"image/png"
	"os"
	"runtime"
	"time"
	"unsafe"

	"github.com/lxn/win"
	"github.com/skip2/go-qrcode"
	"golang.org/x/sys/windows"
)

const (
	trayMessage = win.WM_APP + 10
	showID      = 101 + iota
	pauseID
	resetID
	startID
	trayCheckID
	exitID
	nextID
)

type desktop struct {
	float                                                        winPreview
	b                                                            *bridge
	host                                                         int
	hosts                                                        []string
	port                                                         int
	fingerprint, command, qrText                                 string
	hwnd, status, qr, pin, details, address, pause, reset, start win.HWND
	audioLabel, audioHint                                        win.HWND
	tray                                                         win.NOTIFYICONDATA
	trayReady                                                    bool
	trayCheck                                                    win.HWND
	keepRunning                                                  bool
	taskbar                                                      uint32
	dpi                                                          int32
	labels                                                       map[win.HWND]string
	fonts                                                        map[int32]win.HFONT
}

func (d *desktop) px(n int32) int32 { return (n*d.dpi + 48) / 96 }
func (d *desktop) font(size int32) win.HFONT {
	if f := d.fonts[size]; f != 0 {
		return f
	}
	lf := win.LOGFONT{LfHeight: -d.px(size), LfWeight: 400, LfQuality: 5, LfCharSet: 1}
	if size >= 18 {
		lf.LfWeight = 600
	}
	copy(lf.LfFaceName[:], windows.StringToUTF16("Microsoft YaHei UI"))
	f := win.CreateFontIndirect(&lf)
	d.fonts[size] = f
	return f
}
func (d *desktop) control(class, text string, id win.HMENU, style uint32, x, y, w, h, size int32) win.HWND {
	c := win.CreateWindowEx(0, wide(class), wide(text), win.WS_CHILD|win.WS_VISIBLE|style, d.px(x), d.px(y), d.px(w), d.px(h), d.hwnd, id, win.GetModuleHandle(nil), nil)
	if c == 0 {
		fatal(fmt.Errorf("无法创建控件 %s", class))
	}
	win.SendMessage(c, win.WM_SETFONT, uintptr(d.font(size)), 1)
	return c
}
func (d *desktop) label(y, h, size int32) win.HWND {
	return d.control("STATIC", "", 0, win.SS_CENTER|win.SS_NOPREFIX, 16, y, 428, h, size)
}
func (d *desktop) text(c win.HWND, s string) {
	if d.labels[c] == s {
		return
	}
	d.labels[c] = s
	user.NewProc("SetWindowTextW").Call(uintptr(c), uintptr(unsafe.Pointer(wide(s))))
}
func (d *desktop) button(id win.HMENU, title string, x, y, w int32) win.HWND {
	return d.control("BUTTON", title, id, win.WS_TABSTOP, x, y, w, 36, 14)
}

func (d *desktop) controls() {
	d.text(d.label(16, 34, 23), appName)
	d.status = d.label(55, 25, 15)
	d.qr = d.control("STATIC", "", 0, win.SS_BITMAP|win.SS_CENTERIMAGE, 120, 84, 220, 220, 14)
	d.pin = d.label(310, 36, 20)
	d.address = d.label(352, 40, 14)
	d.details = d.label(394, 48, 13)
	d.pause = d.button(pauseID, "暂停输入", 22, 442, 201)
	d.reset = d.button(resetID, "刷新配对码", 237, 442, 201)
	d.trayCheck = d.control("BUTTON", "关闭或最小化时继续在系统托盘运行", trayCheckID, win.BS_AUTOCHECKBOX|win.WS_TABSTOP, 25, 488, 310, 26, 14)
	d.keepRunning = true
	if err := readPrivate(privatePath("tray-on-close"), &d.keepRunning); err != nil && !os.IsNotExist(err) {
		win.MessageBox(d.hwnd, wide("无法读取托盘设置，已恢复默认值。"), wide(appName), win.MB_ICONWARNING)
		d.keepRunning = true
	}
	if d.keepRunning {
		win.SendMessage(d.trayCheck, win.BM_SETCHECK, 1, 0)
	}
	d.start = d.control("BUTTON", "登录 Windows 时启动并隐藏到托盘", startID, win.BS_AUTOCHECKBOX|win.WS_TABSTOP, 25, 516, 310, 26, 14)
	if startupEnabled() {
		win.SendMessage(d.start, win.BM_SETCHECK, 1, 0)
	}
	if len(d.hosts) > 1 {
		d.button(nextID, "切换地址", 342, 495, 96)
	}
	d.audioLabel = d.control("STATIC", "", 0, win.SS_LEFT|win.SS_NOPREFIX, 25, 550, 412, 22, 13)
	d.audioHint = d.control("STATIC", "", 0, win.SS_LEFT|win.SS_NOPREFIX, 25, 574, 412, 34, 12)
	d.refresh()
}

func (d *desktop) syncAudioControls(st audioStatus) {
	if d.audioLabel == 0 {
		return
	}
	var label string
	switch {
	case st.Active:
		label = fmt.Sprintf("虚拟麦克风：● 串流中 %dkHz（%s）", st.SampleRate/1000, st.Device)
	case st.Virtual && st.Device != "":
		label = "虚拟麦克风：已就绪（" + st.Device + "）"
	default:
		label = "虚拟麦克风：未检测到虚拟声卡"
	}
	d.text(d.audioLabel, label)
	d.text(d.audioHint, st.Hint)
}

// SS_BITMAP takes ownership of neither the current nor the previous bitmap.
func (d *desktop) setQR(value string) {
	if value == d.qrText {
		return
	}
	d.qrText = value
	size := int(d.px(220))
	var bmp win.HBITMAP
	if value == "paired" {
		data, _ := assets.ReadFile("web/icon-192.png")
		img, err := png.Decode(bytes.NewReader(data))
		must(err)
		side := int(d.px(128))
		pixels := make([]uint32, side*side)
		for i := range pixels {
			r, g, b, _ := img.At((i%side)*192/side, (i/side)*192/side).RGBA()
			pixels[i] = (r>>8)<<16 | (g>>8)<<8 | b>>8
		}
		bmp = win.CreateBitmap(int32(side), int32(side), 1, 32, unsafe.Pointer(&pixels[0]))
	} else if value != "" {
		q, err := qrcode.New(value, qrcode.Medium)
		if err != nil {
			fatal(err)
		}
		modules := q.Bitmap()
		n := len(modules)
		scale := size / n
		pad := (size - n*scale) / 2
		pixels := make([]uint32, size*size)
		for i := range pixels {
			x, y := i%size-pad, i/size-pad
			if x < 0 || y < 0 || x >= n*scale || y >= n*scale || !modules[y/scale][x/scale] {
				pixels[i] = 0x00ffffff
			}
		}
		bmp = win.CreateBitmap(int32(size), int32(size), 1, 32, unsafe.Pointer(&pixels[0]))
		if bmp == 0 {
			fatal(fmt.Errorf("无法生成配对二维码"))
		}
	}
	const stmSetImage = 0x0172
	old := win.SendMessage(d.qr, stmSetImage, win.IMAGE_BITMAP, uintptr(bmp))
	if old != 0 {
		win.DeleteObject(win.HGDIOBJ(old))
	}
}

func (d *desktop) refresh() {
	b := d.b
	b.Lock()
	paired, online, paused := b.session != "", b.active != nil, b.paused
	code, pin, deadline, storageErr := b.code, b.pin, b.deadline, b.storageErr
	audioSt := b.audioState()
	if b.attempts == 0 {
		pin = ""
	}
	b.Unlock()
	url := fmt.Sprintf("https://%s:%d/", d.hosts[d.host], d.port)
	mode := "局域网"
	if b.serve {
		mode = "Tailscale"
	}
	d.text(d.address, url)
	status := mode + "   ·   等待手机配对"
	info := "扫码并使用手机输入法"
	second := ""
	remaining := int(time.Until(deadline).Seconds())
	qr := ""
	switch {
	case paired:
		qr = "paired"
		status = mode + "   ·   已授权 1 台手机"
		info = "已配对，等待手机连接"
		if online {
			info = "手机已连接"
			if audioSt.Active {
				info = "手机已连接 · 语音串流中"
			}
		}
		if paused {
			info = "输入已暂停"
		}
		second = "授权已加密保存，重启后可自动重连"
	case remaining <= 0:
		info = "配对码已过期"
		second = "点击下方刷新按钮重新生成"
	default:
		qr = url + "#" + code
		if pin != "" {
			info = "配对码   " + pin
		} else if b.serve {
			info = "请扫码或刷新配对码"
		}
		second = fmt.Sprintf("扫码配对   ·   %d:%02d 后过期", remaining/60, remaining%60)
		if !b.serve {
			second = "SHA-256: " + d.fingerprint[:32] + "\r\n" + d.fingerprint[32:]
		}
	}
	if storageErr != nil {
		second = "无法保存授权，请检查本地存储权限"
	}
	d.setQR(qr)
	d.text(d.status, status)
	d.text(d.pin, info)
	d.text(d.details, second)
	if paired {
		d.text(d.reset, "撤销授权")
	} else {
		d.text(d.reset, "刷新配对码")
	}
	if paused {
		d.text(d.pause, "恢复输入")
	} else {
		d.text(d.pause, "暂停输入")
	}
	win.EnableWindow(d.pause, paired)
	d.syncAudioControls(audioSt)
}

func (d *desktop) hide() {
	if d.trayReady {
		win.ShowWindow(d.hwnd, win.SW_HIDE)
	} else {
		win.MessageBox(d.hwnd, wide("系统托盘不可用，请稍后重试。"), wide(appName), win.MB_ICONWARNING)
	}
}
func (d *desktop) show() {
	d.refresh()
	win.ShowWindow(d.hwnd, win.SW_RESTORE)
	win.SetForegroundWindow(d.hwnd)
}
func (d *desktop) action(id uintptr) {
	b := d.b
	var err error
	switch id {
	case showID:
		d.show()
	case pauseID:
		b.Lock()
		if b.session != "" {
			err = b.save(b.session, b.last, !b.paused)
			if err == nil {
				b.paused = !b.paused
				b.clearDraft()
				if b.paused {
					b.stopAudio()
				}
				b.storageErr = nil
			}
		}
		b.Unlock()
	case resetID:
		b.Lock()
		before := b.session
		b.Unlock()
		if before != "" && win.MessageBox(d.hwnd, wide("撤销后手机将断开，必须重新配对。继续吗？"), wide("撤销授权"), win.MB_YESNO|win.MB_DEFBUTTON2|win.MB_ICONWARNING) != win.IDYES {
			return
		}
		b.Lock()
		if before == b.session {
			err = b.revoke()
		}
		b.Unlock()
	case startID:
		enabled := win.SendMessage(d.start, win.BM_GETCHECK, 0, 0) == 1
		err = setStartup(d.command, enabled)
		if err != nil {
			var checked uintptr
			if startupEnabled() {
				checked = 1
			}
			win.SendMessage(d.start, win.BM_SETCHECK, checked, 0)
		}
	case nextID:
		d.host = (d.host + 1) % len(d.hosts)
	case trayCheckID:
		enabled := win.SendMessage(d.trayCheck, win.BM_GETCHECK, 0, 0) == 1
		err = writePrivate(privatePath("tray-on-close"), enabled)
		if err == nil {
			d.keepRunning = enabled
		} else {
			var previous uintptr
			if d.keepRunning {
				previous = 1
			}
			win.SendMessage(d.trayCheck, win.BM_SETCHECK, previous, 0)
		}
	case exitID:
		win.DestroyWindow(d.hwnd)
		return
	}
	if err != nil {
		win.MessageBox(d.hwnd, wide(err.Error()), wide(appName), win.MB_ICONERROR)
	}
	d.refresh()
}

func (d *desktop) menu() {
	m := win.CreatePopupMenu()
	defer win.DestroyMenu(m)
	appendItem := func(id, flags uintptr, text string) {
		user.NewProc("AppendMenuW").Call(uintptr(m), flags, id, uintptr(unsafe.Pointer(wide(text))))
	}
	d.b.Lock()
	paired, paused := d.b.session != "", d.b.paused
	d.b.Unlock()
	appendItem(showID, 0, "打开 TailVoiceBridge")
	if paired {
		label := "暂停输入"
		if paused {
			label = "恢复输入"
		}
		appendItem(pauseID, 0, label)
		appendItem(resetID, 0, "撤销手机授权…")
	}
	appendItem(0, win.MF_SEPARATOR, "")
	appendItem(exitID, 0, "退出")
	var p win.POINT
	win.GetCursorPos(&p)
	win.SetForegroundWindow(d.hwnd)
	id := win.TrackPopupMenu(m, win.TPM_RETURNCMD|win.TPM_RIGHTBUTTON, p.X, p.Y, 0, d.hwnd, nil)
	win.PostMessage(d.hwnd, win.WM_NULL, 0, 0)
	if id != 0 {
		d.action(uintptr(id))
	}
}
func (d *desktop) proc(hwnd win.HWND, msg uint32, w, l uintptr) uintptr {
	switch msg {
	case 0x312: // WM_HOTKEY
		if w == 1 && d.float.hot {
			d.float.release = time.Now().Add(1200 * time.Millisecond)
		}
		return 0
	case win.WM_COMMAND:
		if w>>16 == 0 {
			d.action(w & 0xffff)
		}
		return 0
	case win.WM_CLOSE:
		if d.keepRunning {
			d.hide()
		} else {
			win.DestroyWindow(hwnd)
		}
		return 0
	case win.WM_SYSCOMMAND:
		if d.keepRunning && w&0xfff0 == win.SC_MINIMIZE {
			d.hide()
			return 0
		}
	case win.WM_TIMER:
		if w == 2 {
			d.tickPreview()
			return 0
		}
		if !d.trayReady {
			d.trayReady = win.Shell_NotifyIcon(win.NIM_ADD, &d.tray)
		}
		if win.IsWindowVisible(hwnd) {
			d.refresh()
		}
		return 0
	case trayMessage:
		switch l {
		case win.WM_LBUTTONUP:
			d.show()
		case win.WM_RBUTTONUP:
			d.menu()
		}
		return 0
	case d.taskbar:
		d.trayReady = win.Shell_NotifyIcon(win.NIM_ADD, &d.tray)
		return 0
	case win.WM_DESTROY:
		d.b.stopAudio()
		if d.float.hot {
			user.NewProc("UnregisterHotKey").Call(uintptr(hwnd), 1)
		}
		win.Shell_NotifyIcon(win.NIM_DELETE, &d.tray)
		win.PostQuitMessage(0)
		return 0
	}
	return win.DefWindowProc(hwnd, msg, w, l)
}

func runDesktop(b *bridge, hosts []string, port int, fingerprint string, background bool, args []string) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	user.NewProc("SetProcessDPIAware").Call()
	d := &desktop{b: b, hosts: hosts, port: port, fingerprint: fingerprint, command: windows.ComposeCommandLine(args), labels: map[win.HWND]string{}, fonts: map[int32]win.HFONT{}}
	d.taskbar = win.RegisterWindowMessage(wide("TaskbarCreated"))
	dc := win.GetDC(0)
	d.dpi = win.GetDeviceCaps(dc, win.LOGPIXELSX)
	win.ReleaseDC(0, dc)
	icon, _ := assets.ReadFile("web/icon-192.png")
	h, _, _ := user.NewProc("CreateIconFromResourceEx").Call(uintptr(unsafe.Pointer(&icon[0])), uintptr(len(icon)), 1, 0x30000, 32, 32, 0)
	if h == 0 {
		h = uintptr(win.LoadIcon(0, win.MAKEINTRESOURCE(32512)))
	}
	inst := win.GetModuleHandle(nil)
	wc := win.WNDCLASSEX{HInstance: inst, LpszClassName: wide(className), LpfnWndProc: windows.NewCallback(d.proc), HIcon: win.HICON(h), HCursor: win.LoadCursor(0, win.MAKEINTRESOURCE(32512)), HbrBackground: win.GetSysColorBrush(win.COLOR_BTNFACE)}
	wc.CbSize = uint32(unsafe.Sizeof(wc))
	if win.RegisterClassEx(&wc) == 0 {
		fatal(fmt.Errorf("无法注册窗口"))
	}
	style := uint32(win.WS_CAPTION | win.WS_SYSMENU | win.WS_MINIMIZEBOX)
	rect := win.RECT{Right: d.px(460), Bottom: d.px(616)}
	user.NewProc("AdjustWindowRectEx").Call(uintptr(unsafe.Pointer(&rect)), uintptr(style), 0, 0)
	width, height := rect.Right-rect.Left, rect.Bottom-rect.Top
	d.hwnd = win.CreateWindowEx(0, wc.LpszClassName, wide(appName+"  ·  v0.7.0"), style, (win.GetSystemMetrics(0)-width)/2, (win.GetSystemMetrics(1)-height)/2, width, height, 0, 0, inst, nil)
	if d.hwnd == 0 {
		fatal(fmt.Errorf("无法创建桌面窗口"))
	}
	d.controls()
	d.tray = win.NOTIFYICONDATA{HWnd: d.hwnd, UID: 1, UFlags: win.NIF_MESSAGE | win.NIF_ICON | win.NIF_TIP, UCallbackMessage: trayMessage, HIcon: win.HICON(h)}
	d.tray.CbSize = uint32(unsafe.Sizeof(d.tray))
	copy(d.tray.SzTip[:], windows.StringToUTF16(appName+" · 点击管理手机连接"))
	d.trayReady = win.Shell_NotifyIcon(win.NIM_ADD, &d.tray)
	win.SetTimer(d.hwnd, 1, 1000, 0)
	win.SetTimer(d.hwnd, 2, 80, 0)
	b.Lock()
	paired := b.session != ""
	b.Unlock()
	if !background || !paired || !d.trayReady {
		d.show()
	}
	var msg win.MSG
	for win.GetMessage(&msg, 0, 0, 0) > 0 {
		if !win.IsDialogMessage(d.hwnd, &msg) {
			win.TranslateMessage(&msg)
			win.DispatchMessage(&msg)
		}
	}
}
