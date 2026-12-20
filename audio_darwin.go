//go:build darwin

package main

import "errors"

func audioOutputSupported() bool { return false }

func listAudioDevices() []audioDevice { return nil }

func openAudioSink(deviceID string, sampleRate, channels int) (audioSink, audioDevice, error) {
	return nil, audioDevice{}, errors.New("macOS 暂未启用语音流直传，请先使用文字中转模式")
}
