package main

import (
	"bytes"
	"crypto"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/asn1"
	"errors"
	"math/big"
	"sort"
	"time"
)

// 必要な項目だけを読む。発行元の書式の癖で全体の解析が失敗しないよう、x509.ParseCertificateは使わない。
type certInfo struct {
	Raw, TBS, Sig, IssuerRaw []byte
	Serial                   *big.Int
	NotBefore, NotAfter      time.Time
	Key                      *rsa.PublicKey
	Name                     string
}

func parseCert(der []byte) (*certInfo, error) {
	var outer struct {
		TBS asn1.RawValue
		Alg asn1.RawValue
		Sig asn1.BitString
	}
	bad := errors.New("証明書の形式を読み取れません")
	if _, err := asn1.Unmarshal(der, &outer); err != nil {
		return nil, bad
	}
	c := &certInfo{Raw: der, TBS: outer.TBS.FullBytes, Sig: outer.Sig.Bytes}
	var f []asn1.RawValue
	for rest := outer.TBS.Bytes; len(rest) > 0; {
		var v asn1.RawValue
		var err error
		if rest, err = asn1.Unmarshal(rest, &v); err != nil {
			return nil, bad
		}
		f = append(f, v)
	}
	if len(f) > 0 && f[0].Class == asn1.ClassContextSpecific && f[0].Tag == 0 {
		f = f[1:]
	}
	if len(f) < 6 {
		return nil, bad
	}
	if _, err := asn1.Unmarshal(f[0].FullBytes, &c.Serial); err != nil {
		return nil, bad
	}
	c.IssuerRaw = f[2].FullBytes
	var val struct{ A, B time.Time }
	if _, err := asn1.Unmarshal(f[3].FullBytes, &val); err != nil {
		return nil, bad
	}
	c.NotBefore, c.NotAfter = val.A, val.B
	k, err := x509.ParsePKIXPublicKey(f[5].FullBytes)
	if err != nil {
		return nil, bad
	}
	rk, ok := k.(*rsa.PublicKey)
	if !ok {
		return nil, errors.New("このカードの署名方式(RSA以外)には未対応です")
	}
	c.Key = rk
	c.Name = holderName(f[6:])
	return c, nil
}

// 氏名は subjectAltName の otherName (1.2.392.200149.8.5.5.1) に入っている。
func holderName(rest []asn1.RawValue) string {
	oid, _ := asn1.Marshal(asn1.ObjectIdentifier{1, 2, 392, 200149, 8, 5, 5, 1})
	for _, v := range rest {
		i := bytes.Index(v.Bytes, oid)
		if i < 0 {
			continue
		}
		var w, s asn1.RawValue
		if _, err := asn1.Unmarshal(v.Bytes[i+len(oid):], &w); err != nil {
			continue
		}
		if w.Class == asn1.ClassContextSpecific {
			if _, err := asn1.Unmarshal(w.Bytes, &s); err != nil {
				continue
			}
			return string(s.Bytes)
		}
		return string(w.Bytes)
	}
	return ""
}

func issuedBy(c, ca *certInfo) bool {
	h := sha256.Sum256(c.TBS)
	return rsa.VerifyPKCS1v15(ca.Key, crypto.SHA256, h[:], c.Sig) == nil
}

func tlv(tag byte, parts ...[]byte) []byte {
	b := bytes.Join(parts, nil)
	n := len(b)
	h := []byte{tag}
	switch {
	case n < 0x80:
		h = append(h, byte(n))
	case n < 0x100:
		h = append(h, 0x81, byte(n))
	case n < 0x10000:
		h = append(h, 0x82, byte(n>>8), byte(n))
	default:
		h = append(h, 0x83, byte(n>>16), byte(n>>8), byte(n))
	}
	return append(h, b...)
}

func oidDER(v ...int) []byte { b, _ := asn1.Marshal(asn1.ObjectIdentifier(v)); return b }

func setOf(items ...[]byte) []byte {
	sort.Slice(items, func(i, j int) bool { return bytes.Compare(items[i], items[j]) < 0 })
	return bytes.Join(items, nil)
}

// buildCMS は PDF に埋める PKCS#7/CMS (detached) を組み立てる。sign は署名対象のSHA-256を、stamp は署名値を受け取る。
func buildCMS(docHash []byte, c, ca *certInfo, now time.Time, sign func([]byte) ([]byte, error), stamp func([]byte) ([]byte, error)) ([]byte, error) {
	null := []byte{5, 0}
	oData := oidDER(1, 2, 840, 113549, 1, 7, 1)
	algSHA := tlv(0x30, oidDER(2, 16, 840, 1, 101, 3, 4, 2, 1), null)
	attr := func(o []byte, v []byte) []byte { return tlv(0x30, o, tlv(0x31, v)) }
	ch := sha256.Sum256(c.Raw)
	st, err := asn1.Marshal(now.UTC().Truncate(time.Second))
	if err != nil {
		return nil, err
	}
	serial, _ := asn1.Marshal(c.Serial)
	attrs := setOf(
		attr(oidDER(1, 2, 840, 113549, 1, 9, 3), oData),
		attr(oidDER(1, 2, 840, 113549, 1, 9, 5), st),
		attr(oidDER(1, 2, 840, 113549, 1, 9, 4), tlv(4, docHash)),
		attr(oidDER(1, 2, 840, 113549, 1, 9, 16, 2, 47), tlv(0x30, tlv(0x30, tlv(0x30, tlv(4, ch[:]))))), // signingCertificateV2
	)
	h := sha256.Sum256(tlv(0x31, attrs))
	sig, err := sign(h[:])
	if err != nil {
		return nil, err
	}
	if err := rsa.VerifyPKCS1v15(c.Key, crypto.SHA256, h[:], sig); err != nil {
		return nil, errors.New("カードが返した署名が証明書の鍵と一致しません。PDFは作成していません。")
	}
	var unsigned []byte
	if stamp != nil { // 署名値へのタイムスタンプを、署名対象外の属性として添える
		tok, err := stamp(sig)
		if err != nil {
			return nil, err
		}
		unsigned = tlv(0xA1, attr(oidDER(1, 2, 840, 113549, 1, 9, 16, 2, 14), tok))
	}
	certs := c.Raw
	if ca != nil {
		certs = setOf(c.Raw, ca.Raw)
	}
	one := []byte{2, 1, 1}
	si := tlv(0x30, one, tlv(0x30, c.IssuerRaw, serial), algSHA, tlv(0xA0, attrs), tlv(0x30, oidDER(1, 2, 840, 113549, 1, 1, 1), null), tlv(4, sig), unsigned)
	sd := tlv(0x30, one, tlv(0x31, algSHA), tlv(0x30, oData), tlv(0xA0, certs), tlv(0x31, si))
	return tlv(0x30, oidDER(1, 2, 840, 113549, 1, 7, 2), tlv(0xA0, sd)), nil
}
