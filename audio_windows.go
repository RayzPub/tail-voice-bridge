//go:build windows

package main

import (
	"encoding/binary"
	"errors"
	"fmt"
	"runtime"
	"strconv"
	"sync"
	"unsafe"

	"golang.org/x/sys/windows"
)

var winmm = windows.NewLazySystemDLL("winmm.dll")

const (
	waveFormatPCM     = 1
	waveCallbackEvent = 0x00050000
	whdrDone          = 0x00000001
	whdrPrepared      = 0x00000002

	waveNumSlots      = 16
	waveSlotCapacity  = 16384 // bytes per unmanaged buffer (~170ms @ 48kHz mono 16-bit)
	waveQueueCapacity = 10    // max queued chunks (~200ms @ 20ms/chunk)
	wavePrerollChunks = 2     // ~40ms jitter cushion on stream start
)

type waveOutCapsW struct {
	Mid           uint16
	Pid           uint16
	DriverVersion uint32
	Pname         [32]uint16
	Formats       uint32
	Channels      uint16
	Reserved1     uint16
	Support       uint32
}

type waveFormatEx struct {
	FormatTag      uint16
	Channels       uint16
	SamplesPerSec  uint32
	AvgBytesPerSec uint32
	BlockAlign     uint16
	BitsPerSample  uint16
	Size           uint16
}

type waveHdr struct {
	Data          uintptr
	BufferLength  uint32
	BytesRecorded uint32
	User          uintptr
	Flags         uint32
	Loops         uint32
	Next          uintptr
	Reserved      uintptr
}

func audioOutputSupported() bool { return true }

func listAudioDevices() []audioDevice {
	n, _, _ := winmm.NewProc("waveOutGetNumDevs").Call()
	count := int(n)
	if count <= 0 {
		return nil
	}
	getCaps := winmm.NewProc("waveOutGetDevCapsW")
	devices := make([]audioDevice, 0, count)
	for i := 0; i < count; i++ {
		var caps waveOutCapsW
		ret, _, _ := getCaps.Call(uintptr(i), uintptr(unsafe.Pointer(&caps)), unsafe.Sizeof(caps))
		if ret != 0 {
			continue
		}
		name := cleanWinMMDeviceName(windows.UTF16ToString(caps.Pname[:]))
		if name == "" {
			name = fmt.Sprintf("音频设备 #%d", i+1)
		}
		devices = append(devices, audioDevice{
			ID:      strconv.Itoa(i),
			Name:    name,
			Virtual: virtualDeviceScore(name) > 0,
		})
	}
	return devices
}

// waveOutGetDevCapsW truncates szPname at 31 UTF-16 chars, which can leave a
// dangling unclosed parenthesis like "CABLE Input (VB-Audio Virtual C".
func cleanWinMMDeviceName(name string) string {
	open := -1
	closeIdx := -1
	for i, r := range name {
		if r == '(' {
			open = i
		} else if r == ')' {
			closeIdx = i
		}
	}
	if open > 0 && closeIdx < open {
		return name + ")"
	}
	return name
}

type winAudioSlot struct {
	hdr   waveHdr
	buf   []byte
	inUse bool
}

type winAudioSink struct {
	handle     uintptr
	event      windows.Handle
	pinner     runtime.Pinner
	slots      []winAudioSlot
	queue      chan []byte
	stopCh     chan struct{}
	doneCh     chan struct{}
	sampleRate int
	channels   int
	closeOnce  sync.Once
}

func openAudioSink(deviceID string, sampleRate, channels int) (audioSink, audioDevice, error) {
	devs := listAudioDevices()
	chosen := selectAudioDevice(devs, deviceID)
	if chosen.ID == "" || !chosen.Virtual {
		return nil, audioDevice{}, errors.New("未检测到虚拟麦克风，请安装 VB-Cable 或改用文字中转")
	}
	id, err := strconv.Atoi(chosen.ID)
	if err != nil || id < 0 {
		return nil, audioDevice{}, errors.New("虚拟麦克风设备索引无效")
	}
	devNum := uintptr(id)

	ev, err := windows.CreateEvent(nil, 0, 0, nil)
	if err != nil {
		return nil, audioDevice{}, fmt.Errorf("无法初始化音频事件：%w", err)
	}

	blockAlign := uint16(channels * 2)
	wfx := waveFormatEx{
		FormatTag:      waveFormatPCM,
		Channels:       uint16(channels),
		SamplesPerSec:  uint32(sampleRate),
		AvgBytesPerSec: uint32(sampleRate) * uint32(blockAlign),
		BlockAlign:     blockAlign,
		BitsPerSample:  16,
		Size:           0,
	}

	var handle uintptr
	ret, _, _ := winmm.NewProc("waveOutOpen").Call(
		uintptr(unsafe.Pointer(&handle)),
		devNum,
		uintptr(unsafe.Pointer(&wfx)),
		uintptr(ev),
		0,
		waveCallbackEvent,
	)
	if ret != 0 {
		_ = windows.CloseHandle(ev)
		return nil, audioDevice{}, fmt.Errorf("无法打开音频输出设备 %q (错误码 %d)", chosen.Name, ret)
	}

	s := &winAudioSink{
		handle:     handle,
		event:      ev,
		slots:      make([]winAudioSlot, waveNumSlots),
		queue:      make(chan []byte, waveQueueCapacity),
		stopCh:     make(chan struct{}),
		doneCh:     make(chan struct{}),
		sampleRate: sampleRate,
		channels:   channels,
	}
	for i := range s.slots {
		s.slots[i].buf = make([]byte, waveSlotCapacity)
		s.pinner.Pin(&s.slots[i].hdr)
		s.pinner.Pin(&s.slots[i].buf[0])
	}
	go s.run()
	return s, chosen, nil
}

