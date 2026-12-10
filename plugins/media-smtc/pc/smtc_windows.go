//go:build windows

package pc

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"math"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	modCombase          = windows.NewLazySystemDLL("combase.dll")
	procRoInitialize    = modCombase.NewProc("RoInitialize")
	procRoUninitialize  = modCombase.NewProc("RoUninitialize")
	procRoGetActFactory = modCombase.NewProc("RoGetActivationFactory")
	procWinCreateString = modCombase.NewProc("WindowsCreateString")
	procWinDeleteString = modCombase.NewProc("WindowsDeleteString")
	procWinGetStringBuf = modCombase.NewProc("WindowsGetStringRawBuffer")
)

const (
	roInitMultithreaded = 1

	asyncStatusStarted   = 0
	asyncStatusCompleted = 1
	asyncStatusCanceled  = 2
	asyncStatusError     = 3

	filetimeUnixEpochDiff = 116444736000000000
	maxThumbBytes         = 1048576
	winrtAsyncTimeout     = 3 * time.Second
)

func mustGUID(s string) windows.GUID {
	g, err := windows.GUIDFromString(s)
	if err != nil {
		panic(err)
	}
	return g
}

var (
	iidIAsyncInfo         = mustGUID("{00000036-0000-0000-C000-000000000046}")
	iidIClosable          = mustGUID("{30D5A829-7FA4-4026-83BB-D75BAE4EA99E}")
	iidSMTCManagerStatics = mustGUID("{2050C4EE-11A0-57DE-AED7-C97C70338245}")
	iidIContentTypeProv   = mustGUID("{97D098A5-3B99-4DE9-88A5-E11D2F50C795}")
	iidIRandomAccessStm   = mustGUID("{905A0FE1-BC53-11DF-8C49-001E4FC686DA}")
	iidIInputStream       = mustGUID("{905A0FE2-BC53-11DF-8C49-001E4FC686DA}")
	iidIBufferFactory     = mustGUID("{71AF914D-C10F-484B-BC50-14BC623B3A27}")
	iidIBufferByteAccess  = mustGUID("{905A0FEF-BC53-11DF-8C49-001E4FC686DA}")
)

type smtcReq struct {
	action string // "" for poll; otherwise "play_pause"|"play"|"pause"|"next"|"prev"
	reply  chan smtcResp
}

type smtcResp struct {
	ok    bool
	state MediaState
	err   error
}

// smtcClient queries and controls Windows SMTC via pure-Go WinRT COM calls on a dedicated OS thread.
type smtcClient struct {
	mu     sync.Mutex
	reqCh  chan smtcReq
	doneCh chan struct{}
	closed bool
}

func newSMTCClient() *smtcClient {
	c := &smtcClient{
		reqCh:  make(chan smtcReq),
		doneCh: make(chan struct{}),
	}
	go c.loop()
	return c
}

func (c *smtcClient) Close() {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return
	}
	c.closed = true
	close(c.reqCh)
	c.mu.Unlock()
	<-c.doneCh
}

func (c *smtcClient) Poll(ctx context.Context) (MediaState, error) {
	resp, err := c.send(ctx, "")
	if err != nil {
		return MediaState{}, err
	}
	return resp.state, resp.err
}

func (c *smtcClient) Action(ctx context.Context, action string) (bool, MediaState, error) {
	resp, err := c.send(ctx, action)
	if err != nil {
		return false, MediaState{}, err
	}
	return resp.ok, resp.state, resp.err
}

func (c *smtcClient) send(ctx context.Context, action string) (smtcResp, error) {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return smtcResp{}, errors.New("SMTC client closed")
	}
	reply := make(chan smtcResp, 1)
	req := smtcReq{action: action, reply: reply}
	select {
	case c.reqCh <- req:
		c.mu.Unlock()
	case <-ctx.Done():
		c.mu.Unlock()
		return smtcResp{}, ctx.Err()
	}

	select {
	case resp := <-reply:
		return resp, nil
	case <-ctx.Done():
		return smtcResp{}, ctx.Err()
	}
}

