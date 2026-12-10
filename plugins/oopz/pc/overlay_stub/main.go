//go:build windows

package main

import (
	"bufio"
	"crypto/rand"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"strings"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	// Same single-instance mutex GUID used by official oopz-overlay2.exe.
	overlayMutexName   = "{5F76D433-BEF6-4CBA-8EAB-EB88496E3676}"
	defaultOverlayURL  = "ws://127.0.0.1:10274"
	overlaySubprotocol = "overlay.oopz"
	maxFrameDiscard    = 16 * 1024 * 1024

	// Marker embedded in the binary so SideCenter never overwrites the official .bak backup with an older stub.
	stubBinaryMarker = "SIDECENTER_OOPZ_OVERLAY_STUB"
)

func main() {
	if os.Getenv("SIDECENTER_STUB_PROBE") == stubBinaryMarker {
		return
	}
	// Acquire single-instance mutex; exit immediately if another instance exists.
	namePtr, err := syscall.UTF16PtrFromString(overlayMutexName)
	if err == nil {
		h, createErr := windows.CreateMutex(nil, false, namePtr)
		if createErr == windows.ERROR_ALREADY_EXISTS {
			if h != 0 {
				_ = windows.CloseHandle(h)
			}
			return
		}
		if h != 0 {
			defer windows.CloseHandle(h)
		}
	}

	// Watch our parent process (if it is an Oopz process and not explorer.exe) as a secondary
	// exit signal alongside the WebSocket lifecycle.
	parentExited := make(chan struct{})
	startParentWatcher(parentExited)

	wsURL := strings.TrimSpace(os.Getenv("XX_DEV_GAME_OVERLAY_URL"))
	if wsURL == "" {
		wsURL = defaultOverlayURL
	}

	// Connect to Oopz's local overlay WebSocket (with brief startup retries in case Oopz
	// launched us right before listening). Exit immediately if unreachable or once disconnected.
	conn, br, err := dialWithRetry(wsURL, overlaySubprotocol, parentExited)
	if err != nil {
		return
	}
	defer conn.Close()

	// Close the socket if parent process exits while blocked in Read.
	done := make(chan struct{})
	defer close(done)
	go func() {
		select {
		case <-parentExited:
			_ = conn.Close()
		case <-done:
		}
	}()

	// Block at 0% CPU until Oopz closes the WebSocket, sends an exit command, or terminates.
	_ = serveWebSocketUntilClose(conn, br)
}

func startParentWatcher(exited chan struct{}) {
	ppid, pname := findParentProcess(uint32(os.Getpid()))
	if ppid == 0 || strings.EqualFold(pname, "explorer.exe") {
		return
	}
	ph, err := windows.OpenProcess(windows.SYNCHRONIZE, false, ppid)
	if err != nil {
		return
	}
	go func() {
		defer windows.CloseHandle(ph)
		_, _ = windows.WaitForSingleObject(ph, windows.INFINITE)
		close(exited)
	}()
}

func findParentProcess(pid uint32) (uint32, string) {
	snap, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return 0, ""
	}
	defer windows.CloseHandle(snap)

	var pe windows.ProcessEntry32
	pe.Size = uint32(unsafe.Sizeof(pe))
	if err := windows.Process32First(snap, &pe); err != nil {
		return 0, ""
	}

	var ppid uint32
	names := make(map[uint32]string, 128)
	for {
		names[pe.ProcessID] = windows.UTF16ToString(pe.ExeFile[:])
		if pe.ProcessID == pid {
			ppid = pe.ParentProcessID
		}
		if err := windows.Process32Next(snap, &pe); err != nil {
			break
		}
	}
	return ppid, names[ppid]
}

func dialWithRetry(wsURL, subproto string, stop <-chan struct{}) (net.Conn, *bufio.Reader, error) {
	var lastErr error
	for attempt := 0; attempt < 4; attempt++ {
		select {
		case <-stop:
			return nil, nil, errors.New("parent exited")
		default:
		}
		conn, br, err := dialWebSocket(wsURL, subproto, 2*time.Second)
		if err == nil {
			return conn, br, nil
		}
		lastErr = err
		if attempt < 3 {
			timer := time.NewTimer(500 * time.Millisecond)
			select {
			case <-stop:
				timer.Stop()
				return nil, nil, errors.New("parent exited")
			case <-timer.C:
			}
		}
	}
	return nil, nil, lastErr
}

func parseWSURL(raw string) (hostPort, reqPath string, err error) {
	s := strings.TrimSpace(raw)
	low := strings.ToLower(s)
	switch {
	case strings.HasPrefix(low, "ws://"):
		s = s[5:]
	case strings.HasPrefix(low, "http://"):
		s = s[7:]
	default:
		return "", "", fmt.Errorf("unsupported websocket url %q", raw)
	}

	reqPath = "/"
	if idx := strings.IndexByte(s, '/'); idx >= 0 {
		reqPath = s[idx:]
		s = s[:idx]
	}
	if s == "" {
		return "", "", errors.New("empty websocket host")
	}
	if _, _, splitErr := net.SplitHostPort(s); splitErr != nil {
		s = net.JoinHostPort(s, "80")
	}
	return s, reqPath, nil
}

