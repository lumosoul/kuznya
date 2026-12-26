package bench

import (
	"context"
	"math"
	"runtime"
	"runtime/debug"
	"sync"
	"sync/atomic"
	"time"
	"unsafe"

	"kuznya/internal/hw"
)

// RAMSpeed — скорость оперативной памяти.
type RAMSpeed struct {
	ReadGBs   hw.Num // ГБ/с, все ядра вместе
	WriteGBs  hw.Num
	LatencyNs hw.Num // задержка случайного обращения
}

// parallel делит работу между ядрами и ждёт всех.
func parallel(threads []hw.Thread, f func(i int)) {
	var wg sync.WaitGroup
	for i, t := range threads {
		wg.Add(1)
		go func() {
			defer wg.Done()
			runtime.LockOSThread()
			if t.ID >= 0 {
				pinThread(t.ID)
			}
			f(i)
		}()
	}
	wg.Wait()
}

// onePerCore оставляет по одному потоку на ядро: память упирается в шину, а
// второй поток того же ядра только мешает.
func onePerCore(ts []hw.Thread) []hw.Thread {
	seen := map[int]bool{}
	var out []hw.Thread
	for _, t := range ts {
		if !seen[t.Core] {
			seen[t.Core] = true
			out = append(out, t)
		}
	}
	return out
}

// MeasureRAM измеряет пропускную способность и задержку. avail — свободная
// память в байтах: замер займёт не больше четверти.
func MeasureRAM(ctx context.Context, c hw.CPU, avail int64, d time.Duration) RAMSpeed {
	r := RAMSpeed{ReadGBs: hw.None, WriteGBs: hw.None, LatencyNs: hw.None}
	ts := onePerCore(usable(c))
	// Буфер должен быть намного больше кэша, иначе измерится кэш.
	size := max(int64(512<<20), 6*(c.CacheL3+c.CacheL2))
	size = min(size, max(avail/4, 64<<20))
	per := int(size) / len(ts) / 4096 * 4096
	bufs := make([][]uint64, len(ts))
	defer debug.FreeOSMemory()
	parallel(ts, func(i int) {
		// Память выделяет тот поток, который будет с ней работать.
		bufs[i] = alignedWords(per / 8)
		fillAsm(unsafe.Pointer(&bufs[i][0]), uintptr(per), 1)
	})
	const chunk = 1 << 20
	run := func(f func(p unsafe.Pointer, n uintptr)) hw.Num {
		best := 0.0
		// Лучший из трёх коротких заходов: пропускную способность можно
		// занизить посторонней нагрузкой, но нельзя завысить.
		for range 3 {
			if ctx.Err() != nil {
				break
			}
			var total atomic.Int64
			from := clock()
			until := from + d/7
			parallel(ts, func(i int) {
				n := int64(0)
				for off := 0; clock() < until; {
					k := min(chunk, per-off)
					f(unsafe.Pointer(&bufs[i][off/8]), uintptr(k))
					n += int64(k)
					if off += k; off >= per {
						off = 0
					}
				}
				total.Add(n)
			})
			best = max(best, float64(total.Load())/(clock()-from).Seconds()/1e9)
		}
		if best <= 0 {
			return hw.None
		}
		return hw.Num(best)
	}
	var sink atomic.Uint64
	r.ReadGBs = run(func(p unsafe.Pointer, n uintptr) { sink.Add(readAsm(p, n)) })
	r.WriteGBs = run(func(p unsafe.Pointer, n uintptr) { fillAsm(p, n, 2) })
	if ctx.Err() == nil {
		r.LatencyNs = latency(ctx, c, min(size, 256<<20), d/7)
	}
	return r
}

