package main

import (
	"encoding/binary"
	"errors"
	"runtime"
	"strings"
	"sync"
	"time"
)

const (
	defaultAudioSampleRate = 48000
	defaultAudioChannels   = 1
	minAudioSampleRate     = 8000
	maxAudioSampleRate     = 96000
	maxAudioFrameBytes     = 65536
)

type audioDevice struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Virtual bool   `json:"virtual"`
}

type audioStatus struct {
	Supported  bool          `json:"supported"`
	Active     bool          `json:"active"`
	Device     string        `json:"device"`
	DeviceID   string        `json:"deviceId"`
	Virtual    bool          `json:"virtual"`
	SampleRate int           `json:"sampleRate,omitempty"`
	Devices    []audioDevice `json:"devices,omitempty"`
	Hint       string        `json:"hint,omitempty"`
}

type audioSink interface {
	WritePCM(pcm []byte) error
	Close() error
}

type audioBridge struct {
	mu          sync.Mutex
	preferredID string
	sink        audioSink
	active      bool
	device      audioDevice
	sampleRate  int
	channels    int
	lastPacket  time.Time
	cachedAt    time.Time
	cachedDevs  []audioDevice

	openSinkFn    func(deviceID string, sampleRate, channels int) (audioSink, audioDevice, error)
	listDevicesFn func() []audioDevice
	supportedFn   func() bool
}

func newAudioBridge() *audioBridge {
	return &audioBridge{
		openSinkFn:    openAudioSink,
		listDevicesFn: listAudioDevices,
		supportedFn:   audioOutputSupported,
	}
}

func (a *audioBridge) supported() bool {
	if a == nil {
		return false
	}
	if a.supportedFn != nil {
		return a.supportedFn()
	}
	return audioOutputSupported()
}

func (a *audioBridge) listLocked(force bool) []audioDevice {
	if !force && time.Since(a.cachedAt) < 2*time.Second && a.cachedDevs != nil {
		return a.cachedDevs
	}
	fn := a.listDevicesFn
	if fn == nil {
		fn = listAudioDevices
	}
	devs := fn()
	a.cachedDevs = devs
	a.cachedAt = time.Now()
	return devs
}

