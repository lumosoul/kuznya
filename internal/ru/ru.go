// Package ru приводит числа к виду, принятому в русском тексте: запятая в
// дробях, неразрывные пробелы, правильные окончания.
package ru

import (
	"math"
	"strconv"
	"strings"
	"time"
)

// NB — неразрывный пробел: число не должно отрываться от единицы.
const NB = "\u00a0"

// Num форматирует число с заданным числом знаков после запятой.
func Num(v float64, digits int) string {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return "—"
	}
	s := strconv.FormatFloat(math.Abs(v), 'f', digits, 64)
	whole, frac, _ := strings.Cut(s, ".")
	// Разряды разделяются начиная с пяти цифр: 1234, но 12 345.
	if len(whole) > 4 {
		var b strings.Builder
		for i, c := range whole {
			if i > 0 && (len(whole)-i)%3 == 0 {
				b.WriteString(NB)
			}
			b.WriteRune(c)
		}
		whole = b.String()
	}
	if frac != "" {
		whole += "," + frac
	}
	if v < 0 && strings.Trim(whole, "0,") != "" {
		return "−" + whole
	}
	return whole
}

// Short форматирует число так, чтобы осталось около трёх значащих цифр.
func Short(v float64) string {
	switch a := math.Abs(v); {
	case a >= 100 || a == 0:
		return Num(v, 0)
	case a >= 10:
		return trim(Num(v, 1))
	default:
		return trim(Num(v, 2))
	}
}

func trim(s string) string {
	if !strings.Contains(s, ",") {
		return s
	}
	return strings.TrimRight(strings.TrimRight(s, "0"), ",")
}

// Unit соединяет число и единицу измерения.
func Unit(v float64, digits int, unit string) string {
	s := Num(v, digits)
	if s == "—" {
		return s
	}
	return s + NB + unit
}

// Plural выбирает форму слова: 1 час, 2 часа, 5 часов.
func Plural(n int64, one, few, many string) string {
	if n < 0 {
		n = -n
	}
	switch d, h := n%10, n%100; {
	case d == 1 && h != 11:
		return one
	case d >= 2 && d <= 4 && (h < 12 || h > 14):
		return few
	}
	return many
}

// Count — число со словом в нужной форме.
func Count(n int64, one, few, many string) string {
	return Num(float64(n), 0) + NB + Plural(n, one, few, many)
}

// Bytes — объём в десятичных единицах, как его пишут на накопителях.
func Bytes(b float64) string {
	switch {
	case b >= 1e15:
		return Short(b/1e15) + NB + "ПБ"
	case b >= 1e12:
		return Short(b/1e12) + NB + "ТБ"
	case b >= 1e9:
		return Short(b/1e9) + NB + "ГБ"
	case b >= 1e6:
		return Short(b/1e6) + NB + "МБ"
	}
	return Short(b/1e3) + NB + "КБ"
}

// GiB — объём оперативной памяти: её считают двоичными гигабайтами.
func GiB(b int64) string {
	return Num(math.Round(float64(b)/(1<<30)), 0) + NB + "ГБ"
}

// Hours — длительность, заданная в часах.
func Hours(h float64) string {
	if h < 1 {
		return Count(int64(math.Round(h*60)), "минута", "минуты", "минут")
	}
	return Count(int64(math.Round(h)), "час", "часа", "часов")
}

// Span — длительность словами: «2 мин 5 с», а от трёх суток — «4 дня».
func Span(d time.Duration) string {
	s := int64(math.Round(d.Seconds()))
	switch {
	case s < 60:
		return Num(float64(s), 0) + NB + "с"
	case s < 3600:
		if s%60 == 0 {
			return Num(float64(s/60), 0) + NB + "мин"
		}
		return Num(float64(s/60), 0) + NB + "мин" + NB + Num(float64(s%60), 0) + NB + "с"
	}
	m := s / 60
	if h := (m + 30) / 60; h >= 72 { // минуты и часы здесь уже ничего не говорят
		return Count((h+12)/24, "день", "дня", "дней")
	}
	if m%60 == 0 {
		return Num(float64(m/60), 0) + NB + "ч"
	}
	return Num(float64(m/60), 0) + NB + "ч" + NB + Num(float64(m%60), 0) + NB + "мин"
}

var months = [...]string{"января", "февраля", "марта", "апреля", "мая", "июня", "июля", "августа", "сентября", "октября", "ноября", "декабря"}

// Date — «26 декабря 2026».
func Date(t time.Time) string {
	return strconv.Itoa(t.Day()) + NB + months[t.Month()-1] + " " + strconv.Itoa(t.Year())
}

// Upper делает первую букву заглавной.
func Upper(s string) string {
	for i, r := range s {
		return strings.ToUpper(string(r)) + s[i+len(string(r)):]
	}
	return s
}
