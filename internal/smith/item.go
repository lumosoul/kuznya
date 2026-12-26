// Package smith собирает предметы: соединяет найденное железо с каталогом
// рынка, заводскими характеристиками и результатами испытаний.
//
// Две оценки предмета считаются порознь и не видят друг друга:
//   - rarity.go определяет класс и редкость. На входе — уровень
//     производительности модели и рынок;
//   - wear.go определяет состояние. На входе — показатели этого экземпляра и
//     его заводской эталон.
package smith

import (
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
	"time"

	"kuznya/internal/condition"
	"kuznya/internal/hw"
	"kuznya/internal/journal"
	"kuznya/internal/market"
	"kuznya/internal/ru"
	"kuznya/internal/trial"
)

// Item — предмет: деталь или компьютер целиком.
type Item struct {
	ID    string      `json:"id"`
	Kind  market.Kind `json:"kind"`
	Slot  string      `json:"slot"`  // «Процессор»
	Name  string      `json:"name"`  // «Intel Core i7-12700H»
	Title string      `json:"title"` // «14 ядер, 20 потоков»
	Look  Look        `json:"look"`

	Rating    *Rating `json:"rating"`    // nil — место на рынке пока неизвестно
	RatingGap string  `json:"ratingGap"` // почему

	Condition    condition.Result `json:"condition"`
	ConditionGap string           `json:"conditionGap"` // чего не хватает для оценки

	Stats  []Stat   `json:"stats"`  // характеристики
	Usage  []Stat   `json:"usage"`  // что накопилось за жизнь
	Advice []Advice `json:"advice"` // что стоит сделать владельцу

	Trial  trial.Kind `json:"trial,omitempty"`  // какое испытание к нему относится
	Target string     `json:"target,omitempty"` // цель испытания
	Last   *Trial     `json:"last,omitempty"`   // последнее испытание
}

// Look — внешний вид предмета для трёхмерной модели.
type Look struct {
	Form  string `json:"form"`  // bga, ihs, card, die, dimm, sodimm, chips, m2, ssd25, hdd, flash, cell, laptop…
	Count int    `json:"count"` // сколько планок, ядер или секций
	Label string `json:"label"` // надпись на детали
	Maker string `json:"maker"`
}

// Stat — характеристика с готовым текстом значения.
type Stat struct {
	Name  string `json:"name"`
	Value string `json:"value"`
	Note  string `json:"note,omitempty"`
}

// Level — важность совета.
type Level string

const (
	Info   Level = "info"
	Warn   Level = "warn"
	Danger Level = "danger"
)

// Advice — совет владельцу. На оценки не влияет.
type Advice struct {
	Level Level  `json:"level"`
	Text  string `json:"text"`
}

// Trial — краткие сведения о последнем испытании предмета.
type Trial struct {
	ID     string       `json:"id"`
	Time   time.Time    `json:"time"`
	Status trial.Status `json:"status"`
	Reason string       `json:"reason,omitempty"`
	Lines  []Stat       `json:"lines"`
}

// Forge — всё снаряжение компьютера.
type Forge struct {
	System Item   `json:"system"`
	Items  []Item `json:"items"`
}

// Input — из чего собираются предметы.
type Input struct {
	Inventory hw.Inventory
	Catalog   *market.Catalog
	Trials    []trial.Result
	Usage     journal.Usage
	Wear      func(device string) []journal.Wear
}

// Build собирает предметы.
func Build(in Input) Forge {
	if in.Wear == nil {
		in.Wear = func(string) []journal.Wear { return nil }
	}
	f := Forge{Items: []Item{}}
	perf := map[market.Kind]float64{}
	add := func(it Item) {
		if it.Rating != nil {
			// В индекс компьютера входят лучшее видеоядро и системный
			// накопитель: они в списке первые.
			if _, ok := perf[it.Kind]; !ok {
				perf[it.Kind] = it.Rating.Perf
			}
		}
		f.Items = append(f.Items, it)
	}
	add(cpuItem(in))
	for _, g := range in.Inventory.GPUs {
		add(gpuItem(in, g))
	}
	add(ramItem(in))
	for _, d := range in.Inventory.Disks {
		add(diskItem(in, d))
	}
	for _, b := range in.Inventory.Batteries {
		add(batteryItem(in, b))
	}
	f.System = systemItem(in, f.Items, perf)
	for i := range f.Items {
		f.Items[i].tidy()
	}
	f.System.tidy()
	return f
}

// tidy ставит срочные советы первыми и заменяет отсутствующие списки пустыми:
// окно ждёт список, а не null.
func (it *Item) tidy() {
	if it.Stats == nil {
		it.Stats = []Stat{}
	}
	if it.Usage == nil {
		it.Usage = []Stat{}
	}
	if it.Advice == nil {
		it.Advice = []Advice{}
	}
	rank := map[Level]int{Danger: 0, Warn: 1, Info: 2}
	sort.SliceStable(it.Advice, func(i, j int) bool { return rank[it.Advice[i].Level] < rank[it.Advice[j].Level] })
	if it.Last != nil && it.Last.Lines == nil {
		it.Last.Lines = []Stat{}
	}
}

// last находит последнее испытание вида kind для цели target.
func last(ts []trial.Result, kind trial.Kind, target string, ok func(trial.Result) bool) *trial.Result {
	for i := len(ts) - 1; i >= 0; i-- {
		t := ts[i]
		if t.Kind == kind && (target == "" || t.Target == target) && ok(t) {
			return &ts[i]
		}
	}
	return nil
}

// fair находит испытание, по которому судят о состоянии: последнее, которое
// дошло до конца в честных условиях. Брошенное на полпути испытание не должно
// стирать то, что уже известно. Если честного нет, возвращается просто
// последнее: по нему видно, что помешало.
func fair(ts []trial.Result, kind trial.Kind, target string, ok func(trial.Result) bool) *trial.Result {
	clean := func(t trial.Result) bool {
		return ok(t) && (t.Status == trial.Done || t.Status == trial.Overheat) && !t.OnBattery && t.Limit == ""
	}
	if t := last(ts, kind, target, clean); t != nil {
		return t
	}
	return last(ts, kind, target, ok)
}

