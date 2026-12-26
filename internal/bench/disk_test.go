package bench

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestDisk(t *testing.T) {
	dir := t.TempDir()
	r, err := MeasureDisk(context.Background(), DiskOptions{Dir: dir, Size: 64 << 20, Rand: 100 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	if r.SeqRead.Or(0) <= 0 || r.SeqWrite.Or(0) <= 0 || r.Rand4K.Or(0) <= 0 || r.Latency.Or(0) <= 0 || r.Mismatches != 0 || r.Written < 128<<20 || r.Written > 256<<20 {
		t.Errorf("%+v", r)
	}
	if l, _ := os.ReadDir(dir); len(l) != 0 {
		t.Error("пробный файл не удалён")
	}
}

func TestDiskFindsCorruption(t *testing.T) {
	name := filepath.Join(t.TempDir(), "x")
	if err := os.WriteFile(name, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	h, _, err := openAll(name, true, diskQueue)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	if _, err := sequential(context.Background(), h, 8, true, func(_, _ float64) {}); err != nil {
		t.Fatal(err)
	}
	if n, err := verify(context.Background(), h[0], 8); n != 0 || err != nil {
		t.Fatalf("исправный файл: %d, %v", n, err)
	}
	f, err := os.OpenFile(name, os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if _, err := f.WriteAt([]byte{0xFF}, 4*diskChunk+12345); err != nil {
		t.Fatal(err)
	}
	if n, _ := verify(context.Background(), h[0], 8); n != 1 {
		t.Errorf("испорченный байт: найдено блоков %d, ожидался 1", n)
	}
}

// Запросы, поданные одновременно, не должны ждать друг друга: в Windows для
// этого у каждого свой открытый файл.
func TestHandles(t *testing.T) {
	name := filepath.Join(t.TempDir(), "x")
	if err := os.WriteFile(name, make([]byte, 4096), 0o600); err != nil {
		t.Fatal(err)
	}
	h, _, err := openAll(name, false, randQueue)
	if err != nil || len(h) != randQueue {
		t.Fatalf("открыто %d, %v", len(h), err)
	}
	seen := map[*os.File]bool{}
	for _, f := range h {
		seen[f] = true
	}
	if len(seen) != randQueue {
		t.Errorf("разных описателей %d из %d", len(seen), randQueue)
	}
	if err := h.Close(); err != nil {
		t.Error(err)
	}
	if err := os.Remove(name); err != nil {
		t.Error(err)
	}
	if _, _, err := openAll(name, false, 2); err == nil {
		t.Error("несуществующий файл открылся")
	}
}

func TestDiskLimits(t *testing.T) {
	if _, err := MeasureDisk(context.Background(), DiskOptions{Dir: t.TempDir(), Size: 1 << 30, Free: 100 << 20}); !errors.Is(err, ErrNoSpace) {
		t.Errorf("при нехватке места ожидался отказ, получено %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	dir := t.TempDir()
	if _, err := MeasureDisk(ctx, DiskOptions{Dir: dir, Size: 64 << 20, Rand: time.Second}); err == nil {
		t.Error("отменённый замер обязан вернуть ошибку")
	}
	if l, _ := os.ReadDir(dir); len(l) != 0 {
		t.Error("после отмены остался пробный файл")
	}
}

// Чужая запись на диск занижает отдельные проходы, но не итог.
func TestSteady(t *testing.T) {
	defer func(d time.Duration) { settle = d }(settle)
	settle = 0
	for name, x := range map[string]struct {
		got, next []float64
		most      int
		want      float64
		passes    int
	}{
		"спокойно":             {[]float64{2200}, []float64{2300}, 4, 2300, 1},
		"помеха в начале":      {[]float64{250}, []float64{2300, 2290}, 4, 2300, 2},
		"помеха в конце":       {[]float64{2300}, []float64{280, 2310}, 4, 2310, 2},
		"быстрый кэш кончился": {[]float64{5000}, []float64{1500, 1500, 1500}, 4, 5000, 3},
		"чтение без разметки":  {nil, []float64{7000, 6900}, 5, 7000, 2},
		"накопитель медленный": {[]float64{90}, []float64{88}, 4, 90, 1},
		"всё время мешают":     {nil, []float64{100, 300, 900, 2700, 8100}, 5, 8100, 5},
	} {
		n := 0
		v, err := steady(t.Context(), x.got, x.most, func() (float64, error) { n++; return x.next[n-1], nil })
		if err != nil || v != x.want || n != x.passes {
			t.Errorf("%s: %v за %d проходов, %v; ожидалось %v за %d", name, v, n, err, x.want, x.passes)
		}
	}
	ctx, stop := context.WithCancel(t.Context())
	stop()
	if _, err := steady(ctx, nil, 4, func() (float64, error) { return 0, ctx.Err() }); err == nil {
		t.Error("отмена не остановила повторы")
	}
}