func (a *audioBridge) devices(force bool) []audioDevice {
	if a == nil {
		return nil
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	devs := a.listLocked(force)
	out := make([]audioDevice, len(devs))
	copy(out, devs)
	return out
}

func (a *audioBridge) preferred() string {
	if a == nil {
		return ""
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.preferredID
}

func (a *audioBridge) setPreferred(deviceID string) error {
	if a == nil {
		return errors.New("当前系统不支持语音直传")
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	devs := a.listLocked(true)
	if deviceID != "" {
		found := false
		for _, d := range devs {
			if d.ID == deviceID && d.Virtual {
				found = true
				break
			}
		}
		if !found {
			return errors.New("所选设备不是有效的虚拟麦克风通道")
		}
	}
	a.preferredID = deviceID
	if !a.active {
		return nil
	}
	sr, ch := a.sampleRate, a.channels
	if a.sink != nil {
		_ = a.sink.Close()
		a.sink = nil
	}
	openFn := a.openSinkFn
	if openFn == nil {
		openFn = openAudioSink
	}
	target := selectAudioDevice(devs, deviceID)
	if target.ID == "" || !target.Virtual {
		a.active = false
		return errors.New(missingVirtualMicMessage())
	}
	sink, chosen, err := openFn(target.ID, sr, ch)
	if err != nil {
		a.active = false
		return err
	}
	a.sink = sink
	a.device = chosen
	return nil
}

func (a *audioBridge) start(sampleRate, channels int) error {
	if a == nil || !a.supported() {
		return errors.New("当前电脑端暂不支持语音流直传")
	}
	if sampleRate == 0 {
		sampleRate = defaultAudioSampleRate
	}
	if channels == 0 {
		channels = defaultAudioChannels
	}
	if sampleRate < minAudioSampleRate || sampleRate > maxAudioSampleRate {
		return errors.New("不支持的语音采样率")
	}
	if channels < 1 || channels > 2 {
		return errors.New("仅支持单声道或双声道语音流")
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.sink != nil {
		_ = a.sink.Close()
		a.sink = nil
		a.active = false
	}
	devs := a.listLocked(true)
	if len(devs) == 0 {
		return errors.New("电脑未检测到可用的音频输出设备")
	}
	target := selectAudioDevice(devs, a.preferredID)
	if target.ID == "" || !target.Virtual {
		return errors.New(missingVirtualMicMessage())
	}
	openFn := a.openSinkFn
	if openFn == nil {
		openFn = openAudioSink
	}
	sink, chosen, err := openFn(target.ID, sampleRate, channels)
	if err != nil {
		return err
	}
	a.sink = sink
	a.active = true
	a.device = chosen
	a.sampleRate = sampleRate
	a.channels = channels
	a.lastPacket = time.Now()
	return nil
}

func (a *audioBridge) write(pcm []byte) error {
	if a == nil || len(pcm) == 0 {
		return nil
	}
	if len(pcm) > maxAudioFrameBytes || len(pcm)%2 != 0 {
		return errors.New("无效的 PCM 音频帧")
	}
	a.mu.Lock()
	sink := a.sink
	active := a.active
	if active {
		a.lastPacket = time.Now()
	}
	a.mu.Unlock()
	if !active || sink == nil {
		return nil
	}
	return sink.WritePCM(pcm)
}

func (a *audioBridge) stop() {
	if a == nil {
		return
	}
	a.mu.Lock()
	sink := a.sink
	a.sink = nil
	a.active = false
	a.mu.Unlock()
	if sink != nil {
		_ = sink.Close()
	}
}

func (a *audioBridge) status() audioStatus {
	if a == nil || !a.supported() {
		return audioStatus{
			Supported: false,
			Hint:      "当前系统暂不支持语音流直传，请使用文字中转模式",
		}
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	devs := a.listLocked(false)
	chosen := a.device
	if !a.active {
		chosen = selectAudioDevice(devs, a.preferredID)
	}
	copied := make([]audioDevice, len(devs))
	copy(copied, devs)
	return audioStatus{
		Supported:  true,
		Active:     a.active,
		Device:     chosen.Name,
		DeviceID:   chosen.ID,
		Virtual:    chosen.Virtual,
		SampleRate: a.sampleRate,
		Devices:    copied,
		Hint:       audioHintForDevice(chosen, len(devs) > 0),
	}
}

func virtualDeviceScore(name string) int {
	lower := strings.ToLower(name)
	switch {
	case strings.Contains(lower, "cable input") && !strings.Contains(lower, "16ch"):
		return 100
	case strings.Contains(lower, "blackhole 2ch"):
		return 100
	case strings.Contains(lower, "blackhole"):
		return 90
	case strings.Contains(lower, "cable in"):
		return 85
	case strings.Contains(lower, "vb-audio") || strings.Contains(lower, "vb-cable"):
		return 80
	case strings.Contains(lower, "loopback"):
		return 78
	case strings.Contains(lower, "voicemeeter input") || strings.Contains(lower, "voicemeeter aux"):
		return 75
	case strings.Contains(lower, "soundflower"):
		return 72
	case strings.Contains(lower, "virtual audio cable") || strings.Contains(lower, "virtual cable"):
		return 70
	default:
		return 0
	}
}

func missingVirtualMicMessage() string {
	if runtime.GOOS == "darwin" {
		return "未检测到虚拟麦克风，请安装 BlackHole 2ch 或改用文字中转"
	}
	return "未检测到虚拟麦克风，请安装 VB-Cable 或改用文字中转"
}

// Only select a virtual audio cable render endpoint. Never fall back to
// physical speakers or headphones so voice never leaks audibly by accident.
func selectAudioDevice(devs []audioDevice, preferredID string) audioDevice {
	if len(devs) == 0 {
		return audioDevice{}
	}
	if preferredID != "" {
		for _, d := range devs {
			if d.ID == preferredID && (d.Virtual || virtualDeviceScore(d.Name) > 0) {
				d.Virtual = true
				return d
			}
		}
	}
	var best audioDevice
	bestScore := 0
	for _, d := range devs {
		if s := virtualDeviceScore(d.Name); s > bestScore {
			d.Virtual = true
			best = d
			bestScore = s
		}
	}
	return best
}

func audioHintForDevice(d audioDevice, _ bool) string {
	if !d.Virtual || d.ID == "" {
		return missingVirtualMicMessage()
	}
	lower := strings.ToLower(d.Name)
	if strings.Contains(lower, "blackhole") {
		return "请在微信或 Mac 声音设置中将麦克风设为「" + d.Name + "」"
	}
	if strings.Contains(lower, "cable") || strings.Contains(lower, "vb-audio") {
		if runtime.GOOS == "darwin" {
			return "请在微信或 Mac 声音设置中将麦克风设为「VB-Cable」"
		}
		return "请在微信或电脑录音设置中将麦克风设为「CABLE Output」"
	}
	if strings.Contains(lower, "voicemeeter") {
		return "请在微信或电脑录音设置中将麦克风设为对应的 VoiceMeeter Output"
	}
	return "请在微信或系统录音设置中选择对应的虚拟麦克风输入设备"
}

func applyPCM16FadeIn(pcm []byte, channels int) {
	if channels < 1 {
		channels = 1
	}
	frameBytes := channels * 2
	totalFrames := len(pcm) / frameBytes
	ramp := min(totalFrames, 128)
	if ramp <= 1 {
		return
	}
	for f := 0; f < ramp; f++ {
		for ch := 0; ch < channels; ch++ {
			off := f*frameBytes + ch*2
			v := int16(binary.LittleEndian.Uint16(pcm[off : off+2]))
			scaled := int16((int32(v) * int32(f)) / int32(ramp))
			binary.LittleEndian.PutUint16(pcm[off:off+2], uint16(scaled))
		}
	}
}
