package main

// PDFの読み取りと「追記」だけを行う最小限の処理。元の内容は1バイトも変えず、末尾に署名を足す。

import (
	"bytes"
	"compress/zlib"
	"errors"
	"fmt"
	"io"
	"sort"
	"strconv"
)

type (
	Name string // '/'を除いた生の表記
	Raw  string // 数値・文字列・true/false/null をそのまま保持
	Ref  struct{ N, G int }
	Arr  []any
	Dict struct {
		K []string
		M map[string]any
	}
)

func (d *Dict) Get(k string) any {
	if d == nil {
		return nil
	}
	return d.M[k]
}
func (d *Dict) Set(k string, v any) {
	if _, ok := d.M[k]; !ok {
		d.K = append(d.K, k)
	}
	d.M[k] = v
}
func newDict(kv ...any) *Dict {
	d := &Dict{M: map[string]any{}}
	for i := 0; i < len(kv); i += 2 {
		d.Set(kv[i].(string), kv[i+1])
	}
	return d
}
func (d *Dict) clone() *Dict {
	n := &Dict{K: append([]string(nil), d.K...), M: map[string]any{}}
	for k, v := range d.M {
		n.M[k] = v
	}
	return n
}

func write(w *bytes.Buffer, v any) {
	switch x := v.(type) {
	case Name:
		w.WriteString("/" + string(x))
	case Raw:
		w.WriteString(string(x))
	case int:
		w.WriteString(strconv.Itoa(x))
	case float64:
		w.WriteString(strconv.FormatFloat(x, 'f', 4, 64))
	case Ref:
		fmt.Fprintf(w, "%d %d R", x.N, x.G)
	case Arr:
		w.WriteByte('[')
		for i, e := range x {
			if i > 0 {
				w.WriteByte(' ')
			}
			write(w, e)
		}
		w.WriteByte(']')
	case *Dict:
		w.WriteString("<<")
		for _, k := range x.K {
			w.WriteString("/" + k + " ")
			write(w, x.M[k])
			w.WriteByte(' ')
		}
		w.WriteString(">>")
	default:
		w.WriteString("null")
	}
}

type lexer struct {
	b     []byte
	p     int
	depth int
}

var errSyntax = errors.New("syntax")

