//go:build darwin

package main

import (
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"unsafe"

	"github.com/ebitengine/purego"
)

const (
	kAudioObjectSystemObject        uint32 = 1
	kAudioHardwarePropertyDevices   uint32 = 0x64657623 // 'dev#'
	kAudioObjectPropertyScopeGlobal uint32 = 0x676c6f62 // 'glob'
	kAudioObjectPropertyScopeOutput uint32 = 0x6f757470 // 'outp'
	kAudioObjectPropertyElementMain uint32 = 0
	kAudioDevicePropertyStreams     uint32 = 0x73746d23 // 'stm#'
	kAudioObjectPropertyName        uint32 = 0x6c6e616d // 'lnam'
	kAudioDevicePropertyDeviceUID   uint32 = 0x75696420 // 'uid '

	kAudioFormatLinearPCM               uint32 = 0x6c70636d // 'lpcm'
	kLinearPCMFormatFlagIsSignedInteger uint32 = 1 << 2
	kLinearPCMFormatFlagIsPacked        uint32 = 1 << 3
	kAudioQueuePropertyCurrentDevice    uint32 = 0x61716364 // 'aqcd'

	kCFStringEncodingUTF8 uint32 = 0x08000100

	macNumAudioBufs   = 16
	macAudioBufCap    = 16384
	macAudioQueueCap  = 10
	macAudioPreroll   = 2
	aqBufDataOffset   = 8  // offsetof(AudioQueueBuffer, mAudioData) on 64-bit macOS
	aqBufLengthOffset = 16 // offsetof(AudioQueueBuffer, mAudioDataByteSize) on 64-bit macOS
)

type audioObjectPropertyAddress struct {
	Selector uint32
	Scope    uint32
	Element  uint32
}

type audioStreamBasicDescription struct {
	SampleRate       float64
	FormatID         uint32
	FormatFlags      uint32
	BytesPerPacket   uint32
	FramesPerPacket  uint32
	BytesPerFrame    uint32
	ChannelsPerFrame uint32
	BitsPerChannel   uint32
	Reserved         uint32
}

var (
	macAudioInitOnce sync.Once
	macAudioReady    bool

	audioObjectGetPropertyDataSize func(uint32, *audioObjectPropertyAddress, uint32, uintptr, *uint32) int32
	audioObjectGetPropertyData     func(uint32, *audioObjectPropertyAddress, uint32, uintptr, *uint32, unsafe.Pointer) int32
	cfStringGetCString             func(uintptr, *byte, int64, uint32) bool
	cfStringCreateWithCString      func(uintptr, string, uint32) uintptr
	cfReleaseRef                   func(uintptr)
	cReadPtr                       func(*uintptr, uintptr, uintptr) uintptr
	cWriteU32                      func(uintptr, *uint32, uintptr) uintptr
	cWritePCM                      func(uintptr, *byte, uintptr) uintptr

	audioQueueNewOutput      func(*audioStreamBasicDescription, uintptr, uintptr, uintptr, uintptr, uint32, *uintptr) int32
	audioQueueSetProperty    func(uintptr, uint32, unsafe.Pointer, uint32) int32
	audioQueueAllocateBuffer func(uintptr, uint32, *uintptr) int32
	audioQueueEnqueueBuffer  func(uintptr, uintptr, uint32, uintptr) int32
	audioQueueStart          func(uintptr, uintptr) int32
	audioQueueStop           func(uintptr, uint8) int32
	audioQueueDispose        func(uintptr, uint8) int32

	macAudioCallbackPtr uintptr
	macSinkCounter      atomic.Uintptr
	macActiveSinks      sync.Map // uintptr -> *macAudioSink
)

func initMacAudio() bool {
	macAudioInitOnce.Do(func() {
		for _, fw := range []string{"CoreFoundation", "CoreAudio", "AudioToolbox"} {
			if _, err := purego.Dlopen("/System/Library/Frameworks/"+fw+".framework/"+fw, purego.RTLD_LAZY|purego.RTLD_GLOBAL); err != nil {
				return
			}
		}
		for name, fn := range map[string]any{
			"AudioObjectGetPropertyDataSize": &audioObjectGetPropertyDataSize,
			"AudioObjectGetPropertyData":     &audioObjectGetPropertyData,
			"CFStringGetCString":             &cfStringGetCString,
			"CFStringCreateWithCString":      &cfStringCreateWithCString,
			"CFRelease":                      &cfReleaseRef,
			"AudioQueueNewOutput":            &audioQueueNewOutput,
			"AudioQueueSetProperty":          &audioQueueSetProperty,
			"AudioQueueAllocateBuffer":       &audioQueueAllocateBuffer,
			"AudioQueueEnqueueBuffer":        &audioQueueEnqueueBuffer,
			"AudioQueueStart":                &audioQueueStart,
			"AudioQueueStop":                 &audioQueueStop,
			"AudioQueueDispose":              &audioQueueDispose,
		} {
			purego.RegisterLibFunc(fn, purego.RTLD_DEFAULT, name)
		}
		purego.RegisterLibFunc(&cReadPtr, purego.RTLD_DEFAULT, "memcpy")
		purego.RegisterLibFunc(&cWriteU32, purego.RTLD_DEFAULT, "memcpy")
		purego.RegisterLibFunc(&cWritePCM, purego.RTLD_DEFAULT, "memcpy")
		macAudioCallbackPtr = purego.NewCallback(func(userData, aq, buf uintptr) uintptr {
			if v, ok := macActiveSinks.Load(userData); ok {
				s := v.(*macAudioSink)
				s.callbacks.Add(1)
				select {
				case s.freeBufs <- buf:
				default:
				}
			}
			return 0
		})
		macAudioReady = true
	})
	return macAudioReady
}

