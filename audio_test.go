package main

import (
	"bytes"
	"crypto/tls"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

type fakeAudioSink struct {
	mu     sync.Mutex
	chunks [][]byte
	closed bool
}

func (f *fakeAudioSink) WritePCM(pcm []byte) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	cp := make([]byte, len(pcm))
	copy(cp, pcm)
	f.chunks = append(f.chunks, cp)
	return nil
}

func (f *fakeAudioSink) Close() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.closed = true
	return nil
}

func TestVirtualDeviceAutoSelection(t *testing.T) {
	devs := []audioDevice{
		{ID: "0", Name: "头戴式耳机 (Jabra EVOLVE 20 MS)", Virtual: false},
		{ID: "1", Name: "CABLE In 16ch (VB-Audio Virtual)", Virtual: true},
		{ID: "2", Name: "CABLE Input (VB-Audio Virtual Cable)", Virtual: true},
		{ID: "3", Name: "LG HDR 4K (NVIDIA High Definition Audio)", Virtual: false},
	}
	got := selectAudioDevice(devs, "")
	if got.ID != "2" {
		t.Fatalf("expected CABLE Input (id=2), got %+v", got)
	}
	// Physical devices must never be selected, even if explicitly preferred.
	got = selectAudioDevice(devs, "0")
	if got.ID != "2" {
		t.Fatalf("expected physical device preference to be ignored, got %+v", got)
	}
	// Another virtual device preference is honored.
	got = selectAudioDevice(devs, "1")
	if got.ID != "1" {
		t.Fatalf("expected virtual preferred device id=1, got %+v", got)
	}
	// Without any virtual loopback cable, even a VM speaker named "Virtual Sound Device" must not be selected.
	physicalOnly := []audioDevice{
		{ID: "0", Name: "Speakers (Realtek Audio)", Virtual: false},
		{ID: "1", Name: "LG HDR 4K (NVIDIA High Definition Audio)", Virtual: false},
		{ID: "2", Name: "Apple Virtual Sound Device", Virtual: false},
	}
	if got := selectAudioDevice(physicalOnly, ""); got.ID != "" || got.Virtual {
		t.Fatalf("expected empty device when no virtual mic exists, got %+v", got)
	}
	// macOS BlackHole 2ch is auto-selected over BlackHole 16ch and physical speakers.
	macDevs := []audioDevice{
		{ID: "speaker", Name: "MacBook Pro Speakers", Virtual: false},
		{ID: "bh16", Name: "BlackHole 16ch", Virtual: true},
		{ID: "bh2", Name: "BlackHole 2ch", Virtual: true},
	}
	if got := selectAudioDevice(macDevs, ""); got.ID != "bh2" {
		t.Fatalf("expected BlackHole 2ch, got %+v", got)
	}
}

func TestAudioRejectsWithoutVirtualMic(t *testing.T) {
	opened := false
	ab := &audioBridge{
		supportedFn: func() bool { return true },
		listDevicesFn: func() []audioDevice {
			return []audioDevice{{ID: "0", Name: "Speakers", Virtual: false}}
		},
		openSinkFn: func(deviceID string, sampleRate, channels int) (audioSink, audioDevice, error) {
			opened = true
			return &fakeAudioSink{}, audioDevice{}, nil
		},
	}
	if err := ab.start(48000, 1); err == nil || !strings.Contains(err.Error(), "未检测到虚拟麦克风") {
		t.Fatalf("expected missing virtual mic error, got %v", err)
	}
	if opened {
		t.Fatal("must never open physical speakers when virtual mic is absent")
	}
	st := ab.status()
	if st.Virtual || st.Active || !strings.Contains(st.Hint, "未检测到虚拟麦克风") {
		t.Fatalf("unexpected status without virtual mic: %+v", st)
	}
}