// best находит лучшее испытание. По нему оцениваются модели, которых нет в
// каталоге: помехи и износ скорость только занижают, а уровень модели — это
// то, на что она способна.
func best(ts []trial.Result, score func(trial.Result) hw.Num) *trial.Result {
	var top *trial.Result
	high := hw.None
	for i := range ts {
		if v := score(ts[i]); ts[i].Status == trial.Done && v.Or(0) > 0 && (!high.Known() || v > high) {
			top, high = &ts[i], v
		}
	}
	return top
}

// faults — неисправности детали, которые нашли испытания.
type faults struct {
	now  int64     // ошибки в последнем своём испытании и в последнем общем после него
	hot  bool      // какое-то из них остановила защита: деталь перегрелась
	past time.Time // когда ошибки были в последний раз до этого
}

// faultsOf ищет неисправности детали part. Общее испытание учитывается наравне
// со своим: под полной нагрузкой детали делят питание и греют друг друга, и
// слабое место проявляется именно там. seen возвращает число ошибок и то,
// участвовала ли деталь в испытании.
func faultsOf(ts []trial.Result, part trial.Kind, seen func(trial.Result) (int64, bool)) faults {
	var f faults
	own, full := false, false
	for i := len(ts) - 1; i >= 0; i-- {
		n, ok := seen(ts[i])
		if !ok {
			continue
		}
		fresh := !own
		if ts[i].Kind == trial.Full {
			fresh = fresh && !full
			full = true
		} else {
			own = true
		}
		if fresh {
			f.now += n
			f.hot = f.hot || ts[i].Hot == part
		} else if n > 0 && f.past.IsZero() {
			f.past = ts[i].Time
		}
	}
	return f
}

// advise добавляет совет: что делать с ошибками сейчас или что они уже были.
func (f faults) advise(it *Item, fix string) {
	switch {
	case f.now > 0:
		it.Advice = append(it.Advice, Advice{Danger, fix})
	case !f.past.IsZero():
		it.Advice = append(it.Advice, Advice{Warn, "Раньше испытание находило ошибки, последний раз " + ru.Date(f.past) + ". Такие сбои бывают редкими: запустите испытание на 30 минут."})
	}
}

func cpuScore(t trial.Result) hw.Num {
	if t.Kind != trial.CPU || t.CPU == nil || t.OnBattery {
		return hw.None
	}
	return hw.Num(t.CPU.Score)
}

func diskScore(id string) func(trial.Result) hw.Num {
	return func(t trial.Result) hw.Num {
		if t.Kind != trial.Disk || t.Disk == nil || t.Target != id || !t.Disk.Direct {
			return hw.None // через кэш системы скорость выходит завышенной в разы
		}
		return hw.Num(math.Sqrt(t.Disk.SeqRead.Or(0) * t.Disk.SeqWrite.Or(0)))
	}
}

func every(trial.Result) bool { return true }

func summary(t *trial.Result, lines []Stat) *Trial {
	if t == nil {
		return nil
	}
	if t.MaxCPUTempC.Known() && t.CPU != nil {
		lines = append(lines, Stat{Name: "Нагрев процессора", Value: ru.Unit(float64(t.MaxCPUTempC), 0, "°C")})
	}
	if t.MaxGPUTempC.Known() && t.GPU != nil {
		lines = append(lines, Stat{Name: "Нагрев видеоядра", Value: ru.Unit(float64(t.MaxGPUTempC), 0, "°C")})
	}
	if t.MaxDiskTempC.Known() && t.Disk != nil {
		lines = append(lines, Stat{Name: "Нагрев накопителя", Value: ru.Unit(float64(t.MaxDiskTempC), 0, "°C")})
	}
	if t.Throttles.Or(0) > 0 && (t.CPU != nil || t.GPU != nil) {
		lines = append(lines, Stat{Name: "Сбросов частоты от перегрева", Value: ru.Num(float64(t.Throttles), 0)})
	}
	return &Trial{ID: t.ID, Time: t.Time, Status: t.Status, Reason: t.Reason, Lines: lines}
}

func ghz(mhz hw.Num) string { return ru.Unit(float64(mhz)/1000, 2, "ГГц") }

func join(s ...string) string {
	var out []string
	for _, x := range s {
		if x != "" {
			out = append(out, x)
		}
	}
	return strings.Join(out, ", ")
}

// --- Процессор ---