func audioOutputSupported() bool {
	return initMacAudio()
}

func cfStringToGo(ref uintptr) string {
	if ref == 0 {
		return ""
	}
	var buf [512]byte
	if !cfStringGetCString(ref, &buf[0], int64(len(buf)), kCFStringEncodingUTF8) {
		return ""
	}
	for i, b := range buf {
		if b == 0 {
			return string(buf[:i])
		}
	}
	return string(buf[:])
}

func coreAudioDeviceString(devID uint32, selector uint32) string {
	addr := audioObjectPropertyAddress{
		Selector: selector,
		Scope:    kAudioObjectPropertyScopeGlobal,
		Element:  kAudioObjectPropertyElementMain,
	}
	var ref uintptr
	size := uint32(unsafe.Sizeof(ref))
	if status := audioObjectGetPropertyData(devID, &addr, 0, 0, &size, unsafe.Pointer(&ref)); status != 0 || ref == 0 {
		return ""
	}
	defer cfReleaseRef(ref)
	return cfStringToGo(ref)
}

func listAudioDevices() []audioDevice {
	if !initMacAudio() {
		return nil
	}
	addr := audioObjectPropertyAddress{
		Selector: kAudioHardwarePropertyDevices,
		Scope:    kAudioObjectPropertyScopeGlobal,
		Element:  kAudioObjectPropertyElementMain,
	}
	var size uint32
	if status := audioObjectGetPropertyDataSize(kAudioObjectSystemObject, &addr, 0, 0, &size); status != 0 || size < 4 {
		return nil
	}
	ids := make([]uint32, size/4)
	if status := audioObjectGetPropertyData(kAudioObjectSystemObject, &addr, 0, 0, &size, unsafe.Pointer(&ids[0])); status != 0 {
		return nil
	}
	outStreamsAddr := audioObjectPropertyAddress{
		Selector: kAudioDevicePropertyStreams,
		Scope:    kAudioObjectPropertyScopeOutput,
		Element:  kAudioObjectPropertyElementMain,
	}
	devices := make([]audioDevice, 0, len(ids))
	for _, id := range ids {
		var streamSize uint32
		if status := audioObjectGetPropertyDataSize(id, &outStreamsAddr, 0, 0, &streamSize); status != 0 || streamSize == 0 {
			continue
		}
		uid := coreAudioDeviceString(id, kAudioDevicePropertyDeviceUID)
		name := coreAudioDeviceString(id, kAudioObjectPropertyName)
		if uid == "" || name == "" {
			continue
		}
		devices = append(devices, audioDevice{
			ID:      uid,
			Name:    name,
			Virtual: virtualDeviceScore(name) > 0,
		})
	}
	return devices
}

type macAudioSink struct {
	id         uintptr
	aq         uintptr
	freeBufs   chan uintptr
	queue      chan []byte
	stopCh     chan struct{}
	doneCh     chan struct{}
	sampleRate int
	channels   int
	callbacks  atomic.Int64
	enqueued   atomic.Int64
	lastStatus atomic.Int32
	closeOnce  sync.Once
}

func openAudioSink(deviceID string, sampleRate, channels int) (audioSink, audioDevice, error) {
	if !initMacAudio() {
		return nil, audioDevice{}, errors.New("无法加载 macOS 音频框架")
	}
	devs := listAudioDevices()
	chosen := selectAudioDevice(devs, deviceID)
	if chosen.ID == "" || !chosen.Virtual {
		return nil, audioDevice{}, errors.New(missingVirtualMicMessage())
	}
	return openMacAudioQueue(chosen, sampleRate, channels)
}

