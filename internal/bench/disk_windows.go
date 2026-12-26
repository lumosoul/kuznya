package bench

import (
	"os"

	"golang.org/x/sys/windows"
)

func openRaw(name string, write bool) (*os.File, bool, error) {
	p, err := windows.UTF16PtrFromString(name)
	if err != nil {
		return nil, false, err
	}
	access := uint32(windows.GENERIC_READ)
	if write {
		access |= windows.GENERIC_WRITE
	}
	const share = windows.FILE_SHARE_READ | windows.FILE_SHARE_WRITE | windows.FILE_SHARE_DELETE
	// Только мимо кэша Windows. Собственный кэш накопителя остаётся включён:
	// с ним измерена и паспортная скорость.
	const noBuffering = 0x20000000
	if h, err := windows.CreateFile(p, access, share, nil, windows.OPEN_EXISTING, noBuffering, 0); err == nil {
		return os.NewFile(uintptr(h), name), true, nil
	}
	h, err := windows.CreateFile(p, access, share, nil, windows.OPEN_EXISTING, windows.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		return nil, false, err
	}
	return os.NewFile(uintptr(h), name), false, nil
}

func dropCache(string) {}
