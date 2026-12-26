//go:build !linux && !windows && !darwin

package bench

import "os"

func openRaw(name string, write bool) (*os.File, bool, error) {
	flag := os.O_RDONLY
	if write {
		flag = os.O_RDWR
	}
	f, err := os.OpenFile(name, flag, 0)
	return f, false, err
}

func dropCache(string) {}