func cpuItem(in Input) Item {
	c := in.Inventory.CPU
	name := market.CPUName(c.Name)
	it := Item{ID: "cpu", Kind: market.CPU, Slot: "Процессор", Name: name, Trial: trial.CPU,
		Title: join(ru.Count(int64(c.Cores), "ядро", "ядра", "ядер"), ru.Count(int64(c.Threads), "поток", "потока", "потоков")),
		Look:  Look{Form: "ihs", Count: c.Cores, Label: name, Maker: maker(c.Vendor)}}
	if c.Sockets > 1 {
		it.Title = join(ru.Count(int64(c.Sockets), "процессор", "процессора", "процессоров"), it.Title)
	}
	switch in.Inventory.Machine.Form {
	case hw.Laptop, hw.Tablet, hw.AllInOne, hw.Mini:
		it.Look.Form = "bga"
	}
	good := best(in.Trials, cpuScore)
	measured := hw.None
	if good != nil {
		measured = hw.Num(good.CPU.Score)
	}
	it.Rating, it.RatingGap = rateCPU(in.Catalog, c.Name, c.Sockets, measured)
	bad := faultsOf(in.Trials, trial.CPU, func(t trial.Result) (int64, bool) {
		if t.CPU == nil {
			return 0, false
		}
		return int64(t.CPU.Errors), true
	})
	bad.advise(&it, "Процессор ошибается в вычислениях, полагаться на него нельзя. Сбросьте в BIOS разгон и пониженное напряжение, обновите прошивку и повторите испытание. Если ошибки остались, меняйте процессор или плату.")
	it.Condition, it.ConditionGap = wearCPU(c, cpuFactory(in.Catalog, c), fair(in.Trials, trial.CPU, "", every), bad)

	if n := len(c.Kinds); n > 1 {
		var counts, names []string
		for _, k := range c.Kinds {
			counts, names = append(counts, strconv.Itoa(k.Count)), append(names, k.Name)
		}
		it.Stats = append(it.Stats, Stat{Name: "Ядра", Value: strings.Join(counts, " + "), Note: strings.Join(names[:n-1], ", ") + " и " + names[n-1]})
	}
	spec, known := in.Catalog.CPUSpec(c.Name)
	if known && spec.Base > 0 {
		it.Stats = append(it.Stats, Stat{Name: "Базовая частота", Value: ru.Unit(spec.Base, 2, "ГГц")})
	} else if c.BaseMHz.Known() {
		it.Stats = append(it.Stats, Stat{Name: "Базовая частота", Value: ghz(c.BaseMHz)})
	}
	if known && spec.Boost > 0 {
		it.Stats = append(it.Stats, Stat{Name: "Предельная частота", Value: ru.Unit(spec.Boost, 2, "ГГц")})
	} else if c.BoostMHz.Known() {
		it.Stats = append(it.Stats, Stat{Name: "Предельная частота", Value: ghz(c.BoostMHz)})
	}
	if c.CacheL3 > 0 {
		it.Stats = append(it.Stats, Stat{Name: "Кэш L3", Value: ru.Num(float64(c.CacheL3)/(1<<20), 0) + ru.NB + "МБ"})
	}
	if known && spec.TDP > 0 {
		it.Stats = append(it.Stats, Stat{Name: "Расчётная мощность", Value: ru.Unit(spec.TDP, 0, "Вт")})
	}
	if c.TjMax.Known() {
		it.Stats = append(it.Stats, Stat{Name: "Предел нагрева", Value: ru.Unit(float64(c.TjMax), 0, "°C")})
	}
	if c.ThrottleCount.Known() {
		v := ru.Num(float64(c.ThrottleCount), 0)
		note := "с последнего включения"
		if c.ThrottleSec.Known() {
			note += ", всего " + ru.Span(time.Duration(float64(c.ThrottleSec)*float64(time.Second)))
		}
		it.Usage = append(it.Usage, Stat{Name: "Сбросов частоты от перегрева", Value: v, Note: note})
	}
	if c.Limit != "" {
		it.Advice = append(it.Advice, Advice{Info, ru.Upper(c.Limit) + ". Пока это так, процессор работает не в полную силу, и к износу это не относится."})
	}
	held := false // заводскую частоту держит и прогретым
	for _, r := range it.Condition.Readings {
		held = held || (r.ID == "sustained" && r.InSpec)
	}
	if t := last(in.Trials, trial.CPU, "", every); t != nil && t.MaxCPUTempC.Known() && float64(t.MaxCPUTempC) >= c.TjMax.Or(100)-5 {
		text := "Под нагрузкой процессор нагрелся до " + ru.Unit(float64(t.MaxCPUTempC), 0, "°C") + " при пределе " + ru.Unit(c.TjMax.Or(100), 0, "°C") + ". "
		if held {
			it.Advice = append(it.Advice, Advice{Info, text + "Заводскую частоту он при этом держит, поэтому в износ нагрев не идёт. Но запаса у охлаждения почти нет: не закрывайте решётки вентиляции."})
		} else {
			it.Advice = append(it.Advice, Advice{Warn, text + "Прочистите охлаждение, а если не поможет, смените термопасту."})
		}
	} else if c.ThrottleSec.Or(0) > 60 {
		it.Advice = append(it.Advice, Advice{Warn, "С включения процессор тормозил от перегрева " + ru.Span(time.Duration(float64(c.ThrottleSec)*float64(time.Second))) + ". Проверьте, не забилось ли охлаждение пылью."})
	}
	if t := last(in.Trials, trial.CPU, "", every); t != nil && t.CPU != nil {
		var l []Stat
		p := t.CPU
		if p.PeakMHz.Known() {
			l = append(l, Stat{Name: "Одно ядро", Value: ghz(p.PeakMHz)})
		}
		if p.SustainedMHz.Known() {
			l = append(l, Stat{Name: "Все ядра, прогретые", Value: ghz(p.SustainedMHz)})
		}
		if p.Render > 0 {
			l = append(l, Stat{Name: "Трассировка", Value: ru.Short(p.Render) + ru.NB + "млн лучей/с"})
		}
		if p.Crypto > 0 {
			l = append(l, Stat{Name: "Шифрование", Value: ru.Short(p.Crypto) + ru.NB + "ГБ/с"})
		}
		l = append(l, Stat{Name: "Ошибок вычислений", Value: ru.Num(float64(p.Errors), 0)})
		it.Last = summary(t, l)
	}
	return it
}

func maker(v string) string {
	switch {
	case strings.Contains(v, "Intel"):
		return "Intel"
	case strings.Contains(v, "AMD"):
		return "AMD"
	}
	return v
}

// --- Видеоядро ---

