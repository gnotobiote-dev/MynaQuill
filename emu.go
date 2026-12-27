//go:build !windows

package main

// 開発・試験用の模擬カード。Windows版の実行ファイルには含まれない。

import (
	"bytes"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"fmt"
	"os"
)

type emuCard struct {
	key      *rsa.PrivateKey
	files    map[int][]byte
	cur      int
	ap, auth bool
	left     *int
	pin      string
	log      []string
}

func (e *emuCard) Close() { e.auth, e.ap = false, false }
func (e *emuCard) Transmit(a []byte) ([]byte, error) {
	sw := func(v int, d ...byte) ([]byte, error) { return append(d, byte(v>>8), byte(v)), nil }
	e.log = append(e.log, fmt.Sprintf("%X", a[:4]))
	switch {
	case bytes.HasPrefix(a, []byte{0, 0xA4, 4, 0x0C}):
		if !bytes.Equal(a[5:], aidJPKI) {
			return sw(0x6A82)
		}
		e.ap = true
		return sw(0x9000)
	case !e.ap:
		return sw(0x6985)
	case bytes.HasPrefix(a, []byte{0, 0xA4, 2, 0x0C, 2}):
		e.cur = int(a[5])<<8 | int(a[6])
		return sw(0x9000)
	case bytes.HasPrefix(a, []byte{0, 0x20, 0, 0x80}):
		if e.cur != efSignPIN {
			return sw(0x6A88)
		}
		if *e.left == 0 {
			return sw(0x6983)
		}
		if len(a) == 4 {
			return sw(0x63C0 | *e.left)
		}
		if string(a[5:]) == e.pin {
			*e.left, e.auth = 5, true
			return sw(0x9000)
		}
		*e.left--
		return sw(0x63C0 | *e.left)
	case a[1] == 0xB0:
		f := e.files[e.cur]
		if e.cur == efSignCert && !e.auth {
			return sw(0x6982)
		}
		o, n := int(a[2])<<8|int(a[3]), int(a[4])
		if n == 0 {
			n = 256
		}
		if f == nil || o >= len(f) {
			return sw(0x6B00)
		}
		return sw(0x9000, append([]byte(nil), f[o:min(len(f), o+n)]...)...)
	case bytes.HasPrefix(a, []byte{0x80, 0x2A, 0, 0x80}):
		if !e.auth || e.cur != efSignKey {
			return sw(0x6982)
		}
		s, err := rsa.SignPKCS1v15(rand.Reader, e.key, crypto.Hash(0), a[5:5+int(a[4])])
		if err != nil {
			return sw(0x6F00)
		}
		return sw(0x9000, s...)
	}
	return sw(0x6D00)
}

var emuLeft = 5

func init() {
	if b, err := os.ReadFile(os.Getenv("TSAROOT")); err == nil {
		tsaRoots = x509.NewCertPool()
		tsaRoots.AppendCertsFromPEM(b)
	}
}

func newEmu(dir string) (*emuCard, error) {
	k, err := os.ReadFile(dir + "/user.key.der")
	if err != nil {
		return nil, err
	}
	pk, err := x509.ParsePKCS8PrivateKey(k)
	if err != nil {
		return nil, err
	}
	c, _ := os.ReadFile(dir + "/user.der")
	ca, _ := os.ReadFile(dir + "/ca.der")
	pad := make([]byte, 400)
	return &emuCard{key: pk.(*rsa.PrivateKey), files: map[int][]byte{efSignCert: append(c, pad...), efSignCA: append(ca, pad...)}, left: &emuLeft, pin: "TEST1234"}, nil
}

func listReaders() ([]string, error) {
	if os.Getenv("EMU") == "" {
		return nil, nil
	}
	return []string{"模擬リーダー"}, nil
}
func openCard(string) (Card, error) {
	if os.Getenv("EMU_NOCARD") != "" {
		return nil, nil
	}
	return newEmu(os.Getenv("EMU"))
}
func openBrowser(u string) { fmt.Println(u) }
func fatalBox(s string)    { fmt.Fprintln(os.Stderr, s) }
