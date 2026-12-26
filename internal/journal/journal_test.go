package journal

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"kuznya/internal/hw"
	"kuznya/internal/trial"
)

func TestTrialsSurviveCrash(t *testing.T) {
	dir := t.TempDir()
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"a", "b"} {
		if err := s.AddTrial(trial.Result{ID: id, Kind: trial.CPU, Noise: hw.None}); err != nil {
			t.Fatal(err)
		}
	}
	// Питание пропало посреди записи.
	f, _ := os.OpenFile(filepath.Join(dir, "trials.jsonl"), os.O_APPEND|os.O_WRONLY, 0)
	_, _ = f.WriteString(`{"id":"обор`)
	f.Close()
	if s, err = Open(dir); err != nil || len(s.Trials()) != 2 {
		t.Fatalf("после обрыва записей %d, %v", len(s.Trials()), err)
	}
	if err := s.AddTrial(trial.Result{ID: "c"}); err != nil {
		t.Fatal(err)
	}
	if s, _ = Open(dir); len(s.Trials()) != 3 || s.Trials()[2].ID != "c" {
		t.Errorf("запись после обрыва потеряна: %+v", s.Trials())
	}
	if s.Trials()[0].Noise.Known() {
		t.Error("«нет данных» превратилось в число")
	}
}

func TestHours(t *testing.T) {
	dir := t.TempDir()
	s, _ := Open(dir)
	at := time.Date(2026, 5, 1, 10, 0, 0, 0, time.UTC)
	x := hw.EmptySample(at)
	x.CPULoad, x.CPUTempC, x.DiskWrite = 50, 70, 1e6
	for i := range 61 { // минута через границу часа
		x.Time = at.Add(time.Duration(i)*time.Second + 59*time.Minute + 30*time.Second)
		if i == 20 {
			x.CPUTempC = 90
		} else {
			x.CPUTempC = 70
		}
		if err := s.Observe(x); err != nil {
			t.Fatal(err)
		}
	}
	x.Time = x.Time.Add(3 * time.Hour) // сон
	_ = s.Observe(x)
	_ = s.Flush()
	s, _ = Open(dir)
	h := s.Hours()
	if len(h) != 2 {
		t.Fatalf("часов %d: %+v", len(h), h)
	}
	if h[0].Seconds < 28 || h[0].Seconds > 31 || h[0].Temp.Max != 90 || h[0].Active != h[0].Seconds {
		t.Errorf("%+v", h[0])
	}
	if w := h[0].Written + h[1].Written; w < 57e6 || w > 61e6 {
		t.Errorf("записано %v, сон не должен считаться", w)
	}
}

func TestHoursSurvivePowerLoss(t *testing.T) {
	dir := t.TempDir()
	s, _ := Open(dir)
	x := hw.EmptySample(time.Date(2026, 5, 1, 10, 0, 0, 0, time.UTC))
	for range 40 * 6 { // 40 минут по 10 секунд
		x.Time = x.Time.Add(10 * time.Second)
		x.CPULoad = 20
		if err := s.Observe(x); err != nil {
			t.Fatal(err)
		}
	}
	whole := s.Hours()
	if len(whole) != 1 || whole[0].Seconds != 2390 {
		t.Fatalf("в памяти: %+v", whole)
	}
	// Flush не вызван: компьютер выключился внезапно.
	s, _ = Open(dir)
	if h := s.Hours(); len(h) != 1 || h[0].Seconds < 1700 || h[0].Load.Avg != 20 {
		t.Fatalf("после обрыва: %+v", h)
	}
	before, _ := os.ReadFile(filepath.Join(dir, "hours.jsonl"))
	if err := s.Compact(x.Time); err != nil {
		t.Fatal(err)
	}
	after, _ := os.ReadFile(filepath.Join(dir, "hours.jsonl"))
	if len(after) >= len(before) {
		t.Errorf("файл не ужался: %d → %d", len(before), len(after))
	}
	want, _ := json.Marshal(s.Hours())
	s, _ = Open(dir)
	if got, _ := json.Marshal(s.Hours()); string(got) != string(want) {
		t.Errorf("сжатие исказило данные: %s против %s", got, want)
	}
	if err := s.Compact(x.Time.Add(3 * 366 * 24 * time.Hour)); err != nil || len(s.Hours()) != 0 {
		t.Errorf("старые записи остались: %v", err)
	}
}

