package probe

import (
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"encoding/xml"
	"io"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"kuznya/internal/hw"
)

// История включений. Каждая ОС ведёт свой журнал, но все они сводятся к
// одному списку событий питания, из которого строятся сеансы работы.

type powerKind int

const (
	powerOn    powerKind = iota // включение
	powerOff                    // штатное выключение
	powerSleep                  // уход в сон
	powerWake                   // пробуждение
	powerLost                   // питание пропало; время — последний признак жизни
)

type powerEvent struct {
	t    time.Time
	kind powerKind
}

// buildSessions складывает события в сеансы. Сон прерывает сеанс.
func buildSessions(evs []powerEvent, now time.Time) []hw.Session {
	sort.SliceStable(evs, func(i, j int) bool { return evs[i].t.Before(evs[j].t) })
	out := []hw.Session{}
	var cur hw.Session
	open := false
	end := func(t time.Time, crash bool) {
		cur.End, cur.Crash = t, crash
		out = append(out, cur)
		open = false
	}
	for _, e := range evs {
		if e.t.IsZero() || e.t.After(now.Add(time.Hour)) {
			continue
		}
		switch e.kind {
		case powerOn, powerWake:
			if open {
				if e.kind == powerWake {
					continue
				}
				// Новое включение без записи о выключении: питание пропало,
				// а когда именно — неизвестно.
				end(cur.Start, true)
			}
			cur, open = hw.Session{Start: e.t, Wake: e.kind == powerWake}, true
		case powerOff, powerSleep:
			if open && cur.Wake && e.t.Sub(cur.Start) < time.Minute {
				open = false // проснулся сам на миг, чтобы уйти в гибернацию
			} else if open {
				end(e.t, false)
			}
		case powerLost:
			if open {
				end(e.t, true)
			} else if n := len(out); n > 0 && out[n-1].End.Before(e.t) && e.t.Sub(out[n-1].End) < 24*time.Hour {
				// Питание пропало во сне: сеанс уже закрыт.
				out[n-1].Crash = true
			}
		}
	}
	if open {
		end(now, false)
	}
	return out
}

// parseBoots разбирает «journalctl --list-boots -o json».
func parseBoots(b []byte) []powerEvent {
	var rows []struct {
		First int64 `json:"first_entry"`
		Last  int64 `json:"last_entry"`
	}
	if json.Unmarshal(b, &rows) != nil {
		return nil
	}
	var out []powerEvent
	for _, r := range rows {
		if r.First > 0 && r.Last >= r.First {
			out = append(out, powerEvent{time.UnixMicro(r.First), powerOn}, powerEvent{time.UnixMicro(r.Last), powerOff})
		}
	}
	return out
}

// parseSuspends разбирает сообщения ядра Linux о сне: по одному объекту JSON
// в строке.
func parseSuspends(b []byte) []powerEvent {
	var out []powerEvent
	for _, l := range strings.Split(string(b), "\n") {
		var r struct {
			Message string `json:"MESSAGE"`
			Time    string `json:"__REALTIME_TIMESTAMP"`
		}
		if json.Unmarshal([]byte(l), &r) != nil {
			continue
		}
		us, err := strconv.ParseInt(r.Time, 10, 64)
		if err != nil {
			continue
		}
		switch {
		case strings.Contains(r.Message, "suspend entry"):
			out = append(out, powerEvent{time.UnixMicro(us), powerSleep})
		case strings.Contains(r.Message, "suspend exit"):
			out = append(out, powerEvent{time.UnixMicro(us), powerWake})
		}
	}
	return out
}

var (
	reLastFull  = regexp.MustCompile(`(?:Mon|Tue|Wed|Thu|Fri|Sat|Sun) (Jan|Feb|Mar|Apr|May|Jun|Jul|Aug|Sep|Oct|Nov|Dec) +(\d+) (\d\d:\d\d:\d\d) (\d{4})`)
	reLastShort = regexp.MustCompile(`(?:Mon|Tue|Wed|Thu|Fri|Sat|Sun) (Jan|Feb|Mar|Apr|May|Jun|Jul|Aug|Sep|Oct|Nov|Dec) +(\d+) (\d\d:\d\d)`)
)