func openMacAudioQueue(chosen audioDevice, sampleRate, channels int) (*macAudioSink, audioDevice, error) {
	bytesPerFrame := uint32(channels * 2)
	asbd := audioStreamBasicDescription{
		SampleRate:       float64(sampleRate),
		FormatID:         kAudioFormatLinearPCM,
		FormatFlags:      kLinearPCMFormatFlagIsSignedInteger | kLinearPCMFormatFlagIsPacked,
		BytesPerPacket:   bytesPerFrame,
		FramesPerPacket:  1,
		BytesPerFrame:    bytesPerFrame,
		ChannelsPerFrame: uint32(channels),
		BitsPerChannel:   16,
	}

	sinkID := macSinkCounter.Add(1)
	s := &macAudioSink{
		id:         sinkID,
		freeBufs:   make(chan uintptr, macNumAudioBufs),
		queue:      make(chan []byte, macAudioQueueCap),
		stopCh:     make(chan struct{}),
		doneCh:     make(chan struct{}),
		sampleRate: sampleRate,
		channels:   channels,
	}
	macActiveSinks.Store(sinkID, s)

	var aq uintptr
	if status := audioQueueNewOutput(&asbd, macAudioCallbackPtr, sinkID, 0, 0, 0, &aq); status != 0 || aq == 0 {
		macActiveSinks.Delete(sinkID)
		return nil, audioDevice{}, fmt.Errorf("无法创建 macOS 音频队列 (错误码 %d)", status)
	}
	s.aq = aq

	uidCF := cfStringCreateWithCString(0, chosen.ID, kCFStringEncodingUTF8)
	if uidCF == 0 {
		audioQueueDispose(aq, 1)
		macActiveSinks.Delete(sinkID)
		return nil, audioDevice{}, errors.New("无法编码 macOS 音频设备 UID")
	}
	status := audioQueueSetProperty(aq, kAudioQueuePropertyCurrentDevice, unsafe.Pointer(&uidCF), uint32(unsafe.Sizeof(uidCF)))
	cfReleaseRef(uidCF)
	if status != 0 {
		audioQueueDispose(aq, 1)
		macActiveSinks.Delete(sinkID)
		return nil, audioDevice{}, fmt.Errorf("无法绑定 macOS 虚拟音频设备 %q (错误码 %d)", chosen.Name, status)
	}

	for i := 0; i < macNumAudioBufs; i++ {
		var buf uintptr
		if st := audioQueueAllocateBuffer(aq, macAudioBufCap, &buf); st != 0 || buf == 0 {
			audioQueueDispose(aq, 1)
			macActiveSinks.Delete(sinkID)
			return nil, audioDevice{}, fmt.Errorf("无法分配 macOS 音频缓冲区 (错误码 %d)", st)
		}
		s.freeBufs <- buf
	}

	go s.run()
	return s, chosen, nil
}

func (s *macAudioSink) WritePCM(pcm []byte) error {
	if len(pcm) == 0 {
		return nil
	}
	select {
	case <-s.stopCh:
		return errors.New("音频流已停止")
	default:
	}
	for len(pcm) > 0 {
		n := len(pcm)
		if n > macAudioBufCap {
			n = macAudioBufCap &^ 3
		}
		chunk := make([]byte, n)
		copy(chunk, pcm[:n])
		pcm = pcm[n:]

		select {
		case s.queue <- chunk:
		default:
			select {
			case <-s.queue:
			default:
			}
			select {
			case s.queue <- chunk:
			case <-s.stopCh:
				return errors.New("音频流已停止")
			}
		}
	}
	return nil
}

func (s *macAudioSink) run() {
	defer close(s.doneCh)
	started := false
	queued := 0
	needFade := true

	enqueue := func(pcm []byte) bool {
		var buf uintptr
		select {
		case <-s.stopCh:
			return false
		case buf = <-s.freeBufs:
		}
		if needFade {
			applyPCM16FadeIn(pcm, s.channels)
			needFade = false
		}
		var dataPtr uintptr
		cReadPtr(&dataPtr, buf+aqBufDataOffset, unsafe.Sizeof(dataPtr))
		if dataPtr == 0 {
			return false
		}
		cWritePCM(dataPtr, &pcm[0], uintptr(len(pcm)))
		size := uint32(len(pcm))
		cWriteU32(buf+aqBufLengthOffset, &size, unsafe.Sizeof(size))
		if st := audioQueueEnqueueBuffer(s.aq, buf, 0, 0); st != 0 {
			s.lastStatus.Store(st)
			return false
		}
		s.enqueued.Add(1)
		queued++
		if !started && queued >= macAudioPreroll {
			if st := audioQueueStart(s.aq, 0); st != 0 {
				s.lastStatus.Store(st)
				return false
			}
			started = true
		}
		return true
	}

	for {
		select {
		case <-s.stopCh:
			return
		case chunk := <-s.queue:
			if !enqueue(chunk) {
				return
			}
		}
	}
}

func (s *macAudioSink) Close() error {
	s.closeOnce.Do(func() {
		close(s.stopCh)
		<-s.doneCh
		audioQueueStop(s.aq, 1)
		audioQueueDispose(s.aq, 1)
		macActiveSinks.Delete(s.id)
	})
	return nil
}
