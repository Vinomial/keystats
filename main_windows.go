package main

import (
	_ "embed"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"syscall"
	"time"
	"unsafe"
)

//go:embed icon.png
var iconPNG []byte

var (
	user32   = syscall.NewLazyDLL("user32.dll")
	kernel32 = syscall.NewLazyDLL("kernel32.dll")
	shell32  = syscall.NewLazyDLL("shell32.dll")
	advapi32 = syscall.NewLazyDLL("advapi32.dll")
	gdi32    = syscall.NewLazyDLL("gdi32.dll")

	pAppendMenu        = user32.NewProc("AppendMenuW")
	pCreateIcon        = user32.NewProc("CreateIconFromResourceEx")
	pCreatePopupMenu   = user32.NewProc("CreatePopupMenu")
	pCreateWindowEx    = user32.NewProc("CreateWindowExW")
	pDefWindowProc     = user32.NewProc("DefWindowProcW")
	pDestroyMenu       = user32.NewProc("DestroyMenu")
	pDispatchMessage   = user32.NewProc("DispatchMessageW")
	pFindWindow        = user32.NewProc("FindWindowW")
	pGetAsyncKeyState  = user32.NewProc("GetAsyncKeyState")
	pGetCursorPos      = user32.NewProc("GetCursorPos")
	pGetDC             = user32.NewProc("GetDC")
	pGetKeyboardType   = user32.NewProc("GetKeyboardType")
	pGetMessage        = user32.NewProc("GetMessageW")
	pGetRawInputData   = user32.NewProc("GetRawInputData")
	pMapVirtualKey     = user32.NewProc("MapVirtualKeyW")
	pMessageBox        = user32.NewProc("MessageBoxW")
	pPostMessage       = user32.NewProc("PostMessageW")
	pPostQuitMessage   = user32.NewProc("PostQuitMessage")
	pRegisterClassEx   = user32.NewProc("RegisterClassExW")
	pRegisterRawInput  = user32.NewProc("RegisterRawInputDevices")
	pRegisterWindowMsg = user32.NewProc("RegisterWindowMessageW")
	pReleaseDC         = user32.NewProc("ReleaseDC")
	pSetDpiAwareness   = user32.NewProc("SetProcessDpiAwarenessContext")
	pSetForegroundWin  = user32.NewProc("SetForegroundWindow")
	pSetTimer          = user32.NewProc("SetTimer")
	pTrackPopupMenu    = user32.NewProc("TrackPopupMenu")
	pCreateMutex       = kernel32.NewProc("CreateMutexW")
	pGetModuleHandle   = kernel32.NewProc("GetModuleHandleW")
	pShellExecute      = shell32.NewProc("ShellExecuteW")
	pShellNotifyIcon   = shell32.NewProc("Shell_NotifyIconW")
	pRegDeleteKeyValue = advapi32.NewProc("RegDeleteKeyValueW")
	pRegGetValue       = advapi32.NewProc("RegGetValueW")
	pRegSetKeyValue    = advapi32.NewProc("RegSetKeyValueW")
	pGetDeviceCaps     = gdi32.NewProc("GetDeviceCaps")
)

const (
	appName   = "KeyStats"
	className = "KeyStatsHiddenWindow"

	wmDestroy    = 0x0002
	wmEndSession = 0x0016
	wmNull       = 0x0000
	wmInput      = 0x00FF
	wmTimer      = 0x0113
	wmLButtonUp  = 0x0202
	wmRButtonUp  = 0x0205
	wmTray       = 0x8001
	wmOpen       = 0x8002

	menuOpen = iota + 100
	menuPause
	menuAuto
	menuFolder
	menuQuit
)

type point struct{ X, Y int32 }

type wndClassEx struct {
	Size, Style                        uint32
	WndProc                            uintptr
	ClsExtra, WndExtra                 int32
	Instance, Icon, Cursor, Background uintptr
	MenuName, ClassName                *uint16
	IconSm                             uintptr
}

type msg struct {
	Hwnd    uintptr
	Message uint32
	WParam  uintptr
	LParam  uintptr
	Time    uint32
	Pt      point
	Private uint32
}

type rawInputDevice struct {
	UsagePage, Usage uint16
	Flags            uint32
	Target           uintptr
}

type rawHeader struct {
	Type, Size     uint32
	Device, WParam uintptr
}

type rawKeyboard struct {
	MakeCode, Flags, Reserved, VKey uint16
	Message, Extra                  uint32
}

type rawMouse struct {
	Flags                   uint16
	_                       uint16
	ButtonFlags, ButtonData uint16
	RawButtons              uint32
	LastX, LastY            int32
	Extra                   uint32
}

