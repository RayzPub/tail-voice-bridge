//go:build darwin

package main

import (
	"testing"
	"time"
	"unsafe"
)

func TestMacAudioStructLayouts(t *testing.T) {
	if got := unsafe.Sizeof(audioObjectPropertyAddress{}); got != 12 {
		t.Fatalf("audioObjectPropertyAddress size = %d, want 12", got)
	}
	if got := unsafe.Sizeof(audioStreamBasicDescription{}); got != 40 {
		t.Fatalf("audioStreamBasicDescription size = %d, want 40", got)
	}
}

func TestMacAudioEnumerationAndSilenceQueue(t *testing.T) {
	if !audioOutputSupported() {
		t.Fatal("expected CoreAudio / AudioToolbox support on macOS")
	}
	devs := listAudioDevices()
	t.Logf("detected %d macOS CoreAudio output device(s):", len(devs))
	for _, d := range devs {
		t.Logf("  [%s] %s (virtual=%v)", d.ID, d.Name, d.Virtual)
	}
	if len(devs) == 0 {
		t.Skip("no macOS output audio devices present")
	}
	// Exercise AudioQueueNewOutput + CurrentDevice + Allocate + Enqueue + Start + Callback + Stop + Dispose
	// with pure silence (all zeros) against the best device (preferring virtual if installed).
	target := selectAudioDevice(devs, "")
	if target.ID == "" {
		target = devs[0]
	}
	sink, opened, err := openMacAudioQueue(target, 48000, 1)
	if err != nil {
		t.Fatalf("openMacAudioQueue(%q) failed: %v", target.Name, err)
	}
	defer sink.Close()
	t.Logf("opened AudioQueue on [%s] %s (virtual=%v)", opened.ID, opened.Name, opened.Virtual)
	silence := make([]byte, 960) // 10ms @ 48kHz mono 16-bit PCM
	for i := 0; i < 20; i++ {
		if err := sink.WritePCM(silence); err != nil {
			t.Fatalf("WritePCM(%d) failed: %v", i, err)
		}
		time.Sleep(10 * time.Millisecond)
	}
	time.Sleep(150 * time.Millisecond)
	cbCount := sink.callbacks.Load()
	t.Logf("AudioQueue enqueued=%d callbacks=%d lastStatus=%d", sink.enqueued.Load(), cbCount, sink.lastStatus.Load())
	if cbCount == 0 {
		t.Fatal("expected AudioQueue output callback to recycle played buffers")
	}
	if err := sink.Close(); err != nil {
		t.Fatalf("Close failed: %v", err)
	}
}
