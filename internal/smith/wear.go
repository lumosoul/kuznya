package smith

import (
	"cmp"
	"fmt"
	"math"
	"strings"

	"kuznya/internal/condition"
	"kuznya/internal/hw"
	"kuznya/internal/market"
	"kuznya/internal/ru"
	"kuznya/internal/trial"
)

// Состояние. Функции этого файла получают показатели конкретного экземпляра и
// его заводские характеристики. Ни рынка, ни класса, ни редкости среди их
// входов нет.

// factoryCPU — заводские частоты процессора, МГц.
type factoryCPU struct {
	boost, base hw.Num
	source      string
}

func cpuFactory(c *market.Catalog, x hw.CPU) factoryCPU {
	f := factoryCPU{boost: x.BoostMHz, base: x.BaseMHz, source: x.ClockSrc}
	if s, ok := c.CPUSpec(x.Name); ok {
		if s.Boost > 0 {
			f.boost, f.source = hw.Num(s.Boost*1000), "паспорт процессора"
		}
		if s.Base > 0 {
			f.base = hw.Num(s.Base * 1000)
		}
	}
	return f
}

const noTrial = "Состояние покажет испытание."

// broken — состояние по одним лишь неисправностям: ошибки и перегрев значат
// поломку при любых условиях, даже если остальное сравнить не удалось.
func broken(faulty []condition.Gauge, why string) (condition.Result, string) {
	for _, g := range faulty {
		if g.Current > 0 {
			return condition.Assess(faulty), why
		}
	}
	return condition.Result{Readings: []condition.Reading{}}, why
}

// faulty превращает неисправности в показатели.
func (f faults) faulty(errs condition.Gauge) []condition.Gauge {
	errs.Current, errs.Direction = float64(f.now), condition.MustBeZero
	g := []condition.Gauge{errs}
	if f.hot {
		// Исправное охлаждение не даёт пройти предел, а исправный чип сам
		// сбрасывает частоту раньше.
		g = append(g, condition.Gauge{ID: "heat", Name: "Остановки из-за перегрева", Current: 1, Direction: condition.MustBeZero, Fault: 25, Source: "датчик температуры",
			Note: "Температура превысила заводской предел, и испытание прервала защита"})
	}
	return g
}

// coreTemp возвращает температуру под нагрузкой, если по ней можно судить о
// перегреве. Датчик на плате часто показывает прохладу и при раскалённых
// ядрах. Верить ему можно, когда он сам горячий или хотя бы заметно прогрелся
// вместе с процессором.
func coreTemp(c hw.CPU, start, hot hw.Num) hw.Num {
	if c.ZoneTemp && float64(hot) < c.TjMax.Or(100)-10 && !(hot-start >= 15) {
		return hw.None
	}
	return hot
}

// powerCapped сообщает, что частоту всех ядер ограничило питание, а не
// перегрев: процессор притормозил, оставаясь заметно холоднее предела. Так
// прошивка ноутбука бережёт слабую зарядку или горячий корпус, и к износу
// это не относится.
func powerCapped(temp, tjMax hw.Num) bool {
	return temp.Known() && float64(temp) < tjMax.Or(100)-10
}

