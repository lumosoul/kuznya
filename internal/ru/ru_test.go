package ru

import (
	"math"
	"strings"
	"testing"
	"time"
)

func TestFormat(t *testing.T) {
	for _, c := range [][2]string{
		{Num(1234.5, 1), "1234,5"}, {Num(12345, 0), "12 345"}, {Num(1234567.891, 2), "1 234 567,89"}, {Num(-3.14, 1), "−3,1"}, {Num(-0.01, 1), "0,0"}, {Num(math.NaN(), 1), "—"},
		{Short(34.61), "34,6"}, {Short(3.5), "3,5"}, {Short(2), "2"}, {Short(189.9), "190"}, {Short(0), "0"}, {Short(30), "30"},
		{Unit(4.69, 2, "ГГц"), "4,69 ГГц"}, {Bytes(34.6e12), "34,6 ТБ"}, {Bytes(512110190592), "512 ГБ"}, {GiB(16 << 30), "16 ГБ"}, {GiB(16456302592), "15 ГБ"},
		{Count(1, "час", "часа", "часов"), "1 час"}, {Count(22, "час", "часа", "часов"), "22 часа"}, {Count(11, "час", "часа", "часов"), "11 часов"}, {Count(112, "час", "часа", "часов"), "112 часов"},
		{Hours(0.5), "30 минут"}, {Hours(10522), "10 522 часа"}, {Span(125 * time.Second), "2 мин 5 с"}, {Span(3600 * time.Second), "1 ч"}, {Span(71 * time.Hour), "71 ч"}, {Span(100 * time.Hour), "4 дня"}, {Span(5736 * time.Hour), "239 дней"}, {Span(45 * time.Second), "45 с"},
		{Date(time.Date(2026, 12, 26, 0, 0, 0, 0, time.UTC)), "26 декабря 2026"}, {Upper("частота"), "Частота"}, {Upper(""), ""},
	} {
		if got := strings.ReplaceAll(c[0], NB, " "); got != c[1] {
			t.Errorf("получено %q, ожидалось %q", got, c[1])
		}
	}
}
