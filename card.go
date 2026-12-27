package main

// マイナンバーカードの公的個人認証アプリ(JPKI-AP)とのやりとり。
// 使うのは「署名用電子証明書」と「署名用秘密鍵」だけ。マイナンバー・顔写真の領域には触れない。

import (
	"bytes"
	"errors"
	"fmt"
	"strings"
)

type Card interface {
	Transmit(apdu []byte) ([]byte, error) // 応答データ+SW1SW2
	Close()
}

var aidJPKI = []byte{0xD3, 0x92, 0xF0, 0x00, 0x26, 0x01, 0x00, 0x00, 0x00, 0x01}

const (
	efSignPIN  = 0x001B
	efSignKey  = 0x001A
	efSignCert = 0x0001
	efSignCA   = 0x0002
)

var errNotMyNumber = errors.New("マイナンバーカードではないカードです")

type pinError struct{ Left int }

func (e pinError) Error() string {
	if e.Left <= 0 {
		return "署名用パスワードがロックされています。市区町村の窓口などで初期化が必要です。"
	}
	return fmt.Sprintf("署名用パスワードが違います。あと%d回まちがえるとロックされます。", e.Left)
}

func send(c Card, apdu ...byte) ([]byte, uint16, error) {
	r, err := c.Transmit(apdu)
	if err != nil {
		return nil, 0, err
	}
	var out []byte
	for {
		if len(r) < 2 {
			return nil, 0, errors.New("カードの応答が短すぎます")
		}
		sw1, sw2 := r[len(r)-2], r[len(r)-1]
		out = append(out, r[:len(r)-2]...)
		if sw1 != 0x61 { // 61xx = 続きがある
			return out, uint16(sw1)<<8 | uint16(sw2), nil
		}
		if r, err = c.Transmit([]byte{0x00, 0xC0, 0x00, 0x00, sw2}); err != nil {
			return nil, 0, err
		}
	}
}

func selectEF(c Card, id int) error {
	_, sw, err := send(c, 0x00, 0xA4, 0x02, 0x0C, 0x02, byte(id>>8), byte(id))
	if err == nil && sw != 0x9000 {
		err = fmt.Errorf("カード内のファイル%04Xを選べません(SW=%04X)", id, sw)
	}
	return err
}

func selectJPKI(c Card) error {
	_, sw, err := send(c, append([]byte{0x00, 0xA4, 0x04, 0x0C, byte(len(aidJPKI))}, aidJPKI...)...)
	if err != nil {
		return err
	}
	if sw != 0x9000 {
		return errNotMyNumber
	}
	return nil
}

// pinLeft は残り回数を調べる。パスワードを送らないので回数は減らない。
func pinLeft(c Card) (int, error) {
	if err := selectEF(c, efSignPIN); err != nil {
		return 0, err
	}
	_, sw, err := send(c, 0x00, 0x20, 0x00, 0x80)
	if err != nil {
		return 0, err
	}
	switch {
	case sw&0xFFF0 == 0x63C0:
		return int(sw & 0xF), nil
	case sw == 0x6983 || sw == 0x6984:
		return 0, nil
	}
	return 0, fmt.Errorf("残り回数を確認できません(SW=%04X)", sw)
}

func normalizePIN(s string) ([]byte, error) {
	s = strings.ToUpper(s)
	if len(s) < 6 || len(s) > 16 {
		return nil, errors.New("署名用パスワードは6〜16文字の英数字です。4桁の数字は別の暗証番号なので使えません。")
	}
	for _, r := range s {
		if !(r >= '0' && r <= '9' || r >= 'A' && r <= 'Z') {
			return nil, errors.New("署名用パスワードに使えるのは半角の英字と数字だけです。")
		}
	}
	return []byte(s), nil
}

func verifyPIN(c Card, pin []byte) error {
	if err := selectEF(c, efSignPIN); err != nil {
		return err
	}
	cmd := append([]byte{0x00, 0x20, 0x00, 0x80, byte(len(pin))}, pin...)
	defer wipe(cmd)
	_, sw, err := send(c, cmd...)
	if err != nil {
		return err
	}
	switch {
	case sw == 0x9000:
		return nil
	case sw&0xFFF0 == 0x63C0:
		return pinError{int(sw & 0xF)}
	case sw == 0x6983 || sw == 0x6984:
		return pinError{0}
	}
	return fmt.Errorf("パスワードの照合でエラーになりました(SW=%04X)", sw)
}

func readCert(c Card, id int) ([]byte, error) {
	if err := selectEF(c, id); err != nil {
		return nil, err
	}
	read := func(off, n int) ([]byte, error) {
		d, sw, err := send(c, 0x00, 0xB0, byte(off>>8), byte(off), byte(n))
		if err != nil {
			return nil, err
		}
		if (sw != 0x9000 && sw != 0x6282) || len(d) == 0 {
			return nil, fmt.Errorf("証明書を読めません(SW=%04X)", sw)
		}
		return d, nil
	}
	h, err := read(0, 4)
	if err != nil {
		return nil, err
	}
	if len(h) < 4 || h[0] != 0x30 || h[1] != 0x82 {
		return nil, errors.New("証明書が記録されていません。署名用電子証明書が発行されていないか、失効している可能性があります。")
	}
	total := 4 + int(h[2])<<8 + int(h[3])
	if total > 0x7FFF {
		return nil, errors.New("証明書の長さが異常です")
	}
	out := append([]byte(nil), h[:4]...)
	for len(out) < total {
		n := total - len(out)
		if n > 0xE0 {
			n = 0xE0
		}
		d, err := read(len(out), n)
		if err != nil {
			return nil, err
		}
		if len(d) > n {
			d = d[:n]
		}
		out = append(out, d...)
	}
	return out, nil
}

var sha256Prefix = []byte{0x30, 0x31, 0x30, 0x0d, 0x06, 0x09, 0x60, 0x86, 0x48, 0x01, 0x65, 0x03, 0x04, 0x02, 0x01, 0x05, 0x00, 0x04, 0x20}

// signDigest は SHA-256 のハッシュ値(DigestInfo形式)をカード内の秘密鍵で署名させる。鍵はカードから出ない。
func signDigest(c Card, digest []byte) ([]byte, error) {
	if err := selectEF(c, efSignKey); err != nil {
		return nil, err
	}
	di := append(append([]byte(nil), sha256Prefix...), digest...)
	cmd := append([]byte{0x80, 0x2A, 0x00, 0x80, byte(len(di))}, di...)
	sig, sw, err := send(c, append(cmd, 0x00)...)
	if err != nil {
		return nil, err
	}
	if sw != 0x9000 || len(bytes.TrimLeft(sig, "\x00")) == 0 {
		return nil, fmt.Errorf("カードが署名を返しませんでした(SW=%04X)", sw)
	}
	return sig, nil
}

func wipe(b []byte) {
	for i := range b {
		b[i] = 0
	}
}