// dialWebSocket performs a minimal RFC 6455 client handshake over raw TCP so the
// embedded stub stays tiny (no net/http or crypto/tls bloat).
func dialWebSocket(wsURL, subproto string, timeout time.Duration) (net.Conn, *bufio.Reader, error) {
	hostPort, reqPath, err := parseWSURL(wsURL)
	if err != nil {
		return nil, nil, err
	}

	conn, err := net.DialTimeout("tcp", hostPort, timeout)
	if err != nil {
		return nil, nil, err
	}

	_ = conn.SetDeadline(time.Now().Add(timeout))
	var keyRaw [16]byte
	if _, err := rand.Read(keyRaw[:]); err != nil {
		_ = conn.Close()
		return nil, nil, err
	}
	key := base64.StdEncoding.EncodeToString(keyRaw[:])

	var req strings.Builder
	req.WriteString("GET ")
	req.WriteString(reqPath)
	req.WriteString(" HTTP/1.1\r\nHost: ")
	req.WriteString(hostPort)
	req.WriteString("\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Key: ")
	req.WriteString(key)
	req.WriteString("\r\nSec-WebSocket-Version: 13\r\n")
	if subproto != "" {
		req.WriteString("Sec-WebSocket-Protocol: ")
		req.WriteString(subproto)
		req.WriteString("\r\n")
	}
	req.WriteString("\r\n")

	if _, err := io.WriteString(conn, req.String()); err != nil {
		_ = conn.Close()
		return nil, nil, err
	}

	br := bufio.NewReaderSize(conn, 4096)
	statusLine, err := br.ReadString('\n')
	if err != nil {
		_ = conn.Close()
		return nil, nil, err
	}
	if !strings.Contains(statusLine, " 101 ") {
		_ = conn.Close()
		return nil, nil, fmt.Errorf("unexpected handshake status: %s", strings.TrimSpace(statusLine))
	}
	for {
		line, err := br.ReadString('\n')
		if err != nil {
			_ = conn.Close()
			return nil, nil, err
		}
		if line == "\r\n" || line == "\n" {
			break
		}
	}

	// Clear handshake deadline so idle socket waits at 0% CPU until server closes or sends data.
	_ = conn.SetDeadline(time.Time{})
	return conn, br, nil
}

func serveWebSocketUntilClose(conn net.Conn, br *bufio.Reader) error {
	var hdr [2]byte
	var mask [4]byte

	for {
		if _, err := io.ReadFull(br, hdr[:]); err != nil {
			return err
		}
		opcode := hdr[0] & 0x0f
		masked := (hdr[1] & 0x80) != 0
		length := uint64(hdr[1] & 0x7f)

		switch length {
		case 126:
			var ext [2]byte
			if _, err := io.ReadFull(br, ext[:]); err != nil {
				return err
			}
			length = uint64(binary.BigEndian.Uint16(ext[:]))
		case 127:
			var ext [8]byte
			if _, err := io.ReadFull(br, ext[:]); err != nil {
				return err
			}
			length = binary.BigEndian.Uint64(ext[:])
		}
		if length > maxFrameDiscard {
			return errors.New("websocket frame too large")
		}
		if masked {
			if _, err := io.ReadFull(br, mask[:]); err != nil {
				return err
			}
		}

		switch opcode {
		case 0x8: // Close
			if length > 0 {
				_, _ = io.CopyN(io.Discard, br, int64(length))
			}
			_ = writeMaskedControlFrame(conn, 0x8, nil)
			return nil

		case 0x9: // Ping -> reply Pong
			if length > 125 {
				return errors.New("invalid ping frame")
			}
			payload := make([]byte, length)
			if length > 0 {
				if _, err := io.ReadFull(br, payload); err != nil {
					return err
				}
				if masked {
					xorMask(payload, mask)
				}
			}
			if err := writeMaskedControlFrame(conn, 0xA, payload); err != nil {
				return err
			}

		case 0x1: // Text
			if length <= 256 {
				payload := make([]byte, length)
				if _, err := io.ReadFull(br, payload); err != nil {
					return err
				}
				if masked {
					xorMask(payload, mask)
				}
				if isExitCommand(payload) {
					_ = writeMaskedControlFrame(conn, 0x8, nil)
					return nil
				}
			} else if _, err := io.CopyN(io.Discard, br, int64(length)); err != nil {
				return err
			}

		default: // Continuation, Binary, Pong, etc.
			if length > 0 {
				if _, err := io.CopyN(io.Discard, br, int64(length)); err != nil {
					return err
				}
			}
		}
	}
}

func isExitCommand(payload []byte) bool {
	s := strings.ToLower(strings.ReplaceAll(string(payload), " ", ""))
	return strings.Contains(s, `"cmd":"exit"`) ||
		strings.Contains(s, `"cmd":"quit"`) ||
		strings.Contains(s, `"cmd":"close"`)
}

func writeMaskedControlFrame(conn net.Conn, opcode byte, payload []byte) error {
	if len(payload) > 125 {
		payload = payload[:125]
	}
	var mask [4]byte
	_, _ = rand.Read(mask[:])

	frame := make([]byte, 2+4+len(payload))
	frame[0] = 0x80 | (opcode & 0x0f)
	frame[1] = 0x80 | byte(len(payload))
	copy(frame[2:6], mask[:])
	for i, b := range payload {
		frame[6+i] = b ^ mask[i%4]
	}
	_ = conn.SetWriteDeadline(time.Now().Add(2 * time.Second))
	_, err := conn.Write(frame)
	_ = conn.SetWriteDeadline(time.Time{})
	return err
}

func xorMask(data []byte, mask [4]byte) {
	for i := range data {
		data[i] ^= mask[i%4]
	}
}
