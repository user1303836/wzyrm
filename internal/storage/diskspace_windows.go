//go:build windows

package storage

import (
	"math"
	"syscall"
	"unsafe"
)

var (
	kernel32DLL         = syscall.NewLazyDLL("kernel32.dll")
	procGetDiskFreeExW  = kernel32DLL.NewProc("GetDiskFreeSpaceExW")
)

func DiskFreeBytes(path string) (int64, bool) {
	if path == "" {
		return 0, false
	}
	ptr, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return 0, false
	}
	var freeBytesAvailable uint64
	r1, _, _ := procGetDiskFreeExW.Call(
		uintptr(unsafe.Pointer(ptr)),
		uintptr(unsafe.Pointer(&freeBytesAvailable)),
		0,
		0,
	)
	if r1 == 0 {
		return 0, false
	}
	if freeBytesAvailable > math.MaxInt64 {
		return math.MaxInt64, true
	}
	return int64(freeBytesAvailable), true
}
