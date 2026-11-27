//go:build windows

package pc

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

var (
	modWinSQLite3      = windows.NewLazySystemDLL("winsqlite3.dll")
	procSQLiteOpenV2   = modWinSQLite3.NewProc("sqlite3_open_v2")
	procSQLiteCloseV2  = modWinSQLite3.NewProc("sqlite3_close_v2")
	procSQLitePrepV2   = modWinSQLite3.NewProc("sqlite3_prepare_v2")
	procSQLiteStep     = modWinSQLite3.NewProc("sqlite3_step")
	procSQLiteColText  = modWinSQLite3.NewProc("sqlite3_column_text")
	procSQLiteColBlob  = modWinSQLite3.NewProc("sqlite3_column_blob")
	procSQLiteColBytes = modWinSQLite3.NewProc("sqlite3_column_bytes")
	procSQLiteColInt64 = modWinSQLite3.NewProc("sqlite3_column_int64")
	procSQLiteFinal    = modWinSQLite3.NewProc("sqlite3_finalize")

	modShell32        = windows.NewLazySystemDLL("shell32.dll")
	procShellExecuteW = modShell32.NewProc("ShellExecuteW")

	modUser32                   = windows.NewLazySystemDLL("user32.dll")
	procAllowSetForegroundWin   = modUser32.NewProc("AllowSetForegroundWindow")
	procGetForegroundWindow     = modUser32.NewProc("GetForegroundWindow")
	procGetWindowThreadPID      = modUser32.NewProc("GetWindowThreadProcessId")
	procEnumWindows             = modUser32.NewProc("EnumWindows")
	procIsWindowVisible         = modUser32.NewProc("IsWindowVisible")
	procGetWindowTextW          = modUser32.NewProc("GetWindowTextW")
	procIsIconic                = modUser32.NewProc("IsIconic")
	procShowWindow              = modUser32.NewProc("ShowWindow")
	procSetForegroundWindow     = modUser32.NewProc("SetForegroundWindow")
	procBringWindowToTop        = modUser32.NewProc("BringWindowToTop")
	procAttachThreadInput       = modUser32.NewProc("AttachThreadInput")

	modOle32             = windows.NewLazySystemDLL("ole32.dll")
	procCoInitializeEx   = modOle32.NewProc("CoInitializeEx")
	procCoUninitialize   = modOle32.NewProc("CoUninitialize")
	procCoCreateInstance = modOle32.NewProc("CoCreateInstance")
	procCLSIDFromString  = modOle32.NewProc("CLSIDFromString")
	procCoTaskMemFree    = modOle32.NewProc("CoTaskMemFree")
)

const (
	sqliteOK           = 0
	sqliteRow          = 100
	sqliteOpenReadOnly = 0x00000001
	sqliteOpenURI      = 0x00000040
	swShowNormal       = 1
	swShow             = 5
	swRestore          = 9
	asfwAny            = ^uintptr(0) // (DWORD)-1 = ASFW_ANY

	coinitApartmentThreaded = 0x2
	clsctxInprocServer      = 0x1
	clsctxLocalServer       = 0x4
	clsctxAll               = clsctxInprocServer | clsctxLocalServer

	maxDisplayNameCache = 64
)