func isSpace(c byte) bool { return c == 0 || c == 9 || c == 10 || c == 12 || c == 13 || c == 32 }
func isDelim(c byte) bool { return bytes.IndexByte([]byte("()<>[]{}/%"), c) >= 0 }
func (l *lexer) skip() {
	for l.p < len(l.b) {
		if isSpace(l.b[l.p]) {
			l.p++
		} else if l.b[l.p] == '%' {
			for l.p < len(l.b) && l.b[l.p] != 10 && l.b[l.p] != 13 {
				l.p++
			}
		} else {
			return
		}
	}
}
func (l *lexer) word() string {
	s := l.p
	for l.p < len(l.b) && !isSpace(l.b[l.p]) && !isDelim(l.b[l.p]) {
		l.p++
	}
	return string(l.b[s:l.p])
}
func (l *lexer) int() (int, bool) {
	l.skip()
	n, err := strconv.Atoi(l.word())
	return n, err == nil
}
func (l *lexer) keyword(k string) bool {
	l.skip()
	if bytes.HasPrefix(l.b[min(l.p, len(l.b)):], []byte(k)) {
		l.p += len(k)
		return true
	}
	return false
}
func (l *lexer) obj() (any, error) {
	l.depth++
	defer func() { l.depth-- }()
	l.skip()
	if l.p >= len(l.b) || l.depth > 200 {
		return nil, errSyntax
	}
	switch c := l.b[l.p]; {
	case c == '/':
		l.p++
		return Name(l.word()), nil
	case c == '(':
		s, n := l.p, 0
		for ; l.p < len(l.b); l.p++ {
			switch l.b[l.p] {
			case '\\':
				l.p++
			case '(':
				n++
			case ')':
				if n--; n == 0 {
					l.p++
					return Raw(l.b[s:l.p]), nil
				}
			}
		}
		return nil, errSyntax
	case c == '[':
		l.p++
		a := Arr{}
		for {
			l.skip()
			if l.p >= len(l.b) {
				return nil, errSyntax
			}
			if l.b[l.p] == ']' {
				l.p++
				return a, nil
			}
			v, err := l.obj()
			if err != nil {
				return nil, err
			}
			a = append(a, v)
		}
	case c == '<' && l.p+1 < len(l.b) && l.b[l.p+1] == '<':
		l.p += 2
		d := newDict()
		for {
			l.skip()
			if l.keyword(">>") {
				return d, nil
			}
			k, err := l.obj()
			if err != nil {
				return nil, err
			}
			kn, ok := k.(Name)
			if !ok {
				return nil, errSyntax
			}
			v, err := l.obj()
			if err != nil {
				return nil, err
			}
			d.Set(string(kn), v)
		}
	case c == '<':
		i := bytes.IndexByte(l.b[l.p:], '>')
		if i < 0 {
			return nil, errSyntax
		}
		s := l.p
		l.p += i + 1
		return Raw(l.b[s:l.p]), nil
	}
	w := l.word()
	if w == "" {
		return nil, errSyntax
	}
	if n, err := strconv.Atoi(w); err == nil && n >= 0 && w[0] != '+' { // "n g R" か
		s := l.p
		if g, ok := l.int(); ok && g >= 0 {
			l.skip()
			if l.p < len(l.b) && l.b[l.p] == 'R' && (l.p+1 == len(l.b) || isSpace(l.b[l.p+1]) || isDelim(l.b[l.p+1])) {
				l.p++
				return Ref{n, g}, nil
			}
		}
		l.p = s
	}
	return Raw(w), nil
}

func num(v any) (float64, bool) {
	switch x := v.(type) {
	case Raw:
		f, err := strconv.ParseFloat(string(x), 64)
		return f, err == nil
	case int:
		return float64(x), true
	}
	return 0, false
}
func integer(v any) (int, bool) { f, ok := num(v); return int(f), ok && f == float64(int(f)) }

type entry struct{ off, gen, stm, idx int } // stm>0 なら圧縮オブジェクト
type PDF struct {
	b         []byte
	base      int // "%PDF-" の位置
	x         map[int]entry
	trailer   *Dict
	last      int  // 最後の startxref の値
	xrefStm   bool // 最後の索引がストリーム形式か
	size      int
	objstm    map[int][]byte
	resolving int
}

var errPDF = errors.New("このPDFは構造を読み取れません。ブラウザなどで「PDFとして保存(印刷)」し直したファイルでお試しください。")