// wearCPU сравнивает процессор с заводскими частотами. bad — неисправности
// из своего и общего испытаний. Второе значение объясняет, чего не хватает для
// полной оценки.
func wearCPU(c hw.CPU, f factoryCPU, t *trial.Result, bad faults) (condition.Result, string) {
	errs := bad.faulty(condition.Gauge{ID: "errors", Name: "Ошибки вычислений", Source: "ответы сверены с эталоном", Note: "Исправный процессор не ошибается никогда"})
	if t == nil || t.CPU == nil {
		return broken(errs, noTrial)
	}
	p := t.CPU
	// Частоты можно сравнивать с заводскими только в чистом испытании.
	why := ""
	switch {
	case t.Status == trial.Stopped:
		why = "Последнее испытание остановлено до конца. Повторите его, чтобы оценить состояние."
	case t.Status == trial.Failed:
		why = "Последнее испытание не удалось: " + t.Reason + "."
	case t.OnBattery:
		why = "Последнее испытание шло от батареи, а от неё процессор работает медленнее. Подключите зарядку и повторите."
	case t.Limit != "":
		why = "Частоту что-то ограничивает: " + t.Limit + ". Снимите ограничение и повторите испытание."
	}
	if why != "" {
		return broken(errs, why)
	}
	base, src := p.BaseMHz, "заводская база, средняя по ядрам"
	if !base.Known() {
		base = f.base
	}
	peak := condition.Gauge{ID: "peak", Name: "Частота одного ядра", Unit: "ГГц", Factory: float64(f.boost) / 1000, Current: float64(p.PeakMHz) / 1000, Tolerance: 0.03, Direction: condition.HigherBetter, Source: f.source,
		Note: "Состарившийся или перегретый кристалл не добирает предельную частоту"}
	hold := condition.Gauge{ID: "sustained", Name: "Частота всех ядер", Unit: "ГГц", Factory: float64(base) / 1000, Current: float64(p.SustainedMHz) / 1000, Tolerance: 0.05, Direction: condition.HigherBetter, Source: src,
		Note: "Завод обещает базовую частоту при долгой нагрузке. Ниже она падает, когда охлаждение не справляется"}
	// Помехи могут только занизить частоту. Поэтому показатель в норме
	// засчитывается всегда, а вне нормы — лишь когда виновато само железо.
	g := errs
	var gaps []string
	temp := coreTemp(c, t.StartTemp, p.HoldTempC)
	capped := powerCapped(temp, c.TjMax)
	if r, ok := condition.Read(peak); ok {
		busy := t.Noise.Or(0) / 100 * float64(max(c.Threads, 1))
		switch {
		case r.InSpec || (busy < 1.5 && float64(t.StartTemp.Or(0)) < c.TjMax.Or(100)-20 && !capped):
			g = append(g, peak)
		case busy >= 1.5:
			gaps = append(gaps, "Предельная частота одного ядра не засчитана: во время испытания "+ru.Count(int64(busy+0.5), "поток", "потока", "потоков")+" занимали другие программы.")
		case capped:
			gaps = append(gaps, "Предельная частота одного ядра не засчитана: в этом испытании процессору не хватало питания.")
		default:
			gaps = append(gaps, "Предельная частота одного ядра не засчитана: процессор не успел остыть перед испытанием.")
		}
	}
	if r, ok := condition.Read(hold); ok {
		switch {
		case r.InSpec || (temp.Known() && !capped):
			g = append(g, hold)
		case capped:
			gaps = append(gaps, "Частота всех ядер не засчитана: её сдержало питание, а не перегрев. Процессор работал при "+ru.Unit(float64(temp), 0, "°C")+", до предела было далеко.")
		default:
			gaps = append(gaps, "Частота всех ядер ниже заводской, но система не сообщает температуру ядер, и отличить перегрев от ограничения питания нельзя. Показатель не засчитан.")
		}
	}
	return condition.Assess(g), strings.Join(gaps, " ")
}

// softLimit сообщает, что известен не предел кристалла, а порог, на котором
// карта сама начинает сбрасывать частоту. Так делает GeForce: у неё он около
// 83 °C, и работать прямо на нём для неё нормально.
func softLimit(x hw.GPU) bool { return !x.Integrated && x.LimitC.Or(100) < 90 }

