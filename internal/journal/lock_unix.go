//go:build !windows

package journal

import (
	"os"
	"path/filepath"

	"golang.org/x/sys/unix"
)

// Lock занимает именованную роль: выполнять её может только одна копия
// программы. Возвращает false, если роль уже занята. Система освобождает её
// сама, даже если программу завершили принудительно.
func (s *Store) Lock(role string) (release func(), ok bool) {
	f, err := os.OpenFile(filepath.Join(s.dir, role+".lock"), os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return func() {}, false
	}
	if unix.Flock(int(f.Fd()), unix.LOCK_EX|unix.LOCK_NB) != nil {
		f.Close()
		return func() {}, false
	}
	return func() { f.Close() }, true
}