// parseLast разбирает вывод команды last для записей reboot и shutdown. Linux
// с ключом -F печатает год, macOS — нет: год выводится из того, что записи
// идут от новых к старым.
func parseLast(s string, now time.Time) []powerEvent {
	var out []powerEvent
	year, prev := now.Year(), now.Add(24*time.Hour)
	for _, l := range strings.Split(s, "\n") {
		kind := powerOn
		switch {
		case strings.HasPrefix(l, "shutdown"):
			kind = powerOff
		case !strings.HasPrefix(l, "reboot"):
			continue
		}
		var t time.Time
		var err error
		if m := reLastFull.FindStringSubmatch(l); m != nil {
			t, err = time.ParseInLocation("Jan 2 15:04:05 2006", m[1]+" "+m[2]+" "+m[3]+" "+m[4], now.Location())
		} else if m := reLastShort.FindStringSubmatch(l); m != nil {
			parse := func(y int) (time.Time, error) {
				return time.ParseInLocation("Jan 2 15:04 2006", m[1]+" "+m[2]+" "+m[3]+" "+strconv.Itoa(y), now.Location())
			}
			t, err = parse(year)
			for n := 0; (err != nil || t.After(prev)) && n < 5; n++ { // 29 февраля бывает не каждый год
				year--
				t, err = parse(year)
			}
		} else {
			continue
		}
		if err != nil {
			continue
		}
		prev = t
		out = append(out, powerEvent{t, kind})
	}
	return out
}

// Строка журнала питания macOS: время, раздел, сообщение.
var (
	rePmset = regexp.MustCompile(`^(\d{4}-\d\d-\d\d \d\d:\d\d:\d\d [+-]\d{4}) (\S+(?: \S+)*?)(?:\s{2,}|\t)(.*)`)
	// Причины, при которых питание пропало или его сняли кнопкой: разрядился
	// или отключён аккумулятор, выдернут кабель, перегрев.
	reBadCause = regexp.MustCompile(`shutdown cause: (?:0|2|3|-\d+):`)
)

// macEvents достаёт события из трёх источников macOS:
//   - журнал питания («pmset -g log -all») знает сон, пробуждения и запуски
//     системы за две недели;
//   - last знает включения и выключения, но показывает их только
//     администраторам;
//   - ядро знает время последнего включения.
//
// Mac неделями не выключают, а только усыпляют, поэтому всё, что старше
// журнала питания, отбрасывается: иначе сон выглядел бы работой.
func macEvents(log, last string, boot, now time.Time) []powerEvent {
	marks := parseLast(last, now)
	var out []powerEvent
	var seen []time.Time // времена записей журнала
	// restart закрывает прошлый сеанс последним признаком жизни и открывает
	// новый.
	restart := func(t time.Time, crash bool) {
		// Записи последней минуты могли появиться уже после включения.
		i := len(seen) - 1
		for i >= 0 && t.Sub(seen[i]) < time.Minute {
			i--
		}
		if i >= 0 {
			end, clean := seen[i], false
			for _, m := range marks { // last округляет время до минут
				if m.kind == powerOff && m.t.After(seen[i].Add(-5*time.Minute)) && m.t.Before(t) {
					clean = true
					if m.t.After(end) {
						end = m.t
					}
				}
			}
			// Если last что-то показывает, а выключения среди записей нет,
			// оно не было штатным.
			if crash || len(marks) > 0 && !clean {
				out = append(out, powerEvent{end, powerLost})
			} else {
				out = append(out, powerEvent{end, powerOff})
			}
		}
		out = append(out, powerEvent{t, powerOn})
	}
	latest := func() time.Time {
		if len(seen) == 0 {
			return time.Time{}
		}
		return seen[len(seen)-1]
	}
	fresh, crash := false, false
	for _, l := range strings.Split(log, "\n") {
		m := rePmset.FindStringSubmatch(l)
		if m == nil {
			continue
		}
		t, err := time.Parse("2006-01-02 15:04:05 -0700", m[1])
		if err != nil {
			continue
		}
		switch m[2] {
		case "ShutdownCause": // пишется после включения, но о прошлом сеансе
			crash = reBadCause.MatchString(m[3])
			continue
		case "Start":
			fresh = true
		}
		switch {
		case t.Before(latest()):
			continue // часы ещё не сверены, время неверно
		case fresh:
			restart(t, crash)
			fresh, crash = false, false
		case len(seen) > 0 && latest().Before(boot) && !t.Before(boot):
			restart(boot, crash) // в журнале запуска нет, но ядро его помнит
			crash = false
		}
		switch m[2] {
		case "Sleep":
			out = append(out, powerEvent{t, powerSleep})
		case "Wake":
			out = append(out, powerEvent{t, powerWake})
		}
		seen = append(seen, t)
	}
	switch {
	case len(seen) > 0 && boot.After(latest()):
		restart(boot, crash)
	case fresh && len(seen) > 0:
		out = append(out, powerEvent{latest(), powerOff})
	}
	if len(out) > 0 {
		return out
	}
	// Журнала питания нет: остаются включения и выключения.
	for _, m := range marks {
		if m.kind == powerOn && m.t.Sub(boot).Abs() < 5*time.Minute {
			return marks
		}
	}
	if !boot.IsZero() {
		marks = append(marks, powerEvent{boot, powerOn})
	}
	return marks
}