func TestAudioWebSocketStreaming(t *testing.T) {
	var mu sync.Mutex
	var sinks []*fakeAudioSink
	devs := []audioDevice{
		{ID: "0", Name: "Speakers", Virtual: false},
		{ID: "1", Name: "CABLE Input (VB-Audio Virtual Cable)", Virtual: true},
		{ID: "2", Name: "VoiceMeeter Input (VB-Audio)", Virtual: true},
	}
	ab := &audioBridge{
		supportedFn:   func() bool { return true },
		listDevicesFn: func() []audioDevice { return devs },
		openSinkFn: func(deviceID string, sampleRate, channels int) (audioSink, audioDevice, error) {
			mu.Lock()
			defer mu.Unlock()
			s := &fakeAudioSink{}
			sinks = append(sinks, s)
			return s, selectAudioDevice(devs, deviceID), nil
		},
	}
	b := &bridge{audio: ab}
	b.reset()

	mux := site("phone")
	mux.HandleFunc("GET /ws", b.socket)
	srv := httptest.NewTLSServer(mux)
	defer srv.Close()

	// Ensure /audio-worklet.js is served properly.
	resp, err := srv.Client().Get(srv.URL + "/audio-worklet.js")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || !strings.Contains(resp.Header.Get("Content-Type"), "javascript") {
		t.Fatalf("unexpected worklet response: %d %q", resp.StatusCode, resp.Header.Get("Content-Type"))
	}

	dial := websocket.Dialer{TLSClientConfig: &tls.Config{RootCAs: srv.Client().Transport.(*http.Transport).TLSClientConfig.RootCAs}}
	wsURL := "wss" + strings.TrimPrefix(srv.URL, "https") + "/ws"
	c, _, err := dial.Dial(wsURL, http.Header{"Origin": {srv.URL}})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	c.SetReadDeadline(time.Now().Add(3 * time.Second))

	type ackMsg struct {
		Type  string      `json:"type"`
		Error string      `json:"error"`
		Audio audioStatus `json:"audio"`
	}
	exchange := func(m message) ackMsg {
		t.Helper()
		if err := c.WriteJSON(m); err != nil {
			t.Fatal(err)
		}
		var a ackMsg
		if err := c.ReadJSON(&a); err != nil || a.Type != "ack" {
			t.Fatalf("ack failed: %v %+v", err, a)
		}
		return a
	}

	session := token()
	a := exchange(message{Type: "pair", Code: b.code, SessionID: session})
	if a.Error != "" || !a.Audio.Supported || !a.Audio.Virtual || a.Audio.DeviceID != "1" {
		t.Fatalf("unexpected initial audio status: %+v", a)
	}

	// Start audio stream.
	a = exchange(message{Type: "audio_start", SessionID: session, SampleRate: 48000, Channels: 1})
	if a.Error != "" || !a.Audio.Active || a.Audio.SampleRate != 48000 {
		t.Fatalf("audio_start failed: %+v", a)
	}

	// Send binary PCM frames.
	frame1 := []byte{1, 2, 3, 4, 5, 6, 7, 8}
	frame2 := []byte{9, 10, 11, 12}
	if err := c.WriteMessage(websocket.BinaryMessage, frame1); err != nil {
		t.Fatal(err)
	}
	if err := c.WriteMessage(websocket.BinaryMessage, frame2); err != nil {
		t.Fatal(err)
	}

	// Attempting to switch to a physical speaker must be rejected.
	a = exchange(message{Type: "audio_device", SessionID: session, DeviceID: "0"})
	if a.Error == "" || a.Audio.DeviceID != "1" {
		t.Fatalf("expected physical speaker switch rejection, got %+v", a)
	}

	// Switch to another virtual output device seamlessly mid-stream.
	a = exchange(message{Type: "audio_device", SessionID: session, DeviceID: "2"})
	if a.Error != "" || a.Audio.DeviceID != "2" || !a.Audio.Active {
		t.Fatalf("audio_device switch failed: %+v", a)
	}
	mu.Lock()
	if len(sinks) != 2 || !sinks[0].closed {
		t.Fatalf("expected first sink closed and second opened, got %d sinks", len(sinks))
	}
	if len(sinks[0].chunks) != 2 || !bytes.Equal(sinks[0].chunks[0], frame1) || !bytes.Equal(sinks[0].chunks[1], frame2) {
		t.Fatalf("unexpected PCM chunks on sink 0: %+v", sinks[0].chunks)
	}
	mu.Unlock()

	// Send a frame to the newly selected sink.
	frame3 := []byte{20, 21, 22, 23}
	if err := c.WriteMessage(websocket.BinaryMessage, frame3); err != nil {
		t.Fatal(err)
	}

	// Stop audio stream.
	a = exchange(message{Type: "audio_stop", SessionID: session})
	if a.Error != "" || a.Audio.Active {
		t.Fatalf("audio_stop failed: %+v", a)
	}
	mu.Lock()
	if !sinks[1].closed || len(sinks[1].chunks) != 1 || !bytes.Equal(sinks[1].chunks[0], frame3) {
		t.Fatalf("unexpected sink 1 state: closed=%v chunks=%v", sinks[1].closed, sinks[1].chunks)
	}
	mu.Unlock()

	// Paused bridge must reject audio_start.
	b.Lock()
	b.paused = true
	b.Unlock()
	a = exchange(message{Type: "audio_start", SessionID: session, SampleRate: 48000, Channels: 1})
	if a.Error == "" || a.Audio.Active {
		t.Fatalf("expected paused rejection, got %+v", a)
	}
}