var (
	// IID_INotificationActivationCallback = {53E31837-6600-4A81-9395-75CFFE746F94}
	iidNotificationActivationCallback = windows.GUID{
		Data1: 0x53E31837,
		Data2: 0x6600,
		Data3: 0x4A81,
		Data4: [8]byte{0x93, 0x95, 0x75, 0xCF, 0xFE, 0x74, 0x6F, 0x94},
	}

	// CLSID_ApplicationActivationManager = {45BA127D-10A8-46EA-8AB7-56EA9078943C}
	clsidAppActivationManager = windows.GUID{
		Data1: 0x45BA127D,
		Data2: 0x10A8,
		Data3: 0x46EA,
		Data4: [8]byte{0x8A, 0xB7, 0x56, 0xEA, 0x90, 0x78, 0x94, 0x3C},
	}

	// IID_IApplicationActivationManager = {2E941141-7F97-4756-BA1D-9DECDE894A3D}
	iidAppActivationManager = windows.GUID{
		Data1: 0x2E941141,
		Data2: 0x7F97,
		Data3: 0x4756,
		Data4: [8]byte{0xBA, 0x1D, 0x9D, 0xEC, 0xDE, 0x89, 0x4A, 0x3D},
	}

	// CLSID_QuietHoursSettings = {F53321FA-34F8-4B7F-B9A3-361877CB94CF}
	clsidQuietHoursSettings = windows.GUID{
		Data1: 0xF53321FA,
		Data2: 0x34F8,
		Data3: 0x4B7F,
		Data4: [8]byte{0xB9, 0xA3, 0x36, 0x18, 0x77, 0xCB, 0x94, 0xCF},
	}

	// IID_IQuietHoursSettings = {6BFF4732-81EC-4FFB-AE67-B6C1BC29631F}
	iidQuietHoursSettings = windows.GUID{
		Data1: 0x6BFF4732,
		Data2: 0x81EC,
		Data3: 0x4FFB,
		Data4: [8]byte{0xAE, 0x67, 0xB6, 0xC1, 0xBC, 0x29, 0x63, 0x1F},
	}

	displayNameMu    sync.Mutex
	displayNameCache = make(map[string]string)
	displayNameOrder []string
)

func wpnDBPath() string {
	localApp := os.Getenv("LOCALAPPDATA")
	if localApp == "" {
		return ""
	}
	return filepath.Join(localApp, "Microsoft", "Windows", "Notifications", "wpndatabase.db")
}

// wpnDBSignature returns a cheap stat-based change token for wpndatabase.db and its WAL file.
func wpnDBSignature() string {
	dbPath := wpnDBPath()
	if dbPath == "" {
		return ""
	}
	var b strings.Builder
	for _, p := range []string{dbPath, dbPath + "-wal"} {
		if st, err := os.Stat(p); err == nil {
			fmt.Fprintf(&b, "%d:%d|", st.Size(), st.ModTime().UnixNano())
		} else {
			b.WriteString("0:0|")
		}
	}
	return b.String()
}

// lookupAppDisplayName reads the friendly DisplayName from HKCU/HKLM AppUserModelId registry.
func lookupAppDisplayName(primaryID string) string {
	pid := strings.TrimSpace(primaryID)
	if pid == "" {
		return ""
	}

	displayNameMu.Lock()
	if v, ok := displayNameCache[pid]; ok {
		displayNameMu.Unlock()
		return v
	}
	displayNameMu.Unlock()

	name := readAUMIDRegValue(pid, "DisplayName")
	// Skip indirect resource strings like "@%SystemRoot%\..."
	if strings.HasPrefix(name, "@") {
		name = ""
	}

	displayNameMu.Lock()
	if _, exists := displayNameCache[pid]; !exists {
		displayNameOrder = append(displayNameOrder, pid)
	}
	displayNameCache[pid] = name
	for len(displayNameOrder) > maxDisplayNameCache {
		oldest := displayNameOrder[0]
		displayNameOrder = displayNameOrder[1:]
		delete(displayNameCache, oldest)
	}
	displayNameMu.Unlock()
	return name
}

