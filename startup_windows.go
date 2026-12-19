package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/lxn/win"
	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

const appName = "TailVoiceBridge"
const className = "TailVoiceBridge.Desktop"
const runKey = `Software\Microsoft\Windows\CurrentVersion\Run`

func wide(s string) *uint16 { p, _ := windows.UTF16PtrFromString(s); return p }
func fatal(err error) {
	win.MessageBox(0, wide(err.Error()), wide(appName), win.MB_ICONERROR)
	os.Exit(1)
}

// Keep the mutex handle for the lifetime of the process, including tray mode.
func singleInstance() bool {
	_, err := windows.CreateMutex(nil, false, wide(`Local\TailVoiceBridge.Desktop`))
	if errors.Is(err, windows.ERROR_ALREADY_EXISTS) {
		if hwnd := win.FindWindow(wide(className), nil); hwnd != 0 {
			win.ShowWindow(hwnd, win.SW_RESTORE)
			win.SetForegroundWindow(hwnd)
		}
		return false
	}
	must(err)
	return true
}

func startupEnabled() bool {
	k, err := registry.OpenKey(registry.CURRENT_USER, runKey, registry.QUERY_VALUE)
	if err != nil {
		return false
	}
	defer k.Close()
	_, _, err = k.GetStringValue(appName)
	return err == nil
}
func setStartup(command string, enabled bool) error {
	k, _, err := registry.CreateKey(registry.CURRENT_USER, runKey, registry.SET_VALUE)
	if err != nil {
		return err
	}
	defer k.Close()
	if !enabled {
		return k.DeleteValue(appName)
	}
	if len(windows.StringToUTF16(command)) > 260 {
		return errors.New("启动命令过长，请将程序移到较短的目录")
	}
	return k.SetStringValue(appName, command)
}

// Reuse a private route only. Never enable Serve or Funnel automatically.
func detectServe() (string, error) {
	cli := filepath.Join(os.Getenv("ProgramFiles"), "Tailscale", "tailscale.exe")
	if _, err := os.Stat(cli); os.IsNotExist(err) {
		return "", nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, cli, "serve", "status", "--json")
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	data, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("无法检查 Tailscale，请检查服务或使用 -lan：%w", err)
	}
	return serveDomain(data)
}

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
