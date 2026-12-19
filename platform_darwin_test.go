package main

import (
	"os"
	"testing"
)

func TestMacFrameworks(t *testing.T) {
	defer pool()()
	for _, name := range []string{"NSApplication", "NSWindow", "NSStatusBar", "NSPasteboard"} {
		if cls(name) == 0 {
			t.Fatalf("%s unavailable", name)
		}
	}
	if os.Getenv("TVB_MAC_GUI_TEST") != "" {
		// Exercise the same background-thread path used by WebSocket handlers.
		result := make(chan target, 1)
		go func() { result <- foreground() }()
		if app := <-result; app.ID == "" || app.Name == "" {
			t.Fatal("no focused window detected")
		}
	}
}
