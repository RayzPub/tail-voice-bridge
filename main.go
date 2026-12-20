package main

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"math/big"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"
)

//go:embed web/*
var assets embed.FS

type target struct{ ID, Name string }

func serveDomain(data []byte) (string, error) {
	var cfg struct {
		Web map[string]struct {
			Handlers map[string]struct{ Proxy string }
		}
		AllowFunnel map[string]bool
	}
	if err := json.Unmarshal(data, &cfg); err != nil {
		return "", err
	}
	for host, route := range cfg.Web {
		if !strings.HasSuffix(host, ".ts.net:9445") || route.Handlers["/"].Proxy != "http://127.0.0.1:18765" {
			continue
		}
		if cfg.AllowFunnel[host] {
			return "", errors.New("检测到公网 Funnel，请先关闭 9445 端口的公网访问")
		}
		return strings.TrimSuffix(host, ":9445"), nil
	}
	return "", nil
}

func token() string { b := make([]byte, 32); rand.Read(b); return hex.EncodeToString(b) }

type bridge struct {
	sync.Mutex
	audio                  *audioBridge
	auto                   *automatic
	code, session, preview string
	draftID, requestID     string
	edit                   *inlineEdit
	candidate              *inlineEdit
	blocked, inlineRequest bool
	hint                   string
	origin, destination    target
	requestUntil           time.Time
	deadline               time.Time
	last                   int64
	active                 *websocket.Conn
	bound                  target
	serve                  bool
	pin                    string
	attempts               int
	store                  string
	paused                 bool
	storageErr             error
}

func (b *bridge) audioEngine() *audioBridge {
	if b.audio == nil {
		b.audio = newAudioBridge()
	}
	return b.audio
}

func (b *bridge) stopAudio() {
	if b.audio != nil {
		b.audio.stop()
	}
}

func (b *bridge) audioState() audioStatus {
	return b.audioEngine().status()
}

func (b *bridge) setAudioDevice(deviceID string) error {
	if err := b.audioEngine().setPreferred(deviceID); err != nil {
		return err
	}
	if b.store != "" {
		return writePrivate(privatePath("audio-device"), deviceID)
	}
	return nil
}

func (b *bridge) restoreAudioDevice() {
	if b.store == "" {
		return
	}
	var saved string
	if err := readPrivate(privatePath("audio-device"), &saved); err == nil && saved != "" {
		_ = b.audioEngine().setPreferred(saved)
	}
}

func (b *bridge) reset() {
	if b.active != nil {
		b.active.Close()
	}
	b.active = nil
	b.bound = target{}
	b.session = ""
	b.clearDraft()
	b.stopAudio()
	b.last = 0
	b.paused = false
	b.storageErr = nil
	b.code = token()
	if b.serve {
		n, err := rand.Int(rand.Reader, big.NewInt(100000000))
		must(err)
		b.pin = fmt.Sprintf("%08d", n.Int64())
		b.attempts = 5
	}
	b.deadline = time.Now().Add(5 * time.Minute)
}

type message struct {
	Stream                                   bool
	Auto                                     bool
	Inline                                   bool
	DraftID, RequestID                       string
	Type, Code, SessionID, Text, Target, Key string
	Sequence                                 int64
	PressEnter, Confirm                      bool
	SampleRate, Channels                     int
	DeviceID                                 string
}

func (b *bridge) pair(m message) bool {
	if m.Type != "pair" || len(m.SessionID) != 64 {
		return false
	}
	if _, err := hex.DecodeString(m.SessionID); err != nil {
		return false
	}
	if b.session != "" {
		return b.session == m.SessionID
	}
	if b.code == "" || time.Now().After(b.deadline) {
		return false
	}
	if m.Code != b.code {
		if !b.serve || len(m.Code) != 8 || b.attempts < 1 {
			return false
		}
		b.attempts--
		if m.Code != b.pin {
			return false
		}
	}
	if err := b.save(m.SessionID, 0, false); err != nil {
		b.storageErr = err
		return false
	}
	b.storageErr = nil
	b.pin = ""
	b.code = ""
	b.session = m.SessionID
	return true
}

