package main

// RFC 3161 タイムスタンプ。送るのは署名値のSHA-256と乱数だけで、PDF・氏名・証明書は送らない。

import (
	"bytes"
	"context"
	"crypto"
	"crypto/ecdsa"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	_ "crypto/sha512"
	"crypto/x509"
	"encoding/asn1"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const isoTime = "2006-01-02T15:04:05-07:00" // ISO 8601 拡張形式

type Stamped struct {
	Token   []byte
	Time    time.Time
	Name    string // 時刻認証局の証明書の名前
	Trusted bool   // Windowsの信頼済みルートまでたどれたか
}

var tsaRoots *x509.CertPool // nil = Windowsの証明書ストア(試験時だけ差し替える)

func checkTSA(s string) error {
	u, err := url.Parse(s)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return errors.New("時刻認証局のURLは http:// または https:// で始めてください。")
	}
	return nil
}

func tsaErr(format string, a ...any) error {
	return fmt.Errorf("タイムスタンプを取得できなかったため、署名を中止しました（PDFは作っていません）。"+format, a...)
}

func requestStamp(tsa string, sig []byte) (*Stamped, error) {
	h := sha256.Sum256(sig)
	nonce, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 63))
	if err != nil {
		return nil, err
	}
	nonce.Add(nonce, big.NewInt(1))
	nb, _ := asn1.Marshal(nonce)
	alg := tlv(0x30, oidDER(2, 16, 840, 1, 101, 3, 4, 2, 1), []byte{5, 0})
	req := tlv(0x30, []byte{2, 1, 1}, tlv(0x30, alg, tlv(4, h[:])), nb, []byte{1, 1, 0xFF})
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()
	r, err := http.NewRequestWithContext(ctx, "POST", tsa, bytes.NewReader(req))
	if err != nil {
		return nil, tsaErr("URLが正しくありません。")
	}
	r.Header.Set("Content-Type", "application/timestamp-query")
	r.Header.Set("Accept", "application/timestamp-reply")
	res, err := http.DefaultClient.Do(r)
	if err != nil {
		return nil, tsaErr("時刻認証局につながりません。通信状態とURLを確認してください。")
	}
	defer res.Body.Close()
	body, err := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	if err != nil {
		return nil, tsaErr("応答の受信が途中で切れました。")
	}
	if res.StatusCode != 200 {
		return nil, tsaErr("時刻認証局がエラーを返しました(HTTP %d)。", res.StatusCode)
	}
	s, err := parseStamp(body, h[:], nonce)
	if err != nil {
		return nil, tsaErr("%s", err.Error())
	}
	return s, nil
}

var (
	oidSigned  = asn1.ObjectIdentifier{1, 2, 840, 113549, 1, 7, 2}
	oidTSTInfo = asn1.ObjectIdentifier{1, 2, 840, 113549, 1, 9, 16, 1, 4}
	oidDigest  = asn1.ObjectIdentifier{1, 2, 840, 113549, 1, 9, 4}
	oidCType   = asn1.ObjectIdentifier{1, 2, 840, 113549, 1, 9, 3}
)

func hashFor(o asn1.ObjectIdentifier) crypto.Hash {
	switch o.String() {
	case "2.16.840.1.101.3.4.2.1":
		return crypto.SHA256
	case "2.16.840.1.101.3.4.2.2":
		return crypto.SHA384
	case "2.16.840.1.101.3.4.2.3":
		return crypto.SHA512
	}
	return 0
}
func sum(h crypto.Hash, b []byte) []byte { x := h.New(); x.Write(b); return x.Sum(nil) }

type algID struct {
	OID asn1.ObjectIdentifier
	P   asn1.RawValue `asn1:"optional"`
}

