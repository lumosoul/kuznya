// Package market хранит каталог рынка: производительность всех известных
// моделей процессоров и видеоядер, распределения памяти, накопителей, батарей
// и целых компьютеров, а также заводские характеристики.
//
// Каталог собирается командой cmd/marketbuild из открытых источников и
// встраивается в программу, поэтому оценка не требует сети.
package market

import (
	"bytes"
	"compress/gzip"
	_ "embed"
	"encoding/json"
	"fmt"
	"math"
	"regexp"
	"sort"
	"strings"
	"sync"

	"kuznya/internal/rating"
)

//go:embed data/market.json.gz
var embedded []byte

// Kind — вид предмета.
type Kind string

const (
	CPU     Kind = "cpu"
	GPU     Kind = "gpu"
	RAM     Kind = "ram"
	Storage Kind = "storage"
	Battery Kind = "battery"
	System  Kind = "system"
)

// Source — источник данных каталога.
type Source struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	URL     string `json:"url"`
	License string `json:"license"`
	Date    string `json:"date"`
	Records int    `json:"records"`
	Use     string `json:"use"`
}

// Model — модель с измеренной производительностью.
type Model struct {
	Name  string  `json:"n"`
	Score float64 `json:"s"`
	Runs  int     `json:"r"`
	// Alias — запись для поиска, которая не считается отдельной моделью
	// рынка: сводное имя или двухпроцессорная сборка.
	Alias bool `json:"a,omitempty"`
}

// Bucket — группа моделей с одинаковой производительностью.
type Bucket struct {
	Value float64 `json:"v"`
	Count int     `json:"c"`
}

// CPUSpec — заводские характеристики процессора.
type CPUSpec struct {
	Name  string  `json:"n"`
	Base  float64 `json:"b,omitempty"` // ГГц
	Boost float64 `json:"t,omitempty"` // ГГц
	TDP   float64 `json:"w,omitempty"` // Вт
}

// DriveSpec — заводские характеристики накопителя.
type DriveSpec struct {
	Class    string  `json:"k"`
	Brand    string  `json:"b"`
	Family   string  `json:"f"`
	Model    string  `json:"m,omitempty"` // номер модели, если известен
	Capacity float64 `json:"g"`           // ГБ
	Read     float64 `json:"r"`           // МБ/с
	Write    float64 `json:"w"`           // МБ/с
	TBW      float64 `json:"t,omitempty"` // ТБ
	RPM      int     `json:"p,omitempty"`
	Loads    float64 `json:"l,omitempty"` // сколько парковок головок выдерживает жёсткий диск
	Source   string  `json:"u"`
}

// File — содержимое каталога.
type File struct {
	Built       string      `json:"built"`
	Reference   string      `json:"reference"` // версия Blender, в шкале которой даны очки
	Sources     []Source    `json:"sources"`
	CPU         []Model     `json:"cpu"`
	GPU         []Model     `json:"gpu"`
	RAM         []Bucket    `json:"ram"`     // ГБ/с
	Storage     []Bucket    `json:"storage"` // МБ/с
	Battery     []Bucket    `json:"battery"` // Вт·ч
	System      []float64   `json:"system"`  // квантили индекса компьютера
	SystemCount int         `json:"systemCount"`
	CPUSpecs    []CPUSpec   `json:"cpuSpecs"`
	DriveSpecs  []DriveSpec `json:"driveSpecs"`
}

// Catalog — каталог, готовый к поиску.
type Catalog struct {
	File    File
	markets map[Kind]*rating.Market
	cpu     map[string]Model
	gpu     map[string]Model
	specs   map[string]CPUSpec
}

// Default возвращает встроенный каталог.
var Default = sync.OnceValue(func() *Catalog {
	c, err := Load(embedded)
	if err != nil {
		panic("встроенный каталог повреждён: " + err.Error())
	}
	return c
})

// Load читает каталог из сжатого JSON.
func Load(gz []byte) (*Catalog, error) {
	zr, err := gzip.NewReader(bytes.NewReader(gz))
	if err != nil {
		return nil, fmt.Errorf("распаковка каталога: %w", err)
	}
	var f File
	if err := json.NewDecoder(zr).Decode(&f); err != nil {
		return nil, fmt.Errorf("разбор каталога: %w", err)
	}
	return New(f), nil
}

// New строит каталог из данных.
func New(f File) *Catalog {
	c := &Catalog{File: f, markets: map[Kind]*rating.Market{}, cpu: map[string]Model{}, gpu: map[string]Model{}, specs: map[string]CPUSpec{}}
	models := func(ms []Model, idx map[string]Model) *rating.Market {
		var s []float64
		for _, m := range ms {
			idx[key(m.Name)] = m
			if !m.Alias {
				s = append(s, m.Score)
			}
		}
		return rating.NewMarket(s)
	}
	buckets := func(bs []Bucket) *rating.Market {
		var s []float64
		for _, b := range bs {
			for range b.Count {
				s = append(s, b.Value)
			}
		}
		return rating.NewMarket(s)
	}
	c.markets[CPU] = models(f.CPU, c.cpu)
	c.markets[GPU] = models(f.GPU, c.gpu)
	c.markets[RAM] = buckets(f.RAM)
	c.markets[Storage] = buckets(f.Storage)
	c.markets[Battery] = buckets(f.Battery)
	c.markets[System] = rating.NewMarket(f.System)
	for _, s := range f.CPUSpecs {
		c.specs[key(s.Name)] = s
	}
	return c
}

