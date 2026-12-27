package main

import (
	"bytes"
	"compress/zlib"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"image"
	_ "image/png"
	"strings"
	"time"
	"unicode/utf16"
)

type Options struct {
	Page   int        `json:"page"`  // 0始まり
	Rect   [4]float64 `json:"rect"`  // PDF座標 (左下x,y,右上x,y)。見える印を付けるときだけ使う
	Stamp  []byte     `json:"stamp"` // PNG。空なら見えない署名
	Reason string     `json:"reason"`
	Place  string     `json:"place"`
	Lock   bool       `json:"lock"`   // 署名後の変更(追加の署名も含む)を認めない
	Signer string     `json:"signer"` // 印に描いた署名者名。証明書の氏名と違えば中止する
	Probe  bool       `json:"probe"`  // 署名せず、証明書の氏名を読むところまで
	TSA    string     `json:"tsa"`    // 空ならタイムスタンプなし(通信しない)
	At     string     `json:"at"`     // 画面で印に描いた時刻(ISO 8601)。署名時刻をこれに揃える
}

const contentsLen = 32768 // 署名データ用に確保する大きさ(バイト)

func text(s string) Raw {
	b := []byte{0xFE, 0xFF}
	for _, u := range utf16.Encode([]rune(s)) {
		b = append(b, byte(u>>8), byte(u))
	}
	return Raw("<" + strings.ToUpper(hex.EncodeToString(b)) + ">")
}
func deflate(b []byte) []byte {
	var w bytes.Buffer
	z := zlib.NewWriter(&w)
	z.Write(b)
	z.Close()
	return w.Bytes()
}
func flag(v any) int { n, _ := integer(v); return n }

