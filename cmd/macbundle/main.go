// Package a universal macOS .app and preserve executable permissions in the ZIP,
// including when the build host is Windows. Run from the repository root.
package main

import (
	"archive/zip"
	"bytes"
	"debug/macho"
	_ "embed"
	"encoding/binary"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"time"
)

//go:embed Info.plist
var plist []byte

const bundle = "TailVoiceBridge.app"
const output = "dist/macos"
const executable = "Contents/MacOS/TailVoiceBridge"

func must(err error) {
	if err != nil {
		log.Fatal(err)
	}
}
func read(path string) []byte { b, e := os.ReadFile(path); must(e); return b }
func build(arch string) []byte {
	tmp, err := os.MkdirTemp("", "tvb-mac-")
	must(err)
	path := filepath.Join(tmp, "TailVoiceBridge-"+arch)
	cmd := exec.Command("go", "build", "-trimpath", "-ldflags", "-s -w", "-o", path, ".")
	cmd.Env = append(os.Environ(), "GOOS=darwin", "GOARCH="+arch, "CGO_ENABLED=0")
	cmd.Stderr = os.Stderr
	err = cmd.Run()
	var data []byte
	if err == nil {
		data, err = os.ReadFile(path)
	}
	cleanup := os.RemoveAll(tmp)
	must(err)
	must(cleanup)
	return data
}
func universal() []byte {
	const alignment = 1 << 14
	out := make([]byte, 48)
	be := binary.BigEndian
	be.PutUint32(out, 0xcafebabe)
	be.PutUint32(out[4:], 2)
	for i, arch := range []string{"amd64", "arm64"} {
		slice := build(arch)
		f, err := macho.NewFile(bytes.NewReader(slice))
		must(err)
		out = append(out, make([]byte, (-len(out))&(alignment-1))...)
		header := out[8+i*20:]
		be.PutUint32(header, uint32(f.Cpu))
		be.PutUint32(header[4:], f.SubCpu)
		be.PutUint32(header[8:], uint32(len(out)))
		be.PutUint32(header[12:], uint32(len(slice)))
		be.PutUint32(header[16:], 14)
		out = append(out, slice...)
	}
	fat, err := macho.NewFatFile(bytes.NewReader(out))
	must(err)
	if fat.Arches[0].Cpu != macho.CpuAmd64 || fat.Arches[1].Cpu != macho.CpuArm64 {
		log.Fatal("unexpected architectures")
	}
	return out
}
func main() {
	root := filepath.Join(output, bundle)
	for _, dir := range []string{"Contents/MacOS", "Contents/Resources"} {
		must(os.MkdirAll(filepath.Join(root, dir), 0755))
	}
	png := read("web/icon-512.png")
	icon := append([]byte("icns....ic09...."), png...)
	binary.BigEndian.PutUint32(icon[4:], uint32(len(icon)))
	binary.BigEndian.PutUint32(icon[12:], uint32(len(icon)-8))
	must(os.WriteFile(filepath.Join(root, "Contents/Info.plist"), plist, 0644))
	must(os.WriteFile(filepath.Join(root, "Contents/Resources/AppIcon.icns"), icon, 0644))
	must(os.WriteFile(filepath.Join(root, executable), universal(), 0755))
	if runtime.GOOS == "darwin" {
		c := exec.Command("/usr/bin/codesign", "--force", "--sign", "-", root)
		c.Stderr = os.Stderr
		must(c.Run())
	}
	name := "TailVoiceBridge-macOS-universal.zip"
	if runtime.GOOS != "darwin" {
		name = "TailVoiceBridge-macOS-universal-unsigned.zip"
	}
	path := filepath.Join(output, name)
	file, err := os.Create(path)
	must(err)
	w := zip.NewWriter(file)
	must(filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		name, err := filepath.Rel(root, p)
		if err != nil {
			return err
		}
		name = filepath.ToSlash(name)
		h := zip.FileHeader{Name: bundle + "/" + name, Method: zip.Deflate, Modified: time.Now().UTC()}
		h.SetMode(0644)
		if name == executable {
			h.SetMode(0755)
		}
		writer, err := w.CreateHeader(&h)
		if err != nil {
			return err
		}
		_, err = writer.Write(read(p))
		return err
	}))
	must(w.Close())
	must(file.Close())
	fmt.Println(path)
}