type smtcWorker struct {
	mgr                uintptr
	lastManagerAttempt time.Time
	lastThumbKey       string
	lastThumbData      string
	thumbRetries       int
}

func (c *smtcClient) loop() {
	defer close(c.doneCh)
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	hr, _, _ := procRoInitialize.Call(roInitMultithreaded)
	if int32(hr) >= 0 {
		defer procRoUninitialize.Call()
	}

	w := &smtcWorker{}
	defer w.resetManager()

	for req := range c.reqCh {
		if req.action == "" {
			st := w.getSnapshot()
			req.reply <- smtcResp{ok: true, state: st}
		} else {
			ok, st, err := w.invokeAction(req.action)
			req.reply <- smtcResp{ok: ok, state: st, err: err}
		}
	}
}

func (w *smtcWorker) resetManager() {
	if w.mgr != 0 {
		comRelease(w.mgr)
		w.mgr = 0
	}
	w.lastThumbKey = ""
	w.lastThumbData = ""
	w.thumbRetries = 0
}

func (w *smtcWorker) ensureManager(force bool) uintptr {
	if w.mgr != 0 && !force {
		return w.mgr
	}
	now := time.Now()
	if !force && now.Sub(w.lastManagerAttempt) < 3*time.Second {
		return w.mgr
	}
	w.lastManagerAttempt = now

	if w.mgr != 0 {
		w.resetManager()
	}

	factory, err := getActivationFactory(
		"Windows.Media.Control.GlobalSystemMediaTransportControlsSessionManager",
		&iidSMTCManagerStatics,
	)
	if err != nil {
		return 0
	}
	defer comRelease(factory)

	var reqOp uintptr
	if int32(vtableCall(factory, 6, uintptr(unsafe.Pointer(&reqOp)))) < 0 || reqOp == 0 {
		return 0
	}
	mgr, err := awaitOpPtr(reqOp, winrtAsyncTimeout)
	if err != nil || mgr == 0 {
		return 0
	}
	w.mgr = mgr
	return w.mgr
}

// getActiveSession returns an AddRef'd session pointer that the caller must Release.
func (w *smtcWorker) getActiveSession(mgr uintptr) (uintptr, error) {
	if mgr == 0 {
		return 0, nil
	}
	var session uintptr
	hr := vtableCall(mgr, 6, uintptr(unsafe.Pointer(&session)))
	if int32(hr) < 0 {
		return 0, fmt.Errorf("GetCurrentSession failed: 0x%08x", uint32(hr))
	}
	if session != 0 {
		return session, nil
	}

	var sessions uintptr
	hr = vtableCall(mgr, 7, uintptr(unsafe.Pointer(&sessions)))
	if int32(hr) < 0 {
		return 0, fmt.Errorf("GetSessions failed: 0x%08x", uint32(hr))
	}
	if sessions == 0 {
		return 0, nil
	}
	defer comRelease(sessions)

	var size uint32
	if int32(vtableCall(sessions, 7, uintptr(unsafe.Pointer(&size)))) < 0 || size == 0 {
		return 0, nil
	}

	var first uintptr
	for i := uint32(0); i < size; i++ {
		var s uintptr
		if int32(vtableCall(sessions, 6, uintptr(i), uintptr(unsafe.Pointer(&s)))) < 0 || s == 0 {
			continue
		}
		if first == 0 {
			first = s
		}
		var pb uintptr
		if int32(vtableCall(s, 9, uintptr(unsafe.Pointer(&pb)))) >= 0 && pb != 0 {
			var st int32
			vtableCall(pb, 7, uintptr(unsafe.Pointer(&st)))
			comRelease(pb)
			if st == 4 { // Playing
				if first != s {
					comRelease(first)
				}
				return s, nil
			}
		}
		if s != first {
			comRelease(s)
		}
	}
	return first, nil
}

