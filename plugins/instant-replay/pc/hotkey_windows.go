//go:build windows

package pc

import (
	"fmt"
	"strings"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	user32            = windows.NewLazySystemDLL("user32.dll")
	procSendInput     = user32.NewProc("SendInput")
	procMapVirtualKey = user32.NewProc("MapVirtualKeyW")
)

const (
	inputKeyboard   = 1
	keyeventfKeyUp  = 0x0002
)

type keyboardInput struct {
	wVk         uint16
	wScan       uint16
	dwFlags     uint32
	time        uint32
	dwExtraInfo uintptr
}

type inputEvent struct {
	typ uint32
	_   uint32 // padding on 64-bit Windows
	ki  keyboardInput
	_   [8]byte // union padding to match sizeof(INPUT) == 40 on amd64
}

func sendHotkey(combo string) error {
	keys, err := parseHotkey(combo)
	if err != nil {
		return err
	}
	// Press all keys in order.
	down := make([]inputEvent, 0, len(keys))
	for _, vk := range keys {
		scan, _, _ := procMapVirtualKey.Call(uintptr(vk), 0)
		down = append(down, inputEvent{
			typ: inputKeyboard,
			ki:  keyboardInput{wVk: vk, wScan: uint16(scan)},
		})
	}
	if err := callSendInput(down); err != nil {
		return err
	}
	time.Sleep(80 * time.Millisecond)

	// Release in reverse order.
	up := make([]inputEvent, 0, len(keys))
	for i := len(keys) - 1; i >= 0; i-- {
		vk := keys[i]
		scan, _, _ := procMapVirtualKey.Call(uintptr(vk), 0)
		up = append(up, inputEvent{
			typ: inputKeyboard,
			ki:  keyboardInput{wVk: vk, wScan: uint16(scan), dwFlags: keyeventfKeyUp},
		})
	}
	return callSendInput(up)
}

func callSendInput(events []inputEvent) error {
	if len(events) == 0 {
		return nil
	}
	n, _, err := procSendInput.Call(
		uintptr(len(events)),
		uintptr(unsafe.Pointer(&events[0])),
		unsafe.Sizeof(events[0]),
	)
	if n == 0 {
		return fmt.Errorf("SendInput failed: %w", err)
	}
	return nil
}

func parseHotkey(combo string) ([]uint16, error) {
	parts := strings.Split(combo, "+")
	var out []uint16
	for _, raw := range parts {
		k := strings.ToUpper(strings.TrimSpace(raw))
		if k == "" {
			continue
		}
		vk, ok := vkMap[k]
		if !ok {
			return nil, fmt.Errorf("unsupported key in hotkey %q: %s", combo, k)
		}
		out = append(out, vk)
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("empty hotkey")
	}
	return out, nil
}

var vkMap = map[string]uint16{
	"CTRL": 0x11, "CONTROL": 0x11,
	"ALT": 0x12, "MENU": 0x12,
	"SHIFT": 0x10,
	"WIN":   0x5B,
	"F1":    0x70, "F2": 0x71, "F3": 0x72, "F4": 0x73,
	"F5": 0x74, "F6": 0x75, "F7": 0x76, "F8": 0x77,
	"F9": 0x78, "F10": 0x79, "F11": 0x7A, "F12": 0x7B,
	"A": 0x41, "B": 0x42, "C": 0x43, "D": 0x44, "E": 0x45,
	"F": 0x46, "G": 0x47, "H": 0x48, "I": 0x49, "J": 0x4A,
	"K": 0x4B, "L": 0x4C, "M": 0x4D, "N": 0x4E, "O": 0x4F,
	"P": 0x50, "Q": 0x51, "R": 0x52, "S": 0x53, "T": 0x54,
	"U": 0x55, "V": 0x56, "W": 0x57, "X": 0x58, "Y": 0x59, "Z": 0x5A,
	"0": 0x30, "1": 0x31, "2": 0x32, "3": 0x33, "4": 0x34,
	"5": 0x35, "6": 0x36, "7": 0x37, "8": 0x38, "9": 0x39,
}
