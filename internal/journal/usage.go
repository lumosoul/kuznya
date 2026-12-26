package journal

import (
	"time"

	"kuznya/internal/hw"
)

// Usage — сводка о том, как используют компьютер.
type Usage struct {
	Since    time.Time    `json:"since"` // начало доступной истории включений
	Sessions int          `json:"sessions"`
	Boots    int          `json:"boots"` // из них включений, а не пробуждений
	Crashes  int          `json:"crashes"`
	Hours    float64      `json:"hours"` // всего часов работы
	PerDay   hw.Num       `json:"perDay"`
	Longest  float64      `json:"longest"` // самый долгий сеанс, ч
	Current  float64      `json:"current"` // текущий сеанс, ч
	Days     []Day        `json:"days"`    // по дням, от старых к новым
	Clock    [7][24]Cells `json:"clock"`   // когда компьютер включён: день недели × час
}

// Day — один день работы.
type Day struct {
	Date   string  `json:"date"`
	Hours  float64 `json:"hours"`
	Load   Stat    `json:"load"`
	Temp   Stat    `json:"temp"`
	Read   float64 `json:"rd"`
	Wrote  float64 `json:"wr"`
	Active float64 `json:"active"` // часов с заметной нагрузкой
}

// Cells — доля часа, в среднем занятая работой.
type Cells float64

// Summarize сводит сеансы из журналов системы и собственные наблюдения.
func Summarize(ss []hw.Session, hours []Hour, now time.Time, days int) Usage {
	u := Usage{PerDay: hw.None, Days: []Day{}}
	loc := now.Location()
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, loc)
	first := today.AddDate(0, 0, 1-days)
	index := map[string]int{}
	for d := first; !d.After(today); d = d.AddDate(0, 0, 1) {
		index[d.Format(time.DateOnly)] = len(u.Days)
		u.Days = append(u.Days, Day{Date: d.Format(time.DateOnly), Load: emptyStat(), Temp: emptyStat()})
	}
	var clock [7][24]float64
	for _, s := range ss {
		if u.Since.IsZero() || s.Start.Before(u.Since) {
			u.Since = s.Start
		}
		u.Sessions++
		if !s.Wake {
			u.Boots++
		}
		if s.Crash {
			u.Crashes++
		}
		h := s.Duration().Hours()
		u.Hours += h
		u.Longest = max(u.Longest, h)
		// Сеанс через полночь делится между днями, а внутри дня — по часам.
		for t := s.Start.In(loc); t.Before(s.End); {
			next := time.Date(t.Year(), t.Month(), t.Day(), t.Hour(), 0, 0, 0, loc).Add(time.Hour)
			if next.After(s.End) {
				next = s.End
			}
			d := next.Sub(t).Hours()
			if i, ok := index[t.Format(time.DateOnly)]; ok {
				u.Days[i].Hours += d
			}
			clock[(int(t.Weekday())+6)%7][t.Hour()] += d
			t = next.In(loc)
		}
	}
	if n := len(ss); n > 0 {
		u.Current = ss[n-1].Duration().Hours()
		if span := now.Sub(u.Since).Hours() / 24; span >= 1 {
			u.PerDay = hw.Num(u.Hours / span)
		}
		// Сколько раз каждый день недели встретился за время истории.
		weeks := [7]float64{}
		for d := u.Since.In(loc); !d.After(now); d = d.AddDate(0, 0, 1) {
			weeks[(int(d.Weekday())+6)%7]++
		}
		for w := range clock {
			for h := range clock[w] {
				u.Clock[w][h] = Cells(min(clock[w][h]/max(weeks[w], 1), 1))
			}
		}
	}
	for _, h := range hours {
		i, ok := index[h.Start.In(loc).Format(time.DateOnly)]
		if !ok {
			continue
		}
		d := &u.Days[i]
		d.Load.join(h.Load)
		d.Temp.join(h.Temp)
		d.Read += h.Read
		d.Wrote += h.Written
		d.Active += h.Active / 3600
	}
	return u
}

// Forecast — прогноз износа.
type Forecast struct {
	PerDay    hw.Num `json:"perDay"`    // записи в день, байт; для батареи — циклов
	YearsLeft hw.Num `json:"yearsLeft"` // на сколько лет хватит остатка
	Basis     string `json:"basis"`     // на чём основан
	// Rough — прогноз прикинут по счётчику наработки, а он у многих NVMe не
	// считает время простоя. Для предупреждений такой не годится.
	Rough bool `json:"rough,omitempty"`
}

// DiskForecast оценивает, на сколько лет хватит ресурса накопителя, если
// пользоваться им так же.
func DiskForecast(s hw.Smart, history []Wear, perDayHours hw.Num) Forecast {
	f := Forecast{PerDay: hw.None, YearsLeft: hw.None}
	if n := len(history); n > 1 {
		a, b := history[0], history[n-1]
		if d := b.Time.Sub(a.Time).Hours() / 24; d >= 7 && a.Written.Known() && b.Written.Known() && b.Written >= a.Written {
			f.PerDay = hw.Num(float64(b.Written-a.Written) / d)
			f.Basis = "по записи за последние дни наблюдений"
		}
	}
	// Наблюдений мало: берём всю жизнь накопителя и привычную
	// продолжительность работы в день.
	if !f.PerDay.Known() && s.Written.Known() && s.Hours.Or(0) > 100 && perDayHours.Or(0) > 0 {
		f.PerDay = hw.Num(float64(s.Written) / float64(s.Hours) * float64(perDayHours))
		f.Basis, f.Rough = "по средней записи за всю жизнь накопителя", true
	}
	used := 100 - s.LifeLeft.Or(100)
	if f.PerDay.Or(0) > 0 && used >= 1 && s.Written.Or(0) > 0 {
		perPercent := float64(s.Written) / used
		f.YearsLeft = hw.Num(float64(s.LifeLeft) * perPercent / float64(f.PerDay) / 365.25)
	}
	return f
}