func gpuItem(in Input, g hw.GPU) Item {
	name := market.GPUName(g.Name)
	full := name
	if g.Vendor != "" && !strings.Contains(strings.ToLower(name), strings.ToLower(g.Vendor)) && !strings.Contains(g.Vendor, "адаптер") {
		full = g.Vendor + " " + name
	}
	it := Item{ID: g.ID, Kind: market.GPU, Slot: "Видеокарта", Name: full, Trial: trial.GPU, Target: g.ID, Title: "Отдельная карта", Look: Look{Form: "card", Count: 1, Label: full, Maker: g.Vendor}}
	if g.Integrated {
		it.Slot, it.Title, it.Look.Form = "Видеоядро", "Встроено в процессор", "die"
	}
	if g.VRAM > 0 && !g.Integrated {
		it.Title = join(it.Title, "память "+ru.GiB(g.VRAM))
	}
	if g.Cores > 0 {
		it.Title = join(it.Title, ru.Count(int64(g.Cores), "ядро", "ядра", "ядер"))
	}
	mine := func(t trial.Result) bool {
		return t.GPU != nil && !t.GPU.Software && sameGPU(t.GPU.Renderer, g, len(in.Inventory.GPUs))
	}
	good := best(in.Trials, func(t trial.Result) hw.Num {
		if t.Kind != trial.GPU || !mine(t) || t.OnBattery {
			return hw.None
		}
		return hw.Num(t.GPU.Score)
	})
	measured := hw.None
	if good != nil {
		measured = hw.Num(good.GPU.Score)
	}
	it.Rating, it.RatingGap = rateGPU(in.Catalog, g, in.Inventory.CPU.Name, measured)
	recent := last(in.Trials, trial.GPU, "", mine)
	bad := faultsOf(in.Trials, trial.GPU, func(t trial.Result) (int64, bool) {
		if !mine(t) || t.GPU.Frames == 0 {
			return 0, false
		}
		return int64(t.GPU.Artifacts), true
	})
	bad.advise(&it, "Видеоядро рисует с ошибками. Сбросьте разгон, проверьте нагрев, обновите драйвер и повторите испытание. Если ошибки остались, неисправна видеопамять или сам чип.")
	it.Condition, it.ConditionGap = wearGPU(g, in.Inventory.CPU, len(in.Inventory.GPUs) == 1, fair(in.Trials, trial.GPU, "", mine), bad)
	if recent == nil {
		if t := last(in.Trials, trial.GPU, "", every); t != nil && t.GPU != nil && t.GPU.Software {
			it.ConditionGap = "В прошлый раз кадры рисовал процессор, а не видеоядро. Включите аппаратное ускорение в браузере и повторите испытание."
		} else if t := last(in.Trials, trial.GPU, g.ID, every); t != nil && t.GPU != nil && t.GPU.Renderer != "" {
			it.ConditionGap = "В прошлый раз окно рисовало на другом видеоядре: " + market.GPUName(t.GPU.Renderer) + ". " + otherGPU(in.Inventory.Machine.Platform)
		}
	}
	if g.MaxMHz.Known() {
		it.Stats = append(it.Stats, Stat{Name: "Предельная частота", Value: ghz(g.MaxMHz)})
	}
	if g.VRAM > 0 {
		it.Stats = append(it.Stats, Stat{Name: "Видеопамять", Value: ru.GiB(g.VRAM)})
	}
	if g.Link.Width > 0 {
		it.Stats = append(it.Stats, Stat{Name: "Разъём", Value: fmt.Sprintf("PCIe %d.0 ×%d", max(g.Link.MaxGen, g.Link.Gen), g.Link.Width)})
	}
	if g.LimitC.Known() {
		it.Stats = append(it.Stats, Stat{Name: "Предел нагрева", Value: ru.Unit(float64(g.LimitC), 0, "°C")})
	}
	if g.Driver != "" {
		it.Stats = append(it.Stats, Stat{Name: "Драйвер", Value: g.Driver})
	}
	hot := g.LimitC.Or(90) - 5
	if softLimit(g) {
		hot = max(float64(g.LimitC)+1, hot)
	}
	if recent != nil && !g.Integrated && recent.MaxGPUTempC.Known() && float64(recent.MaxGPUTempC) >= hot {
		it.Advice = append(it.Advice, Advice{Warn, "Под нагрузкой видеокарта нагрелась до " + ru.Unit(float64(recent.MaxGPUTempC), 0, "°C") + " при пределе " + ru.Unit(g.LimitC.Or(90), 0, "°C") +
			". Прочистите вентиляторы и радиатор, а если не поможет, смените термопасту."})
	}
	// Поколение PCIe в простое снижается само, а вот число линий — нет. В
	// ноутбуках карта распаяна, и часть линий завод не подключает.
	slotted := in.Inventory.Machine.Form == hw.Desktop || in.Inventory.Machine.Form == hw.Server
	if slotted && !g.Integrated && g.Link.Width > 0 && g.Link.Width < g.Link.MaxWidth {
		it.Advice = append(it.Advice, Advice{Warn, fmt.Sprintf("Видеокарта подключена на ×%d вместо ×%d. Проверьте, вставлена ли она до щелчка и в верхний ли разъём.", g.Link.Width, g.Link.MaxWidth)})
	}
	if recent != nil {
		var l []Stat
		p := recent.GPU
		if p.PeakMHz.Known() {
			l = append(l, Stat{Name: "Лучшая частота", Value: ghz(p.PeakMHz)})
		}
		if p.SustainedMHz.Known() {
			l = append(l, Stat{Name: "Частота прогретого", Value: ghz(p.SustainedMHz)})
		}
		if p.EndRate > 0 {
			l = append(l, Stat{Name: "Скорость", Value: ru.Short(p.EndRate) + ru.NB + "млрд операций/с"})
		}
		l = append(l, Stat{Name: "Кадров с ошибками", Value: ru.Num(float64(p.Artifacts), 0)})
		it.Last = summary(recent, l)
	}
	return it
}

// otherGPU подсказывает, как поручить окну нужную видеокарту.
func otherGPU(platform string) string {
	switch platform {
	case "windows":
		return "Откройте «Параметры», «Система», «Дисплей», «Графика», назначьте своему браузеру высокую производительность и запустите программу заново."
	case "linux":
		return "Запустите программу командой DRI_PRIME=1 kuznya, а с драйвером NVIDIA — prime-run kuznya."
	}
	return "Повторите испытание, когда система переключится на эту видеокарту."
}

// sameGPU сверяет имя, которое сообщил WebGL, с найденным видеоядром.
func sameGPU(renderer string, g hw.GPU, total int) bool {
	if renderer == "" {
		return total == 1
	}
	a, b := strings.ToLower(market.GPUName(renderer)), strings.ToLower(market.GPUName(g.Name))
	if a == b || strings.Contains(a, b) || strings.Contains(b, a) {
		return true
	}
	// На Linux драйвер Mesa называет ядро по-своему: «Mesa Intel(R)
	// Graphics (ADL GT2)». Если видеоядро одно, спутать его не с чем.
	return total == 1
}

// --- Память ---

