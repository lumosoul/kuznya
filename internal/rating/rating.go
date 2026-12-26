// Package rating определяет класс и редкость предмета.
//
// Единственный вход — уровень производительности и распределение
// производительности аналогов на рынке. Пакет намеренно ничего не знает об
// износе, температуре, наработке и других признаках состояния: он не
// импортирует пакет condition, и это проверяется тестом архитектуры.
package rating

import (
	"math"
	"sort"
)

// Rarity — редкость: какую долю моделей рынка обходит предмет.
type Rarity string

const (
	Common    Rarity = "common"
	Uncommon  Rarity = "uncommon"
	Rare      Rarity = "rare"
	Epic      Rarity = "epic"
	Legendary Rarity = "legendary"
	Mythic    Rarity = "mythic"
)

// Class — класс: насколько предмет мощнее или слабее типичного аналога.
type Class string

const (
	ClassS Class = "S"
	ClassA Class = "A"
	ClassB Class = "B"
	ClassC Class = "C"
	ClassD Class = "D"
	ClassE Class = "E"
	ClassF Class = "F"
)

// RarityStep описывает порог редкости по доле более слабых моделей рынка.
type RarityStep struct {
	Rarity Rarity  `json:"id"`
	Name   string  `json:"name"`
	From   float64 `json:"from"`
}

// RaritySteps — пороги от низшего к высшему.
var RaritySteps = []RarityStep{
	{Common, "Обычный", 0},
	{Uncommon, "Необычный", 0.40},
	{Rare, "Редкий", 0.65},
	{Epic, "Эпический", 0.85},
	{Legendary, "Легендарный", 0.95},
	{Mythic, "Мифический", 0.99},
}

// ClassStep описывает порог класса по положению на логарифмической шкале:
// 0 — медиана рынка, +1 — верх рынка, −1 — низ рынка.
type ClassStep struct {
	Class Class   `json:"id"`
	From  float64 `json:"from"`
}

// ClassSteps — пороги от низшего к высшему.
var ClassSteps = []ClassStep{
	{ClassF, math.Inf(-1)},
	{ClassE, -0.66},
	{ClassD, -0.33},
	{ClassC, 0},
	{ClassB, 0.25},
	{ClassA, 0.50},
	{ClassS, 0.75},
}

// Market — распределение производительности всех известных аналогов.
type Market struct {
	scores []float64 // по возрастанию
	median float64
	top    float64
	bottom float64
}

// NewMarket строит распределение. Значения ≤ 0, NaN и бесконечности
// отбрасываются: у работающего изделия производительность положительна.
func NewMarket(scores []float64) *Market {
	s := make([]float64, 0, len(scores))
	for _, v := range scores {
		if v > 0 && !math.IsInf(v, 0) && !math.IsNaN(v) {
			s = append(s, v)
		}
	}
	sort.Float64s(s)
	m := &Market{scores: s}
	if len(s) > 0 {
		m.median = m.Quantile(0.5)
		// Крайние полпроцента не задают шкалу: одиночный рекордсмен не
		// должен сдвигать классы всех остальных.
		m.top = m.Quantile(0.995)
		m.bottom = m.Quantile(0.005)
	}
	return m
}

// Len возвращает число моделей в распределении.
func (m *Market) Len() int { return len(m.scores) }

// Median возвращает производительность типичного аналога.
func (m *Market) Median() float64 { return m.median }

// Top возвращает уровень верха рынка (квантиль 99,5 %).
func (m *Market) Top() float64 { return m.top }

// Bottom возвращает уровень низа рынка (квантиль 0,5 %).
func (m *Market) Bottom() float64 { return m.bottom }

// Quantile возвращает производительность, ниже которой лежит доля q рынка.
func (m *Market) Quantile(q float64) float64 {
	n := len(m.scores)
	if n == 0 {
		return math.NaN()
	}
	q = min(max(q, 0), 1)
	pos := q * float64(n-1)
	i := int(math.Floor(pos))
	if i >= n-1 {
		return m.scores[n-1]
	}
	f := pos - float64(i)
	return m.scores[i]*(1-f) + m.scores[i+1]*f
}

// Percentile возвращает долю моделей слабее perf. Модели с точно такой же
// производительностью учитываются наполовину (средний ранг).
func (m *Market) Percentile(perf float64) float64 {
	n := len(m.scores)
	if n == 0 {
		return math.NaN()
	}
	lo := sort.SearchFloat64s(m.scores, perf)
	hi := sort.Search(n, func(i int) bool { return m.scores[i] > perf })
	return (float64(lo) + float64(hi-lo)/2) / float64(n)
}

// Rating — объективная оценка предмета относительно рынка.
type Rating struct {
	Perf        float64 `json:"perf"`
	Percentile  float64 `json:"percentile"`
	Rarity      Rarity  `json:"rarity"`
	RarityName  string  `json:"rarityName"`
	Class       Class   `json:"class"`
	Position    float64 `json:"position"`    // место на шкале классов, −1…+1
	TimesMedian float64 `json:"timesMedian"` // во сколько раз мощнее типичного аналога
}

// Rate оценивает уровень производительности. Функция чистая: одинаковая
// производительность на одном рынке всегда даёт одинаковые класс и редкость.
func (m *Market) Rate(perf float64) (Rating, bool) {
	if m == nil || len(m.scores) == 0 || !(perf > 0) || math.IsInf(perf, 0) {
		return Rating{}, false
	}
	r := Rating{Perf: perf, Percentile: m.Percentile(perf), TimesMedian: perf / m.median}
	for _, s := range RaritySteps {
		if r.Percentile >= s.From {
			r.Rarity, r.RarityName = s.Rarity, s.Name
		}
	}
	r.Position = m.position(perf)
	for _, s := range ClassSteps {
		if r.Position >= s.From {
			r.Class = s.Class
		}
	}
	return r, true
}

// position переводит производительность в место на логарифмической шкале:
// медиана рынка — 0, верх — +1, низ — −1.
func (m *Market) position(perf float64) float64 {
	d := math.Log(perf / m.median)
	span := math.Log(m.top / m.median)
	if d < 0 {
		span = math.Log(m.median / m.bottom)
	}
	if !(span > 0) {
		return 0
	}
	return min(max(d/span, -1), 1)
}

// Density возвращает сглаженную гистограмму рынка по логарифму
// производительности для графика «место на рынке». Значения нормированы на
// максимум.
func (m *Market) Density(bins int) (lo, hi float64, dens []float64) {
	n := len(m.scores)
	if n < 2 || bins < 2 {
		return 0, 0, nil
	}
	lo, hi = m.scores[0], m.scores[n-1]
	if lo == hi {
		return lo, hi, nil
	}
	span := math.Log(hi / lo)
	raw := make([]float64, bins)
	for _, v := range m.scores {
		i := int(math.Log(v/lo) / span * float64(bins))
		raw[min(max(i, 0), bins-1)]++
	}
	dens = make([]float64, bins)
	peak := 0.0
	const r = 2
	for i := range raw {
		sum, w := 0.0, 0.0
		for k := -r; k <= r; k++ {
			if j := i + k; j >= 0 && j < bins {
				c := float64(r + 1 - abs(k))
				sum += raw[j] * c
				w += c
			}
		}
		dens[i] = sum / w
		peak = max(peak, dens[i])
	}
	for i := range dens {
		dens[i] /= peak
	}
	return lo, hi, dens
}

func abs(x int) int {
	if x < 0 {
		return -x
	}
	return x
}
