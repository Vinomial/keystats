package main

import (
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestStoreRoundTrip(t *testing.T) {
	d := t.TempDir()
	s, _ := NewStore(d)
	a := time.Date(2026, 11, 30, 23, 59, 0, 0, time.Local)
	b := time.Date(2026, 12, 1, 0, 1, 0, 0, time.Local)
	s.AddKey(a, "1E", "", 1)
	s.AddKey(b, "1E", "", 1)
	s.AddKey(b, "1E", "", 1)
	if err := s.Save(); err != nil {
		t.Fatal(err)
	}
	s.Save() // 過去の月はメモリから外れる
	s2, _ := NewStore(d)
	s2.AddKey(b, "1E", "", 1) // 続きから数える
	j, err := s2.Range("2026-12-01", "2026-12-31")
	if err != nil {
		t.Fatal(err)
	}
	var r struct {
		First string
		Hours map[string]Hour
	}
	json.Unmarshal(j, &r)
	if r.First != "2026-11-30" || len(r.Hours) != 1 || r.Hours["2026-12-01T00"].Keys["1E"] != 3 {
		t.Fatalf("%s", j)
	}
}

func TestBrokenFileIsKept(t *testing.T) {
	d := t.TempDir()
	os.WriteFile(filepath.Join(d, "2026-12.json"), []byte("{oops"), 0o600)
	s, _ := NewStore(d)
	s.AddKey(time.Date(2026, 12, 2, 1, 0, 0, 0, time.Local), "1E", "", 1)
	if err := s.Save(); err != nil {
		t.Fatal(err)
	}
	g, _ := filepath.Glob(filepath.Join(d, "*.broken-*"))
	if len(g) != 1 {
		t.Fatal(g)
	}
}

func TestSaveRetriesAfterFailure(t *testing.T) {
	d := t.TempDir()
	s, _ := NewStore(d)
	s.AddKey(time.Date(2026, 12, 2, 1, 0, 0, 0, time.Local), "1E", "", 1)
	tmp := filepath.Join(d, "2026-12.json.tmp")
	os.Mkdir(tmp, 0o700) // 一時ファイルを作れなくする
	if s.Save() == nil {
		t.Fatal("失敗が伝わらない")
	}
	os.Remove(tmp)
	if err := s.Save(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(d, "2026-12.json")); err != nil {
		t.Fatal(err)
	}
}

func TestBrokenConfigIsKept(t *testing.T) {
	d := t.TempDir()
	os.WriteFile(filepath.Join(d, "config.json"), []byte("{oops"), 0o600)
	a, first, err := newApp(d, Config{PPI: 100, Layout: "us"})
	if err != nil || first || a.cfg.PPI != 100 || a.cfg.Layout != "us" || len(a.cfg.Token) < 32 {
		t.Fatal(err, first, a)
	}
	g, _ := filepath.Glob(filepath.Join(d, "config.json.broken-*"))
	if len(g) != 1 {
		t.Fatal(g)
	}
	if b, _ := os.ReadFile(g[0]); string(b) != "{oops" {
		t.Fatalf("%s", b)
	}
}

func TestMappedKeys(t *testing.T) {
	for r, want := range map[uint32]string{0x1E: "1E", 0xE030: "E030", 0xE11D: "PAUSE", 0: ""} {
		scan, flags := mapped(r)
		if g := keyID(scan, flags, 0x41); g != want {
			t.Errorf("%X: %q", r, g)
		}
	}
}

func TestKeyRepeat(t *testing.T) {
	var f keyFilter
	n, now := 0, time.Now()
	p := func(up bool, after time.Duration) {
		now = now.Add(after)
		if f.press("1E", up, now) {
			n++
		}
	}
	p(false, 0)
	p(false, 500*time.Millisecond)
	p(false, 30*time.Millisecond) // 押しっぱなし
	p(true, 30*time.Millisecond)
	p(false, 50*time.Millisecond) // 2回目
	p(false, 5*time.Second)       // 離した通知がないまま押し直し
	if n != 3 {
		t.Fatal(n)
	}
	if keyID(0x2A, 2, 0xFF) != "" || keyID(0x5B, 2, 0x5B) != "E05B" || keyID(0x1D, 4, 0x13) != "PAUSE" || keyID(0x1E, 1, 0x41) != "1E" {
		t.Fatal("keyID")
	}
}

func TestServerGuards(t *testing.T) {
	a, first, err := newApp(t.TempDir(), Config{PPI: 100, Layout: "jis"})
	if err != nil || !first {
		t.Fatal(err, first)
	}
	a.addr = "127.0.0.1:47811"
	do := func(host, token, method, path, body string) int {
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		r.Host = host
		r.Header.Set("X-Token", token)
		w := httptest.NewRecorder()
		a.handler().ServeHTTP(w, r)
		return w.Code
	}
	q := "/api/data?from=2026-12-01&to=2026-12-31"
	for _, c := range []struct {
		host, tok, m, p, b string
		want               int
	}{
		{a.addr, a.cfg.Token, "GET", q, "", 200},
		{a.addr, "", "GET", q, "", 403},
		{"evil.example:47811", a.cfg.Token, "GET", q, "", 403},
		{a.addr, a.cfg.Token, "GET", "/api/data?from=x", "", 400},
		{a.addr, a.cfg.Token, "POST", "/api/config", `{"ppi":1,"layout":"us"}`, 400},
		{a.addr, a.cfg.Token, "POST", "/api/config", `{"ppi":140,"layout":"us"}`, 200},
	} {
		if g := do(c.host, c.tok, c.m, c.p, c.b); g != c.want {
			t.Errorf("%+v: %d", c, g)
		}
	}
	if a.cfg.PPI != 140 {
		t.Error("config not applied")
	}
}

func TestCombo(t *testing.T) {
	now := time.Now()
	yes, no := func(byte) bool { return true }, func(byte) bool { return false }
	for _, c := range []struct {
		held []string
		id   string
		want string
	}{
		{nil, "2E", ""},
		{[]string{"1D"}, "2E", "C-2E"},
		{[]string{"36"}, "2E", ""}, // Shiftだけは文字の入力
		{[]string{"E05B", "2A"}, "1F", "SW-1F"},
		{[]string{"2A", "E01D"}, "2C", "CS-2C"},
		{[]string{"1D"}, "2A", ""}, // 修飾キーそのもの
		{[]string{"1E"}, "2E", ""},
	} {
		var f keyFilter
		for _, h := range c.held {
			f.press(h, false, now)
		}
		if g := f.combo(c.id, now, no); g != c.want {
			t.Errorf("%+v: %q", c, g)
		}
	}
	var f keyFilter
	f.press("E05B", false, now)
	later := now.Add(time.Minute)
	if g := f.combo("1E", later, no); g != "" {
		t.Errorf("離した通知のないWinを数えた: %q", g)
	}
	if g := f.combo("1E", later, yes); g != "W-1E" {
		t.Errorf("長く押しているWin: %q", g)
	}
	f.press("E05B", true, later)
	if g := f.combo("1E", later, yes); g != "" {
		t.Errorf("離したWin: %q", g)
	}
}

func TestSpeedAndCombosAreStored(t *testing.T) {
	d := t.TempDir()
	// 項目を足す前の記録に続けて数える
	os.WriteFile(filepath.Join(d, "2026-12.json"), []byte(`{"2026-12-02T01":{"k":{"2E":4},"c":[0,0,0,0,0]}}`), 0o600)
	s, _ := NewStore(d)
	var v speed
	at := time.Date(2026, 12, 2, 1, 0, 0, 0, time.Local)
	for _, sec := range []int{0, 10, 20, 70, 75} { // 60秒間の最多は3回
		n := at.Add(time.Duration(sec) * time.Second)
		s.AddKey(n, "2E", "C-2E", v.add(n))
	}
	if err := s.Save(); err != nil {
		t.Fatal(err)
	}
	s2, _ := NewStore(d)
	h, err := s2.read("2026-12")
	if g := h["2026-12-02T01"]; err != nil || g.Peak != 3 || g.Combos["C-2E"] != 5 || g.Keys["2E"] != 9 {
		t.Fatal(err, g)
	}
}