func ramItem(in Input) Item {
	r := in.Inventory.RAM
	it := Item{ID: "ram", Kind: market.RAM, Slot: "Память", Trial: trial.RAM, Look: Look{Form: "dimm", Count: max(len(r.Modules), 1), Label: r.Type}}
	it.Name = strings.TrimSpace(ru.GiB(r.Total) + " " + r.Type)
	var parts []string
	for _, m := range r.Modules {
		if m.Part != "" {
			parts = append(parts, strings.TrimSpace(m.Maker+" "+m.Part))
		}
		if strings.Contains(strings.ToUpper(m.Form), "SODIMM") {
			it.Look.Form = "sodimm"
		}
		if m.Maker != "" && it.Look.Maker == "" {
			it.Look.Maker = m.Maker
		}
	}
	switch {
	case r.Soldered:
		it.Title, it.Look.Form = "Распаяна на плате", "chips"
	case len(r.Modules) > 0:
		it.Title = ru.Count(int64(len(r.Modules)), "планка", "планки", "планок")
	default:
		it.Title = "Подробностей система не сообщила"
	}
	if in.Inventory.CPU.Vendor == "Apple" && r.Soldered {
		it.Title = "В одном корпусе с процессором"
	}
	measuredRAM := func(t trial.Result) bool { return t.RAM != nil && t.RAM.ReadGBs.Known() }
	t := last(in.Trials, trial.RAM, "", measuredRAM)
	// Лучший из замеров: помехи занижают скорость, а место на рынке от них
	// зависеть не должно.
	read := func(t trial.Result) hw.Num {
		if t.Kind != trial.RAM || t.RAM == nil {
			return hw.None
		}
		return t.RAM.ReadGBs
	}
	measured := hw.None
	if b := best(in.Trials, read); b != nil {
		measured = read(*b)
	}
	clean := fair(in.Trials, trial.RAM, "", measuredRAM)
	bus, sure := busWidth(r, measured, clean)
	it.Rating, it.RatingGap = rateRAM(in.Catalog, r, bus, measured)
	bad := faultsOf(in.Trials, trial.RAM, func(t trial.Result) (int64, bool) {
		if t.RAM == nil || t.RAM.Checked == 0 {
			return 0, false
		}
		return t.RAM.Errors, true
	})
	fix := "Отключите в BIOS разгон памяти, проверьте планки по одной и замените ту, на которой ошибки повторяются."
	if r.Soldered {
		fix = "Она распаяна на плате, поэтому без сервисного центра не обойтись."
	}
	bad.advise(&it, "Память возвращает не то, что в неё записали, и может портить файлы. "+fix)
	it.Condition, it.ConditionGap = wearRAM(r, bus, clean, bad)
	if r.RatedMTs.Known() {
		it.Stats = append(it.Stats, Stat{Name: "Скорость по паспорту", Value: ru.Unit(float64(r.RatedMTs), 0, "МТ/с")})
	}
	if r.ActualMTs.Known() && r.ActualMTs != r.RatedMTs {
		it.Stats = append(it.Stats, Stat{Name: "Работает на скорости", Value: ru.Unit(float64(r.ActualMTs), 0, "МТ/с")})
	}
	if bus > 0 {
		s := Stat{Name: "Ширина шины", Value: ru.Num(float64(bus), 0) + ru.NB + "бит"}
		if !sure {
			s.Note = "оценка: прошивка её не сообщает"
		}
		it.Stats = append(it.Stats, s)
		if r.ActualMTs.Known() {
			it.Stats = append(it.Stats, Stat{Name: "Теоретический предел", Value: ru.Short(float64(r.ActualMTs)*float64(bus)/8000) + ru.NB + "ГБ/с"})
		}
	}
	if len(parts) > 0 {
		it.Stats = append(it.Stats, Stat{Name: "Модель", Value: parts[0]})
	}
	if r.ECCErrors.Or(0) > 0 {
		it.Usage = append(it.Usage, Stat{Name: "Исправлено ошибок ECC", Value: ru.Num(float64(r.ECCErrors), 0)})
		it.Advice = append(it.Advice, Advice{Warn, "Память уже исправляла ошибки на лету. Прогоните долгое испытание, чтобы понять, растёт ли их число."})
	}
	if r.RatedMTs.Known() && r.ActualMTs.Known() && float64(r.ActualMTs) < float64(r.RatedMTs)*0.97 {
		text := "Память работает на " + ru.Num(float64(r.ActualMTs), 0) + " из " + ru.Unit(float64(r.RatedMTs), 0, "МТ/с") + "."
		if r.Soldered || in.Inventory.Machine.Form == hw.Laptop {
			text += " Так её настроил производитель компьютера, это не износ."
		} else {
			text += " Включите в BIOS профиль XMP или EXPO, и она раскроется полностью."
		}
		it.Advice = append(it.Advice, Advice{Info, text})
	}
	if !r.Soldered && len(r.Modules) == 1 && bus == 64 {
		it.Advice = append(it.Advice, Advice{Info, "Стоит одна планка, и память работает вполсилы. Вторая такая же удвоит пропускную способность."})
	}
	if t != nil {
		l := []Stat{}
		if t.RAM.ReadGBs.Known() {
			l = append(l, Stat{Name: "Чтение", Value: ru.Short(float64(t.RAM.ReadGBs)) + ru.NB + "ГБ/с"})
		}
		if t.RAM.WriteGBs.Known() {
			l = append(l, Stat{Name: "Запись", Value: ru.Short(float64(t.RAM.WriteGBs)) + ru.NB + "ГБ/с"})
		}
		if t.RAM.LatencyNs.Known() {
			l = append(l, Stat{Name: "Задержка", Value: ru.Unit(float64(t.RAM.LatencyNs), 0, "нс")})
		}
		if t.RAM.Checked > 0 {
			l = append(l, Stat{Name: "Проверено узорами", Value: ru.Bytes(float64(t.RAM.Checked)), Note: ru.Count(int64(t.RAM.Passes), "проход", "прохода", "проходов")})
		}
		l = append(l, Stat{Name: "Неверных слов", Value: ru.Num(float64(t.RAM.Errors), 0)})
		it.Last = summary(t, l)
	}
	return it
}

// busWidth уточняет ширину шины по замеру: память не может работать быстрее
// теоретического предела. clean — последнее испытание без помех.
func busWidth(r hw.RAM, measured hw.Num, clean *trial.Result) (int, bool) {
	if r.BusSure || !measured.Known() || !r.ActualMTs.Known() {
		return r.BusBits, r.BusSure
	}
	// В недорогих ноутбуках у LPDDR половина обычной шины. Распаянный канал
	// отвалиться не может, поэтому вдвое меньшая скорость говорит о ширине.
	narrow := strings.HasPrefix(r.Type, "LP") && r.BusBits == 128 && clean != nil && !clean.OnBattery && clean.Limit == "" && clean.Noise.Or(100) <= 35
	if narrow && measured <= r.ActualMTs*64/8000 {
		return 64, false
	}
	for _, w := range []int{64, 128, 192, 256, 384, 512, 768, 1024} {
		if w < r.BusBits {
			continue
		}
		if float64(r.ActualMTs)*float64(w)/8000 >= float64(measured) {
			return w, false
		}
	}
	return r.BusBits, false
}

// --- Накопитель ---

