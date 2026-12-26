// Package condition определяет состояние (степень износа) предмета.
//
// Единственный вход — показатели конкретного экземпляра и их заводские
// значения. Пакет намеренно ничего не знает о рынке, классе и редкости: он не
// импортирует пакет rating, и это проверяется тестом архитектуры.
package condition

import (
	"math"
)

// Direction — какое отклонение от эталона считается ухудшением.
type Direction string

const (
	HigherBetter Direction = "higher" // эталон — нижняя граница нормы (частота, ёмкость)
	LowerBetter  Direction = "lower"  // эталон — верхняя граница нормы (задержка)
	MustBeZero   Direction = "zero"   // в эталоне ноль, любое другое значение — неисправность
)

// Gauge — один показатель: заводское значение против текущего.
type Gauge struct {
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	Unit      string    `json:"unit"`
	Factory   float64   `json:"factory"`
	Current   float64   `json:"current"`
	Tolerance float64   `json:"tolerance"` // заводской допуск, доля от эталона
	Direction Direction `json:"direction"`
	Source    string    `json:"source"`         // откуда взяты числа
	Note      string    `json:"note,omitempty"` // что это значит для владельца
	// Fault — что ставить в процентах, если нулевой показатель нарушен.
	// 0 означает «предмет сломан».
	Fault float64 `json:"fault,omitempty"`
	// Spent — это расходуемый ресурс. Когда он кончился, деталь ещё работает,
	// поэтому ниже «ветхой» он её не опускает: сломанной она не стала.
	Spent bool `json:"spent,omitempty"`
}

// Reading — показатель вместе с вычисленной долей от эталона.
type Reading struct {
	Gauge
	Percent float64 `json:"percent"` // 0…100: насколько показатель близок к эталону
	InSpec  bool    `json:"inSpec"`  // укладывается в заводской допуск
}

// Grade — словесная ступень состояния.
type Grade string

const (
	Factory Grade = "factory"
	Solid   Grade = "solid"
	Worn    Grade = "worn"
	Rough   Grade = "rough"
	Failing Grade = "failing"
	Broken  Grade = "broken"
)

// GradeStep описывает порог ступени по проценту от эталона.
type GradeStep struct {
	Grade Grade   `json:"id"`
	Name  string  `json:"name"`
	From  float64 `json:"from"`
}

// GradeSteps — пороги от худшего к лучшему.
var GradeSteps = []GradeStep{
	{Broken, "Сломанное", 0},
	{Failing, "Ветхое", 20},
	{Rough, "Изношенное", 40},
	{Worn, "Потёртое", 60},
	{Solid, "Крепкое", 80},
	{Factory, "Заводское", 95},
}

// Result — состояние предмета.
type Result struct {
	Known     bool      `json:"known"`
	Percent   float64   `json:"percent"`
	Grade     Grade     `json:"grade"`
	GradeName string    `json:"gradeName"`
	Readings  []Reading `json:"readings"`
	Weakest   string    `json:"weakest,omitempty"` // ID показателя, который определил итог
}

// GradeFor возвращает ступень для процента состояния. Процент сначала
// округляется, как на экране: «80 %» и «потёртое» рядом выглядели бы ошибкой.
func GradeFor(percent float64) GradeStep {
	percent = math.Round(percent)
	g := GradeSteps[0]
	for _, s := range GradeSteps {
		if percent >= s.From {
			g = s
		}
	}
	return g
}

// step — ступень, до которой предмет опускает один показатель.
func (r Reading) step() GradeStep {
	s := GradeFor(r.Percent)
	if r.Spent && s.Grade == Broken {
		return GradeSteps[1]
	}
	return s
}

// Read сравнивает один показатель с эталоном.
func Read(g Gauge) (Reading, bool) {
	if math.IsNaN(g.Current) || math.IsNaN(g.Factory) || math.IsInf(g.Current, 0) || math.IsInf(g.Factory, 0) {
		return Reading{}, false
	}
	r := Reading{Gauge: g}
	switch g.Direction {
	case MustBeZero:
		if g.Current <= 0 {
			r.Percent, r.InSpec = 100, true
		} else {
			r.Percent = clamp(g.Fault, 0, 100)
		}
		return r, true
	case LowerBetter:
		if g.Factory <= 0 || g.Current <= 0 {
			return Reading{}, false
		}
		limit := g.Factory * (1 + g.Tolerance)
		r.InSpec = g.Current <= limit
		r.Percent = clamp(100*limit/g.Current, 0, 100)
		return r, true
	default:
		limit := g.Factory * (1 - g.Tolerance)
		if limit <= 0 {
			return Reading{}, false
		}
		r.InSpec = g.Current >= limit
		r.Percent = clamp(100*g.Current/limit, 0, 100)
		return r, true
	}
}

// Assess оценивает предмет. Состояние равно худшему из показателей: изделие
// изношено настолько, насколько изношена самая слабая его часть.
func Assess(gauges []Gauge) Result {
	res := Result{Readings: []Reading{}}
	res.Percent = 100
	s := GradeSteps[len(GradeSteps)-1]
	for _, g := range gauges {
		r, ok := Read(g)
		if !ok {
			continue
		}
		res.Readings = append(res.Readings, r)
		if !res.Known || r.Percent < res.Percent {
			res.Percent, res.Weakest = r.Percent, r.ID
		}
		if x := r.step(); x.From < s.From {
			s = x
		}
		res.Known = true
	}
	if !res.Known {
		return Result{Readings: []Reading{}}
	}
	res.Grade, res.GradeName = s.Grade, s.Name
	return res
}

// Whole сводит состояния компонентов в состояние устройства средним
// гармоническим: слабая часть тянет вниз сильнее, чем крепкие вытягивают
// вверх, но одна изношенная батарея не объявляет весь компьютер негодным.
func Whole(parts []Result) Result {
	sum, n := 0.0, 0
	for _, p := range parts {
		if !p.Known {
			continue
		}
		v := max(p.Percent, 1)
		if p.Grade == Failing {
			// Ресурс кончился, а деталь работает: компьютер из-за неё не сломан.
			v = max(v, GradeSteps[1].From)
		}
		sum += 1 / v
		n++
	}
	if n == 0 {
		return Result{Readings: []Reading{}}
	}
	res := Result{Known: true, Percent: float64(n) / sum, Readings: []Reading{}}
	s := GradeFor(res.Percent)
	res.Grade, res.GradeName = s.Grade, s.Name
	return res
}

func clamp(v, lo, hi float64) float64 { return min(max(v, lo), hi) }