func TestSnapshotOncePerDay(t *testing.T) {
	s, _ := Open(t.TempDir())
	smart := hw.NoSmart()
	smart.Written, smart.LifeLeft = 1e12, 90
	inv := hw.Inventory{Disks: []hw.Disk{{ID: "d", Smart: smart}}, Batteries: []hw.Battery{{ID: "b", FullWh: 44, Cycles: 158}}}
	now := time.Date(2026, 5, 1, 10, 0, 0, 0, time.UTC)
	for _, h := range []int{0, 1, 5, 24, 25, 48} {
		if err := s.Snapshot(inv, now.Add(time.Duration(h)*time.Hour)); err != nil {
			t.Fatal(err)
		}
	}
	if n := len(s.WearOf("d")); n != 3 {
		t.Errorf("снимков %d, ожидалось 3", n)
	}
	if n := len(s.WearOf("b")); n != 3 {
		t.Errorf("снимков батареи %d, ожидалось 3", n)
	}
}

func TestSummarize(t *testing.T) {
	loc := time.FixedZone("x", 3*3600)
	at := func(d, h int) time.Time { return time.Date(2026, 5, d, h, 0, 0, 0, loc) }
	now := at(10, 12)
	u := Summarize([]hw.Session{
		{Start: at(7, 20), End: at(8, 2)},              // через полночь
		{Start: at(9, 10), End: at(9, 14), Wake: true}, // после сна
		{Start: at(10, 9), End: at(10, 12), Crash: false},
	}, nil, now, 7)
	if u.Sessions != 3 || u.Boots != 2 || u.Hours != 13 || u.Longest != 6 || u.Current != 3 {
		t.Errorf("%+v", u)
	}
	got := map[string]float64{}
	for _, d := range u.Days {
		got[d.Date] = d.Hours
	}
	if len(u.Days) != 7 || got["2026-05-07"] != 4 || got["2026-05-08"] != 2 || got["2026-05-10"] != 3 || got["2026-05-06"] != 0 {
		t.Errorf("по дням: %v", got)
	}
	// 7 мая 2026 — четверг, 20:00 занят целиком в один четверг из одного.
	if u.Clock[3][20] != 1 || u.Clock[3][12] != 0 {
		t.Errorf("по часам: %v", u.Clock[3])
	}
	if e := Summarize(nil, nil, now, 7); e.PerDay.Known() || len(e.Days) != 7 {
		t.Errorf("без истории: %+v", e)
	}
}

func TestDiskForecast(t *testing.T) {
	s := hw.NoSmart()
	s.LifeLeft, s.Written, s.Hours = 90, 34.6e12, 10522
	f := DiskForecast(s, nil, 8)
	// 34,6 ТБ за 10 %; в день 26,3 ГБ → 311 ТБ хватит примерно на 32 года.
	if f.YearsLeft.Or(0) < 31 || f.YearsLeft > 34 {
		t.Errorf("%+v", f)
	}
	h := []Wear{{Time: time.Unix(0, 0), Written: 34e12}, {Time: time.Unix(10*86400, 0), Written: 34.6e12}}
	if f = DiskForecast(s, h, 8); f.PerDay != 60e9 {
		t.Errorf("по наблюдениям: %+v", f)
	}
	s.LifeLeft = 100
	if f = DiskForecast(s, h, 8); f.YearsLeft.Known() {
		t.Error("пока износ не заметен, срок предсказать нельзя")
	}
}

func TestSamplingLock(t *testing.T) {
	s, _ := Open(t.TempDir())
	free, ok := s.Lock("collect")
	if !ok {
		t.Fatal("первый не смог")
	}
	if _, ok := s.Lock("collect"); ok {
		t.Error("статистику собирают двое")
	}
	free()
	if free, ok = s.Lock("collect"); !ok {
		t.Error("после освобождения не получилось")
	}
	free()
}
