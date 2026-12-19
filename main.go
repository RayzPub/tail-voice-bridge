package main

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"embed"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"math/big"
	"net"
	"net/http"
	"os/exec"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"
	"github.com/skip2/go-qrcode"
)

//go:embed web/*
var assets embed.FS

func token() string { b := make([]byte, 32); rand.Read(b); return hex.EncodeToString(b) }

type bridge struct {
	sync.Mutex
	code, session, preview string
	deadline               time.Time
	last                   int64
	active                 *websocket.Conn
	bound                  target
	serve                  bool
	pin                    string
	attempts               int
}

func (b *bridge) reset() {
	if b.active != nil {
		b.active.Close()
	}
	b.active = nil
	b.bound = target{}
	b.session = ""
	b.preview = ""
	b.last = 0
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
	Type, Code, SessionID, Text, Target, Key string
	Sequence                                 int64
	PressEnter, Confirm                      bool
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
		return ""
	}
	if m.Sequence <= b.last {
		return "已忽略重复或过期消息"
	}
	b.last = m.Sequence
	switch m.Type {
	case "cancel":
		b.preview = ""
	case "update":
		b.preview = m.Text
	case "release":
		b.bound = target{}
	case "bind":
		if t.ID == "" || t.ID != m.Target {
			return "窗口已变化，请重新锁定"
		}
		b.bound = t
	case "key", "commit":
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
		if err := send(t, m); err != nil {
			return err.Error()
		}
		if m.Type == "commit" {
			b.preview = ""
		}
	default:
		return "未知消息"
	}
	return ""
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
			b.preview = ""
		}
	}()
	for first := true; ; first = false {
		timeout := 12 * time.Second
		if first {
			timeout = 6 * time.Second
		}
		c.SetReadDeadline(time.Now().Add(timeout))
		var m message
		if c.ReadJSON(&m) != nil {
			return
		}
		b.Lock()
		result := ""
		if first {
			if !b.pair(m) {
				b.Unlock()
				c.WriteControl(websocket.CloseMessage, websocket.FormatCloseMessage(4003, "pair"), time.Now().Add(time.Second))
				return
			}
			if b.active != nil {
				b.active.WriteControl(websocket.CloseMessage, websocket.FormatCloseMessage(4004, "replaced"), time.Now().Add(100*time.Millisecond))
				b.active.Close()
			}
			b.active = c
		} else if b.active != c {
			b.Unlock()
			return
		} else {
			result = b.handle(m, foreground(), inject)
		}
		reply := map[string]any{"type": "ack", "sequence": m.Sequence, "last": b.last, "error": result, "current": foreground(), "bound": b.bound}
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
	tpl := &x509.Certificate{SerialNumber: big.NewInt(time.Now().UnixNano()), NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(30 * 24 * time.Hour), ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}
	for _, h := range hosts {
		tpl.IPAddresses = append(tpl.IPAddresses, net.ParseIP(h))
	}
	der, err := x509.CreateCertificate(rand.Reader, tpl, tpl, &key.PublicKey, key)
	must(err)
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}
}

func must(err error) {
	if err != nil {
		log.Fatal(err)
	}
}

func site(page string) *http.ServeMux {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /", func(w http.ResponseWriter, r *http.Request) {
		file := r.URL.Path
		switch file {
		case "/":
			file = "/" + page + ".html"
		case "/app.js", "/style.css", "/logo.svg":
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
		if file == "/app.js" || file == "/sw.js" {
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
	open := flag.Bool("open", true, "open desktop dashboard")
	servePort := flag.Int("serve-port", 0, "Tailscale Serve HTTPS port (requires loopback listen and -host)")
	flag.Parse()
	ln, err := net.Listen("tcp4", *addr)
	must(err)
	ip := ln.Addr().(*net.TCPAddr).IP
	if *servePort != 0 && (!ip.IsLoopback() || !strings.HasSuffix(*domain, ".ts.net") || *servePort < 1 || *servePort > 65535 || *chain != "" || *key != "") {
		log.Fatal("Serve requires a loopback listener, .ts.net host and valid port, without certificate flags")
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
	cert := certificate(hosts)
	if *chain != "" || *key != "" {
		cert, err = tls.LoadX509KeyPair(*chain, *key)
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
	local, err := net.Listen("tcp4", "127.0.0.1:0")
	must(err)
	secret := token()
	desk := site("desktop")
	desk.HandleFunc("POST /manage", func(w http.ResponseWriter, r *http.Request) {
		if r.Host != local.Addr().String() || r.Header.Get("Authorization") != "Bearer "+secret {
			http.Error(w, "Forbidden", 403)
			return
		}
		b.Lock()
		defer b.Unlock()
		if r.URL.Query().Has("reset") {
			b.reset()
		}
		state := map[string]any{"hosts": hosts, "port": port, "fingerprint": fmt.Sprintf("%X", sha256.Sum256(cert.Certificate[0])), "paired": b.session != "", "online": b.active != nil, "preview": b.preview, "bound": b.bound, "expires": int(time.Until(b.deadline).Seconds())}
		if b.serve {
			state["serve"] = true
			delete(state, "fingerprint")
			if b.attempts > 0 && time.Now().Before(b.deadline) {
				state["pin"] = b.pin
			}
		}
		if b.code != "" && time.Now().Before(b.deadline) && r.URL.Query().Has("qr") {
			h := r.URL.Query().Get("qr")
			if h == "" {
				h = hosts[0]
			}
			for _, host := range hosts {
				if h == host {
					png, e := qrcode.Encode(fmt.Sprintf("https://%s:%d/#%s", h, port, b.code), qrcode.Medium, 400)
					if e == nil {
						state["qr"] = base64.StdEncoding.EncodeToString(png)
					}
					break
				}
			}
		}
		w.Header().Set("Cache-Control", "no-store")
		json.NewEncoder(w).Encode(state)
	})
	url := "http://" + local.Addr().String() + "/#" + secret
	fmt.Println("TailVoiceBridge | Close this console to stop.\nPrivate dashboard:", url)
	if *open {
		if err := exec.Command("rundll32.exe", "url.dll,FileProtocolHandler", url).Start(); err != nil {
			log.Print(err)
		}
	}
	must(server(desk).Serve(local))
}