// signPDF は元のPDFの末尾に署名を追記する。cms は署名対象範囲のSHA-256を受け取りCMSを返す。
func signPDF(src []byte, o Options, name string, now time.Time, cms func([]byte) ([]byte, error)) ([]byte, error) {
	p, err := openPDF(src)
	if err != nil {
		return nil, err
	}
	rootRef, ok := p.trailer.Get("Root").(Ref)
	if !ok {
		return nil, errPDF
	}
	root := p.get(rootRef).(*Dict)
	if perms, ok := p.get(root.Get("Perms")).(*Dict); ok { // 「以後変更禁止」の証明済みPDF
		if s, ok := p.get(perms.Get("DocMDP")).(*Dict); ok && mdpLevel(p, s) == 1 {
			return nil, errors.New("このPDFは「以後の変更を認めない」設定で証明済みです。署名を足すと前の署名が無効になるため中止しました。")
		}
	}
	if lockedBySignature(p, root) {
		return nil, errors.New("このPDFは、前の署名で「変更ロック」されています。署名を足すと前の署名が無効になるため中止しました。")
	}
	pg, err := p.page(o.Page)
	if err != nil {
		return nil, err
	}
	u := &updater{p: p, off: map[int]int{}, gen: map[int]int{}, next: p.size}
	u.out.Write(src)
	if len(src) > 0 && src[len(src)-1] != '\n' {
		u.out.WriteByte('\n')
	}
	sigRef, fieldRef := u.alloc(), u.alloc()

	field := newDict("Type", Name("Annot"), "Subtype", Name("Widget"), "FT", Name("Sig"),
		"T", text(fmt.Sprintf("MynaQuill_%s_%d", now.Format("20060102T150405-0700"), sigRef.N)), "V", sigRef, "P", pg.ref, "F", 132)
	if len(o.Stamp) == 0 {
		field.Set("Rect", Arr{0, 0, 0, 0})
	} else {
		r := o.Rect
		if !(r[2]-r[0] > 1 && r[3]-r[1] > 1) {
			return nil, errors.New("印の位置が正しくありません。")
		}
		ap, err := stampForm(u, o, pg.rotate)
		if err != nil {
			return nil, err
		}
		field.Set("Rect", Arr{r[0], r[1], r[2], r[3]})
		field.Set("AP", newDict("N", ap))
	}
	if o.Lock {
		lock := u.alloc()
		u.put(lock, newDict("Type", Name("SigFieldLock"), "Action", Name("All"), "P", 1))
		field.Set("Lock", lock)
	}
	u.put(fieldRef, field)

	// ページの注釈一覧に追加
	if ar, ok := pg.d.Get("Annots").(Ref); ok {
		if a, ok := p.get(ar).(Arr); ok {
			u.put(ar, append(append(Arr{}, a...), fieldRef))
		} else {
			d := pg.d.clone()
			d.Set("Annots", Arr{fieldRef})
			u.put(pg.ref, d)
		}
	} else {
		a, _ := pg.d.Get("Annots").(Arr)
		d := pg.d.clone()
		d.Set("Annots", append(append(Arr{}, a...), fieldRef))
		u.put(pg.ref, d)
	}
	// 文書のフォーム一覧に追加
	form, _ := p.get(root.Get("AcroForm")).(*Dict)
	if form == nil {
		form = newDict()
	}
	nf := form.clone()
	fields, _ := p.get(form.Get("Fields")).(Arr)
	nf.Set("Fields", append(append(Arr{}, fields...), fieldRef))
	nf.Set("SigFlags", flag(p.get(form.Get("SigFlags")))|3)
	if fr, ok := root.Get("AcroForm").(Ref); ok {
		u.put(fr, nf)
	} else {
		r := root.clone()
		r.Set("AcroForm", nf)
		u.put(rootRef, r)
	}

	// 署名辞書。Contents と ByteRange は場所だけ確保して後で埋める
	u.begin(sigRef)
	u.out.WriteString("<</Type /Sig /Filter /Adobe.PPKLite /SubFilter /adbe.pkcs7.detached /ByteRange ")
	brAt := u.out.Len()
	u.out.WriteString(strings.Repeat(" ", 48) + " /Contents ")
	cAt := u.out.Len()
	u.out.WriteString("<" + strings.Repeat("0", contentsLen*2) + ">")
	cEnd := u.out.Len()
	z := now.Format("-0700")
	fmt.Fprintf(&u.out, " /M (D:%s%s'%s')", now.Format("20060102150405"), z[:3], z[3:])
	for _, kv := range [][2]string{{"Name", name}, {"Reason", o.Reason}, {"Location", o.Place}} {
		if kv[1] != "" {
			fmt.Fprintf(&u.out, " /%s %s", kv[0], text(kv[1]))
		}
	}
	if o.Lock { // Acrobatの「署名後に文書をロック」と同じ指定
		u.out.WriteString(" /Reference ")
		write(&u.out, Arr{newDict("Type", Name("SigRef"), "TransformMethod", Name("FieldMDP"), "Data", rootRef,
			"TransformParams", newDict("Type", Name("TransformParams"), "Action", Name("All"), "P", 1, "V", Name("1.2")))})
	}
	u.out.WriteString(">>\nendobj\n")
	u.finish()

	b := u.out.Bytes()
	br := fmt.Sprintf("[0 %d %d %d]", cAt, cEnd, len(b)-cEnd)
	copy(b[brAt:brAt+48], br)
	h := sha256.New()
	h.Write(b[:cAt])
	h.Write(b[cEnd:])
	sig, err := cms(h.Sum(nil))
	if err != nil {
		return nil, err
	}
	if len(sig) > contentsLen {
		return nil, errors.New("署名データが想定より大きく、埋め込めません。")
	}
	copy(b[cAt+1:], strings.ToUpper(hex.EncodeToString(sig)))
	if !bytes.HasPrefix(b, src) {
		return nil, errors.New("内部エラー：元のPDFが変化しました。")
	}
	return b, nil
}

