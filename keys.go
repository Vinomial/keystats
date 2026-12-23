package main

import (
	"fmt"
	"time"
)

// keyFilter は押しっぱなしの自動リピートを除き,1回押すごとに1回と数える.
type keyFilter struct{ held map[string]time.Time }

// 離したことを受け取れないキー(画面ロック中など)があるため,
// リピートが途切れてからこの時間が過ぎたら新しい打鍵とみなす.
const heldTimeout = 1500 * time.Millisecond

func (f *keyFilter) press(id string, up bool, now time.Time) bool {
	if f.held == nil {
		f.held = map[string]time.Time{}
	}
	if up {
		delete(f.held, id)
		return false
	}
	last, ok := f.held[id]
	f.held[id] = now
	return !ok || now.Sub(last) > heldTimeout
}

// modifiers は修飾キーの種類.左右は区別しない.
var modifiers = map[string]byte{
	"1D": 'C', "E01D": 'C', "38": 'A', "E038": 'A',
	"2A": 'S', "36": 'S', "E05B": 'W', "E05C": 'W',
}

// combo は Ctrl,Alt,Win のどれかと一緒に押したキーを "CS-2C"(Ctrl+Shift+Z)のように表す.
// ショートカットでなければ空文字.Shiftだけの組み合わせは文字の入力なので含めない.
// down は修飾キーが今押されているかを返す.画面ロックなどで離した通知が
// 届かなかった修飾キーを,押されたままと扱わないために使う.
func (f *keyFilter) combo(id string, now time.Time, down func(mod byte) bool) string {
	if modifiers[id] != 0 {
		return ""
	}
	on := map[byte]bool{}
	for k, last := range f.held {
		// 離した直後は通知より先に状態が変わるため,押したばかりなら信用する
		if m := modifiers[k]; m != 0 && (now.Sub(last) <= heldTimeout || down(m)) {
			on[m] = true
		}
	}
	if !on['C'] && !on['A'] && !on['W'] {
		return ""
	}
	mods := ""
	for _, m := range "CASW" {
		if on[byte(m)] {
			mods += string(m)
		}
	}
	return mods + "-" + id
}

// speed は直近60秒の打鍵数を数える.時刻はメモリの中だけで持ち,保存しない.
type speed struct{ times []time.Time }

func (s *speed) add(now time.Time) int {
	i := 0
	for i < len(s.times) && now.Sub(s.times[i]) >= time.Minute {
		i++
	}
	s.times = append(s.times[:copy(s.times, s.times[i:])], now)
	return len(s.times)
}

// mapped は MapVirtualKey(MAPVK_VK_TO_VSC_EX) の結果を,Raw Inputと同じ
// スキャンコードと拡張キーの印に直す.上位バイトのE1はPauseだけが使う.
func mapped(r uint32) (scan, flags uint16) {
	switch r >> 8 & 0xFF {
	case 0xE0:
		flags = 2
	case 0xE1:
		flags = 4
	}
	return uint16(r & 0xFF), flags
}

// keyID はキーボード上の位置(スキャンコード)からキーの名前を決める.
// 空文字は数えない入力.
func keyID(scan, flags, vkey uint16) string {
	const e0, e1 = 2, 4
	if vkey == 0xFF || vkey == 0xE7 || scan == 0 || scan == 0xFF {
		return "" // 付随して送られる偽の入力
	}
	if flags&e1 != 0 {
		return "PAUSE"
	}
	if flags&e0 != 0 {
		return fmt.Sprintf("E0%02X", scan&0xFF)
	}
	return fmt.Sprintf("%02X", scan&0xFF)
}