func (b *bridge) handle(m message, t target, send func(target, message) error) string {
	if m.SessionID != b.session || b.session == "" {
		return "会话失效"
	}
	if m.Type == "heartbeat" {
		b.pollAutomatic(t, m, time.Now())
		return ""
	}
	if m.Sequence <= b.last {
		return "已忽略重复或过期消息"
	}
	b.last = m.Sequence
	switch m.Type {
	case "cancel":
		b.clearDraft()
	case "update":
		if b.blocked {
			return conflict
		}
		if b.paused || (m.Text == "" && !m.Inline) || strings.IndexFunc(m.Text, func(r rune) bool { return r < 32 && r != '\n' && r != '\t' || r == 127 }) >= 0 {
			if b.edit != nil || b.streaming() {
				return b.interrupt()
			}
			b.clearDraft()
			return "草稿已暂停或含不支持的字符"
		}
		if m.Auto {
			if err := b.beginAutomatic(t, m); err != "" {
				return err
			}
		}
		if b.draftID == "" {
			b.origin = t
		}
		b.hint = ""
		b.dropCandidate()
		b.inlineRequest = m.Inline
		b.draftID = m.DraftID
		b.requestID = ""
		b.preview = m.Text
		if b.edit != nil {
			return b.syncInline(t, m.Text)
		}
		if b.streaming() {
			return b.appendStream(t, send)
		}
		b.scheduleAutomatic(t, time.Now())
	case "approve":
		if b.requestID == "" || m.RequestID != b.requestID || m.DraftID != b.draftID || time.Now().After(b.requestUntil) {
			return "草稿已变化或确认超时，请重新插入"
		}
		b.requestID = ""
		if b.destination != t || t.ID == "" || b.paused || b.blocked {
			b.disarm()
			b.dropCandidate()
			return "窗口已变化或暂停，未插入"
		}
		if b.edit != nil {
			if err := b.syncInline(t, b.preview); err != "" {
				return err
			}
			b.clearDraft()
			return ""
		}
		if b.candidate != nil {
			b.edit, b.candidate = b.candidate, nil
			if strings.ContainsAny(b.preview, "\n\t") {
				if !b.edit.sync(t, "") {
					return b.interrupt()
				}
				b.stopInline()
			} else {
				return b.syncInline(t, b.preview)
			}
		}
		if b.preview == "" {
			return "此应用仅支持整段插入，请先口述再按快捷键"
		}
		if b.auto != nil && (t != b.auto.window || !b.auto.focused()) {
			b.disarm()
			return "焦点已变化，未插入"
		}
		if err := b.save(b.session, b.last, false); err != nil {
			return "无法保存序号，未插入"
		}
		if err := send(t, message{Type: "commit", Text: b.preview, Target: t.ID, Confirm: true}); err != nil {
			return err.Error()
		}
		if b.auto != nil {
			b.preview, b.draftID = "", ""
			b.hint = autoHint
		} else {
			b.clearDraft()
		}
	case "release":
		b.bound = target{}
	case "bind":
		if t.ID == "" || t.ID != m.Target {
			return "窗口已变化，请重新锁定"
		}
		b.bound = t
	case "key", "commit":
		if b.paused {
			return "电脑已暂停输入，请在托盘恢复"
		}
		if b.bound.ID != "" && t.ID != b.bound.ID {
			return "焦点已变化，请切回锁定窗口"
		}
		if t.ID == "" || m.Target != t.ID {
			return "窗口已变化，未发送。请核对电脑光标后重试"
		}
		if m.Type == "commit" {
			if m.Text == "" || strings.IndexFunc(m.Text, func(r rune) bool { return r < 32 && r != '\n' && r != '\t' || r == 127 }) >= 0 {
				return "文本为空或包含不支持的控制字符"
			}
			if (m.PressEnter || strings.ContainsAny(m.Text, "\n\t")) && !m.Confirm {
				return "请确认换行、制表符或回车风险"
			}
		} else if keys[m.Key] == 0 || (m.Key == "Enter" || m.Key == "Ctrl+C") && !m.Confirm {
			return "按键未授权"
		}
		// Reserve the sequence before the irreversible input event.
		if err := b.save(b.session, b.last, false); err != nil {
			b.storageErr = err
			return "授权记录写入失败，未执行输入"
		}
		b.storageErr = nil
		if err := send(t, m); err != nil {
			return err.Error()
		}
		if m.Type == "commit" {
			b.clearDraft()
		}
	default:
		return "未知消息"
	}
	return ""
}

// Keep older cached pages from starting automatic input. Each phone action
// authorizes either one text insertion or one Enter, never both.
func (b *bridge) handlePhone(m message, t target, send func(target, message) error) string {
	switch m.Type {
	case "heartbeat":
	case "audio_start":
		if m.SessionID != b.session || b.session == "" {
			return "会话失效"
		}
		if b.paused {
			return "电脑已暂停输入，请在托盘恢复"
		}
		if err := b.audioEngine().start(m.SampleRate, m.Channels); err != nil {
			return err.Error()
		}
		return ""
	case "audio_stop":
		if m.SessionID != b.session || b.session == "" {
			return "会话失效"
		}
		b.stopAudio()
		return ""
	case "audio_device":
		if m.SessionID != b.session || b.session == "" {
			return "会话失效"
		}
		if err := b.setAudioDevice(m.DeviceID); err != nil {
			return err.Error()
		}
		return ""
	case "commit":
		if !m.Confirm || m.PressEnter || m.Key != "" {
			return "请在手机上单独确认发送文字"
		}
	case "key":
		if !m.Confirm || m.Key != "Enter" || m.PressEnter || m.Text != "" {
			return "请在手机上单独确认 Enter"
		}
	default:
		return "请刷新手机页面"
	}
	return b.handle(m, t, send)
}

