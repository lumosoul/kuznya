package bench

import (
	"context"
	"os"
	"testing"
	"time"

	"kuznya/internal/probe"
)

// TestCalibrate измеряет установившуюся скорость трассировки. По ней и
// результату официального Blender Benchmark на той же машине получается
// коэффициент renderScale. Запуск: KUZNYA_CALIBRATE=1.
func TestCalibrate(t *testing.T) {
	if os.Getenv("KUZNYA_CALIBRATE") == "" {
		t.Skip("нужен KUZNYA_CALIBRATE=1")
	}
	inv, err := probe.New().Inventory(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	l := StartLoad(context.Background(), inv.CPU, Render)
	defer l.Stop()
	time.Sleep(20 * time.Second)
	l.Stats()
	time.Sleep(40 * time.Second)
	s := l.Stats()
	t.Logf("установившаяся скорость %.3f млн лучей/с при %.0f МГц", s.Rate[Render], s.CoreMHz)
}