func diskItem(in Input, d hw.Disk) Item {
	it := Item{ID: d.ID, Kind: market.Storage, Slot: "Накопитель", Name: d.Model, Trial: trial.Disk, Target: d.ID, Look: Look{Label: d.Model, Count: 1}}
	spec, known := in.Catalog.FindDrive(d.Model, d.Size)
	if d.Kind == hw.Drive && known {
		if d.Kind = hw.SATASSD; spec.RPM > 0 {
			d.Kind = hw.HDD
		}
	}
	switch d.Kind {
	case hw.NVMe:
		it.Title, it.Look.Form = "NVMe SSD", "m2"
	case hw.HDD:
		it.Title, it.Look.Form = "Жёсткий диск", "hdd"
	case hw.Flash:
		it.Title, it.Look.Form = "Флеш-память", "flash"
	case hw.Drive:
		it.Title, it.Look.Form = "Накопитель", "ssd25"
	default:
		it.Title, it.Look.Form = "SSD SATA", "ssd25"
		if d.Bus != "SATA" {
			it.Title = "SSD"
		}
	}
	it.Title = join(it.Title, ru.Bytes(float64(d.Size)))
	if known {
		it.Look.Maker = spec.Brand
		if spec.Model != "" { // у жёстких дисков система сообщает только код
			it.Name = spec.Brand + " " + spec.Family + " " + spec.Model
		}
	}
	tested := func(t trial.Result) bool { return t.Disk != nil }
	good := best(in.Trials, diskScore(d.ID))
	cached := last(in.Trials, trial.Disk, d.ID, func(t trial.Result) bool { return tested(t) && t.Status == trial.Done && !t.Disk.Direct }) != nil
	it.Rating, it.RatingGap = rateDisk(in.Catalog, spec, known, good, cached)
	bad := faultsOf(in.Trials, trial.Disk, func(t trial.Result) (int64, bool) {
		if t.Disk == nil || t.Disk.Written == 0 || (t.Target != d.ID && t.Disk.ID != d.ID) {
			return 0, false
		}
		return int64(t.Disk.Mismatches), true
	})
	bad.advise(&it, "Накопитель вернул не те данные, что были записаны. Скопируйте с него всё важное сегодня же, затем проверьте кабель и разъём.")
	it.Condition, it.ConditionGap = wearDisk(d, spec, known, fair(in.Trials, trial.Disk, d.ID, tested), bad)
	if known {
		it.Stats = append(it.Stats, Stat{Name: "Чтение по паспорту", Value: ru.Unit(spec.Read, 0, "МБ/с")})
		if d.Kind != hw.HDD {
			it.Stats = append(it.Stats, Stat{Name: "Запись по паспорту", Value: ru.Unit(spec.Write, 0, "МБ/с")})
		}
		if spec.TBW > 0 {
			it.Stats = append(it.Stats, Stat{Name: "Ресурс записи", Value: ru.Bytes(spec.TBW * 1e12)})
		}
	}
	if rpm := max(d.RPM, spec.RPM); rpm > 0 && d.Kind == hw.HDD {
		it.Stats = append(it.Stats, Stat{Name: "Вращение", Value: ru.Unit(float64(rpm), 0, "об/мин")})
	}
	if d.Link.Width > 0 {
		it.Stats = append(it.Stats, Stat{Name: "Разъём", Value: fmt.Sprintf("PCIe %d.0 ×%d", d.Link.Gen, d.Link.Width)})
	} else if d.Link.SATA > 0 {
		it.Stats = append(it.Stats, Stat{Name: "Разъём", Value: "SATA " + ru.Short(d.Link.SATA) + ru.NB + "Гбит/с"})
	}
	free, total := int64(0), int64(0)
	for _, m := range d.Mounts {
		if !m.Same {
			free += m.Free
			total += m.Total
		}
	}
	if total > 0 {
		it.Stats = append(it.Stats, Stat{Name: "Свободно", Value: ru.Bytes(float64(free)), Note: "из " + ru.Bytes(float64(total)) + " на подключённых разделах"})
	}
	s := d.Smart
	life := s // по чему прикидывать прогноз, пока наблюдений мало
	if s.Hours.Known() {
		x := Stat{Name: "Наработка", Value: ru.Hours(float64(s.Hours)), Note: ru.Short(float64(s.Hours)/8766) + " года непрерывной работы"}
		if strings.HasPrefix(d.Model, "APPLE SSD") {
			// Этот счётчик стоит, пока накопитель не занят, и занижен в разы.
			x.Note, life.Hours = "только когда накопитель был занят", hw.None
		}
		it.Usage = append(it.Usage, x)
	}
	if s.Written.Known() {
		x := Stat{Name: "Записано", Value: ru.Bytes(float64(s.Written))}
		if d.Size > 0 {
			x.Note = ru.Count(int64(float64(s.Written)/float64(d.Size)), "полная перезапись", "полные перезаписи", "полных перезаписей")
		}
		it.Usage = append(it.Usage, x)
	}
	if s.Read.Known() {
		it.Usage = append(it.Usage, Stat{Name: "Прочитано", Value: ru.Bytes(float64(s.Read))})
	}
	if s.PowerCycles.Known() {
		it.Usage = append(it.Usage, Stat{Name: "Включений", Value: ru.Num(float64(s.PowerCycles), 0)})
	}
	if s.LoadCycles.Known() && d.Kind == hw.HDD {
		it.Usage = append(it.Usage, Stat{Name: "Парковок головок", Value: ru.Num(float64(s.LoadCycles), 0)})
	}
	if s.UnsafeShutdowns.Known() {
		it.Usage = append(it.Usage, Stat{Name: "Обрывов питания", Value: ru.Num(float64(s.UnsafeShutdowns), 0)})
	}
	if s.TempC.Known() {
		it.Usage = append(it.Usage, Stat{Name: "Температура сейчас", Value: ru.Unit(float64(s.TempC), 0, "°C")})
	}
	if f := journal.DiskForecast(life, in.Wear(d.ID), in.Usage.PerDay); f.PerDay.Known() {
		it.Usage = append(it.Usage, Stat{Name: "Записи в день", Value: ru.Bytes(float64(f.PerDay)), Note: f.Basis})
		if f.YearsLeft.Known() {
			y := float64(f.YearsLeft)
			x := Stat{Name: "Ресурса хватит на", Value: ru.Count(int64(y+0.5), "год", "года", "лет"), Note: "если пользоваться так же"}
			switch {
			case y > 50:
				x.Value = "50" + ru.NB + "лет и дольше"
			case y < 1:
				x.Value = "меньше года"
			}
			it.Usage = append(it.Usage, x)
			if y < 1 && !f.Rough && s.LifeLeft.Or(0) > 10 {
				it.Advice = append(it.Advice, Advice{Warn, "Ресурса ячеек осталось меньше чем на год. Подберите замену и сделайте копию данных."})
			}
		}
	}
	for _, r := range it.Condition.Readings {
		if r.Spent && r.Percent <= 10 {
			it.Advice = append(it.Advice, Advice{Warn, r.Name + ": осталось " + ru.Num(r.Percent, 0) + ru.NB + "%. Накопитель может проработать ещё долго, но производитель этого уже не обещает. Держите свежую копию данных и подберите замену."})
		}
	}
	if s.Failing || s.Warning != "" {
		it.Advice = append(it.Advice, Advice{Danger, "Накопитель предупреждает: " + s.Warning + ". Скопируйте с него всё важное сегодня же."})
	}
	if s.CRCErrors.Or(0) > 50 {
		it.Advice = append(it.Advice, Advice{Info, "Накопитель " + ru.Count(int64(s.CRCErrors), "раз", "раза", "раз") + " получал искажённые данные по кабелю. Проверьте или замените кабель SATA."})
	}
	if s.HotMin.Or(0) > 10 {
		it.Advice = append(it.Advice, Advice{Warn, "Накопитель перегревался: " + ru.Count(int64(s.HotMin), "минута", "минуты", "минут") + " выше допустимого за всю жизнь. Ему нужен радиатор или обдув."})
	}
	if d.Link.Width > 0 && (d.Link.Width < d.Link.MaxWidth || d.Link.Gen < d.Link.MaxGen) {
		it.Advice = append(it.Advice, Advice{Info, fmt.Sprintf("Накопитель умеет PCIe %d.0 ×%d, а подключён на PCIe %d.0 ×%d: разъём медленнее его самого.", d.Link.MaxGen, d.Link.MaxWidth, d.Link.Gen, d.Link.Width)})
	}
	for _, m := range d.Mounts {
		if !m.Same && m.Total > 20e9 && float64(m.Free) < 0.1*float64(m.Total) && d.Kind != hw.HDD {
			it.Advice = append(it.Advice, Advice{Warn, "На разделе " + m.Path + " осталось " + ru.Bytes(float64(m.Free)) + ", это меньше десятой части. Без запаса SSD пишет медленнее и быстрее изнашивается."})
			break
		}
	}
	if bad.hot {
		it.Advice = append(it.Advice, Advice{Warn, "Под нагрузкой накопитель нагрелся выше заводского предела, и испытание остановила защита. Ему нужен радиатор или обдув."})
	}
	if t := last(in.Trials, trial.Disk, d.ID, tested); t != nil {
		var l []Stat
		p := t.Disk
		for _, x := range []struct {
			n string
			v hw.Num
		}{{"Чтение подряд", p.SeqRead}, {"Запись подряд", p.SeqWrite}, {"Случайное чтение", p.Rand4K}} {
			if x.v.Known() {
				l = append(l, Stat{Name: x.n, Value: ru.Unit(float64(x.v), 0, "МБ/с")})
			}
		}
		if p.LatencyUs.Known() {
			l = append(l, Stat{Name: "Отклик", Value: ru.Unit(float64(p.LatencyUs), 0, "мкс")})
		}
		l = append(l, Stat{Name: "Искажённых блоков", Value: ru.Num(float64(p.Mismatches), 0)})
		if !p.Direct {
			l = append(l, Stat{Name: "Замер шёл через кэш", Value: "да", Note: "файловая система не умеет прямой доступ, скорость завышена"})
		}
		it.Last = summary(t, l)
	}
	return it
}

