package bench

import (
	"context"
	"testing"
	"time"

	"kuznya/internal/hw"
)

func TestRAMCheckCleanAndFaulty(t *testing.T) {
	ts := onePerCore(usable(hw.CPU{}))
	bufs := make([][]uint64, len(ts))
	for i := range bufs {
		bufs[i] = alignedWords(1 << 14)
	}
	for _, p := range patterns {
		if n := checkPattern(context.Background(), ts, bufs, func(i uint64) uint64 { return p.word(i, 3) }); n != 0 {
			t.Errorf("%s: на исправной памяти найдено ошибок %d", p.name, n)
		}
	}
	// Залипший бит: одно слово при чтении отличается от записанного.
	calls := map[uint64]int{}
	one := ts[:1]
	n := checkPattern(context.Background(), one, bufs[:1], func(i uint64) uint64 {
		calls[i]++
		if i == 777 && calls[i] == 1 { // записалось не то, что просили
			return splitmix(i) ^ 1<<13
		}
		return splitmix(i)
	})
	if n != 1 {
		t.Errorf("испорченное слово: найдено ошибок %d, ожидалась 1", n)
	}
}

func TestRAMCheckStops(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	from := time.Now()
	r := CheckRAM(ctx, hw.CPU{}, 256<<20, time.Hour, func(string, RAMCheck) {})
	if time.Since(from) > 5*time.Second {
		t.Error("проверка не остановилась")
	}
	if r.Errors != 0 {
		t.Errorf("прерванная проверка сообщила об ошибках: %+v", r)
	}
}

func TestRAMSpeed(t *testing.T) {
	r := MeasureRAM(context.Background(), hw.CPU{}, 1<<30, 700*time.Millisecond)
	t.Logf("%+v", r)
	if r.ReadGBs.Or(0) < 0.5 || r.WriteGBs.Or(0) < 0.5 || r.LatencyNs.Or(0) < 5 || r.LatencyNs > 2000 {
		t.Errorf("неправдоподобно: %+v", r)
	}
}
