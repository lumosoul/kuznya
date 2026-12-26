package smith

import (
	"math/rand/v2"
	"strings"
	"testing"
	"time"

	"kuznya/internal/condition"
	"kuznya/internal/hw"
	"kuznya/internal/market"
	"kuznya/internal/trial"
)

func cpuTrial(change func(*trial.Result)) *trial.Result {
	t := trials(4700, 3000, 0, 0, 70, 5000, 3500, 2475, 0)[0]
	t.Noise, t.StartTemp, t.CPU.HoldTempC, t.CPU.Share = 1, 50, 95, 1
	change(&t)
	return &t
}

// Датчик на плате: горячий доказывает перегрев, а холодный не доказывает
// обратного, если почти не прогрелся.
func TestBoardSensor(t *testing.T) {
	c := hw.CPU{Name: "X", Cores: 14, Threads: 20, TjMax: hw.None, ZoneTemp: true}
	f := factoryCPU{boost: 4700, base: 3000, source: "паспорт"}
	for name, x := range map[string]struct {
		start, hot hw.Num
		want       float64
		gap        string
	}{
		"раскалён":              {50, 96, 50, ""},
		"прогрелся вместе":      {45, 75, 100, "сдержало питание"},
		"почти не прогрелся":    {40, 46, 100, "не сообщает температуру ядер"},
		"начало неизвестно":     {hw.None, 60, 100, "не сообщает температуру ядер"},
		"датчика на плате нет":  {hw.None, hw.None, 100, "не сообщает температуру ядер"},
		"горячий с самого утра": {88, 93, 50, ""},
	} {
		own := cpuTrial(func(r *trial.Result) { r.StartTemp, r.CPU.SustainedMHz, r.CPU.HoldTempC = x.start, 1425, x.hot })
		r, gap := wearCPU(c, f, own, faults{})
		if r.Percent < x.want-0.5 || r.Percent > x.want+0.5 || (x.gap == "") != (gap == "") || !strings.Contains(gap, x.gap) {
			t.Errorf("%s: %.1f %%, %q; ожидалось %.0f %%, %q", name, r.Percent, gap, x.want, x.gap)
		}
	}
	// Встроенное видеоядро греется на том же кристалле.
	g := trials(1, 1, 0, 0, 1, 1, 1, 1390, 0)[3]
	g.StartTemp, g.GPU.SustainedMHz, g.GPU.CPUTempC = 40, 455, 46
	if r, gap := wearGPU(hw.GPU{Name: "Встроенное", MaxMHz: 1400, Integrated: true, LimitC: hw.None}, c, true, &g, faults{}); r.Percent != 100 || !strings.Contains(gap, "не сообщает температуру") {
		t.Errorf("видеоядро: %.1f %%, %q", r.Percent, gap)
	}
}

