//go:build windows

//go:generate go build -trimpath "-ldflags=-s -w -H=windowsgui" -o oopz-overlay2.exe ./overlay_stub

package pc

import (
	"bytes"
	"crypto/sha256"
	_ "embed"
	"os"
	"path/filepath"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

//go:embed oopz-overlay2.exe
var embeddedOverlayStub []byte

var overlayStubMarker = []byte("SIDECENTER_OOPZ_OVERLAY_STUB")

func oopzOverlayExePath() string {
	localAppData := os.Getenv("LOCALAPPDATA")
	if localAppData == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return ""
		}
		localAppData = filepath.Join(home, "AppData", "Local")
	}
	return filepath.Join(localAppData, "oopz", "overlay", "oopz-overlay2.exe")
}

// ensureOverlayStub checks whether Oopz's oopz-overlay2.exe matches our embedded
// headless stub; if not (first run or after an Oopz update), it backs up the
// official binary to oopz-overlay2.exe.bak and replaces it with the stub.
func (p *oopzPlugin) ensureOverlayStub() {
	if os.Getenv("SIDECENTER_OOPZ_KEEP_OVERLAY") == "1" || len(embeddedOverlayStub) == 0 {
		return
	}

	target := oopzOverlayExePath()
	if target == "" {
		return
	}
	if _, err := os.Stat(filepath.Dir(target)); err != nil {
		// Oopz overlay directory does not exist on this machine.
		return
	}

	stubSum := sha256.Sum256(embeddedOverlayStub)
	existing, err := os.ReadFile(target)
	if err == nil {
		if sha256.Sum256(existing) == stubSum {
			return
		}
	}

	// Stop any running official oopz-overlay2.exe so the file lock is released
	// and the floating window disappears immediately.
	killed := terminateProcessesByName("oopz-overlay2.exe")

	// Back up the official binary before overwriting (never clobber .bak with an older SideCenter stub).
	bakPath := target + ".bak"
	if len(existing) > 0 && !bytes.Contains(existing, overlayStubMarker) {
		_ = os.WriteFile(bakPath, existing, 0o644)
	}

	// Write stub via temp file + replace; if the old exe is still locked, rename it aside.
	tmpPath := target + ".tmp"
	if err := os.WriteFile(tmpPath, embeddedOverlayStub, 0o755); err != nil {
		if p.pctx != nil {
			p.pctx.Logf("failed to stage overlay stub: %v", err)
		}
		return
	}

	if err := replaceFile(tmpPath, target); err != nil {
		_ = os.Remove(tmpPath)
		if p.pctx != nil {
			p.pctx.Logf("failed to replace oopz-overlay2.exe: %v", err)
		}
		return
	}

	// Clean up any leftover .old file from an earlier locked replacement.
	_ = os.Remove(target + ".old")

	if p.pctx != nil {
		p.pctx.Logf("replaced oopz-overlay2.exe with headless stub (killed=%d, backup=%s)", killed, bakPath)
	}
}

func replaceFile(src, dst string) error {
	if err := os.Remove(dst); err != nil && !os.IsNotExist(err) {
		// On Windows a running exe cannot be deleted, but it can be renamed aside.
		oldPath := dst + ".old"
		_ = os.Remove(oldPath)
		if renErr := os.Rename(dst, oldPath); renErr != nil {
			return renErr
		}
	}
	return os.Rename(src, dst)
}

func terminateProcessesByName(exeName string) int {
	snap, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return 0
	}
	defer windows.CloseHandle(snap)

	var pe windows.ProcessEntry32
	pe.Size = uint32(unsafe.Sizeof(pe))
	if err := windows.Process32First(snap, &pe); err != nil {
		return 0
	}

	killed := 0
	for {
		name := windows.UTF16ToString(pe.ExeFile[:])
		if strings.EqualFold(name, exeName) {
			h, err := windows.OpenProcess(windows.PROCESS_TERMINATE|windows.SYNCHRONIZE, false, pe.ProcessID)
			if err == nil {
				if windows.TerminateProcess(h, 0) == nil {
					_, _ = windows.WaitForSingleObject(h, 1500)
					killed++
				}
				_ = windows.CloseHandle(h)
			}
		}
		if err := windows.Process32Next(snap, &pe); err != nil {
			break
		}
	}
	return killed
}
