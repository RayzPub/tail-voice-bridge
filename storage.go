package main

import (
	"crypto/ecdsa"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"time"
)

func readPrivate(path string, v any) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	plain, err := protect(data, true)
	if err != nil {
		return fmt.Errorf("无法解密 %s：%w", path, err)
	}
	return json.Unmarshal(plain, v)
}

func writePrivate(path string, v any) error {
	data, err := json.Marshal(v)
	if err != nil {
		return err
	}
	blob, err := protect(data, false)
	if err != nil {
		return err
	}
	dir := filepath.Dir(path)
	if err = os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, "state-*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(blob)
	if err == nil {
		err = f.Sync()
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}

type authorization struct {
	Session string
	Last    int64
	Paused  bool
}

func (b *bridge) save(session string, last int64, paused bool) error {
	if b.store == "" {
		return nil
	}
	return writePrivate(b.store, authorization{session, last, paused})
}
func (b *bridge) restore() error {
	var a authorization
	if err := readPrivate(b.store, &a); err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	if _, err := hex.DecodeString(a.Session); err != nil || len(a.Session) != 64 || a.Last < 0 {
		return errors.New("配对记录损坏：" + b.store)
	}
	b.session, b.last, b.paused = a.Session, a.Last, a.Paused
	b.code, b.pin = "", ""
	return nil
}
func (b *bridge) revoke() error {
	if b.store != "" {
		if err := os.Remove(b.store); err != nil && !os.IsNotExist(err) {
			return err
		}
	}
	b.reset()
	return nil
}

type lanIdentity struct{ Cert, Key []byte }

func localCertificate(hosts []string) (tls.Certificate, error) {
	ordered := append([]string(nil), hosts...)
	sort.Strings(ordered)
	path := privatePath("tls:" + strings.Join(ordered, ","))
	var id lanIdentity
	if err := readPrivate(path, &id); err == nil {
		leaf, e := x509.ParseCertificate(id.Cert)
		key, kerr := x509.ParseECPrivateKey(id.Key)
		if e == nil && kerr == nil && leaf.NotAfter.After(time.Now().Add(time.Hour)) &&
			(runtime.GOOS != "darwin" || leaf.Issuer.CommonName != "") {
			return tls.Certificate{Certificate: [][]byte{id.Cert}, PrivateKey: key}, nil
		}
	} else if !os.IsNotExist(err) {
		return tls.Certificate{}, err
	}
	cert := certificate(hosts)
	key, err := x509.MarshalECPrivateKey(cert.PrivateKey.(*ecdsa.PrivateKey))
	if err != nil {
		return tls.Certificate{}, err
	}
	return cert, writePrivate(path, lanIdentity{cert.Certificate[0], key})
}
