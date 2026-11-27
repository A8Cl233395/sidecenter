//go:build windows

package main

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/png"
	"log"
	"os/exec"
	"runtime"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	modUser32  = windows.NewLazySystemDLL("user32.dll")
	modShell32 = windows.NewLazySystemDLL("shell32.dll")
	modKernel  = windows.NewLazySystemDLL("kernel32.dll")

	procGetModuleHandleW        = modKernel.NewProc("GetModuleHandleW")
	procRegisterClassExW        = modUser32.NewProc("RegisterClassExW")
	procCreateWindowExW         = modUser32.NewProc("CreateWindowExW")
	procDefWindowProcW          = modUser32.NewProc("DefWindowProcW")
	procDestroyWindow           = modUser32.NewProc("DestroyWindow")
	procGetMessageW             = modUser32.NewProc("GetMessageW")
	procTranslateMessage        = modUser32.NewProc("TranslateMessage")
	procDispatchMessageW        = modUser32.NewProc("DispatchMessageW")
	procPostQuitMessage         = modUser32.NewProc("PostQuitMessage")
	procPostMessageW            = modUser32.NewProc("PostMessageW")
	procCreatePopupMenu         = modUser32.NewProc("CreatePopupMenu")
	procAppendMenuW             = modUser32.NewProc("AppendMenuW")
	procTrackPopupMenu          = modUser32.NewProc("TrackPopupMenu")
	procDestroyMenu             = modUser32.NewProc("DestroyMenu")
	procGetCursorPos            = modUser32.NewProc("GetCursorPos")
	procSetForegroundWindow     = modUser32.NewProc("SetForegroundWindow")
	procRegisterWindowMessageW  = modUser32.NewProc("RegisterWindowMessageW")
	procCreateIconFromResourceEx = modUser32.NewProc("CreateIconFromResourceEx")
	procDestroyIcon             = modUser32.NewProc("DestroyIcon")
	procShellNotifyIconW        = modShell32.NewProc("Shell_NotifyIconW")
)

const (
	wmNull            = 0x0000
	wmDestroy         = 0x0002
	wmQueryEndSession = 0x0011
	wmEndSession      = 0x0016
	wmCommand         = 0x0111
	wmUser           = 0x0400
	wmTrayCallback   = wmUser + 1
	wmUpdateStatus   = wmUser + 2
	wmQuitApp        = wmUser + 3
	wmLButtonDblClk  = 0x0203
	wmRButtonUp      = 0x0205

	nimAdd    = 0x00000000
	nimModify = 0x00000001
	nimDelete = 0x00000002

	nifMessage = 0x00000001
	nifIcon    = 0x00000002
	nifTip     = 0x00000004

	mfString    = 0x00000000
	mfGrayed    = 0x00000001
	mfDisabled  = 0x00000002
	mfSeparator = 0x00000800

	tpmRightButton = 0x0002
	tpmBottomAlign = 0x0020

	cmdOpenWeb = 1001
	cmdOpenLog = 1002
	cmdExit    = 1003
)

type wndClassExW struct {
	cbSize        uint32
	style         uint32
	lpfnWndProc   uintptr
	cbClsExtra    int32
	cbWndExtra    int32
	hInstance     windows.Handle
	hIcon         windows.Handle
	hCursor       windows.Handle
	hbrBackground windows.Handle
	lpszMenuName  *uint16
	lpszClassName *uint16
	hIconSm       windows.Handle
}

type point struct {
	x, y int32
}

type winMsg struct {
	hwnd    windows.Handle
	message uint32
	wParam  uintptr
	lParam  uintptr
	time    uint32
	pt      point
}

type notifyIconDataW struct {
	cbSize           uint32
	hWnd             windows.Handle
	uID              uint32
	uFlags           uint32
	uCallbackMessage uint32
	hIcon            windows.Handle
	szTip            [128]uint16
	dwState          uint32
	dwStateMask      uint32
	szInfo           [256]uint16
	uVersion         uint32
	szInfoTitle      [64]uint16
	dwInfoFlags      uint32
	guidItem         windows.GUID
	hBalloonIcon     windows.Handle
}

type trayController struct {
	mu          sync.Mutex
	hwnd        windows.Handle
	connected   bool
	webURL      string
	logPath     string
	cancel      context.CancelFunc
	agentDone   <-chan struct{}
	iconOnline  windows.Handle
	iconOffline windows.Handle
	msgTaskbar  uint32
}

var activeTray *trayController