func (w *smtcWorker) resolveSession() (uintptr, bool) {
	mgr := w.ensureManager(false)
	if mgr == 0 {
		return 0, false
	}
	session, err := w.getActiveSession(mgr)
	if err != nil {
		w.resetManager()
		mgr = w.ensureManager(true)
		if mgr == 0 {
			return 0, false
		}
		session, err = w.getActiveSession(mgr)
		if err != nil {
			w.resetManager()
			return 0, false
		}
	}
	return session, true
}

func (w *smtcWorker) getSnapshot() MediaState {
	session, mgrOK := w.resolveSession()
	if !mgrOK {
		return MediaState{HasSession: false, Status: "Unavailable"}
	}
	if session == 0 {
		w.lastThumbKey = ""
		w.lastThumbData = ""
		w.thumbRetries = 0
		return MediaState{HasSession: false, Status: "Idle"}
	}
	defer comRelease(session)

	var appHS uintptr
	var appID string
	if int32(vtableCall(session, 6, uintptr(unsafe.Pointer(&appHS)))) >= 0 && appHS != 0 {
		appID = hstringToGo(appHS)
		deleteHString(appHS)
	}

	// PlaybackInfo
	status := "Unknown"
	rate := 1.0
	var pb uintptr
	if int32(vtableCall(session, 9, uintptr(unsafe.Pointer(&pb)))) >= 0 && pb != 0 {
		var st int32
		if int32(vtableCall(pb, 7, uintptr(unsafe.Pointer(&st)))) >= 0 {
			status = playbackStatusString(st)
		}
		var rateRef uintptr
		if int32(vtableCall(pb, 10, uintptr(unsafe.Pointer(&rateRef)))) >= 0 && rateRef != 0 {
			var rv float64
			if int32(vtableCall(rateRef, 6, uintptr(unsafe.Pointer(&rv)))) >= 0 && rv > 0 {
				rate = rv
			}
			comRelease(rateRef)
		}
		comRelease(pb)
	}

	// TimelineProperties
	var posSec, durSec float64
	var posUpdatedAt int64
	var tl uintptr
	if int32(vtableCall(session, 8, uintptr(unsafe.Pointer(&tl)))) >= 0 && tl != 0 {
		var endTicks, posTicks, lastUpdated int64
		vtableCall(tl, 7, uintptr(unsafe.Pointer(&endTicks)))
		vtableCall(tl, 10, uintptr(unsafe.Pointer(&posTicks)))
		vtableCall(tl, 11, uintptr(unsafe.Pointer(&lastUpdated)))
		posSec = math.Max(0, float64(posTicks)/1e7)
		durSec = math.Max(0, float64(endTicks)/1e7)
		if durSec > 0 && posSec > durSec {
			posSec = durSec
		}
		if lastUpdated > filetimeUnixEpochDiff {
			posUpdatedAt = (lastUpdated - filetimeUnixEpochDiff) / 10000
		}
		comRelease(tl)
	}

	// MediaProperties
	var title, artist, album string
	var propsOp uintptr
	if int32(vtableCall(session, 7, uintptr(unsafe.Pointer(&propsOp)))) >= 0 && propsOp != 0 {
		if props, err := awaitOpPtr(propsOp, winrtAsyncTimeout); err == nil && props != 0 {
			title = readPropString(props, 6)
			artist = readPropString(props, 9)
			album = readPropString(props, 10)

			thumbKey := artist + "|" + title + "|" + album
			needThumb := false
			if thumbKey != w.lastThumbKey {
				w.lastThumbKey = thumbKey
				w.thumbRetries = 0
				w.lastThumbData = ""
				needThumb = true
			} else if w.lastThumbData == "" && w.thumbRetries < 5 {
				w.thumbRetries++
				needThumb = true
			}
			if needThumb {
				var thumbRef uintptr
				if int32(vtableCall(props, 15, uintptr(unsafe.Pointer(&thumbRef)))) >= 0 && thumbRef != 0 {
					w.lastThumbData = readThumbnail(thumbRef)
					comRelease(thumbRef)
				}
			}
			comRelease(props)
		}
	}

	return MediaState{
		HasSession:        true,
		Title:             title,
		Artist:            artist,
		Album:             album,
		AppID:             appID,
		Status:            status,
		PositionSec:       math.Round(posSec*100) / 100,
		PositionUpdatedAt: posUpdatedAt,
		DurationSec:       math.Round(durSec*100) / 100,
		PlaybackRate:      math.Round(rate*100) / 100,
		Thumbnail:         w.lastThumbData,
	}
}

