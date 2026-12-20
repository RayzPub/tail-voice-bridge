//go:build windows

package main

import (
	"testing"
	"time"
	"unsafe"
)

func TestWinAudioStructLayouts(t *testing.T) {
	if got := unsafe.Sizeof(waveOutCapsW{}); got != 84 {
		t.Fatalf("waveOutCapsW size = %d, want 84", got)
	}
	if got := unsafe.Sizeof(waveHdr{}); got != 48 {
		t.Fatalf("waveHdr size = %d, want 48", got)
	}
	if got := cleanWinMMDeviceName("CABLE Input (VB-Audio Virtual C"); got != "CABLE Input (VB-Audio Virtual C)" {
		t.Fatalf("cleanWinMMDeviceName = %q", got)
	}
	if got := cleanWinMMDeviceName("Speakers (Realtek Audio)"); got != "Speakers (Realtek Audio)" {
		t.Fatalf("cleanWinMMDeviceName = %q", got)
	}
}

func TestWinAudioDeviceEnumerationAndSilenceStream(t *testing.T) {
	devs := listAudioDevices()
	t.Logf("detected %d Windows waveOut device(s):", len(devs))
	for _, d := range devs {
		t.Logf("  [%s] %s (virtual=%v)", d.ID, d.Name, d.Virtual)
	}
	if len(devs) == 0 {
		t.Skip("no Windows waveOut devices available in this environment")
	}
	chosen := selectAudioDevice(devs, "")
	if chosen.ID == "" {
		t.Skip("no virtual audio cable installed in this environment")
	}
	// Write a brief silence packet (all zeros) so this test makes no audible noise
	// while exercising real winmm waveOutOpen / Prepare / Write / Unprepare / Close.
	sink, opened, err := openAudioSink(chosen.ID, 48000, 1)
	if err != nil {
		t.Fatalf("openAudioSink(%q) failed: %v", chosen.Name, err)
	}
	defer sink.Close()
	t.Logf("opened sink on [%s] %s (virtual=%v)", opened.ID, opened.Name, opened.Virtual)
	silence := make([]byte, 1920) // 20ms @ 48kHz mono 16-bit PCM
	for i := 0; i < 4; i++ {
		if err := sink.WritePCM(silence); err != nil {
			t.Fatalf("WritePCM(%d) failed: %v", i, err)
		}
	}
	time.Sleep(80 * time.Millisecond)
	if err := sink.Close(); err != nil {
		t.Fatalf("Close failed: %v", err)
	}
}
