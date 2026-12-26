package bench

import (
	"context"
	"os"
	"testing"
	"time"

	"kuznya/internal/hw"
	"kuznya/internal/probe"
)

func TestLoadRunsAndStops(t *testing.T) {
	l := StartLoad(context.Background(), hw.CPU{}, Mixed)
	// Приоритет у нагрузки низкий: пока процессор занят соседними тестами, до
	// неё очередь доходит не сразу.
	var s LoadStats
	var done [numWorks]bool
	mhz := false
	for start := time.Now(); time.Since(start) < 20*time.Second && !(mhz && done == [numWorks]bool{true, true, true, true}); {
		time.Sleep(250 * time.Millisecond)
		s = l.Stats()
		mhz = mhz || s.CoreMHz.Known()
		for w, r := range s.Rate {
			done[w] = done[w] || r > 0
		}
	}
	from := time.Now()
	l.Stop()
	if time.Since(from) > 2*time.Second {
		t.Error("нагрузка не остановилась вовремя")
	}
	if s.Errors != 0 {
		t.Errorf("ошибок вычислений: %d", s.Errors)
	}
	for w, ok := range done {
		if !ok {
			t.Errorf("%s: работа не выполнялась", Works[w].Name)
		}
	}
	if !mhz {
		t.Error("частота не измерена")
	}
}

// TestLiveCPU показывает поведение настоящего процессора под нагрузкой.
func TestLiveCPU(t *testing.T) {
	if os.Getenv("KUZNYA_LIVE") == "" {
		t.Skip("нужен KUZNYA_LIVE=1")
	}
	p := probe.New()
	inv, err := p.Inventory(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	s := MeasureSingle(context.Background(), inv.CPU, 3*time.Second)
	t.Logf("одно ядро: %.0f МГц на CPU %d, %.1f млн лучей/с, ошибок %d", s.PeakMHz, s.CPU, s.Render, s.Errors)
	l := StartLoad(context.Background(), inv.CPU, Render)
	defer l.Stop()
	for i := range 24 {
		time.Sleep(time.Second)
		switch i {
		case 10:
			l.Switch(Vector)
		case 16:
			l.Switch(Crypto)
		case 18:
			l.Switch(Pack)
		case 20:
			l.Switch(Render)
		}
		st, x := l.Stats(), p.Sample(context.Background())
		t.Logf("%2d с: %4.0f МГц (P %4.0f, E %4.0f, база %4.0f), ОС %4.0f МГц %3.0f °C | %.0f млн лучей/с, %.0f млрд оп/с, %.1f ГБ/с, %.0f МБ/с, ошибок %d", i+1,
			st.CoreMHz, st.FastMHz, st.EffMHz, st.BaseMHz, x.CPUMHz, x.CPUTempC, st.Rate[Render], st.Rate[Vector], st.Rate[Crypto], st.Rate[Pack], st.Errors)
	}
}