// Состояние процессора: в износ идёт только то, в чём виновато железо.
func TestWearCPU(t *testing.T) {
	c := hw.CPU{Name: "X", Cores: 14, Threads: 20, TjMax: 100}
	f := factoryCPU{boost: 4700, base: 3000, source: "паспорт"}
	for name, x := range map[string]struct {
		change func(*trial.Result)
		known  bool
		want   float64 // процент
		gap    string  // часть объяснения
	}{
		"как с завода":               {func(*trial.Result) {}, true, 100, ""},
		"ошибка":                     {func(r *trial.Result) { r.CPU.Errors = 1 }, true, 0, ""},
		"не добирает верх":           {func(r *trial.Result) { r.CPU.PeakMHz = 4103 }, true, 90, ""},
		"перегрев под нагрузкой":     {func(r *trial.Result) { r.CPU.SustainedMHz = 1425 }, true, 50, ""},
		"урезано питание":            {func(r *trial.Result) { r.CPU.SustainedMHz, r.CPU.HoldTempC = 1425, 84 }, true, 100, "сдержало питание"},
		"температура неизвестна":     {func(r *trial.Result) { r.CPU.SustainedMHz, r.CPU.HoldTempC = 1425, hw.None }, true, 100, "не сообщает температуру"},
		"чужая нагрузка":             {func(r *trial.Result) { r.CPU.PeakMHz, r.Noise = 4103, 10 }, true, 100, "2 потока занимали другие программы"},
		"чужая нагрузка не помешала": {func(r *trial.Result) { r.Noise = 50 }, true, 100, ""},
		"не остыл":                   {func(r *trial.Result) { r.CPU.PeakMHz, r.StartTemp = 4103, 90 }, true, 100, "не успел остыть"},
		"не хватало питания":         {func(r *trial.Result) { r.CPU.PeakMHz, r.CPU.HoldTempC = 4103, 60 }, true, 100, "не хватало питания"},
		"от батареи":                 {func(r *trial.Result) { r.OnBattery = true }, false, 0, "от батареи"},
		"настройка":                  {func(r *trial.Result) { r.Limit = "тихий режим" }, false, 0, "тихий режим"},
		"прервано":                   {func(r *trial.Result) { r.Status = trial.Stopped }, false, 0, "остановлено"},
		"прервано ошибкой":           {func(r *trial.Result) { r.Status, r.CPU.Errors = trial.Stopped, 3 }, true, 0, "остановлено"},
		"перегрелся сам":             {func(r *trial.Result) { r.Status, r.Hot, r.CPU.SustainedMHz = trial.Overheat, trial.CPU, hw.None }, true, 25, ""},
		"перегрелся накопитель":      {func(r *trial.Result) { r.Status, r.Hot, r.CPU.SustainedMHz = trial.Overheat, trial.Disk, hw.None }, true, 100, ""},
	} {
		own := cpuTrial(x.change)
		r, gap := wearCPU(c, f, own, faults{now: int64(own.CPU.Errors), hot: own.Hot == trial.CPU})
		if r.Known != x.known || r.Percent < x.want-0.5 || r.Percent > x.want+0.5 {
			t.Errorf("%s: известно %v, %.1f %%, ожидалось %v, %.1f %%", name, r.Known, r.Percent, x.known, x.want)
		}
		if (x.gap == "") != (gap == "") || !strings.Contains(strings.ReplaceAll(gap, "\u00a0", " "), x.gap) {
			t.Errorf("%s: объяснение %q, ожидалось %q", name, gap, x.gap)
		}
	}
	if r, gap := wearCPU(c, f, nil, faults{}); r.Known || gap == "" {
		t.Error("без испытания состояние известно")
	}
}