type notifyIconData struct {
	Size             uint32
	Hwnd             uintptr
	ID, Flags, CbMsg uint32
	Icon             uintptr
	Tip              [128]uint16
	State, StateMask uint32
	Info             [256]uint16
	Version          uint32
	InfoTitle        [64]uint16
	InfoFlags        uint32
	Guid             [16]byte
	BalloonIcon      uintptr
}

var (
	app        *App
	hwnd       uintptr
	trayIcon   uintptr
	trayAdded  bool
	taskbarMsg uint32
	keys       keyFilter
	typing     speed
	lastPos    point
	hasPos     bool
	saveFailed bool
)

// u16 の結果をuintptrに直すときは,必ずCallの引数の中で直接変換する.
// 関数や変数を挟むと,呼び出しの前にGCで解放されることがある.
func u16(s string) *uint16 {
	p, _ := syscall.UTF16PtrFromString(s)
	return p
}

func fatal(text string) {
	pMessageBox.Call(0, uintptr(unsafe.Pointer(u16(text))), uintptr(unsafe.Pointer(u16(appName))), 0x10)
	os.Exit(1)
}

func main() {
	runtime.LockOSThread()
	startup := len(os.Args) > 1 && os.Args[1] == "--startup"

	// 二重起動なら,動いている方に統計画面を開いてもらう
	_, _, e := pCreateMutex.Call(0, 0, uintptr(unsafe.Pointer(u16("Local\\KeyStatsSingleInstance"))))
	if e == syscall.ERROR_ALREADY_EXISTS {
		if !startup {
			for i := 0; i < 20; i++ {
				if w, _, _ := pFindWindow.Call(uintptr(unsafe.Pointer(u16(className))), 0); w != 0 {
					pSetForegroundWin.Call(w)
					pPostMessage.Call(w, wmOpen, 0, 0)
					return
				}
				time.Sleep(100 * time.Millisecond)
			}
		}
		return
	}

	if pSetDpiAwareness.Find() == nil {
		pSetDpiAwareness.Call(^uintptr(3)) // PER_MONITOR_AWARE_V2
	}
	base := os.Getenv("LOCALAPPDATA")
	if base == "" {
		fatal("保存先のフォルダーが見つかりませんでした.")
	}
	var first bool
	var err error
	app, first, err = newApp(filepath.Join(base, appName), Config{PPI: detectPPI(), Layout: detectLayout()})
	if err != nil {
		fatal("設定を読み書きできませんでした.\n" + err.Error())
	}
	if err := app.serve(); err != nil {
		fatal("統計画面を用意できませんでした.\n" + err.Error())
	}
	if first || autostartOn() {
		setAutostart(true) // exeを移動しても次回から正しい場所で起動する
	}

	inst, _, _ := pGetModuleHandle.Call(0)
	trayIcon, _, _ = pCreateIcon.Call(uintptr(unsafe.Pointer(&iconPNG[0])), uintptr(len(iconPNG)), 1, 0x00030000, 0, 0, 0)
	r, _, _ := pRegisterWindowMsg.Call(uintptr(unsafe.Pointer(u16("TaskbarCreated"))))
	taskbarMsg = uint32(r)
	wc := wndClassEx{WndProc: syscall.NewCallback(wndProc), Instance: inst, ClassName: u16(className)}
	wc.Size = uint32(unsafe.Sizeof(wc))
	if r, _, e := pRegisterClassEx.Call(uintptr(unsafe.Pointer(&wc))); r == 0 {
		fatal("起動できませんでした.\n" + e.Error())
	}
	hwnd, _, e = pCreateWindowEx.Call(0, uintptr(unsafe.Pointer(u16(className))), uintptr(unsafe.Pointer(u16(appName))), 0, 0, 0, 0, 0, 0, 0, inst, 0)
	if hwnd == 0 {
		fatal("起動できませんでした.\n" + e.Error())
	}
	const inputSink = 0x100 // 他のアプリを使っている間も受け取る
	devs := []rawInputDevice{{1, 6, inputSink, hwnd}, {1, 2, inputSink, hwnd}}
	if r, _, e := pRegisterRawInput.Call(uintptr(unsafe.Pointer(&devs[0])), 2, unsafe.Sizeof(devs[0])); r == 0 {
		fatal("キーボードとマウスの入力を受け取れませんでした.\n" + e.Error())
	}
	addTray()
	pSetTimer.Call(hwnd, 1, 30_000, 0)
	if !startup {
		openDashboard()
	}

	var m msg
	for {
		r, _, _ := pGetMessage.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0)
		if int32(r) <= 0 {
			break
		}
		pDispatchMessage.Call(uintptr(unsafe.Pointer(&m)))
	}
	app.store.Save()
}

