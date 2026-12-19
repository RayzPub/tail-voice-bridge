package main

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"time"

	"github.com/ebitengine/purego/objc"
)

const appName = "TailVoiceBridge"

func fatal(err error) {
	fmt.Fprintln(os.Stderr, err)
	if msg(cls("NSThread"), "isMainThread") != 0 {
		defer pool()()
		msg(cls("NSApplication"), "sharedApplication")
		alert(appName, err.Error(), "关闭", "")
	}
	os.Exit(1)
}

var instanceFile *os.File

func singleInstance() bool {
	path := privatePath("instance")
	must(os.MkdirAll(filepath.Dir(path), 0700))
	var err error
	instanceFile, err = os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0600)
	must(err)
	if err = syscall.Flock(int(instanceFile.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err == syscall.EWOULDBLOCK {
		return false
	}
	must(err)
	return true
}

func detectServe() (string, error) {
	for _, bin := range []string{"/opt/homebrew/bin/tailscale", "/usr/local/bin/tailscale", "/Applications/Tailscale.app/Contents/MacOS/Tailscale"} {
		if _, err := os.Stat(bin); err != nil {
			continue
		}
		ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
		defer cancel()
		data, err := exec.CommandContext(ctx, bin, "serve", "status", "--json").Output()
		if err != nil {
			return "", fmt.Errorf("无法读取 Tailscale Serve 配置。请检查 Tailscale 或使用 -lan：%w", err)
		}
		return serveDomain(data)
	}
	return "", nil
}

func loginService() objc.ID {
	if c := cls("SMAppService"); c != 0 {
		return msg(c, "mainAppService")
	}
	return 0
}