func TestWearDisk(t *testing.T) {
	good := func() hw.Smart {
		s := hw.NoSmart()
		s.Available, s.LifeLeft, s.Spare, s.SpareThreshold, s.MediaErrors = true, 100, 100, 10, 0
		return s
	}
	spec := market.DriveSpec{Read: 7000, Write: 5000, Loads: 300000}
	run := func(read, write float64) *trial.Result {
		x := trials(1, 1, 0, 0, 1, hw.Num(read), hw.Num(write), 1, 0)[2]
		return &x
	}
	for name, x := range map[string]struct {
		disk  func(*hw.Disk)
		t     *trial.Result
		known bool
		want  float64
		weak  string
	}{
		"новый":                     {func(*hw.Disk) {}, nil, true, 100, ""},
		"израсходован на 10 %":      {func(d *hw.Disk) { d.Smart.LifeLeft = 90 }, nil, true, 90, "life"},
		"кончаются запасные":        {func(d *hw.Disk) { d.Smart.Spare = 28 }, nil, true, 28, "spare"},
		"новый Apple, запас 85 %":   {func(d *hw.Disk) { d.Model, d.Smart.Spare, d.Smart.SpareThreshold = "APPLE SSD AP0128J", 85, 2 }, nil, true, 100, ""},
		"Apple с порогом 99 %":      {func(d *hw.Disk) { d.Model, d.Smart.Spare, d.Smart.SpareThreshold = "APPLE SSD AP0128N", 99, 99 }, nil, true, 100, ""},
		"одна ошибка носителя":      {func(d *hw.Disk) { d.Smart.MediaErrors = 1 }, nil, true, 55, "media"},
		"предупреждает об отказе":   {func(d *hw.Disk) { d.Smart.Failing = true }, nil, true, 5, "verdict"},
		"быстрый":                   {func(*hw.Disk) {}, run(6500, 4500), true, 100, ""},
		"вдвое медленнее паспорта":  {func(*hw.Disk) {}, run(2800, 4500), true, 50, "read"},
		"старый разъём не износ":    {func(d *hw.Disk) { d.Link = hw.Link{Gen: 3, Width: 4, MaxGen: 4, MaxWidth: 4} }, run(3400, 3100), true, 100, ""},
		"исказил данные":            {func(*hw.Disk) {}, func() *trial.Result { x := run(6500, 4500); x.Disk.Mismatches = 2; return x }(), true, 0, "mismatch"},
		"замер через кэш":           {func(*hw.Disk) {}, func() *trial.Result { x := run(100, 100); x.Disk.Direct = false; return x }(), true, 100, ""},
		"диск: нестабильный сектор": {func(d *hw.Disk) { d.Kind, d.Smart.Pending = hw.HDD, 1 }, nil, true, 45, "pending"},
		"диск: 5 переназначенных":   {func(d *hw.Disk) { d.Kind, d.Smart.Reallocated = hw.HDD, 5 }, nil, true, 75, "reallocated"},
		"диск: треть парковок":      {func(d *hw.Disk) { d.Kind, d.Smart.LoadCycles = hw.HDD, 100000 }, nil, true, 66.7, "loads"},
		"диск: парковок больше":     {func(d *hw.Disk) { d.Kind, d.Smart.LoadCycles = hw.HDD, 900000 }, nil, true, 0, "loads"},
		"SSD парковок не знает":     {func(d *hw.Disk) { d.Smart.LoadCycles = 900000 }, nil, true, 100, ""},
		"нет самодиагностики":       {func(d *hw.Disk) { d.Smart = hw.NoSmart() }, nil, false, 0, ""},
	} {
		d := hw.Disk{ID: "d", Kind: hw.NVMe, Smart: good(), Link: hw.Link{Gen: 4, Width: 4, MaxGen: 4, MaxWidth: 4}}
		x.disk(&d)
		var bad faults
		if x.t != nil {
			bad.now = int64(x.t.Disk.Mismatches)
		}
		r, _ := wearDisk(d, spec, true, x.t, bad)
		if r.Known != x.known || r.Percent < x.want-0.5 || r.Percent > x.want+0.5 || (x.weak != "" && r.Weakest != x.weak) {
			t.Errorf("%s: %v %.1f %% (%s), ожидалось %v %.1f %% (%s)", name, r.Known, r.Percent, r.Weakest, x.known, x.want, x.weak)
		}
	}
	// Выработанный ресурс — «ветхое», а не «сломанное»: накопитель ещё работает.
	for _, d := range []hw.Disk{{Kind: hw.NVMe, Smart: good()}, {Kind: hw.HDD, Smart: good()}} {
		if d.Kind == hw.HDD {
			d.Smart.LoadCycles = 900000
		} else {
			d.Smart.LifeLeft = 3
		}
		if r, _ := wearDisk(d, spec, true, nil, faults{}); r.Percent > 5 || r.Grade != condition.Failing {
			t.Errorf("ресурс кончился: %.1f %s", r.Percent, r.Grade)
		}
	}
	// Паспорта нет — скорость с эталоном не сравнивается.
	if r, _ := wearDisk(hw.Disk{Kind: hw.NVMe, Smart: good()}, market.DriveSpec{}, false, run(100, 100), faults{}); r.Percent != 100 {
		t.Errorf("скорость без эталона засчитана в износ: %.1f", r.Percent)
	}
}

