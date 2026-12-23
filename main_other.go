//go:build !windows

// Windows以外では入力は記録しない.見本データで統計画面だけを確認できる.
package main

import (
	"fmt"
	"math/rand"
	"os"
	"time"
)

func main() {
	dir, err := os.MkdirTemp("", "keystats-demo")
	if err != nil {
		panic(err)
	}
	a, _, err := newApp(dir, Config{PPI: 120, Layout: "jis"})
	if err != nil {
		panic(err)
	}
	ids := []string{"1E", "12", "17", "18", "16", "31", "14", "1F", "25", "39", "0E", "1C", "2A", "1D", "2E", "2F", "26", "32", "23", "13", "19", "E048", "E050", "E04B", "E04D", "33", "34", "02", "0B", "29", "3A", "52", "20", "30", "15", "11"}
	now := time.Now()
	for i := 24 * 400; i >= 0; i-- {
		t := now.Add(-time.Duration(i) * time.Hour)
		h, wd := t.Hour(), t.Weekday()
		if h < 9 && h > 1 || rand.Float64() < .3 {
			continue
		}
		lv := 1.0
		if h > 20 {
			lv = 2.5
		}
		if wd == 0 || wd == 6 {
			lv *= .6
		}
		a.store.Add(t, func(x *Hour) {
			x.Keys = map[string]int{}
			for j, id := range ids {
				x.Keys[id] = int(lv * rand.Float64() * 260 / (1 + float64(j)*.25))
			}
			x.Dist = lv * rand.Float64() * 160000
			x.Clicks = [5]int{int(lv * rand.Float64() * 300), int(lv * rand.Float64() * 30), int(rand.Float64() * 9), 2, 0}
			x.Combos = map[string]int{}
			for j, id := range []string{"C-2E", "C-2F", "C-2C", "C-1F", "A-0F", "CS-2C", "SW-1F", "C-21", "C-14", "W-20"} {
				x.Combos[id] = int(lv * rand.Float64() * 30 / float64(j+1))
			}
			x.Peak = 60 + int(lv*rand.Float64()*110)
			x.Wheel = lv * rand.Float64() * 400
		})
	}
	if err := a.store.Save(); err != nil {
		panic(err)
	}
	if err := a.serve(); err != nil {
		panic(err)
	}
	fmt.Println(a.URL())
	select {}
}