func wndProc(w uintptr, message uint32, wp, lp uintptr) uintptr {
	switch message {
	case wmInput:
		onInput(lp)
	case wmTimer:
		onTimer()
		return 0
	case wmEndSession:
		if wp != 0 {
			app.store.Save()
		}
		return 0
	case wmOpen:
		openDashboard()
		return 0
	case wmTray:
		switch uint32(lp) {
		case wmLButtonUp:
			openDashboard()
		case wmRButtonUp:
			showMenu()
		}
		return 0
	case wmDestroy:
		pPostQuitMessage.Call(0)
		return 0
	case taskbarMsg:
		if taskbarMsg != 0 { // エクスプローラーが再起動した
			trayAdded = false
			addTray()
			return 0
		}
	}
	r, _, _ := pDefWindowProc.Call(w, uintptr(message), wp, lp)
	return r
}

func onTimer() {
	if !trayAdded {
		addTray()
	}
	err := app.store.Save()
	if err != nil && !saveFailed {
		notify("記録を保存できませんでした", err.Error())
	}
	saveFailed = err != nil
}

var rawBuf [32]uint64 // 8バイト境界にそろえた受信用バッファ

func onInput(h uintptr) {
	const ridInput = 0x10000003
	size := uint32(unsafe.Sizeof(rawBuf))
	hs := unsafe.Sizeof(rawHeader{})
	n, _, _ := pGetRawInputData.Call(h, ridInput, uintptr(unsafe.Pointer(&rawBuf[0])), uintptr(unsafe.Pointer(&size)), hs)
	if int32(n) <= 0 {
		return
	}
	hd := (*rawHeader)(unsafe.Pointer(&rawBuf[0]))
	body := unsafe.Add(unsafe.Pointer(&rawBuf[0]), hs)
	now := time.Now()
	switch hd.Type {
	case 0:
		onMouse((*rawMouse)(body), now)
	case 1:
		onKey((*rawKeyboard)(body), now)
	}
}

func onKey(k *rawKeyboard, now time.Time) {
	scan, flags := k.MakeCode, k.Flags
	if scan == 0 { // 音量キーなど,位置の情報がないもの
		const vkToScanEx = 4
		r, _, _ := pMapVirtualKey.Call(uintptr(k.VKey), vkToScanEx)
		s, f := mapped(uint32(r))
		scan, flags = s, flags|f
	}
	id := keyID(scan, flags, k.VKey)
	if id == "" {
		return
	}
	if keys.press(id, flags&1 != 0, now) && !app.paused.Load() {
		app.store.AddKey(now, id, keys.combo(id, now, modDown), typing.add(now))
	}
}

// modDown は修飾キーが今押されているかをWindowsに尋ねる.
func modDown(mod byte) bool {
	for _, vk := range map[byte][]uintptr{'C': {0x11}, 'A': {0x12}, 'S': {0x10}, 'W': {0x5B, 0x5C}}[mod] {
		if r, _, _ := pGetAsyncKeyState.Call(vk); r&0x8000 != 0 {
			return true
		}
	}
	return false
}

func onMouse(m *rawMouse, now time.Time) {
	var p point
	var dist float64
	if r, _, _ := pGetCursorPos.Call(uintptr(unsafe.Pointer(&p))); r != 0 {
		if hasPos {
			dist = math.Hypot(float64(p.X-lastPos.X), float64(p.Y-lastPos.Y))
		}
		lastPos, hasPos = p, true
	}
	if app.paused.Load() || (dist == 0 && m.ButtonFlags == 0) {
		return
	}
	app.store.Add(now, func(h *Hour) {
		h.Dist += dist
		for i, f := range [5]uint16{0x01, 0x04, 0x10, 0x40, 0x100} {
			if m.ButtonFlags&f != 0 {
				h.Clicks[i]++
			}
		}
		if m.ButtonFlags&(0x400|0x800) != 0 {
			h.Wheel += math.Abs(float64(int16(m.ButtonData))) / 120
		}
	})
}

func trayData() notifyIconData {
	d := notifyIconData{Hwnd: hwnd, ID: 1, Flags: 1 | 2 | 4, CbMsg: wmTray, Icon: trayIcon}
	d.Size = uint32(unsafe.Sizeof(d))
	tip := appName + "(記録中)"
	if app.paused.Load() {
		tip = appName + "(一時停止中)"
	}
	copy(d.Tip[:127], syscall.StringToUTF16(tip))
	return d
}

func addTray() {
	d := trayData()
	r, _, _ := pShellNotifyIcon.Call(0, uintptr(unsafe.Pointer(&d)))
	trayAdded = r != 0
}

func updateTray() {
	d := trayData()
	pShellNotifyIcon.Call(1, uintptr(unsafe.Pointer(&d)))
}

func notify(title, text string) {
	d := trayData()
	d.Flags |= 0x10
	copy(d.InfoTitle[:63], syscall.StringToUTF16(title))
	copy(d.Info[:255], syscall.StringToUTF16(text))
	pShellNotifyIcon.Call(1, uintptr(unsafe.Pointer(&d)))
}