// Market возвращает распределение для вида предмета.
func (c *Catalog) Market(k Kind) *rating.Market { return c.markets[k] }

// FindCPU ищет процессор по имени, которое сообщает система.
func (c *Catalog) FindCPU(raw string, sockets int) (Model, bool) {
	name := CPUName(raw)
	if sockets > 1 {
		if m, ok := c.cpu[key(fmt.Sprintf("%dx %s", sockets, name))]; ok {
			return m, true
		}
		return Model{}, false
	}
	m, ok := c.cpu[key(name)]
	return m, ok
}

// CPUSpec возвращает заводские частоты процессора, если они известны.
func (c *Catalog) CPUSpec(raw string) (CPUSpec, bool) {
	s, ok := c.specs[key(CPUName(raw))]
	return s, ok
}

var reAppleCores = regexp.MustCompile(`(?i)^apple (m\d+(?: (?:pro|max|ultra))?|a\d+(?: pro)?)$`)

// FindGPU ищет видеоядро. cpu нужен встроенным ядрам с общим именем, cores —
// чипам Apple, где одна модель выпускается с разным числом ядер.
func (c *Catalog) FindGPU(raw, cpu string, cores int) (Model, bool) {
	name := GPUName(raw)
	if name == "" {
		return Model{}, false
	}
	if m := reAppleCores.FindStringSubmatch(name); m != nil {
		if cores > 0 {
			if g, ok := c.gpu[key(fmt.Sprintf("%s (GPU - %d cores)", name, cores))]; ok {
				return g, true
			}
		}
		// Число ядер неизвестно: берём младший вариант, чтобы не завысить.
		best, found := Model{}, false
		for k, g := range c.gpu {
			if strings.HasPrefix(k, key(name)+" (gpu - ") && (!found || g.Score < best.Score) {
				best, found = g, true
			}
		}
		return best, found
	}
	if GenericGPU(name) {
		if m, ok := c.gpu[CoupledGPUKey(name, CPUName(cpu))]; ok {
			return m, true
		}
		return Model{}, false
	}
	cands := GPUCandidates(name)
	if len(cands) > 1 {
		// Одна запись PCI на несколько моделей. Если они заметно отличаются,
		// угадывать нельзя: пусть решает замер.
		var got []Model
		for _, n := range cands {
			if m, ok := c.lookupGPU(n); ok {
				got = append(got, m)
			}
		}
		if len(got) == 0 {
			return Model{}, false
		}
		sort.Slice(got, func(i, j int) bool { return got[i].Score < got[j].Score })
		if got[len(got)-1].Score/got[0].Score > 1.25 {
			return Model{}, false
		}
		return got[0], true
	}
	return c.lookupGPU(name)
}

func (c *Catalog) lookupGPU(name string) (Model, bool) {
	k := key(name)
	if m, ok := c.gpu[k]; ok {
		return m, true
	}
	// Мобильные карты до RTX 30 драйвер называл так же, как настольные.
	if s, ok := strings.CutSuffix(k, " laptop"); ok {
		if m, ok := c.gpu[s]; ok {
			return m, true
		}
	}
	// Объём памяти в имени пишут не все источники.
	if s := reTrailGB.ReplaceAllString(k, ""); s != k {
		if m, ok := c.gpu[s]; ok {
			return m, true
		}
	}
	return Model{}, false
}

var reTrailGB = regexp.MustCompile(`(?i)\s+\d+gb\b`)

// Веса компонентов в индексе компьютера. Расчёты и графика определяют
// производительность, память и накопитель её ограничивают.
// Порядок постоянный: от порядка сложения зависит последний знак суммы, а
// одинаковые компьютеры должны получать в точности одинаковый индекс.
var systemWeights = []struct {
	kind   Kind
	weight float64
}{{CPU, 0.35}, {GPU, 0.35}, {RAM, 0.15}, {Storage, 0.15}}

// SystemIndex сводит производительность компонентов в индекс компьютера:
// взвешенное среднее геометрическое отношений к медиане своего рынка.
// Отсутствующие компоненты не учитываются, веса остальных пересчитываются.
func (c *Catalog) SystemIndex(perf map[Kind]float64) (float64, bool) {
	sum, w := 0.0, 0.0
	for _, x := range systemWeights {
		p, ok := perf[x.kind]
		m := c.markets[x.kind]
		if !ok || !(p > 0) || m == nil || m.Len() == 0 {
			continue
		}
		sum += x.weight * math.Log(p/m.Median())
		w += x.weight
	}
	// Без процессора индекс не имеет смысла.
	if w == 0 || !(perf[CPU] > 0) {
		return 0, false
	}
	return math.Exp(sum / w), true
}