func (w *smtcWorker) invokeAction(action string) (bool, MediaState, error) {
	var slot int
	switch action {
	case "play_pause":
		slot = 20 // TryTogglePlayPauseAsync
	case "play":
		slot = 10 // TryPlayAsync
	case "pause":
		slot = 11 // TryPauseAsync
	case "next":
		slot = 16 // TrySkipNextAsync
	case "prev":
		slot = 17 // TrySkipPreviousAsync
	default:
		return false, MediaState{}, fmt.Errorf("unsupported media-smtc action: %s", action)
	}

	session, mgrOK := w.resolveSession()
	if !mgrOK {
		return false, MediaState{}, errors.New("SMTC manager unavailable")
	}
	if session == 0 {
		return false, MediaState{}, errors.New("no active media session")
	}
	defer comRelease(session)

	var op uintptr
	hr := vtableCall(session, slot, uintptr(unsafe.Pointer(&op)))
	if int32(hr) < 0 || op == 0 {
		w.resetManager()
		return false, MediaState{}, fmt.Errorf("SMTC action %s failed: 0x%08x", action, uint32(hr))
	}
	ok, err := awaitOpBool(op, winrtAsyncTimeout)
	if err != nil {
		w.resetManager()
		return false, MediaState{}, fmt.Errorf("SMTC action %s failed: %w", action, err)
	}
	time.Sleep(120 * time.Millisecond)
	return ok, w.getSnapshot(), nil
}

func readPropString(obj uintptr, slot int) string {
	var hs uintptr
	if int32(vtableCall(obj, slot, uintptr(unsafe.Pointer(&hs)))) < 0 || hs == 0 {
		return ""
	}
	defer deleteHString(hs)
	return hstringToGo(hs)
}

