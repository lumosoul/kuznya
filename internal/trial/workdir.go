package trial

import (
	"os"
	"path/filepath"
	"strings"

	"kuznya/internal/hw"
)

// workDir выбирает каталог на накопителе, куда можно положить пробный файл:
// сначала кэш пользователя, если он на этом накопителе, затем самый свободный
// раздел, доступный для записи.
func workDir(d hw.Disk) (string, hw.Mount, bool) {
	if cache, err := os.UserCacheDir(); err == nil {
		dir := filepath.Join(cache, "kuznya")
		if m, ok := mountOf(dir, d.Mounts); ok && os.MkdirAll(dir, 0o755) == nil && writable(dir) {
			return dir, m, true
		}
	}
	best := hw.Mount{}
	for _, m := range d.Mounts {
		if m.Free > best.Free && !strings.HasPrefix(m.Path, "/boot") && writable(m.Path) {
			best = m
		}
	}
	return best.Path, best, best.Path != ""
}

// mountOf находит раздел, на котором лежит каталог, среди разделов накопителя.
func mountOf(dir string, ms []hw.Mount) (hw.Mount, bool) {
	at := mountPoint(existing(dir))
	for _, m := range ms {
		if at != "" && strings.EqualFold(m.Path, at) {
			return m, true
		}
	}
	return hw.Mount{}, false
}

// existing возвращает ближайший существующий каталог, пройдя по ссылкам: кэш
// бывает вынесен ссылкой на другой диск.
func existing(dir string) string {
	for {
		if p, err := filepath.EvalSymlinks(dir); err == nil {
			return p
		}
		up := filepath.Dir(dir)
		if up == dir {
			return dir
		}
		dir = up
	}
}

func writable(dir string) bool {
	f, err := os.CreateTemp(dir, ".kuznya-*.tmp")
	if err != nil {
		return false
	}
	f.Close()
	os.Remove(f.Name())
	return true
}
