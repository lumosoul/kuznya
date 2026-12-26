package smith

import (
	"math"
	"sort"

	"kuznya/internal/hw"
	"kuznya/internal/market"
	"kuznya/internal/rating"
	"kuznya/internal/ru"
	"kuznya/internal/trial"
)

// Класс и редкость. Функции этого файла получают только модель, её уровень
// производительности и рынок. Показателей износа среди их входов нет.

// Rating — место предмета на рынке вместе с объяснением.
type Rating struct {
	rating.Rating
	Unit   string  `json:"unit"`
	Basis  string  `json:"basis"`  // catalog — замеры модели, spec — паспорт, measured — собственный замер
	Source string  `json:"source"` // откуда уровень производительности
	Count  int     `json:"count"`  // сколько моделей на рынке
	Median float64 `json:"median"`
	Mine   hw.Num  `json:"mine"` // собственный замер в той же шкале
	Curve  Curve   `json:"curve"`
	Below  []Peer  `json:"below"` // ближайшие модели слабее
	Above  []Peer  `json:"above"` // и сильнее
}

// Curve — форма рынка для графика.
type Curve struct {
	Lo      float64   `json:"lo"`
	Hi      float64   `json:"hi"`
	Density []float64 `json:"density"`
}

// Peer — соседняя модель на рынке.
type Peer struct {
	Name string  `json:"name"`
	Perf float64 `json:"perf"`
}

func rate(c *market.Catalog, k market.Kind, perf float64, unit, basis, source string, mine hw.Num) *Rating {
	m := c.Market(k)
	r, ok := m.Rate(perf)
	if !ok {
		return nil
	}
	lo, hi, d := m.Density(64)
	return &Rating{Rating: r, Unit: unit, Basis: basis, Source: source, Count: m.Len(), Median: m.Median(), Mine: mine, Curve: Curve{lo, hi, d}, Below: []Peer{}, Above: []Peer{}}
}

const blender = "очков Blender"

const needTrial = "Модели нет в каталоге рынка. Испытайте её, и место определится по замеру."

func rateCPU(c *market.Catalog, name string, sockets int, measured hw.Num) (*Rating, string) {
	if m, ok := c.FindCPU(name, sockets); ok {
		r := rate(c, market.CPU, m.Score, blender, "catalog", medianOf(m.Runs, "этой модели"), measured)
		r.neighbours(c.File.CPU, m)
		return r, ""
	}
	if measured.Known() {
		r := rate(c, market.CPU, float64(measured), blender, "measured", "Собственный замер, переведённый в шкалу рынка. Точность около 20"+ru.NB+"%", measured)
		r.neighbours(c.File.CPU, market.Model{Score: float64(measured)})
		return r, ""
	}
	return nil, needTrial
}

func medianOf(runs int, what string) string {
	return "Медиана " + ru.Num(float64(runs), 0) + ru.NB + ru.Plural(int64(runs), "замера", "замеров", "замеров") + " " + what + " в Blender Open Data"
}

func rateGPU(c *market.Catalog, g hw.GPU, cpu string, measured hw.Num) (*Rating, string) {
	if m, ok := c.FindGPU(g.Name, cpu, g.Cores); ok {
		what := "этой модели"
		if g.Integrated {
			what = "этого видеоядра"
		}
		// Собственный замер рядом не показываем: перевод в очки Blender у
		// видеоядер слишком груб, чтобы сравнивать экземпляр с моделью.
		r := rate(c, market.GPU, m.Score, blender, "catalog", medianOf(m.Runs, what), hw.None)
		r.neighbours(c.File.GPU, m)
		return r, ""
	}
	if measured.Known() {
		r := rate(c, market.GPU, float64(measured), blender, "measured", "Собственный замер, переведённый в шкалу рынка. Точность невысокая: у карт с аппаратной трассировкой лучей уровень бывает занижен", measured)
		r.neighbours(c.File.GPU, market.Model{Score: float64(measured)})
		return r, ""
	}
	return nil, needTrial
}

