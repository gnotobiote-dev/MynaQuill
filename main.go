package main

import (
	"crypto/rand"
	"crypto/subtle"
	"embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const version = "1.8.1"

//go:embed all:web
var webFS embed.FS

var (
	mu      sync.Mutex // カードは同時に1つの処理だけが使う
	clients atomic.Int64
	lastBye atomic.Int64
)

func findCard() (Card, string, error) {
	rs, err := listReaders()
	if err != nil {
		return nil, "", err
	}
	if len(rs) == 0 {
		return nil, "", errors.New("カードリーダーが見つかりません。接続を確認してください。")
	}
	var last error
	for _, r := range rs {
		c, err := openCard(r)
		if err != nil {
			last = err
			continue
		}
		if c == nil {
			continue
		}
		if err = selectJPKI(c); err == nil {
			return c, r, nil
		}
		last = err
		c.Close()
	}
	if last == nil {
		last = errors.New("カードが置かれていません。")
	}
	return nil, "", last
}

func settingsPath() (string, error) {
	d, err := os.UserConfigDir() // Windowsでは %AppData%
	return filepath.Join(d, "MynaQuill", "settings.json"), err
}

func reply(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(v)
}
func fail(w http.ResponseWriter, err error) {
	m := map[string]any{"error": err.Error()}
	var pe pinError
	if errors.As(err, &pe) {
		m["left"] = pe.Left
	}
	reply(w, 422, m)
}

func handler(token, host string) http.Handler {
	sub, _ := fs.Sub(webFS, "web")
	files := http.FileServer(http.FS(sub))
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, ".mjs") {
			w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
		}
		files.ServeHTTP(w, r)
	})
	mux.HandleFunc("/api/live", func(w http.ResponseWriter, r *http.Request) { // 画面が開いている間つながり続ける
		clients.Add(1)
		defer func() { clients.Add(-1); lastBye.Store(time.Now().UnixNano()) }()
		w.Header().Set("Content-Type", "text/event-stream")
		f, _ := w.(http.Flusher)
		for {
			if _, err := w.Write([]byte(": .\n\n")); err != nil {
				return
			}
			if f != nil {
				f.Flush()
			}
			select {
			case <-r.Context().Done():
				return
			case <-time.After(10 * time.Second):
			}
		}
	})
	mux.HandleFunc("/api/version", func(w http.ResponseWriter, r *http.Request) { reply(w, 200, map[string]any{"version": version}) })
	mux.HandleFunc("/api/settings", func(w http.ResponseWriter, r *http.Request) { // 印の設定だけを保存する
		p, err := settingsPath()
		if err != nil {
			fail(w, errors.New("設定の保存場所が分かりません。"))
			return
		}
		switch r.Method {
		case "GET":
			b, err := os.ReadFile(p)
			if err != nil || !json.Valid(b) {
				b = []byte("null")
			}
			reply(w, 200, json.RawMessage(b))
		case "PUT":
			b, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 32<<20))
			if err == nil && !json.Valid(b) {
				err = errors.New("形式")
			}
			if err == nil {
				err = os.MkdirAll(filepath.Dir(p), 0o700)
			}
			if err == nil {
				err = os.WriteFile(p, b, 0o600)
			}
			if err != nil {
				fail(w, errors.New("印の設定を保存できませんでした。"))
				return
			}
			reply(w, 200, map[string]any{})
		case "DELETE":
			if err := os.Remove(p); err != nil && !os.IsNotExist(err) {
				fail(w, errors.New("印の設定を消せませんでした。"))
				return
			}
			reply(w, 200, map[string]any{})
		default:
			http.Error(w, "method", 405)
		}
	})
	mux.HandleFunc("/api/card", func(w http.ResponseWriter, r *http.Request) {
		if !mu.TryLock() {
			reply(w, 200, map[string]any{"busy": true})
			return
		}
		defer mu.Unlock()
		c, rd, err := findCard()
		if err != nil {
			reply(w, 200, map[string]any{"error": err.Error()})
			return
		}
		defer c.Close()
		n, err := pinLeft(c)
		if err != nil {
			reply(w, 200, map[string]any{"error": err.Error()})
			return
		}
		reply(w, 200, map[string]any{"reader": rd, "left": n})
	})
	mux.HandleFunc("/api/sign", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "POST" {
			http.Error(w, "method", 405)
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, 420<<20)
		var q struct {
			PDF   []byte `json:"pdf"`
			PIN   string `json:"pin"`
			Force bool   `json:"force"`
			Options
		}
		if err := json.NewDecoder(r.Body).Decode(&q); err != nil {
			fail(w, errors.New("PDFを受け取れませんでした。300MBを超えるファイルは扱えません。"))
			return
		}
		mu.Lock()
		defer mu.Unlock()
		c, _, err := findCard()
		if err != nil {
			fail(w, err)
			return
		}
		defer c.Close()
		res, err := signWithCard(c, q.PDF, q.Options, q.PIN, q.Force)
		if err != nil {
			fail(w, err)
			return
		}
		m := map[string]any{"pdf": res.PDF, "name": res.Name, "until": res.NotAfter.Local().Format("2006-01-02"), "at": res.At.Format(isoTime)}
		if s := res.Stamp; s != nil {
			m["stamp"] = map[string]any{"time": s.Time.Local().Format(isoTime), "name": s.Name, "trusted": s.Trusted, "gap": int(s.Time.Sub(res.At).Seconds())}
		}
		reply(w, 200, m)
	})
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Cache-Control", "no-store")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Content-Security-Policy", "default-src 'self'; img-src 'self' blob: data:; style-src 'self' 'unsafe-inline'; font-src 'self' data: blob:; script-src 'self' 'wasm-unsafe-eval'; worker-src 'self' blob:; frame-ancestors 'none'; form-action 'none'; base-uri 'none'")
		if r.Host != host { // 外部サイトからのDNSすり替え対策
			http.Error(w, "forbidden", 403)
			return
		}
		if strings.HasPrefix(r.URL.Path, "/api/") {
			t := r.Header.Get("X-Token")
			if r.URL.Path == "/api/live" {
				t = r.URL.Query().Get("t")
			}
			o := r.Header.Get("Origin")
			if subtle.ConstantTimeCompare([]byte(t), []byte(token)) != 1 || (o != "" && o != "http://"+host) {
				http.Error(w, "forbidden", 403)
				return
			}
		}
		mux.ServeHTTP(w, r)
	})
}

func main() {
	l, err := net.Listen("tcp", "127.0.0.1:0") // このパソコンの中だけで待ち受ける
	if err != nil {
		fatalBox("起動できませんでした：" + err.Error())
		os.Exit(1)
	}
	b := make([]byte, 24)
	if _, err := rand.Read(b); err != nil {
		os.Exit(1)
	}
	token, host := hex.EncodeToString(b), l.Addr().String()
	lastBye.Store(time.Now().Add(110 * time.Second).UnixNano())
	go func() { // 画面を閉じて少したてば終了
		for range time.Tick(2 * time.Second) {
			if clients.Load() == 0 && time.Since(time.Unix(0, lastBye.Load())) > 10*time.Second && mu.TryLock() {
				os.Exit(0)
			}
		}
	}()
	openBrowser("http://" + host + "/#" + token)
	srv := &http.Server{Handler: handler(token, host), ReadHeaderTimeout: 10 * time.Second}
	if err := srv.Serve(l); err != nil {
		fatalBox(err.Error())
	}
}