// --- Аккумулятор ---

func batteryItem(in Input, b hw.Battery) Item {
	it := Item{ID: b.ID, Kind: market.Battery, Slot: "Аккумулятор", Name: strings.TrimSpace(b.Maker + " " + b.Name), Look: Look{Form: "cell", Count: 1, Label: b.Name, Maker: b.Maker}}
	it.Title = join(b.Chemistry)
	if b.DesignWh.Known() {
		it.Title = join(b.Chemistry, ru.Unit(float64(b.DesignWh), 1, "Вт·ч")+" с завода")
	}
	if b.VoltageV.Known() {
		it.Look.Count = max(int(float64(b.VoltageV)/3.7+0.5), 1)
	}
	it.Rating, it.RatingGap = rateBattery(in.Catalog, b.DesignWh)
	it.Condition, it.ConditionGap = wearBattery(b)
	if b.DesignWh.Known() {
		it.Stats = append(it.Stats, Stat{Name: "Ёмкость с завода", Value: ru.Unit(float64(b.DesignWh), 1, "Вт·ч")})
	}
	if b.FullWh.Known() {
		it.Stats = append(it.Stats, Stat{Name: "Ёмкость сейчас", Value: ru.Unit(float64(b.FullWh), 1, "Вт·ч")})
	} else if b.Health > 0 {
		it.Stats = append(it.Stats, Stat{Name: "Ёмкость сейчас", Value: ru.Num(b.Health, 0) + ru.NB + "% заводской"})
	}
	if b.LimitPct.Known() {
		it.Stats = append(it.Stats, Stat{Name: "Предел заряда", Value: ru.Num(float64(b.LimitPct), 0) + ru.NB + "%", Note: "ограничение бережёт ёмкость"})
	}
	if b.Cycles.Known() {
		x := Stat{Name: "Циклов заряда", Value: ru.Num(float64(b.Cycles), 0)}
		if b.RatedCyc.Known() {
			x.Note = "из " + ru.Num(float64(b.RatedCyc), 0) + " по паспорту"
		}
		it.Usage = append(it.Usage, x)
	}
	if b.Percent.Known() {
		state := map[string]string{"charging": "заряжается", "discharging": "разряжается", "full": "заряжен полностью", "idle": "не заряжается"}[b.State]
		it.Usage = append(it.Usage, Stat{Name: "Заряд сейчас", Value: ru.Num(float64(b.Percent), 0) + ru.NB + "%", Note: state})
	}
	if b.TempC.Known() {
		it.Usage = append(it.Usage, Stat{Name: "Температура сейчас", Value: ru.Unit(float64(b.TempC), 0, "°C")})
	}
	if b.PowerW.Or(0) > 0 && b.State == "discharging" && !b.Plugged {
		x := Stat{Name: "Расход сейчас", Value: ru.Unit(float64(b.PowerW), 1, "Вт")}
		if b.NowWh.Known() {
			x.Note = "хватит на " + ru.Span(time.Duration(float64(b.NowWh)/float64(b.PowerW)*float64(time.Hour)))
		}
		it.Usage = append(it.Usage, x)
	}
	if h := in.Wear(b.ID); len(h) > 1 {
		a, z := h[0], h[len(h)-1]
		if d := z.Time.Sub(a.Time).Hours() / 24; d >= 14 && a.FullWh.Known() && z.FullWh.Known() {
			it.Usage = append(it.Usage, Stat{Name: "Потеряно за " + ru.Count(int64(d), "день", "дня", "дней"), Value: ru.Unit(max(float64(a.FullWh-z.FullWh), 0), 1, "Вт·ч")})
		}
	}
	if it.Condition.Known {
		switch p := it.Condition.Percent; {
		case p < 60:
			it.Advice = append(it.Advice, Advice{Warn, "Осталось меньше 60 % заводской ёмкости. Аккумулятор пора менять; если корпус начал выпирать, сделайте это немедленно."})
		case p < 80:
			it.Advice = append(it.Advice, Advice{Info, "Производители обычно считают аккумулятор изношенным ниже 80 %. Работать он может ещё долго, но от розетки придётся отходить на меньшее время."})
		}
		if !b.LimitPct.Known() && b.Cycles.Or(0) > 50 {
			it.Advice = append(it.Advice, Advice{Info, "Если ноутбук почти всегда стоит на зарядке, ограничьте заряд 80 %: так ёмкость уходит медленнее."})
		}
	}
	return it
}