// neighbours находит ближайшие модели рынка, проверенные хотя бы несколько
// раз: они помогают представить уровень предмета.
func (r *Rating) neighbours(ms []market.Model, self market.Model) {
	if r == nil {
		return
	}
	var ok []market.Model
	for _, m := range ms {
		if !m.Alias && m.Runs >= 10 && m.Name != self.Name {
			ok = append(ok, m)
		}
	}
	sort.Slice(ok, func(i, j int) bool { return ok[i].Score < ok[j].Score })
	i := sort.Search(len(ok), func(i int) bool { return ok[i].Score >= self.Score })
	for k := max(i-2, 0); k < i; k++ {
		r.Below = append(r.Below, Peer{ok[k].Name, ok[k].Score})
	}
	for k := i; k < min(i+2, len(ok)); k++ {
		r.Above = append(r.Above, Peer{ok[k].Name, ok[k].Score})
	}
}

// rateRAM оценивает память по пропускной способности, на которую она
// рассчитана: паспортная скорость на ширину шины.
func rateRAM(c *market.Catalog, r hw.RAM, bus int, measured hw.Num) (*Rating, string) {
	if r.RatedMTs.Known() && bus > 0 {
		return rate(c, market.RAM, float64(r.RatedMTs)*float64(bus)/8000, "ГБ/с", "spec", "Паспортная скорость "+ru.Unit(float64(r.RatedMTs), 0, "МТ/с")+" на шине "+ru.Num(float64(bus), 0)+ru.NB+"бит", measured), ""
	}
	if measured.Known() {
		// Замер всегда ниже теоретического предела примерно на 15 %.
		return rate(c, market.RAM, float64(measured)/0.85, "ГБ/с", "measured", "Собственный замер: система не сообщила паспортную скорость", measured), ""
	}
	return nil, "Система не сообщила скорость памяти. Испытайте её, и место определится по замеру."
}

func rateDisk(c *market.Catalog, spec market.DriveSpec, known bool, t *trial.Result, cached bool) (*Rating, string) {
	measured := hw.None
	if t != nil {
		measured = hw.Num(math.Sqrt(float64(t.Disk.SeqRead) * float64(t.Disk.SeqWrite)))
	}
	const unit = "МБ/с"
	if known {
		return rate(c, market.Storage, spec.Score(), unit, "spec", "Паспортные скорости чтения и записи", measured), ""
	}
	if measured.Known() {
		return rate(c, market.Storage, float64(measured), unit, "measured", "Собственный замер чтения и записи: паспорта этой модели в каталоге нет", measured), ""
	}
	if cached {
		return nil, "Паспорта этой модели в каталоге нет, а замер прошёл через кэш системы и завышен: определить по нему место нельзя."
	}
	return nil, "Паспорта этой модели в каталоге нет. Испытайте накопитель, и место определится по замеру."
}

func rateBattery(c *market.Catalog, design hw.Num) (*Rating, string) {
	if !design.Known() {
		return nil, "Аккумулятор не сообщил заводскую ёмкость."
	}
	return rate(c, market.Battery, float64(design), "Вт·ч", "spec", "Заводская ёмкость", hw.None), ""
}

func rateSystem(c *market.Catalog, perf map[market.Kind]float64) (*Rating, string) {
	idx, ok := c.SystemIndex(perf)
	if !ok {
		return nil, "Сначала нужно определить место процессора."
	}
	r := rate(c, market.System, idx, "", "catalog", "Производительность процессора, видеоядра, памяти и накопителя вместе. Сравнение идёт с настоящими компьютерами, на которых запускали Blender", hw.None)
	if r != nil && c.File.SystemCount > 0 {
		r.Count = c.File.SystemCount // в каталоге лежат только квантили
	}
	return r, ""
}