func (b *bridge) socket(w http.ResponseWriter, r *http.Request) {
	up := websocket.Upgrader{CheckOrigin: func(r *http.Request) bool { return r.Header.Get("Origin") == "https://"+r.Host }}
	c, err := up.Upgrade(w, r, nil)
	if err != nil {
		return
	}
	defer c.Close()
	c.SetReadLimit(256 << 10)
	defer func() {
		b.Lock()
		defer b.Unlock()
		if b.active == c {
			b.active = nil
			b.clearDraft()
			b.stopAudio()
		}
	}()
	for first := true; ; first = false {
		timeout := 12 * time.Second
		if first {
			timeout = 6 * time.Second
		}
		c.SetReadDeadline(time.Now().Add(timeout))
		msgType, payload, err := c.ReadMessage()
		if err != nil {
			return
		}
		if msgType == websocket.BinaryMessage {
			if first {
				return
			}
			b.Lock()
			active := b.active == c && !b.paused && b.session != ""
			eng := b.audio
			b.Unlock()
			if active && eng != nil {
				_ = eng.write(payload)
			}
			continue
		}
		var m message
		if json.Unmarshal(payload, &m) != nil {
			return
		}
		b.Lock()
		result := ""
		if first {
			if !b.pair(m) {
				code := 4003
				if b.storageErr != nil {
					code = 4010
				}
				b.Unlock()
				c.WriteControl(websocket.CloseMessage, websocket.FormatCloseMessage(code, "pair"), time.Now().Add(time.Second))
				return
			}
			if b.active != nil {
				b.active.WriteControl(websocket.CloseMessage, websocket.FormatCloseMessage(4004, "replaced"), time.Now().Add(100*time.Millisecond))
				b.active.Close()
			}
			b.clearDraft()
			b.stopAudio()
			b.active = c
		} else if b.active != c {
			b.Unlock()
			return
		} else {
			result = b.handlePhone(m, foreground(), inject)
		}
		reply := map[string]any{
			"type":         "ack",
			"sequence":     m.Sequence,
			"last":         b.last,
			"error":        result,
			"current":      foreground(),
			"bound":        b.bound,
			"paused":       b.paused,
			"phoneConfirm": true,
			"audio":        b.audioState(),
		}
		b.Unlock()
		c.SetWriteDeadline(time.Now().Add(3 * time.Second))
		if c.WriteJSON(reply) != nil {
			return
		}
	}
}

func certificate(hosts []string) tls.Certificate {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	must(err)
	tpl := &x509.Certificate{
		SerialNumber: big.NewInt(time.Now().UnixNano()),
		Subject:      pkix.Name{CommonName: "TailVoiceBridge LAN"},
		NotBefore:    time.Now().Add(-time.Hour), NotAfter: time.Now().Add(30 * 24 * time.Hour),
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	for _, h := range hosts {
		tpl.IPAddresses = append(tpl.IPAddresses, net.ParseIP(h))
	}
	der, err := x509.CreateCertificate(rand.Reader, tpl, tpl, &key.PublicKey, key)
	must(err)
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}
}

func must(err error) {
	if err != nil {
		fatal(err)
	}
}

func site(page string) *http.ServeMux {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /", func(w http.ResponseWriter, r *http.Request) {
		file := r.URL.Path
		switch file {
		case "/":
			file = "/" + page + ".html"
		case "/app.js", "/audio-worklet.js", "/style.css", "/logo.svg":
		case "/sw.js", "/manifest.webmanifest", "/icon-180.png", "/icon-192.png", "/icon-512.png":
			if page != "phone" {
				http.NotFound(w, r)
				return
			}
		default:
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Security-Policy", "default-src 'self'; connect-src 'self' wss:; img-src 'self' data:; frame-ancestors 'none'; base-uri 'none'; form-action 'none'")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("Cache-Control", "no-store")
		if file == "/app.js" || file == "/audio-worklet.js" || file == "/sw.js" {
			w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
		}
		if file == "/manifest.webmanifest" {
			w.Header().Set("Content-Type", "application/manifest+json")
		}
		http.ServeFileFS(w, r, assets, "web"+file)
	})
	return mux
}

