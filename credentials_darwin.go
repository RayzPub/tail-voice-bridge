package main

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"unsafe"

	"github.com/ebitengine/purego"
)

func privatePath(scope string) string {
	root, err := os.UserConfigDir()
	must(err)
	return filepath.Join(root, "TailVoiceBridge", fmt.Sprintf("%x.dat", sha256.Sum256([]byte(scope))))
}

// Store only a random wrapping key in the login Keychain. The encrypted
// authorization file can then be atomically replaced for every input event.
var macCipher = sync.OnceValues(func() (cipher.AEAD, error) {
	lib, err := purego.Dlopen("/System/Library/Frameworks/Security.framework/Security", purego.RTLD_LAZY|purego.RTLD_LOCAL)
	if err != nil {
		return nil, err
	}
	var find func(uintptr, uint32, string, uint32, string, *uint32, *unsafe.Pointer, uintptr) int32
	var add func(uintptr, uint32, string, uint32, string, uint32, *byte, uintptr) int32
	var free func(uintptr, unsafe.Pointer) int32
	purego.RegisterLibFunc(&find, lib, "SecKeychainFindGenericPassword")
	purego.RegisterLibFunc(&add, lib, "SecKeychainAddGenericPassword")
	purego.RegisterLibFunc(&free, lib, "SecKeychainItemFreeContent")
	const service = "io.tailvoicebridge.desktop"
	const account = "device-storage"
	var length uint32
	var ptr unsafe.Pointer
	var key [32]byte
	defer clear(key[:])
	status := find(0, uint32(len(service)), service, uint32(len(account)), account, &length, &ptr, 0)
	switch status {
	case 0:
		defer free(0, ptr)
		if length != 32 || ptr == nil {
			return nil, errors.New("钥匙串记录无效")
		}
		copy(key[:], unsafe.Slice((*byte)(ptr), 32))
	case -25300: // errSecItemNotFound
		rand.Read(key[:])
		status = add(0, uint32(len(service)), service, uint32(len(account)), account, 32, &key[0], 0)
	}
	if status != 0 {
		return nil, fmt.Errorf("无法访问登录钥匙串：OSStatus %d", status)
	}
	block, err := aes.NewCipher(key[:])
	if err != nil {
		return nil, err
	}
	return cipher.NewGCMWithRandomNonce(block)
})

func protect(data []byte, decrypt bool) ([]byte, error) {
	a, err := macCipher()
	if err != nil {
		return nil, err
	}
	if decrypt {
		return a.Open(nil, nil, data, nil)
	}
	return a.Seal(nil, nil, data, nil), nil
}