// lockedBySignature は、署名済みの欄に「以後の変更を認めない」指定があるかを調べる。
func lockedBySignature(p *PDF, root *Dict) bool {
	form, _ := p.get(root.Get("AcroForm")).(*Dict)
	seen, found := 0, false
	var walk func(v any)
	walk = func(v any) {
		a, _ := p.get(v).(Arr)
		for _, e := range a {
			if seen++; seen > 20000 || found {
				return
			}
			f, _ := p.get(e).(*Dict)
			if f == nil {
				continue
			}
			sig, _ := p.get(f.Get("V")).(*Dict)
			if lock, _ := p.get(f.Get("Lock")).(*Dict); sig != nil && lock != nil {
				if n, ok := integer(p.get(lock.Get("P"))); ok && n == 1 {
					found = true
				}
			}
			if refs, _ := p.get(sig.Get("Reference")).(Arr); sig != nil {
				for _, r := range refs {
					d, _ := p.get(r).(*Dict)
					t, _ := p.get(d.Get("TransformParams")).(*Dict)
					if n, ok := integer(p.get(t.Get("P"))); ok && n == 1 {
						found = true
					}
				}
			}
			walk(f.Get("Kids"))
		}
	}
	walk(form.Get("Fields"))
	return found
}

func mdpLevel(p *PDF, sig *Dict) int {
	a, _ := p.get(sig.Get("Reference")).(Arr)
	for _, v := range a {
		d, _ := p.get(v).(*Dict)
		if d != nil && p.get(d.Get("TransformMethod")) == Name("DocMDP") {
			if t, ok := p.get(d.Get("TransformParams")).(*Dict); ok {
				if n, ok := integer(p.get(t.Get("P"))); ok {
					return n
				}
			}
			return 2
		}
	}
	return 0
}

// stampForm は PNG を透過付き画像として埋め込み、署名の外観を作る。
func stampForm(u *updater, o Options, rotate int) (Ref, error) {
	im, kind, err := image.Decode(bytes.NewReader(o.Stamp))
	if err != nil || kind != "png" {
		return Ref{}, errors.New("印の画像を読み取れません。")
	}
	w, h := im.Bounds().Dx(), im.Bounds().Dy()
	if w*h == 0 || w*h > 16<<20 {
		return Ref{}, errors.New("印の画像の大きさが不適切です。")
	}
	rgb, alpha := make([]byte, 0, w*h*3), make([]byte, 0, w*h)
	for y := im.Bounds().Min.Y; y < im.Bounds().Max.Y; y++ {
		for x := im.Bounds().Min.X; x < im.Bounds().Max.X; x++ {
			r, g, b, a := im.At(x, y).RGBA()
			if a > 0 {
				r, g, b = r*0xFFFF/a, g*0xFFFF/a, b*0xFFFF/a
			}
			rgb = append(rgb, byte(r>>8), byte(g>>8), byte(b>>8))
			alpha = append(alpha, byte(a>>8))
		}
	}
	img := func(cs string) *Dict {
		return newDict("Type", Name("XObject"), "Subtype", Name("Image"), "Width", w, "Height", h, "ColorSpace", Name(cs), "BitsPerComponent", 8, "Filter", Name("FlateDecode"))
	}
	mask, pic, form := u.alloc(), u.alloc(), u.alloc()
	u.stream(mask, img("DeviceGray"), deflate(alpha))
	d := img("DeviceRGB")
	d.Set("SMask", mask)
	u.stream(pic, d, deflate(rgb))
	W, H := o.Rect[2]-o.Rect[0], o.Rect[3]-o.Rect[1]
	m := Arr{1, 0, 0, 1, 0, 0}
	switch rotate { // ページが回転表示されるぶん、印を逆に回しておく
	case 90:
		W, H, m = H, W, Arr{0, 1, -1, 0, 0, 0}
	case 180:
		m = Arr{-1, 0, 0, -1, 0, 0}
	case 270:
		W, H, m = H, W, Arr{0, -1, 1, 0, 0, 0}
	}
	// Acrobatは検証のとき、外観のResources/XObjectに並ぶ物をすべてフォームとみなし、その中のResourcesを読む。
	// 画像を直接並べると「dict オブジェクトを指定してください」で検証が止まるため、内側のフォームを1段はさむ。
	inner := u.alloc()
	u.stream(inner, newDict("Type", Name("XObject"), "Subtype", Name("Form"), "BBox", Arr{0, 0, W, H},
		"Resources", newDict("XObject", newDict("Im0", pic))), []byte(fmt.Sprintf("q %.4f 0 0 %.4f 0 0 cm /Im0 Do Q", W, H)))
	u.stream(form, newDict("Type", Name("XObject"), "Subtype", Name("Form"), "BBox", Arr{0, 0, W, H}, "Matrix", m,
		"Resources", newDict("XObject", newDict("FRM", inner))), []byte("q 1 0 0 1 0 0 cm /FRM Do Q"))
	return form, nil
}