func openPDF(b []byte) (*PDF, error) {
	h := bytes.Index(b[:min(len(b), 1024)], []byte("%PDF-"))
	if h < 0 {
		return nil, errors.New("PDFファイルではありません。")
	}
	i := bytes.LastIndex(b, []byte("startxref"))
	if i < 0 {
		return nil, errPDF
	}
	p := &PDF{b: b, base: h, x: map[int]entry{}, objstm: map[int][]byte{}}
	l := &lexer{b: b, p: i + 9}
	n, ok := l.int()
	if !ok {
		return nil, errPDF
	}
	p.last = n
	seen := map[int]bool{}
	free := map[int]bool{}
	var load func(off int, first bool) error
	load = func(off int, first bool) error {
		if seen[off] || off < 0 || off+h >= len(b) {
			return nil
		}
		seen[off] = true
		l := &lexer{b: b, p: off + h}
		put := func(n int, e entry, isFree bool) {
			if _, ok := p.x[n]; ok || free[n] {
				return
			}
			if isFree {
				free[n] = true
			} else {
				p.x[n] = e
			}
		}
		var t *Dict
		if l.keyword("xref") {
			for {
				if l.keyword("trailer") {
					break
				}
				s, ok1 := l.int()
				c, ok2 := l.int()
				if !ok1 || !ok2 {
					return errPDF
				}
				for k := 0; k < c; k++ {
					o, ok1 := l.int()
					g, ok2 := l.int()
					l.skip()
					w := l.word()
					if !ok1 || !ok2 || (w != "n" && w != "f") {
						return errPDF
					}
					put(s+k, entry{off: o, gen: g}, w == "f")
				}
			}
			v, err := l.obj()
			if err != nil {
				return errPDF
			}
			t, ok = v.(*Dict)
			if !ok {
				return errPDF
			}
			if x, ok := integer(t.Get("XRefStm")); ok {
				if err := load(x, false); err != nil {
					return err
				}
			}
		} else {
			d, raw, err := p.streamAt(off)
			if err != nil {
				return errPDF
			}
			data, err := p.decode(d, raw)
			if err != nil {
				return err
			}
			t = d
			wa, _ := d.Get("W").(Arr)
			if len(wa) < 3 {
				return errPDF
			}
			var w [3]int
			for k := range w {
				w[k], _ = integer(wa[k])
				if w[k] < 0 || w[k] > 8 {
					return errPDF
				}
			}
			size, _ := integer(d.Get("Size"))
			ix, ok := d.Get("Index").(Arr)
			if !ok {
				ix = Arr{0, size}
			}
			rl := w[0] + w[1] + w[2]
			for k := 0; k+1 < len(ix) && rl > 0; k += 2 {
				s, _ := integer(ix[k])
				c, _ := integer(ix[k+1])
				for q := 0; q < c && len(data) >= rl; q++ {
					var f [3]int
					f[0] = 1
					o := 0
					for z := range w {
						if w[z] > 0 {
							f[z] = 0
						}
						for y := 0; y < w[z]; y++ {
							f[z] = f[z]<<8 | int(data[o])
							o++
						}
					}
					data = data[rl:]
					switch f[0] {
					case 0:
						put(s+q, entry{}, true)
					case 1:
						put(s+q, entry{off: f[1], gen: f[2]}, false)
					case 2:
						put(s+q, entry{stm: f[1], idx: f[2]}, false)
					}
				}
			}
			if first {
				p.xrefStm = true
			}
		}
		if s, ok := integer(t.Get("Size")); ok && s > p.size {
			p.size = s
		}
		if first {
			p.trailer = t
		}
		if pv, ok := integer(t.Get("Prev")); ok {
			return load(pv, false)
		}
		return nil
	}
	if err := load(n, true); err != nil {
		return nil, err
	}
	if p.trailer == nil {
		return nil, errPDF
	}
	for n := range p.x {
		if n >= p.size {
			p.size = n + 1
		}
	}
	if p.trailer.Get("Encrypt") != nil {
		return nil, errors.New("パスワードや編集制限のかかったPDFには署名できません。制限を外したPDFを使ってください。")
	}
	if _, ok := p.get(p.trailer.Get("Root")).(*Dict); !ok {
		return nil, errPDF
	}
	return p, nil
}

func (p *PDF) streamAt(off int) (*Dict, []byte, error) {
	l := &lexer{b: p.b, p: off + p.base}
	if off < 0 || l.p >= len(p.b) {
		return nil, nil, errSyntax
	}
	l.int()
	l.int()
	if !l.keyword("obj") {
		return nil, nil, errSyntax
	}
	v, err := l.obj()
	if err != nil {
		return nil, nil, err
	}
	d, ok := v.(*Dict)
	if !ok || !l.keyword("stream") {
		return nil, nil, errSyntax
	}
	if l.p < len(p.b) && p.b[l.p] == 13 {
		l.p++
	}
	if l.p < len(p.b) && p.b[l.p] == 10 {
		l.p++
	}
	n, ok := integer(p.get(d.Get("Length")))
	if !ok || n < 0 || l.p+n > len(p.b) {
		return nil, nil, errSyntax
	}
	return d, p.b[l.p : l.p+n], nil
}

