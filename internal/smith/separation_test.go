package smith

import (
	"encoding/json"
	"go/parser"
	"go/token"
	"math/rand/v2"
	"os"
	"strings"
	"testing"
	"time"

	"kuznya/internal/hw"
	"kuznya/internal/journal"
	"kuznya/internal/market"
	"kuznya/internal/trial"
)

// Главное требование к программе: класс и редкость зависят только от уровня
// производительности на рынке, состояние — только от отличия экземпляра от
// заводского эталона. Эти тесты держат его.

// Пакеты оценок не знают друг о друге.
func TestPackagesAreSeparated(t *testing.T) {
	for dir, banned := range map[string][]string{
		"../rating":    {"condition", "hw", "trial", "journal", "smith"},
		"../condition": {"rating", "market", "trial", "journal", "smith"},
	} {
		es, err := os.ReadDir(dir)
		if err != nil {
			t.Fatal(err)
		}
		for _, e := range es {
			if !strings.HasSuffix(e.Name(), ".go") {
				continue
			}
			f, err := parser.ParseFile(token.NewFileSet(), dir+"/"+e.Name(), nil, parser.ImportsOnly)
			if err != nil {
				t.Fatal(err)
			}
			for _, i := range f.Imports {
				for _, b := range banned {
					if strings.Trim(i.Path.Value, `"`) == "kuznya/internal/"+b {
						t.Errorf("%s импортирует %s", e.Name(), b)
					}
				}
			}
		}
	}
	// Внутри smith расчёты тоже разнесены по файлам.
	src := func(f string) string {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	if s := src("rarity.go"); strings.Contains(s, "condition.") || strings.Contains(s, "Smart") || strings.Contains(s, "FullWh") {
		t.Error("расчёт редкости пользуется показателями износа")
	}
	if s := src("wear.go"); strings.Contains(s, "rating.") || strings.Contains(s, ".Rate(") || strings.Contains(s, ".Market(") {
		t.Error("расчёт состояния пользуется рынком")
	}
}

func pick[T any](r *rand.Rand, v ...T) T { return v[r.IntN(len(v))] }

// computer собирает случайный исправный компьютер из известных моделей.
func computer(r *rand.Rand) hw.Inventory {
	smart := hw.NoSmart()
	smart.Available, smart.LifeLeft, smart.Spare, smart.SpareThreshold, smart.MediaErrors, smart.Written, smart.Hours = true, 100, 100, 10, 0, 1e12, 100
	drive := pick(r, hw.Disk{Model: "Samsung SSD 980 PRO 1TB", Kind: hw.NVMe, Size: 1000204886016}, hw.Disk{Model: "WDC WD40EFPX-68C6CN0", Kind: hw.HDD, Size: 4000787030016}, hw.Disk{Model: "KINGSTON SA400S37480G", Kind: hw.SATASSD, Size: 480103981056, Bus: "SATA"})
	drive.ID, drive.Smart = "d", smart
	if drive.Kind == hw.NVMe {
		drive.Link = hw.Link{Gen: 4, Width: 4, MaxGen: 4, MaxWidth: 4}
	}
	return hw.Inventory{
		Machine: hw.Machine{Vendor: "ACME", Model: "One", Form: pick(r, hw.Laptop, hw.Desktop)},
		CPU: hw.CPU{Name: pick(r, "12th Gen Intel(R) Core(TM) i7-12700H", "AMD Ryzen 9 7950X 16-Core Processor", "AMD Ryzen 5 3600 6-Core Processor"), Sockets: 1, Cores: 8, Threads: 16,
			BaseMHz: 3000, BoostMHz: 4700, TjMax: 95, ThrottleCount: hw.None, ThrottleSec: hw.None},
		GPUs:      []hw.GPU{{ID: "g", Name: pick(r, "NVIDIA GeForce RTX 4070", "NVIDIA GeForce GTX 1060 6GB", "AMD Radeon RX 6800 XT"), MaxMHz: 2475, MHz: hw.None, LimitC: 90}},
		RAM:       hw.RAM{Total: 32 << 30, Type: "DDR5", RatedMTs: 5600, ActualMTs: 5600, BusBits: 128, BusSure: true, ECCErrors: hw.None, ECCUncorr: hw.None},
		Disks:     []hw.Disk{drive},
		Batteries: []hw.Battery{{ID: "b", Name: "BAT", DesignWh: 60, FullWh: 60, Cycles: 3, RatedCyc: hw.None, Percent: 80, PowerW: hw.None, LimitPct: hw.None, VoltageV: 11.4}},
	}
}

func trials(peak, sustained hw.Num, cpuErr int, ramErr int64, ramRead, seqR, seqW hw.Num, gpuMHz hw.Num, artifacts int) []trial.Result {
	base := func(k trial.Kind) trial.Result {
		return trial.Result{ID: string(k), Kind: k, Time: time.Now(), Status: trial.Done, Noise: 1, MaxCPUTempC: hw.None, MaxGPUTempC: hw.None, MaxDiskTempC: hw.None, MaxFanRPM: hw.None, Throttles: hw.None}
	}
	c, m, d, g := base(trial.CPU), base(trial.RAM), base(trial.Disk), base(trial.GPU)
	c.CPU = &trial.CPUResult{PeakMHz: peak, SustainedMHz: sustained, BaseMHz: 3000, Render: 10, Score: 120, Errors: cpuErr}
	m.RAM = &trial.RAMResult{ReadGBs: ramRead, WriteGBs: hw.None, LatencyNs: hw.None, Passes: 1, Errors: ramErr}
	d.Disk, d.Target = &trial.DiskResult{SeqRead: seqR, SeqWrite: seqW, Rand4K: hw.None, LatencyUs: hw.None, Direct: true}, "d"
	g.GPU = &trial.GPUResult{Renderer: "", PeakMHz: gpuMHz, SustainedMHz: gpuMHz, Artifacts: artifacts, Score: 500}
	return []trial.Result{c, m, d, g}
}

// verdict оставляет от предмета только класс, редкость и место на рынке.
func verdict(it Item) string {
	if it.Rating == nil {
		return "нет"
	}
	b, _ := json.Marshal(it.Rating.Rating)
	return string(b)
}

func all(f Forge) []Item { return append([]Item{f.System}, f.Items...) }

// Износ не меняет ни класс, ни редкость — ни у деталей, ни у компьютера.
func TestWearNeverChangesRarity(t *testing.T) {
	cat := market.Default()
	r := rand.New(rand.NewPCG(5, 6))
	for i := range 300 {
		inv := computer(r)
		fresh := Build(Input{Inventory: inv, Catalog: cat, Trials: trials(4700, 3000, 0, 0, 70, 5000, 3500, 2475, 0)})
		worn := inv
		worn.Disks = append([]hw.Disk{}, inv.Disks...)
		worn.Batteries = append([]hw.Battery{}, inv.Batteries...)
		s := &worn.Disks[0].Smart
		s.LifeLeft, s.Spare, s.MediaErrors, s.Failing = hw.Num(r.Float64()*100), hw.Num(r.Float64()*100), hw.Num(r.IntN(50)), r.IntN(4) == 0
		s.Written, s.Hours, s.Reallocated, s.Pending = hw.Num(r.Float64()*1e15), hw.Num(r.Float64()*9e4), hw.Num(r.IntN(300)), hw.Num(r.IntN(9))
		worn.Batteries[0].FullWh, worn.Batteries[0].Cycles = hw.Num(r.Float64()*60), hw.Num(r.IntN(2000))
		worn.CPU.ThrottleCount, worn.CPU.ThrottleSec, worn.CPU.TempC = hw.Num(r.IntN(1e6)), hw.Num(r.IntN(9e4)), hw.Num(40+r.IntN(60))
		worn.RAM.ECCErrors, worn.RAM.ECCUncorr = hw.Num(r.IntN(100)), hw.Num(r.IntN(3))
		old := Build(Input{Inventory: worn, Catalog: cat, Usage: journal.Usage{Hours: r.Float64() * 1e5, PerDay: 9},
			Trials: trials(hw.Num(1000+r.Float64()*3000), hw.Num(500+r.Float64()*2000), r.IntN(3), int64(r.IntN(3)), hw.Num(5+r.Float64()*60), hw.Num(50+r.Float64()*4000), hw.Num(20+r.Float64()*3000), hw.Num(300+r.Float64()*2000), r.IntN(3))})
		a, b := all(fresh), all(old)
		for j := range a {
			if a[j].Rating == nil {
				t.Fatalf("%s не оценён: %s", a[j].Name, a[j].RatingGap)
			}
			if verdict(a[j]) != verdict(b[j]) {
				t.Fatalf("проход %d, %s: износ изменил оценку\n%s\n%s", i, a[j].Name, verdict(a[j]), verdict(b[j]))
			}
		}
	}
}

// Место на рынке не меняет состояние: те же отклонения от эталона дают тот же
// процент, каким бы ни был рынок и какой бы слабой или сильной ни была модель.
func TestMarketNeverChangesCondition(t *testing.T) {
	real := market.Default()
	r := rand.New(rand.NewPCG(7, 8))
	for range 100 {
		inv := computer(r)
		inv.Batteries[0].FullWh = hw.Num(r.Float64() * 60)
		inv.Disks[0].Smart.LifeLeft = hw.Num(r.Float64() * 100)
		ts := trials(hw.Num(3000+r.Float64()*1700), hw.Num(1500+r.Float64()*2000), 0, 0, hw.Num(20+r.Float64()*60), hw.Num(500+r.Float64()*6000), hw.Num(500+r.Float64()*4000), hw.Num(1000+r.Float64()*1400), 0)
		file := real.File
		// Тот же каталог, но рынок вырос или упал в случайное число раз.
		k := func() float64 { return 0.05 + r.Float64()*30 }
		scale := func(ms []market.Model) []market.Model {
			out := append([]market.Model{}, ms...)
			for i := range out {
				out[i].Score *= k()
			}
			return out
		}
		bs := func(in []market.Bucket) []market.Bucket {
			out := append([]market.Bucket{}, in...)
			for i := range out {
				out[i].Value *= k()
			}
			return out
		}
		file.CPU, file.GPU, file.RAM, file.Storage, file.Battery = scale(file.CPU), scale(file.GPU), bs(file.RAM), bs(file.Storage), bs(file.Battery)
		a, b := all(Build(Input{Inventory: inv, Catalog: real, Trials: ts})), all(Build(Input{Inventory: inv, Catalog: market.New(file), Trials: ts}))
		moved := false
		for j := range a {
			x, _ := json.Marshal(a[j].Condition)
			y, _ := json.Marshal(b[j].Condition)
			if string(x) != string(y) {
				t.Fatalf("%s: рынок изменил состояние\n%s\n%s", a[j].Name, x, y)
			}
			if !a[j].Condition.Known {
				t.Fatalf("%s: состояние неизвестно: %s", a[j].Name, a[j].ConditionGap)
			}
			moved = moved || verdict(a[j]) != verdict(b[j])
		}
		if !moved {
			t.Fatal("рынок изменился, а оценки нет: проверка ничего не проверяет")
		}
	}
}

// Два экземпляра одной модели всегда одного класса и редкости, даже если один
// из них намного медленнее на замере.
func TestSameModelSameRarity(t *testing.T) {
	r := rand.New(rand.NewPCG(9, 9))
	inv := computer(r)
	fast := trials(4700, 3000, 0, 0, 70, 5000, 3500, 2475, 0)
	slow := trials(2000, 1000, 0, 0, 20, 500, 350, 600, 0)
	slow[0].CPU.Score, slow[3].GPU.Score = 10, 10
	slow[0].CPU.HoldTempC, slow[3].GPU.TempC, slow[3].GPU.CPUTempC = 99, 95, 99 // тормозит от перегрева
	a, b := all(Build(Input{Inventory: inv, Catalog: market.Default(), Trials: fast})), all(Build(Input{Inventory: inv, Catalog: market.Default(), Trials: slow}))
	for i := range a {
		if verdict(a[i]) != verdict(b[i]) {
			t.Errorf("%s: %s против %s", a[i].Name, verdict(a[i]), verdict(b[i]))
		}
	}
	if a[1].Condition.Percent <= b[1].Condition.Percent {
		t.Errorf("медленный экземпляр не хуже по состоянию: %v и %v", a[1].Condition.Percent, b[1].Condition.Percent)
	}
}

// Окно перебирает списки без проверок, поэтому null вместо списка сломал бы
// карточку.
func TestListsAreNeverNull(t *testing.T) {
	r := rand.New(rand.NewPCG(4, 4))
	for range 20 {
		inv := computer(r)
		for _, ts := range [][]trial.Result{nil, trials(4700, 3000, 0, 0, 70, 5000, 3500, 2475, 0)} {
			b, err := json.Marshal(Build(Input{Inventory: inv, Catalog: market.Default(), Trials: ts}))
			if err != nil {
				t.Fatal(err)
			}
			for _, k := range []string{"stats", "usage", "advice", "readings", "below", "above", "lines", "density", "items"} {
				if strings.Contains(string(b), `"`+k+`":null`) {
					t.Fatalf("%s: null вместо списка", k)
				}
			}
		}
	}
}
