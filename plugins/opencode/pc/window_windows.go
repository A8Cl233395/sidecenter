//go:build windows

package pc

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	modUser32               = windows.NewLazySystemDLL("user32.dll")
	procGetForegroundWindow = modUser32.NewProc("GetForegroundWindow")
	procGetWindowThreadPID  = modUser32.NewProc("GetWindowThreadProcessId")
	procEnumWindows         = modUser32.NewProc("EnumWindows")
	procIsWindowVisible     = modUser32.NewProc("IsWindowVisible")
	procGetWindowTextW      = modUser32.NewProc("GetWindowTextW")
	procIsIconic            = modUser32.NewProc("IsIconic")
	procShowWindow          = modUser32.NewProc("ShowWindow")
	procSetForegroundWindow = modUser32.NewProc("SetForegroundWindow")
	procBringWindowToTop    = modUser32.NewProc("BringWindowToTop")
	procAttachThreadInput   = modUser32.NewProc("AttachThreadInput")
)

const (
	swShow         = 5
	swRestore      = 9
	stillActivePID = 259
)

type tuiPresence struct {
	Client          string   `json:"client"`
	PID             uint32   `json:"pid"`
	ActiveSessionID string   `json:"activeSessionId"`
	SessionIDs      []string `json:"sessionIds"`
	Directory       string   `json:"directory"`
	UpdatedAt       int64    `json:"updatedAt"`
}

func presenceDir() string {
	base := os.Getenv("LOCALAPPDATA")
	if base == "" {
		if home, err := os.UserHomeDir(); err == nil {
			base = filepath.Join(home, "AppData", "Local")
		}
	}
	return filepath.Join(base, "SideCenter", "opencode-clients")
}

// loadLiveTUIClients reads TUI presence files and prunes dead PIDs automatically.
func loadLiveTUIClients() []tuiPresence {
	dir := presenceDir()
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var out []tuiPresence
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		full := filepath.Join(dir, e.Name())
		b, err := os.ReadFile(full)
		if err != nil {
			continue
		}
		var p tuiPresence
		if err := json.Unmarshal(b, &p); err != nil || p.PID == 0 {
			_ = os.Remove(full)
			continue
		}
		if !isProcessAlive(p.PID) {
			_ = os.Remove(full)
			continue
		}
		out = append(out, p)
	}
	return out
}

func isProcessAlive(pid uint32) bool {
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	if err != nil {
		return false
	}
	defer windows.CloseHandle(h)
	var code uint32
	if err := windows.GetExitCodeProcess(h, &code); err != nil {
		return false
	}
	return code == stillActivePID
}

func snapshotParentMap() (map[uint32]uint32, map[uint32]string) {
	parents := make(map[uint32]uint32)
	names := make(map[uint32]string)
	snap, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return parents, names
	}
	defer windows.CloseHandle(snap)

	var pe windows.ProcessEntry32
	pe.Size = uint32(unsafe.Sizeof(pe))
	if err := windows.Process32First(snap, &pe); err != nil {
		return parents, names
	}
	for {
		parents[pe.ProcessID] = pe.ParentProcessID
		names[pe.ProcessID] = strings.ToLower(windows.UTF16ToString(pe.ExeFile[:]))
		if err := windows.Process32Next(snap, &pe); err != nil {
			break
		}
	}
	return parents, names
}

func ancestorSet(pid uint32, parents map[uint32]uint32, names map[uint32]string) map[uint32]bool {
	set := make(map[uint32]bool)
	cur := pid
	for depth := 0; depth < 12 && cur != 0; depth++ {
		name := names[cur]
		if name == "explorer.exe" || name == "services.exe" || name == "wininit.exe" || name == "svchost.exe" || name == "system" {
			break
		}
		set[cur] = true
		next := parents[cur]
		if next == cur {
			break
		}
		cur = next
	}
	return set
}