func server(m http.Handler) *http.Server {
	return &http.Server{Handler: m, ReadHeaderTimeout: 5 * time.Second, IdleTimeout: 30 * time.Second, WriteTimeout: 10 * time.Second, MaxHeaderBytes: 16384}
}

func localNetwork(ip net.IP) bool {
	v := ip.To4()
	return v != nil && (v.IsLoopback() || v.IsPrivate() || v[0] == 100 && v[1]&192 == 64)
}

func restrict(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		host, _, err := net.SplitHostPort(r.RemoteAddr)
		if err != nil || !localNetwork(net.ParseIP(host)) {
			http.Error(w, "Forbidden", http.StatusForbidden)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func main() {
	addr := flag.String("listen", ":8765", "HTTPS listen address")
	domain := flag.String("host", "", "DNS name for QR")
	chain := flag.String("cert", "", "TLS PEM certificate")
	key := flag.String("key", "", "TLS PEM key")
	background := flag.Bool("background", false, "start minimized to tray")
	lan := flag.Bool("lan", false, "use LAN instead of Tailscale auto-detection")
	servePort := flag.Int("serve-port", 0, "Tailscale Serve HTTPS port (requires loopback listen and -host)")
	flag.Parse()
	if !singleInstance() {
		return
	}
	if !*lan && *servePort == 0 && *addr == ":8765" && *domain == "" && *chain == "" && *key == "" {
		d, err := detectServe()
		must(err)
		if d != "" {
			*domain = d
			*servePort = 9445
			*addr = "127.0.0.1:18765"
		}
	}
	ln, err := net.Listen("tcp4", *addr)
	must(err)
	ip := ln.Addr().(*net.TCPAddr).IP
	if *servePort != 0 && (!ip.IsLoopback() || !strings.HasSuffix(*domain, ".ts.net") || *servePort < 1 || *servePort > 65535 || *chain != "" || *key != "") {
		fatal(fmt.Errorf("Serve requires a loopback listener, .ts.net host and valid port, without certificate flags"))
	}
	hosts := []string{}
	if ip.IsUnspecified() {
		addrs, err := net.InterfaceAddrs()
		must(err)
		for _, a := range addrs {
			v, _, _ := net.ParseCIDR(a.String())
			if localNetwork(v) && !v.IsLoopback() {
				hosts = append(hosts, v.String())
			}
		}
		sort.SliceStable(hosts, func(i, j int) bool {
			return strings.HasPrefix(hosts[i], "192.168.") && !strings.HasPrefix(hosts[j], "192.168.")
		})
	} else {
		hosts = append(hosts, ip.String())
	}
	if ip.IsUnspecified() {
		hosts = append(hosts, "127.0.0.1")
	}
	var cert tls.Certificate
	if *chain != "" || *key != "" {
		if *chain == "" || *key == "" {
			fatal(fmt.Errorf("请同时指定 -cert 和 -key"))
		}
		*chain, err = filepath.Abs(*chain)
		must(err)
		*key, err = filepath.Abs(*key)
		must(err)
		cert, err = tls.LoadX509KeyPair(*chain, *key)
		must(err)
	} else if *servePort == 0 {
		cert, err = localCertificate(hosts)
		must(err)
	}
	if *domain != "" {
		hosts = []string{*domain}
	}
	port := ln.Addr().(*net.TCPAddr).Port
	b := &bridge{serve: *servePort != 0}
	if b.serve {
		port = *servePort
	}
	b.reset()
	scope := fmt.Sprintf("lan-%d", port)
	if *domain != "" {
		scope = fmt.Sprintf("%s-%d", *domain, port)
	}
	b.store = privatePath(scope)
	must(b.restore())
	b.restoreAudioDevice()
	mobile := site("phone")
	mobile.HandleFunc("GET /ws", b.socket)
	go func() {
		if b.serve {
			expected := fmt.Sprintf("%s:%d", *domain, port)
			must(server(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Host != expected {
					http.Error(w, "Invalid host", http.StatusForbidden)
					return
				}
				mobile.ServeHTTP(w, r)
			})).Serve(ln))
			return
		}
		must(server(restrict(mobile)).Serve(tls.NewListener(ln, &tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS12})))
	}()
	fingerprint := ""
	if !b.serve {
		fingerprint = fmt.Sprintf("%X", sha256.Sum256(cert.Certificate[0]))
	}
	exe, err := os.Executable()
	must(err)
	startArgs := []string{exe, "-background", "-listen", *addr, "-host", *domain, "-serve-port", fmt.Sprint(*servePort)}
	if *servePort == 0 {
		startArgs = append(startArgs, "-lan")
	}
	if *chain != "" {
		startArgs = append(startArgs, "-cert", *chain, "-key", *key)
	}
	runDesktop(b, hosts, port, fingerprint, *background, startArgs)
}
