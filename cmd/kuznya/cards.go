package main

import (
	"fmt"
	"io"
	"math"
	"os"
	"strings"
	"unicode/utf8"

	"kuznya/internal/core"
	"kuznya/internal/rating"
	"kuznya/internal/ru"
	"kuznya/internal/smith"
	"kuznya/internal/trial"
)

// Карточки предметов в терминале.

const cardWidth = 78

var rarityColor = map[rating.Rarity][3]int{
	rating.Common: {166, 180, 194}, rating.Uncommon: {102, 230, 168}, rating.Rare: {60, 147, 255},
	rating.Epic: {217, 160, 255}, rating.Legendary: {255, 194, 63}, rating.Mythic: {255, 95, 84},
}

// colorful сообщает, можно ли раскрашивать вывод.
func colorful(w io.Writer) bool {
	f, ok := w.(*os.File)
	if !ok || os.Getenv("NO_COLOR") != "" || os.Getenv("TERM") == "dumb" {
		return false
	}
	st, err := f.Stat()
	return err == nil && st.Mode()&os.ModeCharDevice != 0
}

type painter bool

func (p painter) rgb(c [3]int, s string) string {
	if !p {
		return s
	}
	return fmt.Sprintf("\x1b[38;2;%d;%d;%dm%s\x1b[0m", c[0], c[1], c[2], s)
}

func (p painter) bold(s string) string {
	if !p {
		return s
	}
	return "\x1b[1m" + s + "\x1b[0m"
}

func (p painter) dim(s string) string {
	if !p {
		return s
	}
	return "\x1b[2m" + s + "\x1b[0m"
}

func width(s string) int { return utf8.RuneCountInString(s) }

func pad(s string, n int) string { return s + strings.Repeat(" ", max(n-width(s), 0)) }

// wrap переносит текст по словам. Неразрывные пробелы не разрываются.
func wrap(s string, n int) []string {
	var out []string
	line := ""
	for _, w := range strings.Split(s, " ") {
		if line != "" && width(line)+1+width(w) > n {
			out = append(out, line)
			line = ""
		}
		if line != "" {
			line += " "
		}
		line += w
	}
	return append(out, line)
}

func bar(share float64, n int, full, empty string) (string, string) {
	k := min(max(int(share*float64(n)+0.5), 0), n)
	return strings.Repeat(full, k), strings.Repeat(empty, n-k)
}

func printForge(w io.Writer, st core.State) {
	p := painter(colorful(w))
	printCard(w, p, st.Forge.System, true)
	for _, it := range st.Forge.Items {
		printCard(w, p, it, true)
	}
	if len(st.Gaps) > 0 {
		fmt.Fprintln(w, p.bold("Чего узнать не удалось"))
		for _, g := range st.Gaps {
			text := g.What + ": " + g.Why
			if g.Fix != "" {
				text += ". " + g.Fix
			}
			for i, l := range wrap(text, cardWidth-2) {
				fmt.Fprintln(w, map[bool]string{true: "- ", false: "  "}[i == 0]+l)
			}
		}
	}
}

