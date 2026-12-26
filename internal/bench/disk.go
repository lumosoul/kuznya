package bench

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"sync/atomic"
	"time"

	"kuznya/internal/hw"
)

// DiskSpeed — скорость накопителя.
type DiskSpeed struct {
	SeqRead    hw.Num  // МБ/с, подряд, очередь 8
	SeqWrite   hw.Num  // МБ/с
	Rand4K     hw.Num  // МБ/с, случайные блоки 4 КБ, очередь 32
	Latency    hw.Num  // мкс, случайное чтение 4 КБ по одному
	Written    float64 // сколько байт записано на накопитель
	Mismatches int     // блоков, прочитанных не так, как записаны
	Direct     bool    // мимо кэша ОС
}

// ErrNoSpace — на накопителе мало места для пробного файла.
var ErrNoSpace = errors.New("на накопителе мало свободного места")

const (
	diskChunk = 1 << 20
	diskQueue = 8
	randQueue = 32
)

// DiskOptions — параметры замера накопителя.
type DiskOptions struct {
	Dir      string // куда положить пробный файл
	Size     int64  // объём пробного файла
	Free     int64  // свободное место; 0 — неизвестно
	Rand     time.Duration
	Progress func(name string, frac float64, mbps float64)
}

// MeasureDisk измеряет накопитель пробным файлом и сверяет прочитанное с
// записанным. Файл удаляется в любом случае.
func MeasureDisk(ctx context.Context, o DiskOptions) (res DiskSpeed, err error) {
	res = DiskSpeed{SeqRead: hw.None, SeqWrite: hw.None, Rand4K: hw.None, Latency: hw.None}
	if o.Progress == nil {
		o.Progress = func(string, float64, float64) {}
	}
	size := o.Size / diskChunk * diskChunk
	if o.Free > 0 && o.Free < size*4 {
		size = o.Free / 4 / diskChunk * diskChunk
	}
	if size < 64<<20 {
		return res, ErrNoSpace
	}
	f, err := os.CreateTemp(o.Dir, ".kuznya-*.tmp")
	if err != nil {
		return res, fmt.Errorf("пробный файл: %w", err)
	}
	name := f.Name()
	f.Close()
	defer os.Remove(name)

	w, direct, err := openAll(name, true, diskQueue)
	if err != nil {
		return res, fmt.Errorf("пробный файл: %w", err)
	}
	res.Direct = direct
	chunks := size / diskChunk
	// Первый проход размечает файл: вместе с накопителем работает файловая
	// система, поэтому одного его для замера мало.
	pass := func(f handles, name string, write bool) (float64, error) {
		v, err := sequential(ctx, f, chunks, write, func(fr, v float64) { o.Progress(name, fr, v) })
		if write && err == nil {
			res.Written += float64(size)
		}
		return v, err
	}
	var v float64
	if v, err = pass(w, "Разметка", true); err == nil {
		if v, err = steady(ctx, []float64{v}, 4, func() (float64, error) { return pass(w, "Запись", true) }); err == nil {
			res.SeqWrite = hw.Num(v)
			err = w[0].Sync()
		}
	}
	if e := w.Close(); err == nil {
		err = e
	}
	if err != nil {
		return res, err
	}
	dropCache(name)
	r, _, err := openAll(name, false, randQueue)
	if err != nil {
		return res, err
	}
	defer r.Close()
	if v, err = steady(ctx, nil, 5, func() (float64, error) { return pass(r, "Чтение", false) }); err != nil {
		return res, err
	}
	res.SeqRead = hw.Num(v)
	o.Progress("Случайное чтение", 0, 0)
	ops, _, err := random(ctx, r, size, randQueue, o.Rand)
	if err != nil {
		return res, err
	}
	res.Rand4K = hw.Num(ops * 4096 / 1e6)
	o.Progress("Случайное чтение", 0.5, float64(res.Rand4K))
	_, lat, err := random(ctx, r, size, 1, o.Rand)
	if err != nil {
		return res, err
	}
	res.Latency = hw.Num(lat.Seconds() * 1e6)
	res.Mismatches, err = verify(ctx, r[0], chunks)
	return res, err
}