// wearGPU сравнивает видеоядро с заводскими частотами. Процессор c нужен
// встроенному видеоядру: оно делит с ним и кристалл, и питание. only
// означает, что видеоядро в компьютере одно и датчики следят именно за ним.
func wearGPU(x hw.GPU, c hw.CPU, only bool, t *trial.Result, bad faults) (condition.Result, string) {
	errs := bad.faulty(condition.Gauge{ID: "artifacts", Name: "Кадры с ошибками", Source: "кадры сверены с эталоном", Note: "Исправное видеоядро рисует одинаковые кадры одинаково"})
	if t == nil {
		return broken(errs, noTrial)
	}
	p := t.GPU
	why := ""
	switch {
	case t.Status == trial.Stopped:
		why = "Последнее испытание остановлено до конца. Повторите его, чтобы оценить состояние."
	case t.Status == trial.Failed:
		why = "Последнее испытание не удалось: " + t.Reason + "."
	case t.OnBattery:
		why = "Последнее испытание шло от батареи. Подключите зарядку и повторите."
	}
	if why != "" {
		return broken(errs, why)
	}
	g := errs
	if !only && p.Load.Or(0) < 50 {
		return condition.Assess(g), "Частоты не сравнивались: датчики следили за другим видеоядром."
	}
	// Предел в драйвере отдельной карты — верх кривой напряжений, и даже новая
	// карта под нагрузкой до него немного не доходит.
	tol, temp, limit := 0.15, p.TempC, x.LimitC.Or(90)
	if x.Integrated {
		tol, temp, limit = 0.08, coreTemp(c, t.StartTemp, p.CPUTempC), c.TjMax.Or(100)
	}
	near := 10.0
	if softLimit(x) { // карта держится вплотную к порогу
		near = 4
	}
	var gaps []string
	peak := condition.Gauge{ID: "clock", Name: "Лучшая частота", Unit: "ГГц", Factory: float64(x.MaxMHz) / 1000, Current: float64(p.PeakMHz) / 1000, Tolerance: tol, Direction: condition.HigherBetter, Source: "предел, заданный заводом в драйвере",
		Note: "Видеоядро должно разгоняться до заводского предела"}
	hold := condition.Gauge{ID: "hold", Name: "Частота прогретого", Unit: "ГГц", Factory: float64(x.MaxMHz) / 1000, Current: float64(p.SustainedMHz) / 1000, Tolerance: 0.35, Direction: condition.HigherBetter, Source: "предел, заданный заводом в драйвере",
		Note: "Если частота под нагрузкой проваливается, охлаждение не справляется"}
	a, okPeak := condition.Read(peak)
	b, okHold := condition.Read(hold)
	if okPeak {
		if a.InSpec {
			g = append(g, peak)
		} else {
			// Кристалл от старости частоту почти не теряет, а вот предел
			// мощности не даёт дойти до верха и новой карте.
			gaps = append(gaps, "Лучшая частота "+ru.Unit(float64(p.PeakMHz)/1000, 2, "ГГц")+" из "+ru.Unit(float64(x.MaxMHz)/1000, 2, "ГГц")+" не засчитана в износ: под тяжёлой нагрузкой до предела не пускает питание.")
		}
	}
	if okHold {
		switch {
		case b.InSpec || temp.Or(0) >= limit-near:
			g = append(g, hold)
		case temp.Or(0) > 0: // ноль присылают датчики, которые молчат
			gaps = append(gaps, "Частота прогретого видеоядра не засчитана: её сдержало питание, а не перегрев. Температура была "+ru.Unit(float64(temp), 0, "°C")+", до предела далеко.")
		default:
			gaps = append(gaps, "Частота прогретого видеоядра низкая, но система не сообщает температуру, и отличить перегрев от ограничения питания нельзя. Показатель не засчитан.")
		}
	}
	if !okPeak && !okHold {
		gaps = append(gaps, "Драйвер не сообщает частоту видеоядра, поэтому проверена только безошибочность.")
	}
	return condition.Assess(g), strings.Join(gaps, " ")
}