func (p *PDF) decode(d *Dict, raw []byte) ([]byte, error) {
	f := p.get(d.Get("Filter"))
	parms := p.get(d.Get("DecodeParms"))
	if a, ok := f.(Arr); ok {
		if len(a) == 0 {
			f = nil
		} else if len(a) == 1 {
			f = p.get(a[0])
			if b, ok := parms.(Arr); ok && len(b) == 1 {
				parms = p.get(b[0])
			}
		}
	}
	if f == nil {
		return raw, nil
	}
	if f != Name("FlateDecode") {
		return nil, errPDF
	}
	z, err := zlib.NewReader(bytes.NewReader(raw))
	if err != nil {
		return nil, errPDF
	}
	out, err := io.ReadAll(io.LimitReader(z, 200<<20))
	if err != nil && len(out) == 0 {
		return nil, errPDF
	}
	pd, _ := parms.(*Dict)
	pred, _ := integer(pd.Get("Predictor"))
	if pred < 10 {
		if pred > 1 {
			return nil, errPDF
		}
		return out, nil
	}
	col, ok := integer(pd.Get("Columns"))
	if !ok {
		col = 1
	}
	if col < 1 || col > 1<<16 {
		return nil, errPDF
	}
	prev := make([]byte, col)
	var res []byte
	for len(out) > col {
		t, row := out[0], append([]byte(nil), out[1:col+1]...)
		out = out[col+1:]
		for i := range row {
			var a, c byte
			if i > 0 {
				a, c = row[i-1], prev[i-1]
			}
			switch t {
			case 1:
				row[i] += a
			case 2:
				row[i] += prev[i]
			case 3:
				row[i] += byte((int(a) + int(prev[i])) / 2)
			case 4:
				pa, pb, pc := abs(int(prev[i])-int(c)), abs(int(a)-int(c)), abs(int(a)+int(prev[i])-2*int(c))
				if pa <= pb && pa <= pc {
					row[i] += a
				} else if pb <= pc {
					row[i] += prev[i]
				} else {
					row[i] += c
				}
			}
		}
		res = append(res, row...)
		prev = row
	}
	return res, nil
}
func abs(a int) int {
	if a < 0 {
		return -a
	}
	return a
}

// get は参照をたどって実体を返す(ストリームは辞書だけ)。
func (p *PDF) get(v any) any {
	r, ok := v.(Ref)
	if !ok {
		return v
	}
	if p.resolving > 50 {
		return nil
	}
	p.resolving++
	defer func() { p.resolving-- }()
	e, ok := p.x[r.N]
	if !ok {
		return nil
	}
	if e.stm > 0 {
		data, ok := p.objstm[e.stm]
		se := p.x[e.stm]
		d, raw, err := p.streamAt(se.off)
		if err != nil || se.stm > 0 {
			return nil
		}
		if !ok {
			if data, err = p.decode(d, raw); err != nil {
				return nil
			}
			p.objstm[e.stm] = data
		}
		n, _ := integer(p.get(d.Get("N")))
		first, _ := integer(p.get(d.Get("First")))
		l := &lexer{b: data}
		for i := 0; i < n; i++ {
			on, _ := l.int()
			off, ok := l.int()
			if ok && on == r.N && first+off >= 0 && first+off < len(data) {
				o, err := (&lexer{b: data, p: first + off}).obj()
				if err != nil {
					return nil
				}
				return p.get(o)
			}
		}
		return nil
	}
	l := &lexer{b: p.b, p: e.off + p.base}
	if e.off < 0 || l.p >= len(p.b) {
		return nil
	}
	n, ok1 := l.int()
	l.int()
	if !ok1 || n != r.N || !l.keyword("obj") {
		return nil
	}
	o, err := l.obj()
	if err != nil {
		return nil
	}
	return p.get(o)
}

type pageInfo struct {
	ref    Ref
	d      *Dict
	rotate int
}