// parseStamp は応答が「今送ったハッシュへの正しい返事か」を、署名の検算まで含めて確かめる。
func parseStamp(body, want []byte, nonce *big.Int) (*Stamped, error) {
	bad := errors.New("時刻認証局の応答を読み取れません。")
	var resp struct {
		Status struct {
			Code int
			Text asn1.RawValue  `asn1:"optional,tag:16"`
			Fail asn1.BitString `asn1:"optional"`
		}
		Token asn1.RawValue `asn1:"optional"`
	}
	if _, err := asn1.Unmarshal(body, &resp); err != nil {
		return nil, bad
	}
	if resp.Status.Code > 1 || len(resp.Token.FullBytes) == 0 {
		return nil, fmt.Errorf("時刻認証局に断られました(状態%d)。", resp.Status.Code)
	}
	var ci struct {
		OID asn1.ObjectIdentifier
		C   asn1.RawValue `asn1:"tag:0"`
	}
	if _, err := asn1.Unmarshal(resp.Token.FullBytes, &ci); err != nil || !ci.OID.Equal(oidSigned) {
		return nil, bad
	}
	var sd struct {
		V     int
		Algs  asn1.RawValue
		Encap struct {
			OID asn1.ObjectIdentifier
			C   asn1.RawValue `asn1:"optional,tag:0"`
		}
		Certs asn1.RawValue `asn1:"optional,tag:0"`
		CRLs  asn1.RawValue `asn1:"optional,tag:1"`
		SIs   asn1.RawValue
	}
	if _, err := asn1.Unmarshal(ci.C.Bytes, &sd); err != nil || !sd.Encap.OID.Equal(oidTSTInfo) {
		return nil, bad
	}
	var info []byte
	if _, err := asn1.Unmarshal(sd.Encap.C.Bytes, &info); err != nil {
		return nil, bad
	}
	var si struct {
		V     int
		SID   asn1.RawValue
		Dig   algID
		Attrs asn1.RawValue `asn1:"optional,tag:0"`
		Alg   algID
		Sig   []byte
	}
	if _, err := asn1.Unmarshal(sd.SIs.Bytes, &si); err != nil || len(si.Attrs.Bytes) == 0 {
		return nil, bad
	}

	// 1. 署名対象と時刻の中身
	var parts []asn1.RawValue
	var body2 asn1.RawValue
	if _, err := asn1.Unmarshal(info, &body2); err != nil {
		return nil, bad
	}
	for rest := body2.Bytes; len(rest) > 0; {
		var v asn1.RawValue
		var err error
		if rest, err = asn1.Unmarshal(rest, &v); err != nil {
			return nil, bad
		}
		parts = append(parts, v)
	}
	if len(parts) < 5 {
		return nil, bad
	}
	var imp struct {
		Alg algID
		H   []byte
	}
	if _, err := asn1.Unmarshal(parts[2].FullBytes, &imp); err != nil {
		return nil, bad
	}
	if hashFor(imp.Alg.OID) != crypto.SHA256 || !bytes.Equal(imp.H, want) {
		return nil, errors.New("返ってきたタイムスタンプが、この署名のものではありません。")
	}
	gen, err := parseGenTime(string(parts[4].Bytes))
	if err != nil || parts[4].Tag != asn1.TagGeneralizedTime {
		return nil, bad
	}
	okNonce := false
	for _, v := range parts[5:] {
		if v.Class == asn1.ClassUniversal && v.Tag == asn1.TagInteger {
			n := new(big.Int)
			if _, err := asn1.Unmarshal(v.FullBytes, &n); err == nil && n.Cmp(nonce) == 0 {
				okNonce = true
			}
		}
	}
	if !okNonce {
		return nil, errors.New("返ってきたタイムスタンプが、今回の依頼への返事だと確認できません。")
	}

	// 2. 時刻認証局の署名
	var certs []*x509.Certificate
	for rest := sd.Certs.Bytes; len(rest) > 0; {
		var v asn1.RawValue
		var err error
		if rest, err = asn1.Unmarshal(rest, &v); err != nil {
			return nil, bad
		}
		if c, err := x509.ParseCertificate(v.FullBytes); err == nil {
			certs = append(certs, c)
		}
	}
	var signer *x509.Certificate
	for _, c := range certs {
		if si.SID.Class == asn1.ClassContextSpecific {
			if len(c.SubjectKeyId) > 0 && bytes.Equal(si.SID.Bytes, c.SubjectKeyId) {
				signer = c
			}
			continue
		}
		sn, _ := asn1.Marshal(c.SerialNumber)
		if bytes.Equal(si.SID.Bytes, append(append([]byte(nil), c.RawIssuer...), sn...)) {
			signer = c
		}
	}
	h := hashFor(si.Dig.OID)
	if signer == nil || h == 0 {
		return nil, errors.New("時刻認証局の証明書または署名方式を確認できません。")
	}
	okDigest, okType := false, false
	for rest := si.Attrs.Bytes; len(rest) > 0; {
		var a struct {
			OID asn1.ObjectIdentifier
			V   asn1.RawValue
		}
		var err error
		if rest, err = asn1.Unmarshal(rest, &a); err != nil {
			return nil, bad
		}
		if a.OID.Equal(oidDigest) {
			var d []byte
			asn1.Unmarshal(a.V.Bytes, &d)
			okDigest = bytes.Equal(d, sum(h, info))
		}
		if a.OID.Equal(oidCType) {
			var o asn1.ObjectIdentifier
			asn1.Unmarshal(a.V.Bytes, &o)
			okType = o.Equal(oidTSTInfo)
		}
	}
	d := sum(h, tlv(0x31, si.Attrs.Bytes))
	okSig := false
	switch k := signer.PublicKey.(type) {
	case *rsa.PublicKey:
		okSig = rsa.VerifyPKCS1v15(k, h, d, si.Sig) == nil
	case *ecdsa.PublicKey:
		okSig = ecdsa.VerifyASN1(k, d, si.Sig)
	}
	tsUse := false
	for _, e := range signer.ExtKeyUsage {
		tsUse = tsUse || e == x509.ExtKeyUsageTimeStamping
	}
	if !okDigest || !okType || !okSig || !tsUse {
		return nil, errors.New("返ってきたタイムスタンプの署名が正しくありません。")
	}

	// 3. 信頼できる発行元までたどれるか(たどれなくても埋め込むが、結果に明示する)
	mid := x509.NewCertPool()
	for _, c := range certs {
		mid.AddCert(c)
	}
	_, verr := signer.Verify(x509.VerifyOptions{Roots: tsaRoots, Intermediates: mid, CurrentTime: gen, KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageTimeStamping}})
	name := signer.Subject.CommonName
	if name == "" {
		name = strings.Join(signer.Subject.Organization, " ")
	}
	return &Stamped{resp.Token.FullBytes, gen, name, verr == nil}, nil
}

func parseGenTime(s string) (time.Time, error) { // 小数秒が付くことがある
	return time.Parse("20060102150405Z", s)
}