func printCard(w io.Writer, p painter, it smith.Item, details bool) {
	color := rarityColor[rating.Common]
	title := "класс не определён"
	if r := it.Rating; r != nil {
		color = rarityColor[r.Rarity]
		title = r.RarityName + ", класс " + string(r.Class)
	}
	edge := func(s string) string { return p.rgb(color, s) }
	inner := cardWidth - 4
	line := func(plain, shown string) {
		fmt.Fprintln(w, edge("│")+" "+shown+strings.Repeat(" ", max(inner-width(plain), 0))+" "+edge("│"))
	}
	text := func(s string) { line(s, s) }
	fmt.Fprintln(w, edge("┌─ ")+it.Slot+" "+edge(strings.Repeat("─", max(cardWidth-5-width(it.Slot), 0))+"┐"))
	name := it.Name
	if width(name)+width(title)+2 > inner {
		for _, l := range wrap(name, inner) {
			line(l, p.bold(edge(l)))
		}
		line(title, edge(title))
	} else {
		gap := strings.Repeat(" ", inner-width(name)-width(title))
		line(name+gap+title, p.bold(edge(name))+gap+edge(title))
	}
	if it.Title != "" {
		line(it.Title, p.dim(it.Title))
	}
	const label, size = 11, 24
	if r := it.Rating; r != nil {
		a, b := bar(r.Percentile, size, "█", "░")
		s := " сильнее " + ru.Num(math.Floor(r.Percentile*100+1e-9), 0) + ru.NB + "% рынка"
		line(pad("Рынок", label)+a+b+s, pad("Рынок", label)+edge(a)+p.dim(b)+s)
	} else {
		for _, l := range wrap(it.RatingGap, inner) {
			line(l, p.dim(l))
		}
	}
	if c := it.Condition; c.Known {
		a, b := bar(c.Percent/100, size, "▓", "╱")
		s := " " + ru.Num(c.Percent, 0) + ru.NB + "%, " + strings.ToLower(c.GradeName)
		line(pad("Состояние", label)+a+b+s, pad("Состояние", label)+a+p.dim(b)+s)
	} else {
		line(pad("Состояние", label)+"неизвестно", pad("Состояние", label)+p.dim("неизвестно"))
	}
	if it.ConditionGap != "" {
		for _, l := range wrap(it.ConditionGap, inner) {
			line(l, p.dim(l))
		}
	}
	if details {
		stats := append(append([]smith.Stat{}, it.Stats...), it.Usage...)
		if len(stats) > 0 {
			text("")
		}
		for _, s := range stats {
			dots := strings.Repeat(".", max(inner-width(s.Name)-width(s.Value)-2, 1))
			line(s.Name+" "+dots+" "+s.Value, s.Name+" "+p.dim(dots)+" "+s.Value)
		}
		for _, a := range it.Advice {
			text("")
			mark := map[smith.Level]string{smith.Info: "Совет: ", smith.Warn: "Внимание: ", smith.Danger: "Опасно: "}[a.Level]
			for _, l := range wrap(mark+a.Text, inner) {
				text(l)
			}
		}
	}
	fmt.Fprintln(w, edge("└"+strings.Repeat("─", cardWidth-2)+"┘"))
}

// printTrials показывает предметы, которые испытывались, и их измерения.
func printTrials(w io.Writer, st core.State, done []trial.Result) {
	p := painter(colorful(w))
	for _, r := range done {
		for _, it := range append([]smith.Item{st.Forge.System}, st.Forge.Items...) {
			if it.Trial != r.Kind || (it.Target != "" && it.Target != r.Target) || it.Last == nil {
				continue
			}
			printCard(w, p, it, false)
			for _, s := range it.Last.Lines {
				note := ""
				if s.Note != "" {
					note = " (" + s.Note + ")"
				}
				fmt.Fprintf(w, "  %s: %s%s\n", s.Name, s.Value, note)
			}
		}
		if r.Status != trial.Done {
			fmt.Fprintln(w, "  Испытание прервано: "+r.Reason)
		}
		fmt.Fprintln(w)
	}
}

// progress показывает ход испытания одной обновляемой строкой.
type progress struct {
	w     io.Writer
	live  bool
	phase string
}

func newProgress(w io.Writer) *progress { return &progress{w: w, live: colorful(w)} }

func (g *progress) show(e trial.Event) {
	if e.Result != nil {
		if g.live {
			fmt.Fprint(g.w, "\r\x1b[K")
		}
		return
	}
	s := e.Title
	if q := e.Point; q != nil {
		if q.CPUMHz.Known() {
			s += ", " + ru.Unit(float64(q.CPUMHz)/1000, 2, "ГГц")
		}
		if q.CPUTempC.Known() {
			s += ", " + ru.Unit(float64(q.CPUTempC), 0, "°C")
		}
		if q.Rate.Known() && e.Unit != "" {
			s += ", " + ru.Short(float64(q.Rate)) + ru.NB + e.Unit
		}
	}
	if e.Errors > 0 {
		s += ", ошибок: " + ru.Num(float64(e.Errors), 0)
	}
	if !g.live {
		// Вывод идёт в файл: хватит названий фаз.
		if e.Phase != g.phase {
			g.phase = e.Phase
			fmt.Fprintln(g.w, e.Title)
		}
		return
	}
	a, b := bar(e.Frac, 20, "█", "░")
	fmt.Fprintf(g.w, "\r\x1b[K%s%s %3.0f %%  %s", a, b, e.Frac*100, s)
}