func (p *PDF) page(want int) (*pageInfo, error) {
	root := p.get(p.trailer.Get("Root")).(*Dict)
	i := 0
	seen := map[Ref]bool{}
	var walk func(v any, rot int) *pageInfo
	walk = func(v any, rot int) *pageInfo {
		r, ok := v.(Ref)
		d, ok2 := p.get(v).(*Dict)
		if !ok || !ok2 || seen[r] {
			return nil
		}
		seen[r] = true
		if q, ok := integer(p.get(d.Get("Rotate"))); ok {
			rot = q
		}
		if k, ok := p.get(d.Get("Kids")).(Arr); ok {
			for _, c := range k {
				if f := walk(c, rot); f != nil {
					return f
				}
			}
			return nil
		}
		if i == want {
			return &pageInfo{r, d, ((rot % 360) + 360) % 360}
		}
		i++
		return nil
	}
	if f := walk(root.Get("Pages"), 0); f != nil {
		return f, nil
	}
	return nil, errPDF
}

/* ---- 追記 ---- */
type updater struct {
	p    *PDF
	out  bytes.Buffer
	off  map[int]int
	gen  map[int]int
	next int
}

func (u *updater) alloc() Ref { u.next++; return Ref{u.next - 1, 0} }
func (u *updater) begin(r Ref) {
	u.off[r.N] = u.out.Len() - u.p.base
	u.gen[r.N] = r.G
	fmt.Fprintf(&u.out, "%d %d obj\n", r.N, r.G)
}
func (u *updater) put(r Ref, v any) {
	u.begin(r)
	write(&u.out, v)
	u.out.WriteString("\nendobj\n")
}
func (u *updater) stream(r Ref, d *Dict, data []byte) {
	d.Set("Length", len(data))
	u.begin(r)
	write(&u.out, d)
	u.out.WriteString("\nstream\n")
	u.out.Write(data)
	u.out.WriteString("\nendstream\nendobj\n")
}
func (u *updater) finish() {
	t := newDict()
	for _, k := range []string{"Root", "Info", "ID"} {
		if v := u.p.trailer.Get(k); v != nil {
			t.Set(k, v)
		}
	}
	t.Set("Prev", u.p.last)
	var self Ref
	if u.p.xrefStm {
		self = u.alloc()
		u.off[self.N] = u.out.Len() - u.p.base
	}
	start := u.out.Len() - u.p.base
	ns := make([]int, 0, len(u.off))
	for n := range u.off {
		ns = append(ns, n)
	}
	sort.Ints(ns)
	t.Set("Size", u.next)
	var ix Arr
	var tab, bin bytes.Buffer
	for i := 0; i < len(ns); {
		j := i
		for j < len(ns) && ns[j] == ns[i]+j-i {
			j++
		}
		ix = append(ix, ns[i], j-i)
		fmt.Fprintf(&tab, "%d %d\n", ns[i], j-i)
		for ; i < j; i++ {
			o, g := u.off[ns[i]], u.gen[ns[i]]
			fmt.Fprintf(&tab, "%010d %05d n \n", o, g)
			bin.Write([]byte{1, byte(o >> 24), byte(o >> 16), byte(o >> 8), byte(o), byte(g >> 8), byte(g)})
		}
	}
	if u.p.xrefStm {
		t.Set("Type", Name("XRef"))
		t.Set("W", Arr{1, 4, 2})
		t.Set("Index", ix)
		t.Set("Length", bin.Len())
		fmt.Fprintf(&u.out, "%d 0 obj\n", self.N)
		write(&u.out, t)
		u.out.WriteString("\nstream\n")
		u.out.Write(bin.Bytes())
		u.out.WriteString("\nendstream\nendobj\n")
	} else {
		u.out.WriteString("xref\n")
		u.out.Write(tab.Bytes())
		u.out.WriteString("trailer\n")
		write(&u.out, t)
		u.out.WriteString("\n")
	}
	fmt.Fprintf(&u.out, "startxref\n%d\n%%%%EOF\n", start)
}