// Слово «исправен» от самого накопителя не означает, что он как новый.
func TestUnknownLife(t *testing.T) {
	mute := hw.NoSmart()
	mute.Available = true
	spec := market.DriveSpec{Read: 560, Write: 530}
	run := func(read, write float64) *trial.Result {
		x := trials(1, 1, 0, 0, 1, hw.Num(read), hw.Num(write), 1, 0)[2]
		return &x
	}
	for name, x := range map[string]struct {
		d     hw.Disk
		spec  bool
		t     *trial.Result
		known bool
		want  float64
		gap   string
	}{
		"SSD: только «исправен»":          {hw.Disk{Kind: hw.SATASSD, Bus: "SATA", Smart: mute}, true, nil, false, 0, "Проведите испытание"},
		"SSD: паспорта нет":               {hw.Disk{Kind: hw.SATASSD, Bus: "SATA", Smart: mute}, false, run(540, 500), false, 0, "остаток ресурса узнать не удалось"},
		"SSD: скорость как в паспорте":    {hw.Disk{Kind: hw.SATASSD, Bus: "SATA", Smart: mute}, true, run(540, 500), true, 100, "износ от записи в оценку не вошёл"},
		"SSD: скорость просела":           {hw.Disk{Kind: hw.SATASSD, Bus: "SATA", Smart: mute}, true, run(180, 500), true, 40, "износ от записи"},
		"SSD: порт SATA 3 Гбит/с":         {hw.Disk{Kind: hw.SATASSD, Bus: "SATA", Smart: mute}, true, run(275, 255), false, 0, "порту SATA 3"},
		"SSD: порт известен":              {hw.Disk{Kind: hw.SATASSD, Bus: "SATA", Smart: mute, Link: hw.Link{SATA: 3}}, true, run(275, 255), true, 100, "износ от записи"},
		"SSD: предупреждает об отказе":    {hw.Disk{Kind: hw.SATASSD, Bus: "SATA", Smart: func() hw.Smart { s := mute; s.Failing = true; return s }()}, true, nil, true, 5, "износ от записи"},
		"диск: только «исправен»":         {hw.Disk{Kind: hw.HDD, Bus: "SATA", Smart: mute}, true, nil, false, 0, "Проведите испытание"},
		"диск: испорченных мест нет":      {hw.Disk{Kind: hw.HDD, Bus: "SATA", Smart: func() hw.Smart { s := mute; s.Reallocated = 0; return s }()}, true, nil, true, 100, ""},
		"SSD в корпусе USB 2.0":           {hw.Disk{Kind: hw.SATASSD, Bus: "USB", Smart: hw.NoSmart()}, true, run(38, 30), false, 0, "Скорость чтения и записи не засчитана: накопитель подключён по USB"},
		"SSD в быстром корпусе USB":       {hw.Disk{Kind: hw.SATASSD, Bus: "USB", Smart: hw.NoSmart()}, true, run(530, 500), true, 100, "Самодиагностика недоступна"},
		"в корпусе USB, без самодиагноза": {hw.Disk{Kind: hw.Drive, Bus: "USB", Smart: hw.NoSmart()}, false, run(120, 110), false, 0, "не отвечает"},
	} {
		r, gap := wearDisk(x.d, spec, x.spec, x.t, faults{})
		plain := strings.ReplaceAll(gap, "\u00a0", " ")
		if r.Known != x.known || r.Percent < x.want-0.5 || r.Percent > x.want+0.5 || (x.gap == "") != (gap == "") || !strings.Contains(plain, x.gap) {
			t.Errorf("%s: %v %.1f %%, %q; ожидалось %v %.0f %%, %q", name, r.Known, r.Percent, gap, x.known, x.want, x.gap)
		}
	}
}

// Аккумулятор, который сообщает ёмкость только в процентах.
func TestRelativeBattery(t *testing.T) {
	b := hw.Battery{DesignWh: hw.None, FullWh: hw.None, Health: 78}
	if r, gap := wearBattery(b); r.Percent != 78 || gap != "" || r.Readings[0].Unit != "%" {
		t.Errorf("%+v, %q", r, gap)
	}
	b.Health = 0
	if r, gap := wearBattery(b); r.Known || gap == "" {
		t.Errorf("%+v", r)
	}
}

// GeForce держится вплотную к своему порогу, и это не повод чистить кулеры.
func TestGPUHeatAdvice(t *testing.T) {
	inv := computer(rand.New(rand.NewPCG(3, 3)))
	inv.Machine.Form = hw.Desktop
	for _, x := range []struct {
		limit, temp hw.Num
		want        bool
	}{{83, 79, false}, {83, 83, false}, {83, 88, true}, {87, 87, false}, {87, 89, true}, {hw.None, 84, false}, {hw.None, 86, true}, {100, 94, false}, {100, 96, true}} {
		inv.GPUs[0].LimitC, inv.GPUs[0].Integrated = x.limit, false
		inv.GPUs[0].Link = hw.Link{Gen: 4, Width: 8, MaxGen: 4, MaxWidth: 16}
		r := trials(1, 1, 0, 0, 1, 1, 1, 2400, 0)[3]
		r.MaxGPUTempC = x.temp
		heat, link := false, false
		for _, i := range Build(Input{Inventory: inv, Catalog: market.Default(), Trials: []trial.Result{r}}).Items {
			for _, a := range i.Advice {
				heat = heat || strings.Contains(a.Text, "Прочистите вентиляторы")
				link = link || strings.Contains(a.Text, "вставлена ли она до щелчка")
			}
		}
		if heat != x.want || !link {
			t.Errorf("порог %v, температура %v: совет о чистке %v, о разъёме %v", x.limit, x.temp, heat, link)
		}
	}
	inv.Machine.Form = hw.Laptop // у ноутбука карта распаяна
	for _, i := range Build(Input{Inventory: inv, Catalog: market.Default()}).Items {
		for _, a := range i.Advice {
			if strings.Contains(a.Text, "до щелчка") {
				t.Error("владельцу ноутбука советуют переставить распаянную карту")
			}
		}
	}
}

