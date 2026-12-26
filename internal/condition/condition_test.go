package condition

import (
	"math"
	"testing"
)

func higher(factory, current, tol float64) Gauge {
	return Gauge{ID: "g", Factory: factory, Current: current, Tolerance: tol, Direction: HigherBetter}
}

func TestRead(t *testing.T) {
	for name, c := range map[string]struct {
		g    Gauge
		want float64
		spec bool
	}{
		"как с завода":          {higher(100, 100, 0), 100, true},
		"лучше завода":          {higher(100, 130, 0), 100, true},
		"ёмкость 74,4 %":        {higher(59.4, 44.2, 0), 74.41, false},
		"внутри допуска":        {higher(100, 97, 0.03), 100, true},
		"за допуском":           {higher(100, 48.5, 0.03), 50, false},
		"ничего не осталось":    {higher(100, 0, 0), 0, false},
		"задержка в норме":      {Gauge{Factory: 100, Current: 90, Direction: LowerBetter}, 100, true},
		"задержка вдвое больше": {Gauge{Factory: 100, Current: 200, Direction: LowerBetter}, 50, false},
		"ноль ошибок":           {Gauge{Direction: MustBeZero}, 100, true},
		"ошибка":                {Gauge{Current: 1, Direction: MustBeZero}, 0, false},
		"ошибка с ограничением": {Gauge{Current: 1, Direction: MustBeZero, Fault: 45}, 45, false},
	} {
		r, ok := Read(c.g)
		if !ok || math.Abs(r.Percent-c.want) > 0.01 || r.InSpec != c.spec {
			t.Errorf("%s: %.2f %v (принято: %v), ожидалось %.2f %v", name, r.Percent, r.InSpec, ok, c.want, c.spec)
		}
	}
}

func TestUnknownIsSkipped(t *testing.T) {
	nan := math.NaN()
	for name, g := range map[string]Gauge{
		"нет замера": higher(100, nan, 0), "нет эталона": higher(nan, 50, 0), "эталон ноль": higher(0, 50, 0), "бесконечность": higher(100, math.Inf(1), 0),
	} {
		if _, ok := Read(g); ok {
			t.Errorf("%s: показатель принят", name)
		}
	}
	if r := Assess([]Gauge{higher(100, nan, 0)}); r.Known || r.Percent != 0 || r.Grade != "" {
		t.Errorf("без данных состояние известно: %+v", r)
	}
}

// Предмет изношен настолько, насколько изношен худший показатель.
func TestAssessTakesWorst(t *testing.T) {
	a, b, c := higher(100, 90, 0), higher(100, 62, 0), higher(100, 100, 0)
	a.ID, b.ID, c.ID = "a", "b", "c"
	r := Assess([]Gauge{a, b, c})
	if r.Percent != 62 || r.Weakest != "b" || r.Grade != Worn || len(r.Readings) != 3 {
		t.Errorf("%+v", r)
	}
}

func TestGrades(t *testing.T) {
	// Ступень соответствует проценту на экране, а он округлён.
	for p, want := range map[float64]Grade{100: Factory, 94.6: Factory, 94.4: Solid, 79.7: Solid, 79.4: Worn, 60: Worn, 59.4: Rough, 40: Rough, 20: Failing, 19.4: Broken, 0: Broken} {
		if g := GradeFor(p); g.Grade != want {
			t.Errorf("%v %%: %s вместо %s", p, g.Grade, want)
		}
	}
}

// Выработанный ресурс — не поломка: SSD с нулевым остатком ещё работает.
func TestSpentIsNotBroken(t *testing.T) {
	life, bad := higher(100, 0, 0), Gauge{ID: "bad", Current: 1, Direction: MustBeZero}
	life.Spent = true
	r := Assess([]Gauge{life})
	if r.Percent != 0 || r.Grade != Failing {
		t.Errorf("ресурс исчерпан: %+v", r)
	}
	if r := Assess([]Gauge{life, bad}); r.Grade != Broken {
		t.Errorf("с настоящей поломкой: %+v", r)
	}
	if r := Assess([]Gauge{higher(100, 0, 0)}); r.Grade != Broken {
		t.Errorf("обычный показатель: %+v", r)
	}
	fresh := Result{Known: true, Percent: 100, Grade: Factory}
	if w := Whole([]Result{fresh, fresh, fresh, r}); math.Abs(w.Percent-50) > 0.01 || w.Grade != Rough {
		t.Errorf("компьютер с выработанным накопителем: %+v", w)
	}
}

func TestWhole(t *testing.T) {
	part := func(p float64) Result { return Result{Known: true, Percent: p} }
	near := func(name string, got, want float64) {
		if math.Abs(got-want) > 0.05 {
			t.Errorf("%s: %.2f вместо %.2f", name, got, want)
		}
	}
	near("все новые", Whole([]Result{part(100), part(100)}).Percent, 100)
	near("гармоническое среднее", Whole([]Result{part(100), part(50)}).Percent, 66.67)
	near("неизвестные не учитываются", Whole([]Result{part(80), {}}).Percent, 80)
	if Whole([]Result{{}, {}}).Known {
		t.Error("состояние из ничего")
	}
	// Сломанная деталь тянет вниз сильнее, чем в обычном среднем, но не до нуля.
	r := Whole([]Result{part(100), part(100), part(100), part(0)})
	if r.Percent > 10 || r.Percent <= 0 {
		t.Errorf("со сломанной деталью: %.1f", r.Percent)
	}
}
