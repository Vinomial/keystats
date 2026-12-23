package main

import (
	"crypto/rand"
	"crypto/subtle"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sync"
	"sync/atomic"
	"time"
)

//go:embed dashboard.html
var dashboard []byte

// version はビルド時に -ldflags "-X main.version=..." で埋め込む.
var version = "dev"

type Config struct {
	Token  string  `json:"token"`
	PPI    float64 `json:"ppi"`    // 画面の1インチあたりのピクセル数(距離の換算用)
	Layout string  `json:"layout"` // "jis" または "us"
}

type App struct {
	store  *Store
	dir    string
	cfgMu  sync.Mutex
	cfg    Config
	paused atomic.Bool
	addr   string
}

// newApp は設定を読む.初回起動なら first が true.
func newApp(dir string, def Config) (a *App, first bool, err error) {
	st, err := NewStore(filepath.Join(dir, "data"))
	if err != nil {
		return nil, false, err
	}
	a = &App{store: st, dir: dir, cfg: def}
	b, err := os.ReadFile(a.cfgPath())
	if errors.Is(err, fs.ErrNotExist) {
		first = true
	} else if err != nil {
		return nil, false, err
	} else if json.Unmarshal(b, &a.cfg) != nil {
		if err := keepBroken(a.cfgPath(), time.Now()); err != nil {
			return nil, false, err
		}
		a.cfg = def
	}
	if len(a.cfg.Token) < 32 {
		t := make([]byte, 16)
		if _, err := rand.Read(t); err != nil {
			return nil, false, err
		}
		a.cfg.Token = hex.EncodeToString(t)
	}
	if !validPPI(a.cfg.PPI) {
		a.cfg.PPI = 96
	}
	if !validLayout(a.cfg.Layout) {
		a.cfg.Layout = "jis"
	}
	return a, first, a.saveConfig()
}

func validPPI(p float64) bool { return p >= 40 && p <= 800 }

func validLayout(l string) bool { return l == "jis" || l == "us" }

func (a *App) cfgPath() string { return filepath.Join(a.dir, "config.json") }

func (a *App) saveConfig() error {
	b, err := json.MarshalIndent(a.cfg, "", "  ")
	if err != nil {
		return err
	}
	return writeFile(a.cfgPath(), b)
}

func (a *App) URL() string { return "http://" + a.addr + "/#" + a.cfg.Token }

// serve はこのPCの中からだけ開ける統計画面を用意する.
func (a *App) serve() error {
	var ln net.Listener
	var err error
	for p := 47811; p < 47821; p++ {
		if ln, err = net.Listen("tcp4", fmt.Sprintf("127.0.0.1:%d", p)); err == nil {
			break
		}
	}
	if ln == nil {
		return err
	}
	a.addr = ln.Addr().String()
	srv := &http.Server{Handler: a.handler(), ReadHeaderTimeout: 5 * time.Second}
	go srv.Serve(ln)
	return nil
}

var dateRe = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}$`)

func (a *App) handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Content-Security-Policy",
			"default-src 'none'; style-src 'unsafe-inline'; script-src 'unsafe-inline'; connect-src 'self'; img-src data:; frame-ancestors 'none'")
		w.Write(dashboard)
	})
	mux.HandleFunc("/api/data", func(w http.ResponseWriter, r *http.Request) {
		from, to := r.URL.Query().Get("from"), r.URL.Query().Get("to")
		if !dateRe.MatchString(from) || !dateRe.MatchString(to) {
			http.Error(w, "bad date", http.StatusBadRequest)
			return
		}
		b, err := a.store.Range(from, to)
		if err != nil {
			http.Error(w, "read error", http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.Write(b)
	})
	mux.HandleFunc("/api/config", func(w http.ResponseWriter, r *http.Request) {
		a.cfgMu.Lock()
		defer a.cfgMu.Unlock()
		if r.Method == http.MethodPost {
			n := a.cfg
			if json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&n) != nil ||
				!validPPI(n.PPI) || !validLayout(n.Layout) {
				http.Error(w, "bad config", http.StatusBadRequest)
				return
			}
			a.cfg.PPI, a.cfg.Layout = n.PPI, n.Layout
			if err := a.saveConfig(); err != nil {
				http.Error(w, "save error", http.StatusInternalServerError)
				return
			}
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{
			"ppi": a.cfg.PPI, "layout": a.cfg.Layout, "paused": a.paused.Load(), "version": version})
	})
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		// 他のWebサイトから読み取られないように,宛先と合言葉を確かめる
		if r.Host != a.addr {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		if len(r.URL.Path) > 4 && r.URL.Path[:5] == "/api/" &&
			subtle.ConstantTimeCompare([]byte(r.Header.Get("X-Token")), []byte(a.cfg.Token)) != 1 {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		mux.ServeHTTP(w, r)
	})
}