func wearRAM(r hw.RAM, bus int, t *trial.Result, bad faults) (condition.Result, string) {
	var g []condition.Gauge
	if r.ECCUncorr.Or(0) > 0 {
		g = append(g, condition.Gauge{ID: "ecc", Name: "Неисправимые ошибки ECC", Current: float64(r.ECCUncorr), Direction: condition.MustBeZero, Fault: 20, Source: "счётчик контроллера памяти"})
	}
	if bad.now > 0 || (t != nil && t.RAM.Passes > 0) {
		g = append(g, condition.Gauge{ID: "errors", Name: "Неверные слова", Current: float64(bad.now), Direction: condition.MustBeZero, Source: "узоры записаны и прочитаны заново",
			Note: "Исправная память возвращает ровно то, что в неё записали"})
	}
	if t == nil {
		return condition.Assess(g), noTrial
	}
	gap := ""
	if r.GPUBus {
		gap = "Скорость на состояние не влияет: всю шину этого чипа занимает только видеоядро, процессор её загрузить не может."
	} else if r.ActualMTs.Known() && bus > 0 {
		x := condition.Gauge{ID: "bandwidth", Name: "Пропускная способность", Unit: "ГБ/с", Factory: float64(r.ActualMTs) * float64(bus) / 8000, Current: float64(t.RAM.ReadGBs), Tolerance: 0.4, Direction: condition.HigherBetter,
			Source: "теоретический предел шины", Note: "Новая память читается на 60–90" + ru.NB + "% от теории; заметно ниже — отвалился канал"}
		// Помехи могут только занизить скорость, поэтому замер в норме
		// засчитывается всегда.
		v, ok := condition.Read(x)
		switch {
		case !ok:
		case v.InSpec || (t.Noise.Or(0) <= 35 && !t.OnBattery && t.Limit == ""):
			g = append(g, x)
		case t.OnBattery:
			gap = "Скорость не засчитана: испытание шло от батареи. Подключите зарядку и повторите."
		case t.Limit != "":
			gap = "Скорость не засчитана: " + t.Limit + "."
		default:
			gap = "Скорость не засчитана: компьютер был занят другими программами."
		}
	}
	return condition.Assess(g), gap
}

// linkLimit — сколько МБ/с на практике пропускает разъём накопителя и как этот
// предел назвать.
func linkLimit(d hw.Disk) (float64, string) {
	lane := []float64{0, 210, 420, 880, 1800, 3700, 7400}
	switch l := d.Link; {
	case l.SATA > 0:
		return l.SATA * 560 / 6, "предел канала SATA " + ru.Short(l.SATA) + ru.NB + "Гбит/с"
	case d.Bus == "SATA":
		return 560, "предел канала SATA"
	case l.Gen > 0 && l.Gen < len(lane) && l.Width > 0:
		return lane[l.Gen] * float64(l.Width), fmt.Sprintf("предел разъёма PCIe %d.0 ×%d", l.Gen, l.Width)
	}
	return math.Inf(1), ""
}

// slowPort узнаёт порт SATA вдвое медленнее обычного, когда система его
// скорость не назвала: чтение упирается ровно в его предел.
func slowPort(d hw.Disk, spec market.DriveSpec, read hw.Num) bool {
	return d.Bus == "SATA" && d.Link.SATA == 0 && d.Kind != hw.HDD && spec.Read > 400 && read >= 230 && read <= 290
}

