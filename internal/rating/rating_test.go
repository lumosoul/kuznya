package rating

import (
	"math"
	"math/rand/v2"
	"testing"
)

func market(n int) *Market {
	r := rand.New(rand.NewPCG(1, 2))
	s := make([]float64, n)
	for i := range s {
		s[i] = 100 * math.Exp(r.NormFloat64())
	}
	return NewMarket(s)
}

// Больше производительность — не ниже ни редкость, ни класс.
func TestMonotone(t *testing.T) {
	m := market(2000)
	order := map[Rarity]int{}
	for i, s := range RaritySteps {
		order[s.Rarity] = i
	}
	class := map[Class]int{}
	for i, s := range ClassSteps {
		class[s.Class] = i
	}
	prev, _ := m.Rate(m.Quantile(0) / 2)
	for p := m.Quantile(0) / 2; p < m.Quantile(1)*2; p *= 1.01 {
		r, ok := m.Rate(p)
		if !ok {
			t.Fatalf("%v не оценено", p)
		}
		if order[r.Rarity] < order[prev.Rarity] || class[r.Class] < class[prev.Class] || r.Percentile < prev.Percentile {
			t.Fatalf("при %v оценка упала: %+v → %+v", p, prev, r)
		}
		prev = r
	}
	if prev.Rarity != Mythic || prev.Class != ClassS {
		t.Errorf("вершина рынка: %+v", prev)
	}
}

// Доли рынка в каждой редкости соответствуют объявленным порогам.
func TestRarityShares(t *testing.T) {
	r := rand.New(rand.NewPCG(3, 4))
	s := make([]float64, 10000)
	for i := range s {
		s[i] = 1 + r.Float64()*1000
	}
	m := NewMarket(s)
	count := map[Rarity]int{}
	for _, v := range s {
		x, _ := m.Rate(v)
		count[x.Rarity]++
	}
	want := map[Rarity]float64{Common: .40, Uncommon: .25, Rare: .20, Epic: .10, Legendary: .04, Mythic: .01}
	for k, w := range want {
		if got := float64(count[k]) / float64(len(s)); math.Abs(got-w) > 0.002 {
			t.Errorf("%s: %.3f рынка вместо %.2f", k, got, w)
		}
	}
}

func TestClassAnchors(t *testing.T) {
	m := market(5000)
	for _, c := range []struct {
		perf float64
		want Class
	}{{m.Median(), ClassC}, {m.Median() * 0.999, ClassD}, {m.Top(), ClassS}, {m.Bottom(), ClassF}} {
		if r, _ := m.Rate(c.perf); r.Class != c.want {
			t.Errorf("%.1f: класс %s, ожидался %s", c.perf, r.Class, c.want)
		}
	}
	if r, _ := m.Rate(m.Median()); math.Abs(r.TimesMedian-1) > 1e-9 || math.Abs(r.Percentile-0.5) > 0.001 {
		t.Errorf("медиана: %+v", r)
	}
}

// Одна сборка-рекордсмен не сдвигает классы остальных.
func TestOutlierDoesNotMoveClasses(t *testing.T) {
	s := make([]float64, 1000)
	for i := range s {
		s[i] = 100 + float64(i)
	}
	a, b := NewMarket(s), NewMarket(append(append([]float64{}, s...), 1e9))
	for _, p := range []float64{150, 500, 700, 900} {
		x, _ := a.Rate(p)
		y, _ := b.Rate(p)
		if x.Class != y.Class || x.Rarity != y.Rarity {
			t.Errorf("%v: %s/%s → %s/%s", p, x.Class, x.Rarity, y.Class, y.Rarity)
		}
	}
}

func TestBadInput(t *testing.T) {
	m := market(100)
	for _, p := range []float64{0, -1, math.NaN(), math.Inf(1)} {
		if _, ok := m.Rate(p); ok {
			t.Errorf("%v получило оценку", p)
		}
	}
	if _, ok := NewMarket(nil).Rate(5); ok {
		t.Error("оценка без рынка")
	}
	if n := NewMarket([]float64{1, 0, -3, math.NaN(), math.Inf(1), 2}).Len(); n != 2 {
		t.Errorf("учтено %d моделей вместо 2", n)
	}
	one := NewMarket([]float64{5, 5, 5})
	if r, ok := one.Rate(5); !ok || r.Class != ClassC || r.Percentile != 0.5 {
		t.Errorf("рынок из одинаковых моделей: %+v", r)
	}
}

func TestDensity(t *testing.T) {
	m := market(3000)
	lo, hi, d := m.Density(64)
	if lo != m.Quantile(0) || hi != m.Quantile(1) || len(d) != 64 {
		t.Fatalf("%v %v %d", lo, hi, len(d))
	}
	peak, at := 0.0, 0
	for i, v := range d {
		if v < 0 || v > 1 {
			t.Fatalf("плотность %v вне 0…1", v)
		}
		if v > peak {
			peak, at = v, i
		}
	}
	// У логнормального рынка вершина у медианы.
	mid := int(math.Log(m.Median()/lo) / math.Log(hi/lo) * 64)
	if peak != 1 || at < mid-6 || at > mid+6 {
		t.Errorf("вершина %v в столбце %d, медиана в %d", peak, at, mid)
	}
}
