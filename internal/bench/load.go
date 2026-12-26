package bench

import (
	"context"
	"math"
	"runtime"
	"sort"
	"sync"
	"sync/atomic"
	"time"

	"kuznya/internal/hw"
)

// Mixed — чередование всех видов нагрузки.
const Mixed Work = -1

// usable возвращает потоки, на которых можно работать: карту из описания
// процессора за вычетом запрещённых системой.
func usable(c hw.CPU) []hw.Thread {
	out := usableThreads(c)
	// Нагрузка займёт их все, а окну и датчикам тоже нужно время. К тому же
	// сам Go видит не больше 64 потоков в Windows и не больше квоты в контейнере.
	if n := len(out) + 4; runtime.GOMAXPROCS(0) < n {
		runtime.GOMAXPROCS(n)
	}
	return out
}

func usableThreads(c hw.CPU) []hw.Thread {
	ok := map[int]bool{}
	for _, id := range allowedCPUs() {
		ok[id] = true
	}
	var out []hw.Thread
	for _, t := range c.Map {
		if len(ok) == 0 || ok[t.ID] {
			out = append(out, t)
		}
	}
	if len(out) > 0 {
		return out
	}
	// Строение неизвестно: считаем каждый поток отдельным ядром.
	for i := range max(runtime.NumCPU(), 1) {
		out = append(out, hw.Thread{ID: -1, Core: i, BaseMHz: hw.None, BoostMHz: hw.None})
	}
	return out
}

// Load — нагрузка на все ядра процессора. Вид работы можно менять на ходу.
type Load struct {
	threads []hw.Thread
	lanes   []lane
	work    atomic.Int64
	errors  atomic.Int64
	wg      sync.WaitGroup
	stop    context.CancelFunc
	since   time.Duration
	spent   time.Duration // процессорное время к моменту прошлого снимка
}

// lane — счётчики одного потока. Отступ разводит их по разным строкам кэша.
type lane struct {
	mu     sync.Mutex
	amount [numWorks]float64
	clocks []float64
	_      [64]byte
}

// LoadStats — показатели нагрузки с прошлого снимка.
type LoadStats struct {
	Rate     [numWorks]float64 // работа в секунду в единицах Works
	CoreMHz  hw.Num            // средняя частота ядер
	BaseMHz  hw.Num            // заводская базовая частота, средняя по тем же ядрам
	FastMHz  hw.Num            // средняя частота производительных ядер
	EffMHz   hw.Num            // средняя частота энергоэффективных ядер
	Errors   int               // неверные ответы с начала нагрузки
	Interval time.Duration
	// Share — какую долю процессорного времени система отдала нагрузке. Всё
	// остальное заняли другие программы, и к скорости железа это не относится.
	Share float64
}

// StartLoad запускает нагрузку. Она работает до Stop или отмены ctx.
func StartLoad(ctx context.Context, c hw.CPU, w Work) *Load {
	ctx, cancel := context.WithCancel(ctx)
	l := &Load{threads: usable(c), stop: cancel}
	l.lanes = make([]lane, len(l.threads))
	l.work.Store(int64(w))
	traceScene() // подготовка сцены не должна попасть в замер
	l.since, l.spent = clock(), cpuTime()
	for i := range l.threads {
		l.wg.Add(1)
		go l.spin(ctx, i)
	}
	return l
}

// Switch меняет вид нагрузки.
func (l *Load) Switch(w Work) { l.work.Store(int64(w)) }

// Stop останавливает нагрузку и ждёт завершения потоков.
func (l *Load) Stop() {
	l.stop()
	l.wg.Wait()
}

func (l *Load) spin(ctx context.Context, lane int) {
	defer l.wg.Done()
	// Поток не возвращается в общий котёл: вместе с горутиной исчезнут и его
	// привязка к ядру, и пониженный приоритет.
	runtime.LockOSThread()
	if id := l.threads[lane].ID; id >= 0 {
		pinThread(id)
	}
	lowerPriority()
	b := newBlock()
	ln := &l.lanes[lane]
	last := clock()
	for i := uint32(lane * 7); ctx.Err() == nil; i++ {
		w := Work(l.work.Load())
		if w == Mixed {
			w = Work(i / 16 % uint32(numWorks))
		}
		n, ok := b.run(w, i)
		if !ok {
			l.errors.Add(1)
		}
		f := 0.0
		if clock()-last > 30*time.Millisecond {
			if f, ok = clockMHz(100 * time.Microsecond); !ok {
				l.errors.Add(1)
			}
			last = clock()
		}
		ln.mu.Lock()
		if ok {
			ln.amount[w] += n
		}
		if f > 0 {
			ln.clocks = append(ln.clocks, f)
		}
		ln.mu.Unlock()
	}
}