// latency идёт по случайной цепочке: следующий адрес известен только после
// чтения предыдущего, поэтому предвыборка не помогает.
func latency(ctx context.Context, c hw.CPU, size int64, d time.Duration) hw.Num {
	const line = 8 // слов в строке кэша
	n := int(size / 64)
	buf := alignedWords(n * line)
	order := make([]uint32, n)
	for i := range order {
		order[i] = uint32(i)
	}
	// Алгоритм Саттоло: получается один цикл через все строки.
	x := uint64(0x9E3779B97F4A7C15)
	for i := n - 1; i > 0; i-- {
		x ^= x << 13
		x ^= x >> 7
		x ^= x << 17
		j := int(x % uint64(i))
		order[i], order[j] = order[j], order[i]
	}
	for i := range n {
		buf[int(order[i])*line] = uint64(order[(i+1)%n]) * line
	}
	res := make(chan float64, 1)
	go func() {
		runtime.LockOSThread()
		for _, t := range usable(c) {
			if t.ID >= 0 && !t.Eff {
				pinThread(t.ID)
				break
			}
		}
		at, best := uint64(0), math.Inf(1)
		for from := clock(); clock()-from < d && ctx.Err() == nil; {
			t := clock()
			for range 50000 {
				at = buf[at]
			}
			best = min(best, float64((clock()-t).Nanoseconds())/50000)
		}
		if at == math.MaxUint64 { // чтобы компилятор не выбросил цикл
			best = 0
		}
		res <- best
	}()
	if v := <-res; !math.IsInf(v, 0) && v > 0 {
		return hw.Num(v)
	}
	return hw.None
}

// RAMCheck — итог проверки памяти узорами.
type RAMCheck struct {
	Bytes  int64 // объём проверенной памяти
	Passes int   // полных проходов
	Errors int64 // неверно прочитанных слов
}

func splitmix(x uint64) uint64 {
	x += 0x9E3779B97F4A7C15
	x = (x ^ x>>30) * 0xBF58476D1CE4E5B9
	x = (x ^ x>>27) * 0x94D049BB133111EB
	return x ^ x>>31
}

// patterns — узоры проверки. Случайные зависят от адреса слова, поэтому
// находят и перепутанные линии адреса; шахматные и сплошные — залипшие биты
// и влияние соседних ячеек.
var patterns = []struct {
	name string
	word func(i, pass uint64) uint64
}{
	{"случайный узор", func(i, p uint64) uint64 { return splitmix(i ^ p<<40) }},
	{"обратный случайный", func(i, p uint64) uint64 { return ^splitmix(i ^ p<<40) }},
	{"шахматный", func(i, p uint64) uint64 { return 0x5555555555555555 << ((i + p) & 1) }},
	{"бегущая единица", func(i, p uint64) uint64 { return 1 << ((i + p) & 63) }},
	{"бегущий ноль", func(i, p uint64) uint64 { return ^(uint64(1) << ((i + p) & 63)) }},
}

// CheckRAM записывает узоры в size байт памяти и сверяет прочитанное, пока не
// выйдет время; один проход выполняется всегда. progress получает название
// узора и долю готовности прохода.
func CheckRAM(ctx context.Context, c hw.CPU, size int64, d time.Duration, progress func(name string, r RAMCheck)) RAMCheck {
	ts := onePerCore(usable(c))
	per := int(size) / len(ts) / 4096 * 512
	bufs := make([][]uint64, len(ts))
	parallel(ts, func(i int) { bufs[i] = alignedWords(per) })
	defer debug.FreeOSMemory()
	r := RAMCheck{Bytes: int64(per) * 8 * int64(len(ts))}
	from := clock()
	for pass := uint64(0); ctx.Err() == nil && (pass == 0 || clock()-from < d); pass++ {
		for _, p := range patterns {
			if ctx.Err() != nil || pass > 0 && clock()-from >= d {
				return r
			}
			progress(p.name, r)
			r.Errors += checkPattern(ctx, ts, bufs, func(i uint64) uint64 { return p.word(i, pass) })
		}
		r.Passes++
	}
	return r
}

func checkPattern(ctx context.Context, ts []hw.Thread, bufs [][]uint64, word func(uint64) uint64) int64 {
	var bad atomic.Int64
	// Сначала записывается вся память и только потом читается: иначе ответ
	// пришёл бы из кэша, а не из микросхем.
	parallel(ts, func(t int) {
		b, base := bufs[t], uint64(t)<<48
		for i := range b {
			if i&0xfffff == 0 && ctx.Err() != nil {
				return
			}
			b[i] = word(base + uint64(i))
		}
	})
	parallel(ts, func(t int) {
		b, base := bufs[t], uint64(t)<<48
		n := int64(0)
		for i := range b {
			if i&0xfffff == 0 && ctx.Err() != nil {
				return
			}
			if b[i] != word(base+uint64(i)) {
				n++
			}
		}
		bad.Add(n)
	})
	if ctx.Err() != nil {
		return 0 // проверка прервана: память записана не полностью
	}
	return bad.Load()
}
