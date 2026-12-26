package trial

import (
	"os"
	"path/filepath"
	"testing"

	"kuznya/internal/hw"
)

func TestWorkDir(t *testing.T) {
	home := t.TempDir()
	for _, k := range []string{"HOME", "XDG_CACHE_HOME", "LocalAppData"} {
		t.Setenv(k, home)
	}
	at := mountPoint(existing(home))
	if at == "" {
		t.Fatal("точка подключения домашнего каталога не найдена")
	}
	// Объём раздела общий с корнем, а сам корень закрыт для записи: так
	// устроены Fedora с btrfs и любой Mac.
	d := hw.Disk{Mounts: []hw.Mount{{Path: "/нет-такого", Free: 5e9, Total: 9e9}, {Path: at, Free: 4e9, Total: 8e9, Same: true}}}
	dir, m, ok := workDir(d)
	if !ok || filepath.Base(dir) != "kuznya" || m.Path != at || m.Free != 4e9 {
		t.Errorf("%q %+v %v", dir, m, ok)
	}
	if l, _ := os.ReadDir(dir); len(l) != 0 {
		t.Errorf("остались файлы проверки: %v", l)
	}
	// Кэш на другом диске: берём свободный раздел этого.
	other := t.TempDir()
	if dir, m, ok := workDir(hw.Disk{Mounts: []hw.Mount{{Path: "/нет-такого", Free: 9e9}, {Path: other, Free: 1e9}}}); !ok || dir != other || m.Free != 1e9 {
		t.Errorf("%q %+v %v", dir, m, ok)
	}
	if _, _, ok := workDir(hw.Disk{}); ok {
		t.Error("каталог нашёлся на диске без разделов")
	}
}