// --- Компьютер целиком ---

var formNames = map[hw.Form]string{hw.Laptop: "Ноутбук", hw.Desktop: "Настольный компьютер", hw.AllInOne: "Моноблок", hw.Mini: "Мини-компьютер", hw.Server: "Сервер", hw.Tablet: "Планшет", hw.Virtual: "Виртуальная машина"}

func systemItem(in Input, items []Item, perf map[market.Kind]float64) Item {
	m := in.Inventory.Machine
	name := strings.TrimSpace(m.Vendor + " " + m.Model)
	if strings.HasPrefix(strings.ToLower(m.Model), strings.ToLower(m.Vendor)) {
		name = m.Model
	}
	if name == "" {
		name = "Этот компьютер"
	}
	it := Item{ID: "system", Kind: market.System, Slot: "Компьютер", Name: name, Title: join(formNames[m.Form], m.OS), Trial: trial.Full, Look: Look{Form: string(m.Form), Count: 1, Label: name, Maker: m.Vendor}}
	it.Rating, it.RatingGap = rateSystem(in.Catalog, perf)
	var parts []condition.Result
	unknown := 0
	worst, slot, broken := 101.0, "", false
	for _, x := range items {
		parts = append(parts, x.Condition)
		if !x.Condition.Known {
			unknown++
		} else if x.Condition.Percent < worst {
			worst, slot, broken = x.Condition.Percent, x.Slot, x.Condition.Grade == condition.Broken
			it.Condition.Weakest = x.ID
		}
	}
	weak := it.Condition.Weakest
	it.Condition = condition.Whole(parts)
	it.Condition.Weakest = weak
	switch {
	case !it.Condition.Known:
		it.ConditionGap = "Испытайте детали, чтобы узнать их состояние."
	case unknown > 0:
		it.ConditionGap = "Учтены не все детали: " + ru.Count(int64(unknown), "ещё не испытана", "ещё не испытаны", "ещё не испытаны") + "."
	}
	if it.Condition.Known && broken {
		it.Advice = append(it.Advice, Advice{Warn, "Есть неисправность: " + strings.ToLower(slot) + ", " + ru.Num(worst, 0) + ru.NB + "% от заводского. Что с этим делать, написано в карточке детали."})
	} else if it.Condition.Known && worst < 90 {
		it.Advice = append(it.Advice, Advice{Info, "Слабее всего сейчас " + strings.ToLower(slot) + ": " + ru.Num(worst, 0) + ru.NB + "% от заводского."})
	}
	if m.Board != "" && !strings.Contains(name, m.Board) {
		it.Stats = append(it.Stats, Stat{Name: "Плата", Value: m.Board})
	}
	if m.BIOS != "" {
		it.Stats = append(it.Stats, Stat{Name: "Прошивка", Value: strings.TrimSpace(m.BIOS + " " + m.BIOSDate)})
	}
	if m.Kernel != "" {
		it.Stats = append(it.Stats, Stat{Name: "Ядро системы", Value: m.Kernel})
	}
	if m.Virtual {
		it.Advice = append(it.Advice, Advice{Warn, "Это виртуальная машина. Износ и частоты относятся к настоящему компьютеру, на котором она запущена, и отсюда не видны."})
	}
	u := in.Usage
	if u.Sessions > 0 {
		it.Usage = append(it.Usage, Stat{Name: "Работает сейчас", Value: ru.Span(time.Duration(u.Current * float64(time.Hour)))})
		it.Usage = append(it.Usage, Stat{Name: "Сеансов в журнале", Value: ru.Num(float64(u.Sessions), 0), Note: "с " + ru.Date(u.Since)})
		if u.PerDay.Known() {
			it.Usage = append(it.Usage, Stat{Name: "В среднем за день", Value: ru.Span(time.Duration(float64(u.PerDay) * float64(time.Hour)))})
		}
		if u.Crashes > 0 {
			it.Usage = append(it.Usage, Stat{Name: "Обрывов питания", Value: ru.Num(float64(u.Crashes), 0)})
		}
	}
	if t := last(in.Trials, trial.Full, "", every); t != nil {
		var l []Stat
		if t.CPU != nil {
			l = append(l, Stat{Name: "Ошибок процессора", Value: ru.Num(float64(t.CPU.Errors), 0)})
			if t.CPU.SustainedMHz.Known() {
				l = append(l, Stat{Name: "Частота всех ядер", Value: ghz(t.CPU.SustainedMHz)})
			}
		}
		if t.RAM != nil {
			l = append(l, Stat{Name: "Ошибок памяти", Value: ru.Num(float64(t.RAM.Errors), 0)})
		}
		if t.Disk != nil {
			l = append(l, Stat{Name: "Ошибок накопителя", Value: ru.Num(float64(t.Disk.Mismatches), 0)})
		}
		if t.GPU != nil {
			l = append(l, Stat{Name: "Ошибок видеоядра", Value: ru.Num(float64(t.GPU.Artifacts), 0)})
		}
		it.Last = summary(t, l)
	}
	return it
}