func TestWearRAMAndGPU(t *testing.T) {
	ram := hw.RAM{ActualMTs: 3733, RatedMTs: 4267, ECCErrors: hw.None, ECCUncorr: hw.None}
	run := func(read hw.Num, errs int64) *trial.Result {
		x := trials(1, 1, 0, errs, read, 1, 1, 1, 0)[1]
		return &x
	}
	if r, _ := wearRAM(ram, 128, run(49.6, 0), faults{}); r.Percent != 100 {
		t.Errorf("исправная память: %.1f", r.Percent)
	}
	if r, _ := wearRAM(ram, 128, run(49.6, 1), faults{now: 1}); r.Percent != 0 || r.Weakest != "errors" {
		t.Errorf("память с ошибкой: %.1f", r.Percent)
	}
	if r, _ := wearRAM(ram, 128, run(20, 0), faults{}); r.Percent > 60 || r.Weakest != "bandwidth" {
		t.Errorf("отвалился канал: %.1f (%s)", r.Percent, r.Weakest)
	}
	if r, gap := wearRAM(ram, 128, nil, faults{}); r.Known || gap == "" {
		t.Error("без испытания состояние памяти известно")
	}
}

// Скорость памяти занижают и помехи, поэтому медленный замер не всегда износ.
func TestSlowRAMIsNotAlwaysWorn(t *testing.T) {
	ram := hw.RAM{ActualMTs: 3733, RatedMTs: 4267, ECCErrors: hw.None, ECCUncorr: hw.None}
	for name, x := range map[string]struct {
		change func(*trial.Result)
		gap    string
	}{
		"занят":     {func(r *trial.Result) { r.Noise = 60 }, "занят другими программами"},
		"батарея":   {func(r *trial.Result) { r.OnBattery = true }, "от батареи"},
		"настройка": {func(r *trial.Result) { r.Limit = "тихий режим" }, "тихий режим"},
	} {
		slow, fast := trials(1, 1, 0, 0, 20, 1, 1, 1, 0)[1], trials(1, 1, 0, 0, 49, 1, 1, 1, 0)[1]
		x.change(&slow)
		x.change(&fast)
		if r, gap := wearRAM(ram, 128, &slow, faults{}); r.Percent != 100 || !strings.Contains(gap, x.gap) {
			t.Errorf("%s: %.1f %%, %q", name, r.Percent, gap)
		}
		if r, gap := wearRAM(ram, 128, &fast, faults{}); len(r.Readings) != 2 || gap != "" {
			t.Errorf("%s: быстрый замер не засчитан: %q", name, gap)
		}
	}
}

