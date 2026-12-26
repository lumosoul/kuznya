package bench

import (
	"os"

	"golang.org/x/sys/unix"
)

func openRaw(name string, write bool) (*os.File, bool, error) {
	flag := os.O_RDONLY
	if write {
		flag = os.O_RDWR
	}
	f, err := os.OpenFile(name, flag, 0)
	if err != nil {
		return nil, false, err
	}
	_, err = unix.FcntlInt(f.Fd(), unix.F_NOCACHE, 1)
	return f, err == nil, nil
}

func dropCache(string) {}