func readAUMIDRegValue(primaryID, valueName string) string {
	subkey := `Software\Classes\AppUserModelId\` + primaryID
	for _, root := range []registry.Key{registry.CURRENT_USER, registry.LOCAL_MACHINE} {
		k, err := registry.OpenKey(root, subkey, registry.QUERY_VALUE)
		if err != nil {
			continue
		}
		val, _, err := k.GetStringValue(valueName)
		_ = k.Close()
		if err == nil && strings.TrimSpace(val) != "" {
			return strings.TrimSpace(val)
		}
	}
	return ""
}

// queryWindowsToasts reads active toast notifications directly from Windows' wpndatabase.db
// via OS-bundled winsqlite3.dll (zero CGO, zero external dependencies).
func queryWindowsToasts() ([]winToastRow, error) {
	dbPath := wpnDBPath()
	if dbPath == "" {
		return nil, errors.New("LOCALAPPDATA not set")
	}
	if _, err := os.Stat(dbPath); err != nil {
		return nil, err
	}
	if err := modWinSQLite3.Load(); err != nil {
		return nil, err
	}

	// Open read-only WITHOUT immutable=1 so SQLite reads the live -wal journal.
	slashPath := filepath.ToSlash(dbPath)
	uri := "file:/" + url.PathEscape(slashPath)
	uri = strings.ReplaceAll(uri, "%2F", "/")
	uri = strings.ReplaceAll(uri, "%3A", ":")
	uri += "?mode=ro"

	uriC := cStr(uri)
	var db uintptr
	r, _, _ := procSQLiteOpenV2.Call(
		uintptr(unsafe.Pointer(&uriC[0])),
		uintptr(unsafe.Pointer(&db)),
		sqliteOpenReadOnly|sqliteOpenURI,
		0,
	)
	if r != sqliteOK || db == 0 {
		if db != 0 {
			procSQLiteCloseV2.Call(db)
		}
		return nil, fmt.Errorf("sqlite3_open_v2 failed: %d", r)
	}
	defer procSQLiteCloseV2.Call(db)

	const query = `
		SELECT n.Id, n.ArrivalTime, COALESCE(h.PrimaryId, ''), n.Payload
		FROM Notification n
		LEFT JOIN NotificationHandler h ON n.HandlerId = h.RecordId
		WHERE n.Type = 'toast'
		ORDER BY n."Order" ASC
	`
	sqlStr := cStr(query)
	var stmt uintptr
	r, _, _ = procSQLitePrepV2.Call(
		db,
		uintptr(unsafe.Pointer(&sqlStr[0])),
		uintptr(len(sqlStr)-1),
		uintptr(unsafe.Pointer(&stmt)),
		0,
	)
	if r != sqliteOK || stmt == 0 {
		return nil, fmt.Errorf("sqlite3_prepare_v2 failed: %d", r)
	}
	defer procSQLiteFinal.Call(stmt)

	var out []winToastRow
	for {
		step, _, _ := procSQLiteStep.Call(stmt)
		if step != sqliteRow {
			break
		}
		id, _, _ := procSQLiteColInt64.Call(stmt, 0)
		arrival, _, _ := procSQLiteColInt64.Call(stmt, 1)
		primaryPtr, _, _ := procSQLiteColText.Call(stmt, 2)
		blobPtr, _, _ := procSQLiteColBlob.Call(stmt, 3)
		blobLen, _, _ := procSQLiteColBytes.Call(stmt, 3)

		var payload []byte
		if blobPtr != 0 && blobLen > 0 && blobLen < 512*1024 {
			src := unsafe.Slice((*byte)(unsafe.Pointer(blobPtr)), int(blobLen))
			payload = make([]byte, len(src))
			copy(payload, src)
		}

		out = append(out, winToastRow{
			ID:          int64(id),
			ArrivalTime: int64(arrival),
			PrimaryID:   goStrFromPtr(primaryPtr),
			Payload:     payload,
		})
	}
	return out, nil
}

// activateWindowsToast invokes the native Windows toast activation directly in pure Go (no PowerShell/UIA):
// 1. Win32 COM INotificationActivationCallback (exact native callback for Firefox/Chrome/Edge/Electron/Win32).
// 2. Protocol / URI launch via ShellExecuteW (for activationType="protocol" or URI launch strings).
// 3. UWP/Packaged COM IApplicationActivationManager::ActivateApplication (passes launch args to UWP apps),
//    or ShellExecuteW when PrimaryId is a local executable path.
func activateWindowsToast(_ context.Context, req activateReq) (string, error) {
	invokedArgs := req.Arguments
	if invokedArgs == "" {
		invokedArgs = req.Launch
	}

	// Stage 1: Protocol / URI explicit activation.
	if strings.EqualFold(req.ActivationType, "protocol") && strings.TrimSpace(invokedArgs) != "" {
		if err := shellOpen(strings.TrimSpace(invokedArgs), ""); err == nil {
			return "protocol", nil
		}
	}

	// Stage 2: Native Win32 COM INotificationActivationCallback via Registry CustomActivator.
	if req.PrimaryID != "" {
		if clsidStr := readAUMIDRegValue(req.PrimaryID, "CustomActivator"); clsidStr != "" {
			procAllowSetForegroundWin.Call(asfwAny)
			fgBefore, _, _ := procGetForegroundWindow.Call()
			if err := invokeCOMNotificationActivator(clsidStr, req.PrimaryID, invokedArgs); err == nil {
				// Wait briefly for the app to switch to the target tab/chat, then assist foreground
				// focus if Windows' foreground lock blocked the app's own SetForegroundWindow.
				go func(pid, title string, before uintptr) {
					time.Sleep(180 * time.Millisecond)
					fgAfter, _, _ := procGetForegroundWindow.Call()
					if fgAfter == before {
						focusAppWindowByAUMID(pid, title)
					}
				}(req.PrimaryID, req.Title, fgBefore)
				return "com_activator", nil
			}
		}
	}

	// Stage 3: Implicit URI launch if launch/arguments is a valid URI.
	if trimmed := strings.TrimSpace(invokedArgs); looksLikeURI(trimmed) {
		if err := shellOpen(trimmed, ""); err == nil {
			return "uri", nil
		}
	}

	// Stage 4: Local executable path or UWP IApplicationActivationManager (with arguments).
	pid := strings.TrimSpace(req.PrimaryID)
	if pid != "" {
		if _, err := os.Stat(pid); err == nil {
			if err := shellOpen(pid, ""); err == nil {
				return "exe", nil
			}
		}
		if err := activateUWPApplication(pid, invokedArgs); err == nil {
			return "uwp_activate", nil
		}
	}

	return "", errors.New("failed to activate notification via COM, URI, or UWP activator")
}

// invokeCOMNotificationActivator instantiates the app's CustomActivator COM class and calls
// INotificationActivationCallback::Activate(appUserModelId, invokedArgs, NULL, 0).
func invokeCOMNotificationActivator(clsidStr, appUserModelID, invokedArgs string) error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	hrInit, _, _ := procCoInitializeEx.Call(0, coinitApartmentThreaded)
	if hrInit == 0 || hrInit == 1 { // S_OK or S_FALSE
		defer procCoUninitialize.Call()
	}

	clsidUTF16, err := windows.UTF16PtrFromString(clsidStr)
	if err != nil {
		return err
	}
	var clsid windows.GUID
	hr, _, _ := procCLSIDFromString.Call(uintptr(unsafe.Pointer(clsidUTF16)), uintptr(unsafe.Pointer(&clsid)))
	if int32(hr) < 0 {
		return fmt.Errorf("CLSIDFromString(%s) failed: 0x%08x", clsidStr, uint32(hr))
	}

	var obj uintptr
	hr, _, _ = procCoCreateInstance.Call(
		uintptr(unsafe.Pointer(&clsid)),
		0,
		clsctxAll,
		uintptr(unsafe.Pointer(&iidNotificationActivationCallback)),
		uintptr(unsafe.Pointer(&obj)),
	)
	if int32(hr) < 0 || obj == 0 {
		return fmt.Errorf("CoCreateInstance(%s) failed: 0x%08x", clsidStr, uint32(hr))
	}
	vtbl := *(**[4]uintptr)(unsafe.Pointer(obj))
	defer syscall.SyscallN(vtbl[2], obj) // IUnknown::Release

	aumidPtr, err := windows.UTF16PtrFromString(appUserModelID)
	if err != nil {
		return err
	}
	argsPtr, err := windows.UTF16PtrFromString(invokedArgs)
	if err != nil {
		return err
	}

	// INotificationActivationCallback::Activate(appUserModelId, invokedArgs, data=NULL, count=0)
	hr, _, _ = syscall.SyscallN(
		vtbl[3],
		obj,
		uintptr(unsafe.Pointer(aumidPtr)),
		uintptr(unsafe.Pointer(argsPtr)),
		0,
		0,
	)
	if int32(hr) < 0 {
		return fmt.Errorf("INotificationActivationCallback::Activate failed: 0x%08x", uint32(hr))
	}
	return nil
}

// activateUWPApplication invokes IApplicationActivationManager::ActivateApplication for UWP/MSIX apps.
func activateUWPApplication(appUserModelID, arguments string) error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	hrInit, _, _ := procCoInitializeEx.Call(0, coinitApartmentThreaded)
	if hrInit == 0 || hrInit == 1 {
		defer procCoUninitialize.Call()
	}

	var obj uintptr
	hr, _, _ := procCoCreateInstance.Call(
		uintptr(unsafe.Pointer(&clsidAppActivationManager)),
		0,
		clsctxLocalServer,
		uintptr(unsafe.Pointer(&iidAppActivationManager)),
		uintptr(unsafe.Pointer(&obj)),
	)
	if int32(hr) < 0 || obj == 0 {
		return fmt.Errorf("CoCreateInstance(ApplicationActivationManager) failed: 0x%08x", uint32(hr))
	}
	vtbl := *(**[4]uintptr)(unsafe.Pointer(obj))
	defer syscall.SyscallN(vtbl[2], obj) // IUnknown::Release

	aumidPtr, err := windows.UTF16PtrFromString(appUserModelID)
	if err != nil {
		return err
	}
	var argsPtr *uint16
	if arguments != "" {
		argsPtr, err = windows.UTF16PtrFromString(arguments)
		if err != nil {
			return err
		}
	}

	var pid uint32
	// IApplicationActivationManager::ActivateApplication(appUserModelId, arguments, AO_NONE=0, &pid)
	hr, _, _ = syscall.SyscallN(
		vtbl[3],
		obj,
		uintptr(unsafe.Pointer(aumidPtr)),
		uintptr(unsafe.Pointer(argsPtr)),
		0,
		uintptr(unsafe.Pointer(&pid)),
	)
	if int32(hr) < 0 {
		return fmt.Errorf("ActivateApplication failed: 0x%08x", uint32(hr))
	}
	return nil
}

// sendTestWindowsToast fires a real Windows native toast notification for POC verification.
func sendTestWindowsToast(ctx context.Context, title, body, launch string) error {
	psScript := `
$ErrorActionPreference = 'Stop'
[Windows.UI.Notifications.ToastNotificationManager, Windows.UI.Notifications, ContentType = WindowsRuntime] | Out-Null
[Windows.Data.Xml.Dom.XmlDocument, Windows.Data.Xml.Dom.XmlDocument, ContentType = WindowsRuntime] | Out-Null

$title = [System.Security.SecurityElement]::Escape([Text.Encoding]::UTF8.GetString([Convert]::FromBase64String($env:SC_TEST_TITLE)))
$body = [System.Security.SecurityElement]::Escape([Text.Encoding]::UTF8.GetString([Convert]::FromBase64String($env:SC_TEST_BODY)))
$launch = [System.Security.SecurityElement]::Escape([Text.Encoding]::UTF8.GetString([Convert]::FromBase64String($env:SC_TEST_LAUNCH)))

$launchAttr = ''
if (-not [string]::IsNullOrEmpty($launch)) {
    $launchAttr = " activationType='protocol' launch='$launch'"
}

$xml = New-Object Windows.Data.Xml.Dom.XmlDocument
$xml.LoadXml("<toast$launchAttr><visual><binding template='ToastGeneric'><text>$title</text><text>$body</text></binding></visual></toast>")
$toast = New-Object Windows.UI.Notifications.ToastNotification $xml
$appId = '{1AC14E77-02E7-4E5D-B744-2EB1AE5198B7}\WindowsPowerShell\v1.0\powershell.exe'
[Windows.UI.Notifications.ToastNotificationManager]::CreateToastNotifier($appId).Show($toast)
`
	runCtx, cancel := context.WithTimeout(ctx, 6*time.Second)
	defer cancel()

	cmd := exec.CommandContext(runCtx, "powershell.exe",
		"-NoProfile", "-NonInteractive", "-WindowStyle", "Hidden",
		"-Command", psScript,
	)
	cmd.SysProcAttr = &syscall.SysProcAttr{
		HideWindow:    true,
		CreationFlags: 0x08000000, // CREATE_NO_WINDOW
	}
	cmd.Env = append(os.Environ(),
		"SC_TEST_TITLE="+base64.StdEncoding.EncodeToString([]byte(title)),
		"SC_TEST_BODY="+base64.StdEncoding.EncodeToString([]byte(body)),
		"SC_TEST_LAUNCH="+base64.StdEncoding.EncodeToString([]byte(launch)),
	)
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("test toast failed: %v (%s)", err, strings.TrimSpace(string(out)))
	}
	return nil
}

func looksLikeURI(s string) bool {
	if s == "" || strings.ContainsAny(s, " \r\n\t") {
		return false
	}
	idx := strings.IndexByte(s, ':')
	if idx <= 1 {
		return false
	}
	scheme := strings.ToLower(s[:idx])
	for i := 0; i < len(scheme); i++ {
		c := scheme[i]
		if !((c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '+' || c == '-' || c == '.') {
			return false
		}
	}
	// Exclude Windows drive paths like C:\foo
	if len(scheme) == 1 {
		return false
	}
	return true
}

func shellOpen(target, params string) error {
	verbPtr, err := windows.UTF16PtrFromString("open")
	if err != nil {
		return err
	}
	targetPtr, err := windows.UTF16PtrFromString(target)
	if err != nil {
		return err
	}
	var paramPtr *uint16
	if params != "" {
		paramPtr, err = windows.UTF16PtrFromString(params)
		if err != nil {
			return err
		}
	}
	r, _, _ := procShellExecuteW.Call(
		0,
		uintptr(unsafe.Pointer(verbPtr)),
		uintptr(unsafe.Pointer(targetPtr)),
		uintptr(unsafe.Pointer(paramPtr)),
		0,
		swShowNormal,
	)
	if r <= 32 {
		return fmt.Errorf("ShellExecuteW returned %d", r)
	}
	return nil
}

func cStr(s string) []byte {
	b := make([]byte, len(s)+1)
	copy(b, s)
	return b
}

func goStrFromPtr(ptr uintptr) string {
	if ptr == 0 {
		return ""
	}
	var buf []byte
	for i := uintptr(0); i < 64*1024; i++ {
		b := *(*byte)(unsafe.Pointer(ptr + i))
		if b == 0 {
			break
		}
		buf = append(buf, b)
	}
	return string(buf)
}

func inferExeCandidates(primaryID string) []string {
	l := strings.ToLower(primaryID)
	switch {
	case strings.Contains(l, "firefox"):
		return []string{"firefox.exe"}
	case strings.Contains(l, "msedge") || strings.Contains(l, "microsoftedge"):
		return []string{"msedge.exe"}
	case strings.Contains(l, "chrome"):
		return []string{"chrome.exe"}
	case strings.Contains(l, "brave"):
		return []string{"brave.exe"}
	case strings.Contains(l, "zen"):
		return []string{"zen.exe"}
	case strings.Contains(l, "discord"):
		return []string{"discord.exe"}
	case strings.Contains(l, "telegram"):
		return []string{"telegram.exe"}
	case strings.Contains(l, "wechat") || strings.Contains(l, "weixin"):
		return []string{"wechat.exe", "weixin.exe"}
	case strings.Contains(l, "qq"):
		return []string{"qq.exe"}
	case strings.Contains(l, "code"):
		return []string{"code.exe"}
	}
	return nil
}

func focusAppWindowByAUMID(primaryID, title string) {
	exes := inferExeCandidates(primaryID)
	if len(exes) == 0 {
		return
	}
	exeSet := make(map[string]bool, len(exes))
	for _, e := range exes {
		exeSet[e] = true
	}

	snap, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return
	}
	defer windows.CloseHandle(snap)

	targetPIDs := make(map[uint32]bool)
	var pe windows.ProcessEntry32
	pe.Size = uint32(unsafe.Sizeof(pe))
	if err := windows.Process32First(snap, &pe); err == nil {
		for {
			name := strings.ToLower(windows.UTF16ToString(pe.ExeFile[:]))
			if exeSet[name] {
				targetPIDs[pe.ProcessID] = true
			}
			if err := windows.Process32Next(snap, &pe); err != nil {
				break
			}
		}
	}
	if len(targetPIDs) == 0 {
		return
	}

	titleLower := strings.ToLower(strings.TrimSpace(title))
	var bestHwnd uintptr
	var fallbackHwnd uintptr

	cb := syscall.NewCallback(func(hwnd uintptr, _ uintptr) uintptr {
		vis, _, _ := procIsWindowVisible.Call(hwnd)
		if vis == 0 {
			return 1
		}
		var wpid uint32
		procGetWindowThreadPID.Call(hwnd, uintptr(unsafe.Pointer(&wpid)))
		if !targetPIDs[wpid] {
			return 1
		}
		var buf [256]uint16
		n, _, _ := procGetWindowTextW.Call(hwnd, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
		if n == 0 {
			return 1
		}
		if fallbackHwnd == 0 {
			fallbackHwnd = hwnd
		}
		if titleLower != "" && strings.Contains(strings.ToLower(windows.UTF16ToString(buf[:n])), titleLower) {
			bestHwnd = hwnd
			return 0
		}
		return 1
	})
	procEnumWindows.Call(cb, 0)

	hwnd := bestHwnd
	if hwnd == 0 {
		hwnd = fallbackHwnd
	}
	if hwnd == 0 {
		return
	}
	bringWindowToFrontWin(hwnd)
}

func bringWindowToFrontWin(hwnd uintptr) {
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

func withQuietHoursCOM(fn func(obj uintptr, vtbl *[8]uintptr) error) error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	hrInit, _, _ := procCoInitializeEx.Call(0, coinitApartmentThreaded)
	if hrInit == 0 || hrInit == 1 { // S_OK or S_FALSE
		defer procCoUninitialize.Call()
	}

	var obj uintptr
	hr, _, _ := procCoCreateInstance.Call(
		uintptr(unsafe.Pointer(&clsidQuietHoursSettings)),
		0,
		clsctxLocalServer,
		uintptr(unsafe.Pointer(&iidQuietHoursSettings)),
		uintptr(unsafe.Pointer(&obj)),
	)
	if int32(hr) < 0 || obj == 0 {
		return fmt.Errorf("CoCreateInstance(QuietHoursSettings) failed: 0x%08x", uint32(hr))
	}
	vtbl := *(**[8]uintptr)(unsafe.Pointer(obj))
	defer syscall.SyscallN(vtbl[2], obj) // IUnknown::Release
	return fn(obj, vtbl)
}

func getQuietHoursProfile() (string, error) {
	var profile string
	err := withQuietHoursCOM(func(obj uintptr, vtbl *[8]uintptr) error {
		var ptr *uint16
		hr, _, _ := syscall.SyscallN(vtbl[3], obj, uintptr(unsafe.Pointer(&ptr))) // get_UserSelectedProfile
		if int32(hr) < 0 {
			return fmt.Errorf("get_UserSelectedProfile failed: 0x%08x", uint32(hr))
		}
		if ptr == nil {
			return nil
		}
		defer procCoTaskMemFree.Call(uintptr(unsafe.Pointer(ptr)))
		profile = windows.UTF16PtrToString(ptr)
		return nil
	})
	return profile, err
}

func setQuietHoursProfile(profile string) error {
	p, err := windows.UTF16PtrFromString(profile)
	if err != nil {
		return err
	}
	return withQuietHoursCOM(func(obj uintptr, vtbl *[8]uintptr) error {
		hr, _, _ := syscall.SyscallN(vtbl[4], obj, uintptr(unsafe.Pointer(p))) // put_UserSelectedProfile
		if int32(hr) < 0 {
			return fmt.Errorf("put_UserSelectedProfile(%s) failed: 0x%08x", profile, uint32(hr))
		}
		return nil
	})
}