func readThumbnail(thumbRef uintptr) string {
	if thumbRef == 0 {
		return ""
	}
	var openOp uintptr
	if int32(vtableCall(thumbRef, 6, uintptr(unsafe.Pointer(&openOp)))) < 0 || openOp == 0 {
		return ""
	}
	stream, err := awaitOpPtr(openOp, winrtAsyncTimeout)
	if err != nil || stream == 0 {
		return ""
	}
	defer func() {
		comClose(stream)
		comRelease(stream)
	}()

	contentType := "image/jpeg"
	if ctProv, err := comQueryInterface(stream, &iidIContentTypeProv); err == nil && ctProv != 0 {
		raw := readPropString(ctProv, 6)
		comRelease(ctProv)
		if i := strings.IndexAny(raw, ",;"); i >= 0 {
			raw = raw[:i]
		}
		raw = strings.TrimSpace(raw)
		if raw != "" {
			contentType = raw
		}
	}

	inputStream, err := comQueryInterface(stream, &iidIInputStream)
	if err != nil || inputStream == 0 {
		return ""
	}
	defer comRelease(inputStream)

	var streamSize uint64
	if ras, err := comQueryInterface(stream, &iidIRandomAccessStm); err == nil && ras != 0 {
		vtableCall(ras, 6, uintptr(unsafe.Pointer(&streamSize)))
		comRelease(ras)
	}
	if streamSize > maxThumbBytes {
		return ""
	}

	bufFactory, err := getActivationFactory("Windows.Storage.Streams.Buffer", &iidIBufferFactory)
	if err != nil || bufFactory == 0 {
		return ""
	}
	defer comRelease(bufFactory)

	const chunkSize uint32 = 32768
	var ibuf uintptr
	if int32(vtableCall(bufFactory, 6, uintptr(chunkSize), uintptr(unsafe.Pointer(&ibuf)))) < 0 || ibuf == 0 {
		return ""
	}
	defer comRelease(ibuf)

	byteAccess, err := comQueryInterface(ibuf, &iidIBufferByteAccess)
	if err != nil || byteAccess == 0 {
		return ""
	}
	defer comRelease(byteAccess)

	var out []byte
	if streamSize > 0 && streamSize <= maxThumbBytes {
		out = make([]byte, 0, streamSize)
	}
	for {
		vtableCall(ibuf, 8, 0) // put_Length(0)
		var readOp uintptr
		// IInputStream.ReadAsync(buffer, count, InputStreamOptions.Partial=1, &op)
		if int32(vtableCall(inputStream, 6, ibuf, uintptr(chunkSize), 1, uintptr(unsafe.Pointer(&readOp)))) < 0 || readOp == 0 {
			return ""
		}
		resBuf, err := awaitOpWithProgressPtr(readOp, winrtAsyncTimeout)
		if err != nil {
			return ""
		}
		if resBuf != 0 {
			comRelease(resBuf)
		}
		var n uint32
		if int32(vtableCall(ibuf, 7, uintptr(unsafe.Pointer(&n)))) < 0 {
			return ""
		}
		if n == 0 {
			break
		}
		if len(out)+int(n) > maxThumbBytes {
			return ""
		}
		var dataPtr uintptr
		if int32(vtableCall(byteAccess, 3, uintptr(unsafe.Pointer(&dataPtr)))) < 0 || dataPtr == 0 {
			return ""
		}
		out = append(out, unsafe.Slice((*byte)(unsafe.Pointer(dataPtr)), n)...)
	}
	if len(out) == 0 {
		return ""
	}
	return "data:" + contentType + ";base64," + base64.StdEncoding.EncodeToString(out)
}

func playbackStatusString(v int32) string {
	switch v {
	case 0:
		return "Closed"
	case 1:
		return "Opened"
	case 2:
		return "Changing"
	case 3:
		return "Stopped"
	case 4:
		return "Playing"
	case 5:
		return "Paused"
	default:
		return "Unknown"
	}
}

func vtableCall(obj uintptr, idx int, args ...uintptr) uintptr {
	vtbl := *(*uintptr)(unsafe.Pointer(obj))
	fn := *(*uintptr)(unsafe.Pointer(vtbl + uintptr(idx)*unsafe.Sizeof(uintptr(0))))
	var all [8]uintptr
	all[0] = obj
	n := 1 + copy(all[1:], args)
	r, _, _ := syscall.SyscallN(fn, all[:n]...)
	return r
}

func comRelease(obj uintptr) {
	if obj != 0 {
		vtableCall(obj, 2)
	}
}

func comQueryInterface(obj uintptr, iid *windows.GUID) (uintptr, error) {
	var out uintptr
	hr := vtableCall(obj, 0, uintptr(unsafe.Pointer(iid)), uintptr(unsafe.Pointer(&out)))
	if int32(hr) < 0 {
		return 0, fmt.Errorf("QueryInterface failed: 0x%08x", uint32(hr))
	}
	return out, nil
}

func comClose(obj uintptr) {
	if obj == 0 {
		return
	}
	if closable, err := comQueryInterface(obj, &iidIClosable); err == nil && closable != 0 {
		vtableCall(closable, 6)
		comRelease(closable)
	}
}

func newHString(s string) (uintptr, error) {
	u16, err := windows.UTF16FromString(s)
	if err != nil {
		return 0, err
	}
	var hs uintptr
	var p uintptr
	if len(u16) > 0 {
		p = uintptr(unsafe.Pointer(&u16[0]))
	}
	hr, _, _ := procWinCreateString.Call(p, uintptr(len(u16)-1), uintptr(unsafe.Pointer(&hs)))
	if int32(hr) < 0 {
		return 0, fmt.Errorf("WindowsCreateString failed: 0x%08x", uint32(hr))
	}
	return hs, nil
}