// Ошибки общего испытания портят состояние той детали, которая ошиблась, пока
// новое испытание не покажет, что всё в порядке.
func TestFaultsOfFullTrial(t *testing.T) {
	inv := computer(rand.New(rand.NewPCG(1, 1)))
	when := time.Now().Add(-time.Hour)
	step := func(r trial.Result) trial.Result { when = when.Add(time.Minute); r.Time = when; return r }
	full := func(cpu int, ram int64, disk, gpu int) trial.Result {
		x := trials(4700, 3000, cpu, ram, 70, 5000, 3500, 2475, gpu)
		r := x[0]
		r.Kind, r.RAM, r.Disk, r.GPU = trial.Full, x[1].RAM, x[2].Disk, x[3].GPU
		r.RAM.Checked, r.GPU.Frames, r.Disk.Written, r.Disk.ID, r.Disk.Mismatches = 1<<30, 100, 1e9, "d", disk
		return step(r)
	}
	own := func(errs int64) trial.Result {
		r := trials(1, 1, 0, errs, 70, 1, 1, 1, 0)[1]
		r.RAM.Checked = 1 << 30
		return step(r)
	}
	state := func(ts ...trial.Result) map[string]float64 {
		out := map[string]float64{}
		for _, i := range Build(Input{Inventory: inv, Catalog: market.Default(), Trials: ts}).Items {
			out[string(i.Kind)] = -1
			if i.Condition.Known {
				out[string(i.Kind)] = i.Condition.Percent
			}
		}
		return out
	}
	if s := state(full(0, 0, 0, 0)); s["cpu"] != -1 || s["ram"] != -1 || s["gpu"] != -1 {
		t.Errorf("чистое общее испытание не заменяет отдельных: %v", s)
	}
	if s := state(full(1, 2, 3, 4)); s["cpu"] != 0 || s["ram"] != 0 || s["gpu"] != 0 || s["storage"] != 0 {
		t.Errorf("ошибки общего испытания потеряны: %v", s)
	}
	if s := state(own(0), full(0, 5, 0, 0)); s["ram"] != 0 || s["storage"] != 100 {
		t.Errorf("ошибка памяти после чистого своего испытания: %v", s)
	}
	if s := state(full(0, 5, 0, 0), own(0)); s["ram"] != 100 {
		t.Errorf("память проверена заново, а состояние прежнее: %v", s)
	}
	if s := state(own(0), full(0, 5, 0, 0), full(0, 0, 0, 0)); s["ram"] != 100 {
		t.Errorf("общее испытание повторено без ошибок, а состояние прежнее: %v", s)
	}
	hot := full(0, 0, 0, 0)
	hot.Status, hot.Hot = trial.Overheat, trial.GPU
	if s := state(hot); s["gpu"] != 25 || s["cpu"] != -1 {
		t.Errorf("перегрев видеокарты в общем испытании: %v", s)
	}
	advice := func(ts ...trial.Result) Advice {
		for _, i := range Build(Input{Inventory: inv, Catalog: market.Default(), Trials: ts}).Items {
			if i.Kind == market.RAM && len(i.Advice) > 0 {
				return i.Advice[0]
			}
		}
		return Advice{}
	}
	if a := advice(own(3)); a.Level != Danger {
		t.Errorf("совет при ошибках: %+v", a)
	}
	if a := advice(own(3), own(0)); a.Level != Warn || !strings.Contains(a.Text, "Раньше") {
		t.Errorf("прошлые ошибки забыты: %+v", a)
	}
}