func getWindowTitle(hwnd uintptr) string {
	var buf [256]uint16
	n, _, _ := procGetWindowTextW.Call(hwnd, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
	if n == 0 {
		return ""
	}
	return windows.UTF16ToString(buf[:n])
}

type windowCandidate struct {
	hwnd  uintptr
	title string
}

func enumWindowsForPIDSet(pids map[uint32]bool) []windowCandidate {
	var list []windowCandidate
	cb := syscall.NewCallback(func(hwnd uintptr, _ uintptr) uintptr {
		vis, _, _ := procIsWindowVisible.Call(hwnd)
		if vis == 0 {
			return 1
		}
		var wpid uint32
		procGetWindowThreadPID.Call(hwnd, uintptr(unsafe.Pointer(&wpid)))
		if pids[wpid] {
			t := strings.TrimSpace(getWindowTitle(hwnd))
			if t != "" {
				list = append(list, windowCandidate{hwnd: hwnd, title: t})
			}
		}
		return 1
	})
	procEnumWindows.Call(cb, 0)
	return list
}

func scoreTerminalWindow(winTitle, sessionTitle, directory string) int {
	wl := strings.ToLower(strings.TrimSpace(winTitle))
	if wl == "" {
		return -100
	}
	score := 0

	// Highest priority: exact/prefix match on OpenCode session title (OpenCode sets "OC | <title>").
	st := strings.ToLower(strings.TrimSpace(sessionTitle))
	if st != "" {
		runes := []rune(st)
		if len(runes) > 24 {
			st = string(runes[:24])
		}
		if strings.Contains(wl, st) {
			score += 100
		}
	}

	// Strong signal: OpenCode terminal title marker.
	if strings.Contains(wl, "oc |") || strings.Contains(wl, "opencode") {
		score += 50
	}

	// Secondary signal: project folder name.
	if dir := strings.TrimRight(strings.TrimSpace(directory), `\/`); dir != "" {
		base := strings.ToLower(filepath.Base(dir))
		if base != "" && strings.Contains(wl, base) {
			score += 20
		}
	}

	// Penalize generic blank shell windows when multiple WindowsTerminal windows share one PID.
	if wl == "powershell" || wl == "windows powershell" || wl == "pwsh" || wl == "command prompt" || wl == "cmd.exe" || wl == "命令提示符" {
		score -= 20
	}
	return score
}

func findBestWindowForPIDSet(pids map[uint32]bool, sessionTitle, directory string) uintptr {
	cands := enumWindowsForPIDSet(pids)
	if len(cands) == 0 {
		return 0
	}
	if len(cands) == 1 {
		return cands[0].hwnd
	}
	bestIdx := 0
	bestScore := scoreTerminalWindow(cands[0].title, sessionTitle, directory)
	for i := 1; i < len(cands); i++ {
		sc := scoreTerminalWindow(cands[i].title, sessionTitle, directory)
		if sc > bestScore {
			bestScore = sc
			bestIdx = i
		}
	}
	return cands[bestIdx].hwnd
}

func findOpenCodeDesktopWindow(names map[uint32]string) uintptr {
	desktopPIDs := make(map[uint32]bool)
	for pid, name := range names {
		if name == "opencode.exe" || name == "opencode-desktop.exe" {
			desktopPIDs[pid] = true
		}
	}
	if len(desktopPIDs) == 0 {
		return 0
	}
	cands := enumWindowsForPIDSet(desktopPIDs)
	if len(cands) == 0 {
		return 0
	}
	return cands[0].hwnd
}

func matchTUIClient(clients []tuiPresence, sessionID string) *tuiPresence {
	if sessionID == "" {
		if len(clients) > 0 {
			return &clients[0]
		}
		return nil
	}
	for i := range clients {
		if clients[i].ActiveSessionID == sessionID {
			return &clients[i]
		}
	}
	for i := range clients {
		for _, id := range clients[i].SessionIDs {
			if id == sessionID {
				return &clients[i]
			}
		}
	}
	return nil
}

// isOpenCodeFocused checks whether the foreground window on PC is either the TUI terminal
// hosting sessionID or OpenCode Desktop.
func isOpenCodeFocused(sessionID, sessionTitle, directory string) bool {
	fg, _, _ := procGetForegroundWindow.Call()
	if fg == 0 {
		return false
	}
	var fgPID uint32
	procGetWindowThreadPID.Call(fg, uintptr(unsafe.Pointer(&fgPID)))
	if fgPID == 0 {
		return false
	}

	parents, names := snapshotParentMap()
	fgName := names[fgPID]
	if fgName == "opencode.exe" || fgName == "opencode-desktop.exe" {
		return true
	}

	clients := loadLiveTUIClients()
	if c := matchTUIClient(clients, sessionID); c != nil {
		anc := ancestorSet(c.PID, parents, names)
		if anc[fgPID] {
			// WindowsTerminal shares one PID across all windows; verify the foreground window
			// is actually the OpenCode window rather than a separate blank terminal window.
			cands := enumWindowsForPIDSet(anc)
			if len(cands) <= 1 {
				return true
			}
			best := findBestWindowForPIDSet(anc, sessionTitle, directory)
			return best == fg
		}
	}
	return false
}

// focusOrLaunchSession brings the matching OpenCode TUI terminal or Desktop window to the front.
// If no background TUI terminal or Desktop window exists, it launches a new terminal entering sessionID.
func focusOrLaunchSession(sessionID, sessionTitle, directory string) (string, error) {
	parents, names := snapshotParentMap()
	clients := loadLiveTUIClients()

	// 1. Prefer an existing TUI terminal hosting this exact session.
	if c := matchTUIClient(clients, sessionID); c != nil {
		anc := ancestorSet(c.PID, parents, names)
		dir := directory
		if dir == "" {
			dir = c.Directory
		}
		if hwnd := findBestWindowForPIDSet(anc, sessionTitle, dir); hwnd != 0 {
			bringWindowToFront(hwnd)
			return "tui_focus", nil
		}
	}

	// 2. Otherwise, if OpenCode Desktop is running in the background, bring it to foreground.
	if hwnd := findOpenCodeDesktopWindow(names); hwnd != 0 {
		bringWindowToFront(hwnd)
		return "desktop_focus", nil
	}

	// 3. No background terminal/Desktop found -> launch a new terminal automatically entering the session.
	if err := launchSessionTerminal(sessionID, directory); err != nil {
		return "", err
	}
	return "terminal_launch", nil
}

func bringWindowToFront(hwnd uintptr) {
	iconic, _, _ := procIsIconic.Call(hwnd)
	if iconic != 0 {
		procShowWindow.Call(hwnd, swRestore)
	} else {
		procShowWindow.Call(hwnd, swShow)
	}

	fg, _, _ := procGetForegroundWindow.Call()
	fgThread, _, _ := procGetWindowThreadPID.Call(fg, 0)
	targetThread, _, _ := procGetWindowThreadPID.Call(hwnd, 0)
	curThread := uintptr(windows.GetCurrentThreadId())

	if fgThread != 0 && fgThread != curThread {
		procAttachThreadInput.Call(curThread, fgThread, 1)
		defer procAttachThreadInput.Call(curThread, fgThread, 0)
	}
	if targetThread != 0 && targetThread != curThread {
		procAttachThreadInput.Call(curThread, targetThread, 1)
		defer procAttachThreadInput.Call(curThread, targetThread, 0)
	}

	procBringWindowToTop.Call(hwnd)
	procSetForegroundWindow.Call(hwnd)
}

func launchSessionTerminal(sessionID, directory string) error {
	args := []string{}
	if sessionID != "" {
		args = append(args, "-s", sessionID)
	}

	// Prefer Windows Terminal (wt.exe) for a clean interactive TUI experience.
	if wtPath, err := exec.LookPath("wt.exe"); err == nil {
		wtArgs := []string{}
		if directory != "" {
			wtArgs = append(wtArgs, "-d", directory)
		}
		wtArgs = append(wtArgs, "opencode")
		wtArgs = append(wtArgs, args...)
		cmd := exec.Command(wtPath, wtArgs...)
		return cmd.Start()
	}

	// Fallback to pwsh / powershell in a visible console window.
	shellPath, err := exec.LookPath("pwsh.exe")
	if err != nil {
		shellPath = "powershell.exe"
	}
	ocCmd := "opencode"
	if sessionID != "" {
		ocCmd = fmt.Sprintf("opencode -s '%s'", strings.ReplaceAll(sessionID, "'", "''"))
	}
	cmd := exec.Command(shellPath, "-NoExit", "-Command", ocCmd)
	if directory != "" {
		cmd.Dir = directory
	}
	// CREATE_NEW_CONSOLE ensures a visible terminal window is created from the windowless tray app.
	cmd.SysProcAttr = &syscall.SysProcAttr{
		CreationFlags: 0x00000010, // CREATE_NEW_CONSOLE
	}
	return cmd.Start()
}