func runWithTray(ctx context.Context, cancel context.CancelFunc, agentDone <-chan struct{}, webURL, logPath string, onReady func(setStatus func(bool))) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	t := &trayController{
		webURL:      webURL,
		logPath:     logPath,
		cancel:      cancel,
		agentDone:   agentDone,
		iconOnline:  createStatusIcon(color.RGBA{R: 63, G: 185, B: 80, A: 255}),
		iconOffline: createStatusIcon(color.RGBA{R: 204, G: 167, B: 0, A: 255}),
	}
	activeTray = t
	defer func() {
		if t.iconOnline != 0 {
			procDestroyIcon.Call(uintptr(t.iconOnline))
		}
		if t.iconOffline != 0 {
			procDestroyIcon.Call(uintptr(t.iconOffline))
		}
		activeTray = nil
	}()

	tbName, _ := windows.UTF16PtrFromString("TaskbarCreated")
	tbMsg, _, _ := procRegisterWindowMessageW.Call(uintptr(unsafe.Pointer(tbName)))
	t.msgTaskbar = uint32(tbMsg)

	hInst, _, _ := procGetModuleHandleW.Call(0)
	className, _ := windows.UTF16PtrFromString("SideCenterTrayWindow")
	wndProc := syscall.NewCallback(trayWndProc)

	wc := wndClassExW{
		cbSize:        uint32(unsafe.Sizeof(wndClassExW{})),
		lpfnWndProc:   wndProc,
		hInstance:     windows.Handle(hInst),
		lpszClassName: className,
	}
	procRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc)))

	hwnd, _, err := procCreateWindowExW.Call(
		0,
		uintptr(unsafe.Pointer(className)),
		uintptr(unsafe.Pointer(className)),
		0, 0, 0, 0, 0, 0, 0,
		hInst, 0,
	)
	if hwnd == 0 {
		log.Printf("[tray] CreateWindowExW failed: %v", err)
		onReady(func(bool) {})
		<-ctx.Done()
		return
	}
	t.hwnd = windows.Handle(hwnd)
	t.addOrUpdateIcon(nimAdd)

	// Close tray when ctx is cancelled externally (e.g. Ctrl+C).
	go func() {
		<-ctx.Done()
		procPostMessageW.Call(uintptr(t.hwnd), wmQuitApp, 0, 0)
	}()

	onReady(func(connected bool) {
		t.mu.Lock()
		t.connected = connected
		t.mu.Unlock()
		procPostMessageW.Call(uintptr(t.hwnd), wmUpdateStatus, 0, 0)
	})

	var m winMsg
	for {
		ret, _, _ := procGetMessageW.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0)
		if int32(ret) <= 0 {
			break
		}
		procTranslateMessage.Call(uintptr(unsafe.Pointer(&m)))
		procDispatchMessageW.Call(uintptr(unsafe.Pointer(&m)))
	}
}

func trayWndProc(hwnd windows.Handle, msg uint32, wParam, lParam uintptr) uintptr {
	t := activeTray
	if t != nil && t.msgTaskbar != 0 && msg == t.msgTaskbar {
		t.addOrUpdateIcon(nimAdd)
		return 0
	}

	switch msg {
	case wmTrayCallback:
		switch uint32(lParam) {
		case wmRButtonUp:
			if t != nil {
				t.showMenu()
			}
		case wmLButtonDblClk:
			if t != nil {
				openExternal(t.webURL)
			}
		}
		return 0
	case wmUpdateStatus:
		if t != nil {
			t.addOrUpdateIcon(nimModify)
		}
		return 0
	case wmCommand:
		if t != nil {
			switch uint16(wParam & 0xffff) {
			case cmdOpenWeb:
				openExternal(t.webURL)
			case cmdOpenLog:
				if t.logPath != "" {
					cmd := exec.Command("notepad.exe", t.logPath)
					_ = cmd.Start()
				}
			case cmdExit:
				t.cancel()
				procDestroyWindow.Call(uintptr(hwnd))
			}
		}
		return 0
	case wmQueryEndSession:
		// Allow Windows shutdown/logoff to proceed; actual cleanup runs in WM_ENDSESSION.
		return 1
	case wmEndSession:
		if wParam != 0 && t != nil {
			log.Printf("[tray] Windows session ending, restoring plugin state...")
			t.cancel()
			if t.agentDone != nil {
				select {
				case <-t.agentDone:
				case <-time.After(1500 * time.Millisecond):
					log.Printf("[tray] timed out waiting for plugin cleanup during WM_ENDSESSION")
				}
			}
			t.deleteIcon()
			procDestroyWindow.Call(uintptr(hwnd))
		}
		return 0
	case wmQuitApp:
		procDestroyWindow.Call(uintptr(hwnd))
		return 0
	case wmDestroy:
		if t != nil {
			t.cancel()
			t.deleteIcon()
		}
		procPostQuitMessage.Call(0)
		return 0
	}
	ret, _, _ := procDefWindowProcW.Call(uintptr(hwnd), uintptr(msg), wParam, lParam)
	return ret
}

func (t *trayController) addOrUpdateIcon(action uint32) {
	t.mu.Lock()
	connected := t.connected
	t.mu.Unlock()

	icon := t.iconOffline
	tip := "SideCenter PC — Reconnecting..."
	if connected {
		icon = t.iconOnline
		tip = "SideCenter PC — Connected"
	}

	var nid notifyIconDataW
	nid.cbSize = uint32(unsafe.Sizeof(nid))
	nid.hWnd = t.hwnd
	nid.uID = 1
	nid.uFlags = nifMessage | nifIcon | nifTip
	nid.uCallbackMessage = wmTrayCallback
	nid.hIcon = icon
	copyUTF16(nid.szTip[:], tip)

	procShellNotifyIconW.Call(uintptr(action), uintptr(unsafe.Pointer(&nid)))
}