// Stats возвращает показатели с прошлого вызова.
func (l *Load) Stats() LoadStats {
	now := clock()
	s := LoadStats{CoreMHz: hw.None, BaseMHz: hw.None, FastMHz: hw.None, EffMHz: hw.None, Interval: now - l.since, Errors: int(l.errors.Load())}
	l.since = now
	spent := cpuTime()
	s.Share = min(max((spent-l.spent).Seconds()/(s.Interval.Seconds()*float64(len(l.threads))), 0), 1)
	l.spent = spent
	core := map[int]float64{}
	base := map[int]hw.Thread{}
	for i := range l.lanes {
		ln := &l.lanes[i]
		ln.mu.Lock()
		for w, a := range ln.amount {
			s.Rate[w] += a
			ln.amount[w] = 0
		}
		f := quantile(ln.clocks, 0.75)
		ln.clocks = ln.clocks[:0]
		ln.mu.Unlock()
		// Потоки одного ядра мешают друг другу, поэтому частоту ядра точнее
		// показывает тот из них, что успел больше.
		t := l.threads[i]
		core[t.Core] = max(core[t.Core], f)
		base[t.Core] = t
	}
	for w := range s.Rate {
		s.Rate[w] /= max(s.Interval.Seconds(), 1e-3)
	}
	var all, fast, eff, fact []float64
	for id, f := range core {
		if f <= 0 {
			continue
		}
		all = append(all, f)
		if base[id].Eff {
			eff = append(eff, f)
		} else {
			fast = append(fast, f)
		}
		if b := base[id].BaseMHz; b.Known() {
			fact = append(fact, float64(b))
		}
	}
	s.CoreMHz, s.FastMHz, s.EffMHz = mean(all), mean(fast), mean(eff)
	if len(fact) == len(all) {
		s.BaseMHz = mean(fact)
	}
	return s
}

func mean(v []float64) hw.Num {
	if len(v) == 0 {
		return hw.None
	}
	t := 0.0
	for _, x := range v {
		t += x
	}
	return hw.Num(t / float64(len(v)))
}

func quantile(v []float64, q float64) float64 {
	if len(v) == 0 {
		return 0
	}
	s := append([]float64(nil), v...)
	sort.Float64s(s)
	return s[min(int(math.Round(q*float64(len(s)-1))), len(s)-1)]
}

// Single — показатели одного ядра.
type Single struct {
	PeakMHz hw.Num  // лучшая частота
	Render  float64 // млн лучей/с
	CPU     int     // на каком логическом процессоре; −1 — выбирала система
	Errors  int
}

// MeasureSingle ищет самое быстрое ядро и измеряет его предельную частоту и
// скорость в одиночку.
func MeasureSingle(ctx context.Context, c hw.CPU, d time.Duration) Single {
	done := make(chan Single, 1)
	go func() {
		runtime.LockOSThread() // поток умрёт вместе с горутиной
		r := Single{CPU: -1, PeakMHz: hw.None}
		check := func(t time.Duration) float64 {
			f, ok := clockMHz(t)
			if !ok {
				r.Errors++
			}
			return f
		}
		// Разгон с места занимает несколько миллисекунд, поэтому каждое ядро
		// сначала прогревается.
		// Перегретому кристаллу хватает нескольких миллисекунд, чтобы сбросить
		// частоту, поэтому считается и короткий разгон при выборе ядра.
		best := 0.0
		for _, t := range usable(c) {
			if t.ID < 0 || t.Eff || ctx.Err() != nil {
				continue
			}
			if !pinThread(t.ID) {
				continue
			}
			var got []float64
			for from := clock(); clock()-from < 40*time.Millisecond; {
				got = append(got, check(400*time.Microsecond))
			}
			if top := quantile(got, 0.95); top > best {
				best, r.CPU = top, t.ID
			}
		}
		if r.CPU >= 0 {
			pinThread(r.CPU)
		}
		var clocks []float64
		for from := clock(); clock()-from < d/2 && ctx.Err() == nil; {
			clocks = append(clocks, check(500*time.Microsecond))
		}
		// Верх распределения без единичных выбросов таймера.
		if f := max(quantile(clocks, 0.98), best); f > 0 {
			r.PeakMHz = hw.Num(f)
		}
		b := newBlock()
		rays, from := 0.0, clock()
		for i := uint32(0); clock()-from < d/2 && ctx.Err() == nil; i++ {
			n, ok := b.run(Render, i)
			if !ok {
				r.Errors++
			}
			rays += n
		}
		r.Render = rays / max((clock()-from).Seconds(), 1e-3)
		done <- r
	}()
	return <-done
}