func (s *winAudioSink) WritePCM(pcm []byte) error {
	if len(pcm) == 0 {
		return nil
	}
	select {
	case <-s.stopCh:
		return errors.New("音频流已停止")
	default:
	}
	// Split oversized frames if needed so every piece fits in a single slot.
	for len(pcm) > 0 {
		n := len(pcm)
		if n > waveSlotCapacity {
			n = waveSlotCapacity &^ 3 // keep 16-bit mono/stereo sample alignment
		}
		chunk := make([]byte, n)
		copy(chunk, pcm[:n])
		pcm = pcm[n:]

		select {
		case s.queue <- chunk:
		default:
			// Drop oldest queued packet to keep real-time latency bounded.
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

func (s *winAudioSink) run() {
	defer close(s.doneCh)
	prepare := winmm.NewProc("waveOutPrepareHeader")
	unprepare := winmm.NewProc("waveOutUnprepareHeader")
	write := winmm.NewProc("waveOutWrite")

	reclaim := func() int {
		inFlight := 0
		for i := range s.slots {
			sl := &s.slots[i]
			if !sl.inUse {
				continue
			}
			if sl.hdr.Flags&whdrDone != 0 {
				if sl.hdr.Flags&whdrPrepared != 0 {
					unprepare.Call(s.handle, uintptr(unsafe.Pointer(&sl.hdr)), unsafe.Sizeof(waveHdr{}))
				}
				sl.inUse = false
			} else {
				inFlight++
			}
		}
		return inFlight
	}

	findFree := func() *winAudioSlot {
		for i := range s.slots {
			if !s.slots[i].inUse {
				return &s.slots[i]
			}
		}
		return nil
	}

	submit := func(pcm []byte, fadeIn bool) bool {
		for {
			reclaim()
			sl := findFree()
			if sl != nil {
				copy(sl.buf[:len(pcm)], pcm)
				if fadeIn {
					applyPCM16FadeIn(sl.buf[:len(pcm)], s.channels)
				}
				sl.hdr = waveHdr{
					Data:         uintptr(unsafe.Pointer(&sl.buf[0])),
					BufferLength: uint32(len(pcm)),
				}
				hdrPtr := uintptr(unsafe.Pointer(&sl.hdr))
				if ret, _, _ := prepare.Call(s.handle, hdrPtr, unsafe.Sizeof(waveHdr{})); ret != 0 {
					return false
				}
				if ret, _, _ := write.Call(s.handle, hdrPtr, unsafe.Sizeof(waveHdr{})); ret != 0 {
					unprepare.Call(s.handle, hdrPtr, unsafe.Sizeof(waveHdr{}))
					return false
				}
				sl.inUse = true
				return true
			}
			select {
			case <-s.stopCh:
				return false
			default:
			}
			_, _ = windows.WaitForSingleObject(s.event, 40)
		}
	}

	pending := make([][]byte, 0, wavePrerollChunks)
	needFade := true

	for {
		select {
		case <-s.stopCh:
			return
		case chunk := <-s.queue:
			inFlight := reclaim()
			if inFlight == 0 && len(pending) < wavePrerollChunks-1 {
				pending = append(pending, chunk)
				continue
			}
			if len(pending) > 0 {
				for _, p := range pending {
					if !submit(p, needFade) {
						return
					}
					needFade = false
				}
				pending = pending[:0]
			}
			if !submit(chunk, needFade) {
				return
			}
			needFade = false
		}
	}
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

func (s *winAudioSink) Close() error {
	s.closeOnce.Do(func() {
		close(s.stopCh)
		_ = windows.SetEvent(s.event)
		<-s.doneCh

		winmm.NewProc("waveOutReset").Call(s.handle)
		unprepare := winmm.NewProc("waveOutUnprepareHeader")
		for i := range s.slots {
			sl := &s.slots[i]
			if sl.hdr.Flags&whdrPrepared != 0 {
				unprepare.Call(s.handle, uintptr(unsafe.Pointer(&sl.hdr)), unsafe.Sizeof(waveHdr{}))
			}
		}
		winmm.NewProc("waveOutClose").Call(s.handle)
		s.pinner.Unpin()
		_ = windows.CloseHandle(s.event)
	})
	return nil
}