func (t *trayController) deleteIcon() {
	var nid notifyIconDataW
	nid.cbSize = uint32(unsafe.Sizeof(nid))
	nid.hWnd = t.hwnd
	nid.uID = 1
	procShellNotifyIconW.Call(nimDelete, uintptr(unsafe.Pointer(&nid)))
}

func (t *trayController) showMenu() {
	t.mu.Lock()
	connected := t.connected
	t.mu.Unlock()

	hMenu, _, _ := procCreatePopupMenu.Call()
	if hMenu == 0 {
		return
	}
	defer procDestroyMenu.Call(hMenu)

	statusText := "Hub: Reconnecting..."
	if connected {
		statusText = "Hub: Connected"
	}
	appendMenuItem(hMenu, mfString|mfDisabled|mfGrayed, 0, statusText)
	appendMenuItem(hMenu, mfSeparator, 0, "")
	appendMenuItem(hMenu, mfString, cmdOpenWeb, "Open Web Console")
	if t.logPath != "" {
		appendMenuItem(hMenu, mfString, cmdOpenLog, "Open Log File")
	}
	appendMenuItem(hMenu, mfSeparator, 0, "")
	appendMenuItem(hMenu, mfString, cmdExit, "Exit SideCenter")

	var pt point
	procGetCursorPos.Call(uintptr(unsafe.Pointer(&pt)))
	procSetForegroundWindow.Call(uintptr(t.hwnd))
	procTrackPopupMenu.Call(
		hMenu,
		tpmRightButton|tpmBottomAlign,
		uintptr(pt.x),
		uintptr(pt.y),
		0,
		uintptr(t.hwnd),
		0,
	)
	procPostMessageW.Call(uintptr(t.hwnd), wmNull, 0, 0)
}

func appendMenuItem(hMenu uintptr, flags, id uintptr, label string) {
	if label == "" {
		procAppendMenuW.Call(hMenu, flags, id, 0)
		return
	}
	p, _ := windows.UTF16PtrFromString(label)
	procAppendMenuW.Call(hMenu, flags, id, uintptr(unsafe.Pointer(p)))
}

func openExternal(target string) {
	if target == "" {
		return
	}
	cmd := exec.Command("rundll32.exe", "url.dll,FileProtocolHandler", target)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000}
	_ = cmd.Start()
}

func copyUTF16(dst []uint16, s string) {
	u, err := windows.UTF16FromString(s)
	if err != nil {
		return
	}
	n := copy(dst, u)
	if n > 0 && n == len(dst) {
		dst[len(dst)-1] = 0
	}
}

// createStatusIcon renders a sharp 32x32 landscape SideCenter layout icon
// aligned to a 2px grid so it stays razor-sharp even when scaled to 16x16.
func createStatusIcon(statusColor color.RGBA) windows.Handle {
	const size = 32
	img := image.NewNRGBA(image.Rect(0, 0, size, size))

	frame := color.RGBA{R: 214, G: 214, B: 214, A: 255}
	panel := color.RGBA{R: 24, G: 24, B: 24, A: 255}
	centerBg := color.RGBA{R: 31, G: 31, B: 31, A: 255}
	divider := color.RGBA{R: 68, G: 68, B: 68, A: 255}
	accent := color.RGBA{R: 0, G: 120, B: 212, A: 255}
	white := color.RGBA{R: 245, G: 245, B: 245, A: 255}
	muted := color.RGBA{R: 134, G: 134, B: 134, A: 255}

	fillRect := func(x0, y0, x1, y1 int, c color.RGBA) {
		for y := y0; y < y1; y++ {
			for x := x0; x < x1; x++ {
				img.Set(x, y, c)
			}
		}
	}

	// Outer sharp landscape frame (28x24)
	fillRect(2, 4, 30, 28, frame)
	// Inner dark panel
	fillRect(4, 6, 28, 26, panel)

	// Left rail active accent stripe (VS Code blue) + vertical divider
	fillRect(4, 8, 8, 16, accent)
	fillRect(8, 6, 10, 26, divider)

	// Center stage + mini display bars
	fillRect(10, 6, 22, 20, centerBg)
	fillRect(12, 10, 20, 14, white)
	fillRect(12, 16, 17, 18, muted)

	// Bottom dock divider + mini play accent
	fillRect(10, 20, 22, 22, divider)
	fillRect(18, 22, 22, 26, accent)

	// Right rail divider + live status block (green online / amber reconnecting)
	fillRect(22, 6, 24, 26, divider)
	fillRect(24, 6, 28, 16, statusColor)

	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		return 0
	}
	b := buf.Bytes()
	h, _, _ := procCreateIconFromResourceEx.Call(
		uintptr(unsafe.Pointer(&b[0])),
		uintptr(len(b)),
		1,          // fIcon = TRUE
		0x00030000, // dwVer
		size,
		size,
		0,
	)
	return windows.Handle(h)
}