// handles — пробный файл, открытый мимо кэша ОС отдельно для каждого
// одновременного запроса. В Windows запросы к одному открытому файлу
// выполняются по очереди, и быстрый накопитель показался бы изношенным.
type handles []*os.File

func openAll(name string, write bool, n int) (handles, bool, error) {
	var h handles
	direct := true
	for range n {
		f, d, err := openRaw(name, write)
		if err != nil {
			h.Close()
			return nil, false, err
		}
		h, direct = append(h, f), direct && d
	}
	return h, direct, nil
}

func (h handles) Close() error {
	var err error
	for _, f := range h {
		err = errors.Join(err, f.Close())
	}
	return err
}

// steady повторяет проход, пока два лучших результата не сойдутся, но не
// больше most раз, и возвращает лучший. Посторонняя работа с накопителем
// может занизить скорость, а завысить её нечем. got — уже сделанные проходы.
func steady(ctx context.Context, got []float64, most int, pass func() (float64, error)) (float64, error) {
	from := clock()
	for {
		sort.Sort(sort.Reverse(sort.Float64Slice(got)))
		if n := len(got); n >= 2 {
			// Медленную флешку долгими повторами не мучаем.
			if got[1] >= got[0]*0.85 || n >= most || clock()-from > 10*time.Second {
				return got[0], nil
			}
			// Чужой записи нужно время, чтобы закончиться.
			select {
			case <-ctx.Done():
			case <-time.After(settle):
			}
		}
		v, err := pass()
		if err != nil {
			return 0, err
		}
		got = append(got, v)
	}
}

// settle — пауза перед повторным проходом.
var settle = time.Second

// stamp заполняет блок данными, которые накопитель не сможет сжать, и
// помечает его номером.
func stamp(b []byte, chunk int64, seed []byte) {
	copy(b, seed)
	for i := 0; i < len(b); i += 4096 {
		binary.LittleEndian.PutUint64(b[i:], splitmix(uint64(chunk)<<20|uint64(i)))
	}
}

var seedBlock = sync.OnceValue(func() []byte {
	b := alignedBytes(diskChunk)
	for i := 0; i < len(b); i += 8 {
		binary.LittleEndian.PutUint64(b[i:], splitmix(uint64(i)*0x9E37))
	}
	return b
})

// sequential проходит файл подряд блоками по мегабайту, восемь запросов
// одновременно, и возвращает скорость в МБ/с.
func sequential(ctx context.Context, h handles, chunks int64, write bool, progress func(frac, mbps float64)) (float64, error) {
	seed := seedBlock()
	var next, done atomic.Int64
	var wg sync.WaitGroup
	errs := make(chan error, diskQueue)
	from := clock()
	for _, f := range h[:diskQueue] {
		wg.Add(1)
		go func() {
			defer wg.Done()
			b := alignedBytes(diskChunk)
			copy(b, seed)
			for ctx.Err() == nil {
				i := next.Add(1) - 1
				if i >= chunks {
					return
				}
				var err error
				if write {
					stamp(b, i, seed)
					_, err = f.WriteAt(b, i*diskChunk)
				} else {
					_, err = f.ReadAt(b, i*diskChunk)
				}
				if err != nil {
					errs <- err
					next.Store(chunks)
					return
				}
				if n := done.Add(1); n%32 == 0 {
					s := (clock() - from).Seconds()
					progress(float64(n)/float64(chunks), float64(n*diskChunk)/1e6/max(s, 1e-6))
				}
			}
		}()
	}
	wg.Wait()
	d := (clock() - from).Seconds()
	select {
	case err := <-errs:
		return 0, err
	default:
	}
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	return float64(chunks*diskChunk) / 1e6 / max(d, 1e-6), nil
}

