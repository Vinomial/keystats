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