func showMenu() {
	menu, _, _ := pCreatePopupMenu.Call()
	if menu == 0 {
		return
	}
	defer pDestroyMenu.Call(menu)
	item := func(id uintptr, text string, checked bool) {
		var f uintptr
		if checked {
			f = 0x8
		}
		pAppendMenu.Call(menu, f, id, uintptr(unsafe.Pointer(u16(text))))
	}
	sep := func() { pAppendMenu.Call(menu, 0x800, 0, 0) }
	auto := autostartOn()
	item(menuOpen, "統計を開く", false)
	sep()
	item(menuPause, "記録を一時停止", app.paused.Load())
	item(menuAuto, "Windowsの起動時に開始", auto)
	item(menuFolder, "データフォルダーを開く", false)
	sep()
	item(menuQuit, "終了", false)

	var p point
	pGetCursorPos.Call(uintptr(unsafe.Pointer(&p)))
	pSetForegroundWin.Call(hwnd)
	const rightButton, returnCmd = 0x2, 0x100
	id, _, _ := pTrackPopupMenu.Call(menu, rightButton|returnCmd, uintptr(p.X), uintptr(p.Y), 0, hwnd, 0)
	pPostMessage.Call(hwnd, wmNull, 0, 0)
	switch id {
	case menuOpen:
		openDashboard()
	case menuPause:
		app.paused.Store(!app.paused.Load())
		updateTray()
	case menuAuto:
		if !setAutostart(!auto) {
			notify("自動起動の設定を変更できませんでした", "もう一度お試しください.")
		}
	case menuFolder:
		shellOpen(app.store.dir)
	case menuQuit:
		if err := app.store.Save(); err != nil && !confirmQuit(err) {
			return
		}
		d := trayData()
		pShellNotifyIcon.Call(2, uintptr(unsafe.Pointer(&d)))
		pPostQuitMessage.Call(0)
	}
}

// confirmQuit は保存できないまま終了してよいかを尋ねる.
// 終了するとアイコンが消えて通知も出せないため,ダイアログを使う.
func confirmQuit(err error) bool {
	const yesNo, warning, defaultNo, foreground, yes = 0x4, 0x30, 0x100, 0x10000, 6
	text := "記録を保存できませんでした.保存せずに終了しますか?\n" + err.Error()
	r, _, _ := pMessageBox.Call(hwnd, uintptr(unsafe.Pointer(u16(text))), uintptr(unsafe.Pointer(u16(appName))), yesNo|warning|defaultNo|foreground)
	return r == yes
}

func shellOpen(target string) {
	pShellExecute.Call(0, uintptr(unsafe.Pointer(u16("open"))), uintptr(unsafe.Pointer(u16(target))), 0, 0, 1)
}

func openDashboard() { shellOpen(app.URL()) }

const (
	hkcu   = 0x80000001
	runKey = `Software\Microsoft\Windows\CurrentVersion\Run`
)

func autostartOn() bool {
	const anyString = 0x2 | 0x4
	r, _, _ := pRegGetValue.Call(hkcu, uintptr(unsafe.Pointer(u16(runKey))), uintptr(unsafe.Pointer(u16(appName))), anyString, 0, 0, 0)
	return r == 0
}

func setAutostart(on bool) bool {
	if !on {
		r, _, _ := pRegDeleteKeyValue.Call(hkcu, uintptr(unsafe.Pointer(u16(runKey))), uintptr(unsafe.Pointer(u16(appName))))
		return r == 0
	}
	exe, err := os.Executable()
	if err != nil {
		return false
	}
	v := syscall.StringToUTF16(`"` + exe + `" --startup`)
	r, _, _ := pRegSetKeyValue.Call(hkcu, uintptr(unsafe.Pointer(u16(runKey))), uintptr(unsafe.Pointer(u16(appName))), 1, uintptr(unsafe.Pointer(&v[0])), uintptr(len(v)*2))
	return r == 0
}

// detectPPI は画面の実寸から1インチあたりのピクセル数を求める.
func detectPPI() float64 {
	dc, _, _ := pGetDC.Call(0)
	if dc == 0 {
		return 96
	}
	defer pReleaseDC.Call(0, dc)
	mm, _, _ := pGetDeviceCaps.Call(dc, 4)
	px, _, _ := pGetDeviceCaps.Call(dc, 118)
	if mm == 0 {
		return 96
	}
	ppi := math.Round(float64(px) / float64(mm) * 25.4)
	if !validPPI(ppi) {
		return 96
	}
	return ppi
}

func detectLayout() string {
	t, _, _ := pGetKeyboardType.Call(0)
	s, _, _ := pGetKeyboardType.Call(1)
	if t == 7 && s != 2 {
		return "us"
	}
	if t == 4 {
		return "us"
	}
	return "jis"
}