type Result struct {
	PDF      []byte
	Name     string
	NotAfter time.Time
	At       time.Time
	Stamp    *Stamped
}

// signWithCard はカードを1回開いてから閉じるまでの一連の処理。
func signWithCard(c Card, src []byte, o Options, pin string, force bool) (*Result, error) {
	if _, err := openPDF(src); err != nil { // パスワードを送る前にPDF側の問題を洗い出す
		return nil, err
	}
	pb, err := normalizePIN(pin)
	if err != nil {
		return nil, err
	}
	defer wipe(pb)
	if err := selectJPKI(c); err != nil {
		return nil, err
	}
	left, err := pinLeft(c)
	if err != nil {
		return nil, err
	}
	if left == 0 {
		return nil, pinError{0}
	}
	if left <= 2 && !force {
		return nil, fmt.Errorf("残り%d回です。ロックを避けるため送信を止めました。パスワードに確信があるときだけ「残りわずかでも送る」にチェックしてください。", left)
	}
	if o.TSA != "" {
		if err := checkTSA(o.TSA); err != nil {
			return nil, err
		}
	}
	now := time.Now().Truncate(time.Second)
	if t, err := time.Parse(time.RFC3339, o.At); err == nil && t.Sub(now).Abs() < 2*time.Minute {
		now = t.Local()
	}
	// PDFの組み立てだけを先に試し、失敗するPDFならパスワードを送らない
	if _, err := signPDF(src, o, "", now, func([]byte) ([]byte, error) { return []byte{0x30, 0}, nil }); err != nil {
		return nil, err
	}
	if err := verifyPIN(c, pb); err != nil {
		return nil, err
	}
	der, err := readCert(c, efSignCert)
	if err != nil {
		return nil, err
	}
	cert, err := parseCert(der)
	if err != nil {
		return nil, err
	}
	if now.After(cert.NotAfter) {
		return nil, fmt.Errorf("署名用電子証明書の有効期限が%sに切れています。市区町村の窓口で更新が必要です。", cert.NotAfter.Local().Format("2006-01-02"))
	}
	if now.Before(cert.NotBefore) {
		return nil, errors.New("証明書の有効期間より前の日時です。パソコンの時計を確認してください。")
	}
	if o.Probe {
		if cert.Name == "" {
			return nil, errors.New("証明書から氏名を読み取れないため、署名者名入りの印は作れません。別の種類の印を選んでください。")
		}
		return &Result{Name: cert.Name, NotAfter: cert.NotAfter, At: now}, nil
	}
	if o.Signer != "" && o.Signer != cert.Name {
		return nil, errors.New("印の署名者名が、置かれているカードの氏名と一致しません。カードを確かめてやり直してください。")
	}
	var ca *certInfo
	if d, err := readCert(c, efSignCA); err == nil {
		if x, err := parseCert(d); err == nil && issuedBy(cert, x) {
			ca = x
		}
	}
	var st *Stamped
	var stamp func([]byte) ([]byte, error)
	if o.TSA != "" {
		stamp = func(sig []byte) ([]byte, error) {
			s, err := requestStamp(o.TSA, sig)
			if err != nil {
				return nil, err
			}
			st = s
			return s.Token, nil
		}
	}
	out, err := signPDF(src, o, cert.Name, now, func(h []byte) ([]byte, error) {
		return buildCMS(h, cert, ca, now, func(d []byte) ([]byte, error) { return signDigest(c, d) }, stamp)
	})
	if err != nil {
		return nil, err
	}
	return &Result{out, cert.Name, cert.NotAfter, now, st}, nil
}
