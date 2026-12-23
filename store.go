package main

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"sync"
	"time"
)

// Hour は1時間分の集計.押した順番や文章は記録せず,回数だけを持つ.
type Hour struct {
	Keys   map[string]int `json:"k,omitempty"` // スキャンコード → 打鍵数
	Dist   float64        `json:"d,omitempty"` // カーソルの移動距離(ピクセル)
	Clicks [5]int         `json:"c"`           // 左,右,中,戻る,進む
	Wheel  float64        `json:"w,omitempty"` // ホイールの目盛り数
	Combos map[string]int `json:"s,omitempty"` // ショートカット("C-2E" = Ctrl+C)→ 回数
	Peak   int            `json:"p,omitempty"` // 60秒間の最多打鍵数
}

type month struct {
	hours map[string]*Hour // "2026-12-23T22" → 集計
	dirty bool
}

// Store は月ごとのJSONファイルに集計を保存する.
type Store struct {
	dir    string
	mu     sync.Mutex // months を守る
	saveMu sync.Mutex // ファイル書き込みを直列にする
	months map[string]*month
}

const hourLayout = "2006-01-02T15"

var monthFile = regexp.MustCompile(`^\d{4}-\d{2}\.json$`)

func NewStore(dir string) (*Store, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	return &Store{dir: dir, months: map[string]*month{}}, nil
}

func (s *Store) read(name string) (map[string]*Hour, error) {
	b, err := os.ReadFile(filepath.Join(s.dir, name+".json"))
	if errors.Is(err, fs.ErrNotExist) {
		return map[string]*Hour{}, nil
	}
	if err != nil {
		return nil, err
	}
	h := map[string]*Hour{}
	if err := json.Unmarshal(b, &h); err != nil {
		return nil, err
	}
	for k, v := range h {
		if v == nil {
			delete(h, k)
		}
	}
	return h, nil
}

// Add は時刻 t の集計を f で更新する.
func (s *Store) Add(t time.Time, f func(*Hour)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	name := t.Format("2006-01")
	m := s.months[name]
	if m == nil {
		h, err := s.read(name)
		if err != nil {
			if keepBroken(filepath.Join(s.dir, name+".json"), t) != nil {
				return
			}
			h = map[string]*Hour{}
		}
		m = &month{hours: h}
		s.months[name] = m
	}
	key := t.Format(hourLayout)
	h := m.hours[key]
	if h == nil {
		h = &Hour{}
		m.hours[key] = h
	}
	f(h)
	m.dirty = true
}

// AddKey は1打鍵を加える.combo は空文字ならショートカットではない.
// rate は直近60秒の打鍵数で,その時間の最大だけを残す.
func (s *Store) AddKey(t time.Time, id, combo string, rate int) {
	s.Add(t, func(h *Hour) {
		if h.Keys == nil {
			h.Keys = map[string]int{}
		}
		h.Keys[id]++
		if combo != "" {
			if h.Combos == nil {
				h.Combos = map[string]int{}
			}
			h.Combos[combo]++
		}
		if rate > h.Peak {
			h.Peak = rate
		}
	})
}

// Save は変更のあった月だけを書き出す.書き込み途中で落ちても元のファイルは壊れない.
func (s *Store) Save() error {
	s.saveMu.Lock()
	defer s.saveMu.Unlock()
	cur := time.Now().Format("2006-01")
	out := map[string][]byte{}
	s.mu.Lock()
	for name, m := range s.months {
		if m.dirty {
			b, err := json.Marshal(m.hours)
			if err != nil {
				s.mu.Unlock()
				return err
			}
			out[name] = b
			m.dirty = false
		} else if name != cur {
			delete(s.months, name)
		}
	}
	s.mu.Unlock()

	var first error
	for name, b := range out {
		if err := writeFile(filepath.Join(s.dir, name+".json"), b); err != nil {
			s.mu.Lock()
			if m := s.months[name]; m != nil {
				m.dirty = true // 次回もう一度試す
			}
			s.mu.Unlock()
			if first == nil {
				first = err
			}
		}
	}
	return first
}

// keepBroken は読めないファイルを上書きしないよう,別名で残す.
func keepBroken(path string, t time.Time) error {
	return os.Rename(path, path+".broken-"+t.Format("20060102-150405"))
}

func writeFile(path string, b []byte) error {
	tmp := path + ".tmp"
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	_, err = f.Write(b)
	if err == nil {
		err = f.Sync()
	}
	if e := f.Close(); err == nil {
		err = e
	}
	if err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// Range は from から to まで(両端を含む日付)の集計をJSONで返す.
func (s *Store) Range(from, to string) ([]byte, error) {
	names := map[string]bool{}
	files, err := os.ReadDir(s.dir)
	if err != nil {
		return nil, err
	}
	for _, f := range files {
		if monthFile.MatchString(f.Name()) {
			names[f.Name()[:7]] = true
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for n := range s.months {
		names[n] = true
	}
	order := make([]string, 0, len(names))
	for n := range names {
		order = append(order, n)
	}
	sort.Strings(order)
	res := struct {
		First string           `json:"first"` // 記録のある最初の日
		Hours map[string]*Hour `json:"hours"`
	}{Hours: map[string]*Hour{}}
	for _, n := range order {
		if res.First != "" && (n < from[:7] || n > to[:7]) {
			continue
		}
		var hours map[string]*Hour
		if m := s.months[n]; m != nil {
			hours = m.hours
		} else if hours, err = s.read(n); err != nil {
			continue
		}
		for k, h := range hours {
			if len(k) != len(hourLayout) {
				continue
			}
			d := k[:10]
			if res.First == "" || d < res.First {
				res.First = d
			}
			if d >= from && d <= to {
				res.Hours[k] = h
			}
		}
	}
	return json.Marshal(res)
}