// winEvent — запись журнала Windows в XML.
type winEvent struct {
	Provider struct {
		Name string `xml:"Name,attr"`
	} `xml:"System>Provider"`
	ID   int `xml:"System>EventID"`
	Time struct {
		At string `xml:"SystemTime,attr"`
	} `xml:"System>TimeCreated"`
	Data []struct {
		Name  string `xml:"Name,attr"`
		Value string `xml:",chardata"`
	} `xml:"EventData>Data"`
	Binary string `xml:"EventData>Binary"`
}

func (e winEvent) data(name string) string {
	for _, d := range e.Data {
		if d.Name == name {
			return strings.TrimSpace(d.Value)
		}
	}
	return ""
}

// parseWinEvents читает вывод «wevtutil qe … /f:xml»: события идут подряд,
// без общего корня. Пишет их wevtutil в местной кодировке, и русское имя
// компьютера, которое есть в каждом событии, оборвало бы разбор.
func parseWinEvents(b []byte) []winEvent {
	d := xml.NewDecoder(strings.NewReader(strings.ToValidUTF8(string(b), "?")))
	d.Strict = false
	d.CharsetReader = func(_ string, r io.Reader) (io.Reader, error) { return r, nil }
	var out []winEvent
	for {
		tok, err := d.Token()
		if err != nil {
			return out
		}
		if s, ok := tok.(xml.StartElement); ok && s.Name.Local == "Event" {
			var e winEvent
			if d.DecodeElement(&e, &s) == nil {
				out = append(out, e)
			}
		}
	}
}

// winPower переводит события Windows в события питания. loc — часовой пояс,
// в котором Windows записала время обрыва.
//
// Собственное событие о пробуждении, 107, не подходит: его время Windows
// ставит до сверки часов, то есть почти то же, что у засыпания. Верное время
// есть в событиях с номером 1: о сверке часов и о возвращении из сна. Они же
// появляются после «быстрого запуска», когда выключение на деле было
// гибернацией.
func winPower(evs []winEvent, loc *time.Location) []powerEvent {
	var out []powerEvent
	for _, e := range evs {
		t, err := time.Parse(time.RFC3339Nano, e.Time.At)
		if err != nil {
			continue
		}
		switch e.ID {
		case 6005:
			out = append(out, powerEvent{t, powerOn})
		case 6006:
			out = append(out, powerEvent{t, powerOff})
		case 42, 506: // обычный сон и современный режим ожидания
			out = append(out, powerEvent{t, powerSleep})
		case 507:
			out = append(out, powerEvent{t, powerWake})
		case 1:
			from, to := e.data("SleepTime"), e.data("WakeTime")
			if from == "" && e.data("Reason") == "2" { // часы сверены с аппаратными
				from, to = e.data("OldTime"), e.data("NewTime")
			}
			slept, err1 := time.Parse(time.RFC3339Nano, from)
			woke, err2 := time.Parse(time.RFC3339Nano, to)
			if err1 != nil || err2 != nil {
				continue
			}
			if woke.Sub(slept) > time.Minute {
				out = append(out, powerEvent{slept, powerSleep})
			}
			out = append(out, powerEvent{woke, powerWake})
		case 6008:
			// К записи об обрыве приложено время последнего признака жизни.
			if at, ok := lastAlive(e.Binary, loc); ok && at.Before(t) {
				out = append(out, powerEvent{at, powerLost})
			}
		}
	}
	return out
}

// lastAlive разбирает структуру SYSTEMTIME из события 6008.
func lastAlive(h string, loc *time.Location) (time.Time, bool) {
	b, err := hex.DecodeString(strings.TrimSpace(h))
	if err != nil || len(b) < 16 {
		return time.Time{}, false
	}
	f := func(i int) int { return int(binary.LittleEndian.Uint16(b[2*i:])) }
	if f(0) < 2000 || f(0) > 2200 || f(1) < 1 || f(1) > 12 || f(3) < 1 || f(3) > 31 || f(4) > 23 || f(5) > 59 {
		return time.Time{}, false
	}
	return time.Date(f(0), time.Month(f(1)), f(3), f(4), f(5), f(6), 0, loc), true
}

// winCPUClocks достаёт номинальную и предельную частоты из события 55
// Kernel-Processor-Power: Windows пишет его при каждом включении.
func winCPUClocks(evs []winEvent) (nominal, boost hw.Num) {
	nominal, boost = hw.None, hw.None
	for _, e := range evs {
		n, p := hw.None, hw.None
		for _, d := range e.Data {
			switch k := strings.ToLower(d.Name); {
			case strings.Contains(k, "nominal") && strings.Contains(k, "freq"):
				n = posNum(d.Value)
			case strings.Contains(k, "max") && strings.Contains(k, "perf"):
				p = posNum(d.Value)
			}
		}
		if n.Known() && (!nominal.Known() || n > nominal) {
			nominal = n
		}
		if b := hw.Num(float64(n) * float64(p) / 100); b.Known() && p >= 100 && (!boost.Known() || b > boost) {
			boost = b
		}
	}
	return
}