// Состояние видеоядра: испорченный кадр — неисправность, просевшая частота —
// износ охлаждения, но только если видеоядро и правда было горячим.
func TestWearGPU(t *testing.T) {
	own := hw.GPU{Name: "Встроенное", MaxMHz: 1400, Integrated: true, LimitC: hw.None}
	card := hw.GPU{Name: "Отдельная", MaxMHz: 2500, LimitC: 88}
	for name, x := range map[string]struct {
		gpu    hw.GPU
		change func(*trial.Result)
		only   bool
		want   float64
		gap    string
	}{
		"исправное":                {own, func(*trial.Result) {}, true, 100, ""},
		"испорченный кадр":         {own, func(r *trial.Result) { r.GPU.Artifacts = 1 }, true, 0, ""},
		"перегрев":                 {own, func(r *trial.Result) { r.GPU.SustainedMHz, r.GPU.CPUTempC = 455, 97 }, true, 50, ""},
		"урезано питание":          {own, func(r *trial.Result) { r.GPU.SustainedMHz, r.GPU.CPUTempC = 455, 84 }, true, 100, "сдержало питание"},
		"температура неизвестна":   {own, func(r *trial.Result) { r.GPU.SustainedMHz, r.GPU.CPUTempC = 455, hw.None }, true, 100, "не сообщает температуру"},
		"частота неизвестна":       {own, func(r *trial.Result) { r.GPU.PeakMHz, r.GPU.SustainedMHz = hw.None, hw.None }, true, 100, "не сообщает частоту"},
		"карта в пределе мощности": {card, func(r *trial.Result) { r.GPU.PeakMHz, r.GPU.SustainedMHz, r.GPU.TempC = 1900, 1800, 70 }, true, 100, "не пускает питание"},
		"карта перегрелась":        {card, func(r *trial.Result) { r.GPU.PeakMHz, r.GPU.SustainedMHz, r.GPU.TempC = 2480, 813, 87 }, true, 50, ""},
		"карта тёплая, не горячая": {card, func(r *trial.Result) { r.GPU.PeakMHz, r.GPU.SustainedMHz, r.GPU.TempC = 2480, 813, 80 }, true, 100, "сдержало питание"},
		"датчик у другого ядра":    {card, func(r *trial.Result) { r.GPU.PeakMHz, r.GPU.SustainedMHz, r.GPU.Load = 300, 300, 2 }, false, 100, "за другим видеоядром"},
		"от батареи":               {own, func(r *trial.Result) { r.OnBattery = true }, true, -1, "от батареи"},
		"прервано ошибкой":         {own, func(r *trial.Result) { r.Status, r.GPU.Artifacts = trial.Failed, 2 }, true, 0, "не удалось"},
	} {
		r := trials(1, 1, 0, 0, 1, 1, 1, x.gpu.MaxMHz-10, 0)[3]
		r.GPU.TempC, r.GPU.CPUTempC, r.GPU.Load = 70, 80, 99
		x.change(&r)
		c, gap := wearGPU(x.gpu, hw.CPU{TjMax: 100}, x.only, &r, faults{now: int64(r.GPU.Artifacts)})
		if c.Known != (x.want >= 0) || c.Known && (c.Percent < x.want-0.5 || c.Percent > x.want+0.5) {
			t.Errorf("%s: известно %v, %.1f %%, ожидалось %.0f %%", name, c.Known, c.Percent, x.want)
		}
		if (x.gap == "") != (gap == "") || !strings.Contains(strings.ReplaceAll(gap, "\u00a0", " "), x.gap) {
			t.Errorf("%s: объяснение %q, ожидалось %q", name, gap, x.gap)
		}
	}
	if r, gap := wearGPU(own, hw.CPU{TjMax: 100}, true, nil, faults{}); r.Known || gap == "" {
		t.Error("без испытания состояние видеоядра известно")
	}
}

// Медленная запись не износ, если накопитель забит или перегрет.
func TestSlowDiskIsNotAlwaysWorn(t *testing.T) {
	s := hw.NoSmart()
	s.Available, s.LifeLeft = true, 100
	d := hw.Disk{ID: "d", Kind: hw.NVMe, Smart: s, Link: hw.Link{Gen: 4, Width: 4, MaxGen: 4, MaxWidth: 4}}
	for name, x := range map[string]struct {
		read, write float64
		free, temp  hw.Num
		want        float64
		gap         string
	}{
		"простор и прохлада":  {6900, 1750, 0.6, 50, 50, ""},
		"забит":               {6900, 1750, 0.02, 50, 100, "негде разместиться"},
		"забит, чтение вяло":  {2800, 4900, 0.02, 50, 50, ""},
		"перегрет":            {2800, 1750, 0.6, 80, 100, "притормозил"},
		"место неизвестно":    {6900, 1750, hw.None, hw.None, 50, ""},
		"забит, но не слабее": {6900, 4900, 0.02, 80, 100, ""},
		"занят другими":       {900, 280, 0.6, 50, 100, "другие программы"},
	} {
		r := trials(1, 1, 0, 0, 1, hw.Num(x.read), hw.Num(x.write), 1, 0)[2]
		r.Disk.FreeShare, r.MaxDiskTempC = x.free, x.temp
		if name == "занят другими" {
			r.Disk.Foreign = 600
		}
		c, gap := wearDisk(d, market.DriveSpec{Read: 7000, Write: 5000}, true, &r, faults{})
		if c.Percent < x.want-0.5 || c.Percent > x.want+0.5 || (x.gap == "") != (gap == "") || !strings.Contains(gap, x.gap) {
			t.Errorf("%s: %.1f %%, %q; ожидалось %.0f %%, %q", name, c.Percent, gap, x.want, x.gap)
		}
	}
}