func deleteHString(hs uintptr) {
	if hs != 0 {
		procWinDeleteString.Call(hs)
	}
}

func hstringToGo(hs uintptr) string {
	if hs == 0 {
		return ""
	}
	var length uint32
	ptr, _, _ := procWinGetStringBuf.Call(hs, uintptr(unsafe.Pointer(&length)))
	if ptr == 0 || length == 0 {
		return ""
	}
	return windows.UTF16ToString(unsafe.Slice((*uint16)(unsafe.Pointer(ptr)), length))
}

func getActivationFactory(className string, iid *windows.GUID) (uintptr, error) {
	hs, err := newHString(className)
	if err != nil {
		return 0, err
	}
	defer deleteHString(hs)
	var factory uintptr
	hr, _, _ := procRoGetActFactory.Call(hs, uintptr(unsafe.Pointer(iid)), uintptr(unsafe.Pointer(&factory)))
	if int32(hr) < 0 {
		return 0, fmt.Errorf("RoGetActivationFactory(%s) failed: 0x%08x", className, uint32(hr))
	}
	return factory, nil
}

func waitAsyncInfo(op uintptr, timeout time.Duration) error {
	info, err := comQueryInterface(op, &iidIAsyncInfo)
	if err != nil {
		return err
	}
	defer comRelease(info)

	deadline := time.Now().Add(timeout)
	for {
		var status int32
		hr := vtableCall(info, 7, uintptr(unsafe.Pointer(&status)))
		if int32(hr) < 0 {
			return fmt.Errorf("IAsyncInfo.get_Status failed: 0x%08x", uint32(hr))
		}
		switch status {
		case asyncStatusCompleted:
			return nil
		case asyncStatusCanceled:
			return errors.New("WinRT async operation canceled")
		case asyncStatusError:
			var errCode int32
			vtableCall(info, 8, uintptr(unsafe.Pointer(&errCode)))
			return fmt.Errorf("WinRT async operation error: 0x%08x", uint32(errCode))
		}
		if time.Now().After(deadline) {
			vtableCall(info, 9) // Cancel
			return errors.New("WinRT async operation timed out")
		}
		time.Sleep(2 * time.Millisecond)
	}
}

func awaitOpPtr(op uintptr, timeout time.Duration) (uintptr, error) {
	defer comRelease(op)
	if err := waitAsyncInfo(op, timeout); err != nil {
		return 0, err
	}
	var res uintptr
	hr := vtableCall(op, 8, uintptr(unsafe.Pointer(&res)))
	if int32(hr) < 0 {
		return 0, fmt.Errorf("GetResults(ptr) failed: 0x%08x", uint32(hr))
	}
	return res, nil
}

func awaitOpBool(op uintptr, timeout time.Duration) (bool, error) {
	defer comRelease(op)
	if err := waitAsyncInfo(op, timeout); err != nil {
		return false, err
	}
	var res byte
	hr := vtableCall(op, 8, uintptr(unsafe.Pointer(&res)))
	if int32(hr) < 0 {
		return false, fmt.Errorf("GetResults(bool) failed: 0x%08x", uint32(hr))
	}
	return res != 0, nil
}

func awaitOpWithProgressPtr(op uintptr, timeout time.Duration) (uintptr, error) {
	defer comRelease(op)
	if err := waitAsyncInfo(op, timeout); err != nil {
		return 0, err
	}
	var res uintptr
	hr := vtableCall(op, 10, uintptr(unsafe.Pointer(&res)))
	if int32(hr) < 0 {
		return 0, fmt.Errorf("GetResults(progress ptr) failed: 0x%08x", uint32(hr))
	}
	return res, nil
}