// random читает случайные блоки по 4 КБ и возвращает число операций в
// секунду и среднюю задержку одной операции.
func random(ctx context.Context, h handles, size int64, queue int, d time.Duration) (float64, time.Duration, error) {
	var ops, busy atomic.Int64
	var wg sync.WaitGroup
	errs := make(chan error, queue)
	from := clock()
	until := from + d
	for q, f := range h[:queue] {
		wg.Add(1)
		go func() {
			defer wg.Done()
			b := alignedBytes(4096)
			x := splitmix(uint64(q) + uint64(time.Now().UnixNano()))
			for clock() < until && ctx.Err() == nil {
				x = splitmix(x)
				t := clock()
				if _, err := f.ReadAt(b, int64(x%uint64(size/4096))*4096); err != nil {
					errs <- err
					return
				}
				busy.Add(int64(clock() - t))
				ops.Add(1)
			}
		}()
	}
	wg.Wait()
	select {
	case err := <-errs:
		return 0, 0, err
	default:
	}
	if err := ctx.Err(); err != nil {
		return 0, 0, err
	}
	n := ops.Load()
	if n == 0 {
		return 0, 0, errors.New("накопитель не ответил вовремя")
	}
	return float64(n) / (clock() - from).Seconds(), time.Duration(busy.Load() / n), nil
}

// verify перечитывает файл и сверяет его с тем, что было записано.
func verify(ctx context.Context, f *os.File, chunks int64) (int, error) {
	seed := seedBlock()
	want, got := make([]byte, diskChunk), alignedBytes(diskChunk)
	bad := 0
	// Полная сверка заняла бы столько же, сколько чтение; хватает каждого
	// четвёртого блока.
	for i := int64(0); i < chunks; i += 4 {
		if err := ctx.Err(); err != nil {
			return bad, err
		}
		if _, err := f.ReadAt(got, i*diskChunk); err != nil && err != io.EOF {
			return bad, err
		}
		stamp(want, i, seed)
		if string(want) != string(got) {
			bad++
		}
	}
	return bad, nil
}

// CleanLeftovers удаляет пробные файлы, оставшиеся после аварийного
// завершения.
func CleanLeftovers(dir string) {
	l, _ := filepath.Glob(filepath.Join(dir, ".kuznya-*.tmp"))
	for _, p := range l {
		if st, err := os.Stat(p); err == nil && time.Since(st.ModTime()) > time.Hour {
			_ = os.Remove(p)
		}
	}
}

// SoakDisk читает пробный файл по кругу, пока не отменят ctx, и сверяет
// данные. Это часть общего испытания: важна не скорость, а безошибочность.
func SoakDisk(ctx context.Context, o DiskOptions) (res DiskSpeed, err error) {
	res = DiskSpeed{SeqRead: hw.None, SeqWrite: hw.None, Rand4K: hw.None, Latency: hw.None}
	size := o.Size / diskChunk * diskChunk
	if o.Free > 0 && o.Free < size*4 {
		return res, ErrNoSpace
	}
	f, err := os.CreateTemp(o.Dir, ".kuznya-*.tmp")
	if err != nil {
		return res, fmt.Errorf("пробный файл: %w", err)
	}
	name := f.Name()
	f.Close()
	defer os.Remove(name)
	w, direct, err := openAll(name, true, diskQueue)
	if err != nil {
		return res, err
	}
	defer w.Close()
	res.Direct = direct
	chunks := size / diskChunk
	quiet := func(_, _ float64) {}
	if _, err := sequential(ctx, w, chunks, true, quiet); err != nil {
		return res, ignoreCancel(ctx, err)
	}
	res.Written = float64(size)
	for ctx.Err() == nil {
		v, err := sequential(ctx, w, chunks, false, quiet)
		if err != nil {
			return res, ignoreCancel(ctx, err)
		}
		res.SeqRead = hw.Num(v)
		n, err := verify(ctx, w[0], chunks)
		res.Mismatches += n
		if err != nil {
			return res, ignoreCancel(ctx, err)
		}
	}
	return res, nil
}

// ignoreCancel отличает плановое окончание от настоящей ошибки.
func ignoreCancel(ctx context.Context, err error) error {
	if ctx.Err() != nil {
		return nil
	}
	return err
}