// wearDisk сравнивает накопитель с новым таким же. О самом износе говорят
// остаток ресурса, испорченные места и скорость. Одно лишь «исправен» от
// самого накопителя означает, что он не сломан, а не что он как новый.
func wearDisk(d hw.Disk, spec market.DriveSpec, known bool, t *trial.Result, bad faults) (condition.Result, string) {
	s := d.Smart
	src := "самодиагностика накопителя"
	telling := s.LifeLeft.Known() || (d.Kind == hw.HDD && (s.Reallocated.Known() || s.Pending.Known()))
	var g []condition.Gauge
	zero := func(id, name string, v hw.Num, fault float64, note string) {
		if v.Known() {
			g = append(g, condition.Gauge{ID: id, Name: name, Current: float64(v), Direction: condition.MustBeZero, Fault: fault, Source: src, Note: note})
		}
	}
	if s.LifeLeft.Known() {
		g = append(g, condition.Gauge{ID: "life", Name: "Ресурс ячеек", Unit: "%", Factory: 100, Current: float64(s.LifeLeft), Direction: condition.HigherBetter, Spent: true, Source: src,
			Note: "Каждая запись понемногу изнашивает ячейки"})
	}
	// У накопителей Apple запас и новым бывает от 71 до 100 %, поэтому об износе
	// он не говорит. Если запас опустится ниже порога, накопитель сам
	// предупредит об отказе.
	if s.Spare.Known() && !strings.HasPrefix(d.Model, "APPLE SSD") {
		g = append(g, condition.Gauge{ID: "spare", Name: "Запасные блоки", Unit: "%", Factory: 100, Current: float64(s.Spare), Direction: condition.HigherBetter, Spent: true, Source: src,
			Note: "Ими накопитель заменяет отказавшие"})
	}
	if s.Available {
		v := 0.0
		if s.Failing {
			v = 1
		}
		zero("verdict", "Предупреждения об отказе", hw.Num(v), 5, "Накопитель сам следит за собой и сообщает о скором отказе")
	}
	many := func(v hw.Num, few, some, lots float64) float64 {
		switch {
		case v < 10:
			return few
		case v < 100:
			return some
		}
		return lots
	}
	if d.Kind == hw.HDD {
		zero("reallocated", "Переназначенные секторы", s.Reallocated, many(s.Reallocated, 75, 60, 40), "Испорченные места, которые диск заменил запасными")
		zero("pending", "Нестабильные секторы", s.Pending, 45, "Места, которые диск не смог прочитать с первого раза")
		zero("uncorrectable", "Нечитаемые секторы", s.Uncorrectable, 30, "Данные в них уже потеряны")
		zero("spin", "Неудачные раскрутки", s.SpinRetry, 50, "Мотору не хватило сил раскрутить пластины")
		if known && spec.Loads > 0 && s.LoadCycles.Known() {
			g = append(g, condition.Gauge{ID: "loads", Name: "Ресурс парковок", Unit: "%", Factory: 100, Current: 100 * max(1-float64(s.LoadCycles)/spec.Loads, 0), Direction: condition.HigherBetter, Spent: true, Source: "паспорт накопителя",
				Note: "Головки сходили с пластин " + ru.Count(int64(s.LoadCycles), "раз", "раза", "раз") + ", паспорт обещает " + ru.Num(spec.Loads, 0)})
		}
	} else {
		zero("media", "Ошибки носителя", s.MediaErrors, many(s.MediaErrors, 55, 35, 15), "Данные, которые не удалось прочитать даже с исправлением ошибок")
		if s.ReallocNorm.Known() && s.Reallocated.Or(0) > 0 {
			g = append(g, condition.Gauge{ID: "reallocated", Name: "Запас на замену блоков", Unit: "%", Factory: 100, Current: float64(s.ReallocNorm), Direction: condition.HigherBetter, Source: src})
		}
	}
	gap := ""
	if t != nil || bad.now > 0 {
		zero("mismatch", "Искажённые блоки", hw.Num(bad.now), 0, "Прочитано не то, что было записано")
	}
	if t != nil {
		if known && t.Status == trial.Done && t.Disk.Direct && t.Noise.Or(0) <= 50 {
			limit, port := linkLimit(d)
			tr, tw := 0.2, 0.3
			if d.Kind == hw.HDD {
				// Паспорт указывает скорость у края пластины, у центра она вдвое
				// ниже, а куда попадёт пробный файл, выбирает файловая система.
				tr, tw = 0.55, 0.55
			}
			from := "паспорт накопителя"
			if limit < spec.Read {
				from = port
			}
			read := condition.Gauge{ID: "read", Name: "Скорость чтения", Unit: "МБ/с", Factory: min(spec.Read, limit), Current: float64(t.Disk.SeqRead), Tolerance: tr, Direction: condition.HigherBetter, Source: from}
			write := condition.Gauge{ID: "write", Name: "Скорость записи", Unit: "МБ/с", Factory: min(spec.Write, limit), Current: float64(t.Disk.SeqWrite), Tolerance: tw, Direction: condition.HigherBetter, Source: from}
			// Горячий накопитель сам снижает скорость, а почти полному негде
			// держать быстрый кэш. Ни то ни другое не износ.
			hot := d.Kind != hw.HDD && float64(t.MaxDiskTempC.Or(0)) >= min(s.WarnC.Or(75), 75)-3
			full := d.Kind != hw.HDD && t.Disk.FreeShare.Or(1) < 0.25
			busy := t.Disk.Foreign.Or(0) > max(min(spec.Read, limit)/20, 5)
			usb, port3 := d.Bus == "USB", slowPort(d, spec, t.Disk.SeqRead)
			var why [2]string // почему скорость чтения и записи не засчитана
			for i, x := range []condition.Gauge{read, write} {
				v, ok := condition.Read(x)
				switch {
				case !ok:
				case v.InSpec || (!hot && !busy && !usb && !port3 && !(full && x.ID == "write")):
					g, telling = append(g, x), true
				case usb:
					why[i] = "накопитель подключён по USB, и её ограничивает порт."
				case port3:
					why[i] = "похоже, накопитель подключён к порту SATA 3" + ru.NB + "Гбит/с, а он вдвое медленнее."
				case busy:
					why[i] = "с накопителем в это время работали другие программы."
				case hot:
					why[i] = "накопитель нагрелся до " + ru.Unit(float64(t.MaxDiskTempC), 0, "°C") + " и притормозил."
				default:
					why[i] = "свободно лишь " + ru.Num(float64(t.Disk.FreeShare)*100, 0) + ru.NB + "% места, и быстрому кэшу накопителя негде разместиться."
				}
			}
			if why[0] != "" && why[0] == why[1] {
				gap = "Скорость чтения и записи не засчитана: " + why[0]
			} else {
				for i, name := range []string{read.Name, write.Name} {
					if why[i] != "" {
						gap = join2(gap, name+" не засчитана: "+why[i])
					}
				}
			}
		}
	}
	r := condition.Assess(g)
	if r.Percent >= 100 && !telling {
		r = condition.Result{Readings: []condition.Reading{}}
	}
	switch {
	case !r.Known:
		why := "Накопитель не отвечает на запрос самодиагностики, поэтому износ неизвестен."
		if s.Available {
			why = "Накопитель сообщает, что исправен, но остаток ресурса узнать не удалось, поэтому износ неизвестен."
		}
		if known && t == nil {
			why += " Проведите испытание: оно сравнит скорость с паспортной."
		}
		gap = join2(gap, why)
	case !s.Available:
		gap = join2(gap, "Самодиагностика недоступна: оценены только скорость и безошибочность.")
	case d.Kind != hw.HDD && !s.LifeLeft.Known():
		gap = join2(gap, "Остаток ресурса ячеек узнать не удалось, поэтому износ от записи в оценку не вошёл.")
	}
	return r, gap
}

func join2(a, b string) string { return strings.TrimSpace(a + " " + b) }

func wearBattery(b hw.Battery) (condition.Result, string) {
	g := condition.Gauge{ID: "capacity", Name: "Ёмкость", Unit: "Вт·ч", Factory: float64(b.DesignWh), Current: float64(b.FullWh), Direction: condition.HigherBetter, Source: cmp.Or(b.Source, "контроллер аккумулятора"),
		Note: "Сколько энергии он вмещает сейчас и сколько вмещал новым"}
	if b.Health > 0 {
		g.Unit, g.Factory, g.Current = "%", 100, b.Health
		g.Note = "Сколько энергии он вмещает сейчас, если новым вмещал 100" + ru.NB + "%. В ватт-часах он ёмкость не сообщает"
	}
	r := condition.Assess([]condition.Gauge{g})
	if !r.Known {
		return r, "Аккумулятор не сообщил ёмкость."
	}
	return r, ""
}
