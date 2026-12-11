//go:build windows

package main

import (
	"os"
	"path/filepath"
	"syscall"
	"unsafe"
)

var (
	kernel32DLL  = syscall.NewLazyDLL("kernel32.dll")
	procLockEx   = kernel32DLL.NewProc("LockFileEx")
	procUnlockEx = kernel32DLL.NewProc("UnlockFileEx")
)

func lockDir(dir string) (func(), error) {
	f, err := os.OpenFile(filepath.Join(dir, ".lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	var ov syscall.Overlapped
	r, _, err := procLockEx.Call(f.Fd(), 0x03, 0, 1, 0, uintptr(unsafe.Pointer(&ov)))
	if r == 0 {
		f.Close()
		return nil, err
	}
	return func() {
		var uov syscall.Overlapped
		procUnlockEx.Call(f.Fd(), 0, 1, 0, uintptr(unsafe.Pointer(&uov)))
		f.Close()
	}, nil
}
