package bench

import (
	"os"

	"golang.org/x/sys/unix"
)

// openRaw открывает файл мимо кэша ОС. Если файловая система этого не умеет
// (например, tmpfs), открывает обычным образом и честно об этом сообщает.
func openRaw(name string, write bool) (*os.File, bool, error) {
	flag := os.O_RDONLY
	if write {
		flag = os.O_RDWR
	}
	if f, err := os.OpenFile(name, flag|unix.O_DIRECT, 0); err == nil {
		return f, true, nil
	}
	f, err := os.OpenFile(name, flag, 0)
	return f, false, err
}

// dropCache просит систему забыть содержимое файла.
func dropCache(name string) {
	if f, err := os.Open(name); err == nil {
		_ = unix.Fadvise(int(f.Fd()), 0, 0, unix.FADV_DONTNEED)
		f.Close()
	}
}
