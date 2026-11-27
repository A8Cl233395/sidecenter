//go:build windows

package main

import (
	"os"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	// Same single-instance mutex GUID used by official oopz-overlay2.exe.
	overlayMutexName = "{5F76D433-BEF6-4CBA-8EAB-EB88496E3676}"
)

func main() {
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

	// Block with 0% CPU until our parent process (oopz.exe) exits or terminates us.
	ppid := findParentPID(uint32(os.Getpid()))
	if ppid > 0 {
		if ph, err := windows.OpenProcess(windows.SYNCHRONIZE, false, ppid); err == nil {
			defer windows.CloseHandle(ph)
			_, _ = windows.WaitForSingleObject(ph, windows.INFINITE)
			return
		}
	}

	// Fallback if parent handle couldn't be opened: park forever until killed.
	select {}
}

func findParentPID(pid uint32) uint32 {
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
	for {
		if pe.ProcessID == pid {
			return pe.ParentProcessID
		}
		if err := windows.Process32Next(snap, &pe); err != nil {
			break
		}
	}
	return 0
}