// Модель вне каталога оценивается по лучшему замеру, и помехи её не роняют.
func TestUnknownModelKeepsBestMeasurement(t *testing.T) {
	inv := hw.Inventory{CPU: hw.CPU{Name: "Неведомый Z9", Sockets: 1, Cores: 8, Threads: 8, BaseMHz: 3000, BoostMHz: 4000, TjMax: hw.None, ThrottleSec: hw.None, ThrottleCount: hw.None}}
	good, bad := *cpuTrial(func(*trial.Result) {}), *cpuTrial(func(r *trial.Result) { r.CPU.Score = 30 })
	battery := *cpuTrial(func(r *trial.Result) { r.CPU.Score, r.OnBattery = 900, true })
	a := Build(Input{Inventory: inv, Catalog: market.Default(), Trials: []trial.Result{good}})
	b := Build(Input{Inventory: inv, Catalog: market.Default(), Trials: []trial.Result{good, bad, battery}})
	if a.Items[0].Rating == nil || a.Items[0].Rating.Basis != "measured" || verdict(a.Items[0]) != verdict(b.Items[0]) {
		t.Errorf("%s\n%s", verdict(a.Items[0]), verdict(b.Items[0]))
	}
	if c := Build(Input{Inventory: inv, Catalog: market.Default()}); c.Items[0].Rating != nil || c.Items[0].RatingGap == "" {
		t.Error("неизвестная модель без замера получила оценку")
	}
}

// Замер через кэш системы завышен в разы и места на рынке не определяет, даже
// если он быстрее честного.
func TestCachedDiskIsNotRated(t *testing.T) {
	inv := hw.Inventory{Disks: []hw.Disk{{ID: "d", Model: "NONAME X1", Kind: hw.NVMe, Bus: "NVMe", Size: 512e9, Smart: hw.NoSmart()}}}
	run := func(read, write hw.Num, direct bool) trial.Result {
		r := trials(1, 1, 0, 0, 1, read, write, 1, 0)[2]
		r.Disk.Direct = direct
		return r
	}
	disk := func(ts ...trial.Result) Item {
		for _, it := range Build(Input{Inventory: inv, Catalog: market.Default(), Trials: ts}).Items {
			if it.Kind == "storage" {
				return it
			}
		}
		t.Fatal("нет накопителя")
		return Item{}
	}
	honest, cached := run(2800, 2000, true), run(18000, 3000, false)
	if it := disk(cached); it.Rating != nil || !strings.Contains(it.RatingGap, "через кэш") {
		t.Errorf("%s, %q", verdict(it), it.RatingGap)
	}
	if a, b := disk(honest), disk(honest, cached); a.Rating == nil || verdict(a) != verdict(b) {
		t.Errorf("честный замер %s, вместе с кэшем %s", verdict(a), verdict(b))
	}
}

// Брошенное или нечестное испытание не стирает того, что уже известно.
func TestAbortedTrialKeepsCondition(t *testing.T) {
	inv := computer(rand.New(rand.NewPCG(2, 2)))
	good := trials(4700, 3000, 0, 0, 70, 5000, 3500, 1070, 0)
	good[3].GPU.TempC = 89 // карта перегревается и сбрасывает частоту
	read := func(ts ...trial.Result) map[string]Item {
		out := map[string]Item{}
		for _, i := range Build(Input{Inventory: inv, Catalog: market.Default(), Trials: append(append([]trial.Result{}, good...), ts...)}).Items {
			out[string(i.Kind)] = i
		}
		return out
	}
	want := read()
	for name, change := range map[string]func(*trial.Result){
		"остановлено": func(r *trial.Result) { r.Status = trial.Stopped },
		"не удалось":  func(r *trial.Result) { r.Status = trial.Failed },
		"от батареи":  func(r *trial.Result) { r.OnBattery = true },
	} {
		var bad []trial.Result
		for _, r := range trials(900, 500, 0, 0, 9, 100, 100, 300, 0) {
			change(&r)
			r.ID = "позже-" + r.ID
			bad = append(bad, r)
		}
		got := read(bad...)
		for k, w := range want {
			if g := got[k]; g.Condition.Percent != w.Condition.Percent || g.ConditionGap != w.ConditionGap {
				t.Errorf("%s, %s: было %.0f %%, стало %.0f %% (%s)", name, k, w.Condition.Percent, g.Condition.Percent, g.ConditionGap)
			}
			if g := got[k]; k != "battery" && (g.Last == nil || !strings.HasPrefix(g.Last.ID, "позже-")) {
				t.Errorf("%s, %s: последнее испытание показано старое", name, k)
			}
		}
	}
}
