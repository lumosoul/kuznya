package trial

import (
	"context"
	"errors"
	"math"
	"sort"
	"sync"
	"time"

	"kuznya/internal/bench"
	"kuznya/internal/hw"
)

// minSeconds — самая короткая нагрузка, при которой измерения ещё имеют
// смысл.
var minSeconds = map[Kind]int{CPU: 30, GPU: 15, RAM: 5, Disk: 5, Full: 30}

type phase struct {
	id, title, note, unit string
	seconds               float64
}

// run — одно испытание.
type run struct {
	env     Env
	inv     hw.Inventory
	opts    Options
	cancel  context.CancelCauseFunc
	gpu     chan GPUReport
	started time.Time

	mu     sync.Mutex
	res    Result
	phase  phase
	total  float64       // ожидаемая длительность всего испытания
	waited float64       // сколько из неё ушло на остывание сверх обычного
	rate   func() hw.Num // текущая скорость работы
	mhz    hw.Num        // частота, измеренная самой нагрузкой
	errors map[Kind]int  // найденные ошибки по частям компьютера
	hot    map[Kind]int  // сколько замеров подряд деталь горячее предела
	first  hw.Num        // счётчик сбросов частоты в начале
	latest hw.Sample     // последние показания датчиков
	floor  int64         // меньше стольких свободных байт памяти оставаться не должно
}

func (r *run) event() Event {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.eventLocked()
}

func (r *run) eventLocked() Event {
	t := time.Since(r.started).Seconds()
	total := max(r.total+max(r.waited, 0), 1)
	bad := 0
	for _, n := range r.errors {
		bad += n
	}
	return Event{Trial: r.res.ID, Kind: r.opts.Kind, Target: r.opts.Target, Phase: r.phase.id, Title: r.phase.title, Note: r.phase.note, Unit: r.phase.unit,
		Seconds: r.phase.seconds, Frac: min(t/total, 0.995), Left: max(total-t, 0), Errors: bad}
}

// enter начинает новую фазу.
func (r *run) enter(p phase) {
	r.mu.Lock()
	r.phase = p
	r.rate = nil
	e := r.eventLocked()
	r.mu.Unlock()
	r.env.Emit(e)
}

func (r *run) setRate(f func() hw.Num) {
	r.mu.Lock()
	r.rate = f
	r.mu.Unlock()
}

func (r *run) setErrors(part Kind, n int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.errors == nil {
		r.errors = map[Kind]int{}
	}
	r.errors[part] = n
}

// temp возвращает последнюю измеренную температуру процессора.
func (r *run) temp() hw.Num {
	r.mu.Lock()
	defer r.mu.Unlock()
	if time.Since(r.latest.Time) > 5*time.Second {
		return hw.None
	}
	return r.latest.CPUTempC
}

func (r *run) setClock(f hw.Num) {
	r.mu.Lock()
	r.mhz = f
	r.mu.Unlock()
}

// execute проводит испытание целиком и всегда возвращает результат.
func (r *run) execute(ctx context.Context) Result {
	defer r.env.Awake()()
	watch, stopWatch := context.WithCancel(ctx)
	var wg sync.WaitGroup
	quiet := r.calm(ctx)
	wg.Add(1)
	go func() {
		defer wg.Done()
		r.watch(watch)
	}()
	var err error
	switch r.opts.Kind {
	case CPU:
		err = r.runCPU(ctx)
	case RAM:
		err = r.runRAM(ctx, quiet)
	case Disk:
		err = r.runDisk(ctx, quiet)
	case GPU:
		err = r.runGPU(ctx, float64(r.opts.Seconds))
	case Full:
		err = r.runFull(ctx, quiet)
	}
	stopWatch()
	wg.Wait()

	r.mu.Lock()
	defer r.mu.Unlock()
	r.res.Seconds = time.Since(r.started).Seconds()
	r.res.Status = Done
	var hot overheat
	switch cause := context.Cause(ctx); {
	case errors.As(cause, &hot):
		r.res.Status, r.res.Reason, r.res.Hot = Overheat, hot.Error(), hot.part
	case errors.Is(cause, errMemory):
		r.res.Status, r.res.Reason = Failed, errMemory.Error()
	case errors.Is(cause, errStopped) || ctx.Err() != nil:
		r.res.Status, r.res.Reason = Stopped, errStopped.Error()
	case err != nil:
		r.res.Status, r.res.Reason = Failed, err.Error()
	}
	r.res.Track = thin(r.res.Track, 240)
	return r.res
}

const (
	coolC   = 62               // остывший процессор: на такой температуре разгон ещё не ограничен
	coolMax = 25 * time.Second // дольше ждать остывания нет смысла
	busyMBs = 20               // с такого чужого обмена накопитель считается занятым
)

// foreign — сколько МБ/с читают и пишут на накопители другие программы.
func foreign(s hw.Sample) float64 { return (s.DiskRead.Or(0) + s.DiskWrite.Or(0)) / 1e6 }

// calm измеряет чужую загрузку, даёт процессору остыть, а накопителю закончить
// чужую работу: разогретый кристалл не показывает предельной частоты, а занятый
// накопитель — скорости, даже если они новые.
func (r *run) calm(ctx context.Context) hw.Sample {
	r.total = 3 + float64(r.opts.Seconds)
	note := "Проверяю, не занят ли компьютер другими делами, и даю ему остыть"
	if r.opts.Kind == Disk {
		note = "Жду, пока другие программы закончат работать с накопителем"
	}
	r.enter(phase{id: "calm", title: "Затишье", note: note, seconds: 2})
	first := r.env.Sample(ctx)
	r.mu.Lock()
	r.first = first.Throttles
	r.mu.Unlock()
	last := first
	lowest, since := first.CPUTempC, time.Now()
	for from := time.Now(); ctx.Err() == nil; {
		sleep(ctx, time.Second)
		last = r.env.Sample(ctx)
		if t := last.CPUTempC; t.Known() && (!lowest.Known() || t < lowest-0.9) {
			lowest, since = t, time.Now()
		}
		spent := time.Since(from)
		if spent < 1900*time.Millisecond {
			continue
		}
		hot := last.CPUTempC.Or(0) > coolC && (r.opts.Kind == CPU || r.opts.Kind == Full) && time.Since(since) <= 5*time.Second
		busy := foreign(last) > busyMBs && r.opts.Kind == Disk
		if !hot && !busy || spent > coolMax {
			break
		}
	}
	r.mu.Lock()
	r.res.Noise, r.res.StartTemp = last.CPULoad, last.CPUTempC
	r.res.OnBattery = last.OnBattery || first.OnBattery
	r.waited = time.Since(r.started).Seconds() - 2
	r.mu.Unlock()
	return last
}

// watch раз в секунду снимает показания датчиков и следит за температурой.
func (r *run) watch(ctx context.Context) {
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
		s := r.env.Sample(ctx)
		if ctx.Err() != nil {
			return
		}
		r.mu.Lock()
		r.latest = s
		p := Point{T: math.Round(time.Since(r.started).Seconds()*10) / 10, Phase: r.phase.id, CPUMHz: s.CPUMHz, CPUTempC: s.CPUTempC, GPUMHz: s.GPUMHz, GPUTempC: s.GPUTempC,
			GPULoad: s.GPULoad, DiskTempC: s.DiskTempC, FanRPM: s.FanRPM, Rate: hw.None}
		if r.mhz.Or(0) > 0 {
			p.CPUMHz = r.mhz // своя частота точнее: она средняя по ядрам, а не лучшая
		}
		if r.rate != nil {
			p.Rate = r.rate()
		}
		r.res.Track = append(r.res.Track, p)
		top := func(dst *hw.Num, v hw.Num) {
			if v.Known() && (!dst.Known() || v > *dst) {
				*dst = v
			}
		}
		top(&r.res.MaxCPUTempC, s.CPUTempC)
		top(&r.res.MaxGPUTempC, s.GPUTempC)
		top(&r.res.MaxDiskTempC, s.DiskTempC)
		top(&r.res.MaxFanRPM, s.FanRPM)
		if s.Throttles.Known() && r.first.Known() {
			r.res.Throttles = s.Throttles - r.first
		}
		r.res.OnBattery = r.res.OnBattery || s.OnBattery
		if why, hot := r.tooHot(s); hot {
			r.cancel(why)
		}
		if s.RAMUsed.Known() && r.freeRAM(s) < r.floor {
			r.cancel(errMemory)
		}
		e := r.eventLocked()
		e.Point = &p
		r.mu.Unlock()
		r.env.Emit(e)
	}
}

// tooHot решает, пора ли остановить нагрузку. Процессор сам сбрасывает
// частоту на заводском пределе, поэтому работа на нём нормальна; остановка
// нужна, если температура его превысила и не падает.
func (r *run) tooHot(s hw.Sample) (overheat, bool) {
	if r.hot == nil {
		r.hot = map[Kind]int{}
	}
	check := func(part Kind, v hw.Num, limit float64) bool {
		if !v.Known() || float64(v) < limit {
			r.hot[part] = 0
			return false
		}
		r.hot[part]++
		return r.hot[part] >= 3
	}
	if check(CPU, s.CPUTempC, r.inv.CPU.TjMax.Or(105)+4) {
		return overheat{CPU, "процессор"}, true
	}
	gpu := 105.0
	if len(r.inv.GPUs) > 0 {
		// GeForce сообщает не предел, а порог около 83 °C, на котором карта
		// держится штатно. Останавливать испытание на нём рано.
		gpu = max(r.inv.GPUs[0].LimitC.Or(gpu), 95)
	}
	if check(GPU, s.GPUTempC, gpu+2) {
		return overheat{GPU, "видеоядро"}, true
	}
	disk := 90.0
	for _, d := range r.inv.Disks {
		if d.System || len(r.inv.Disks) == 1 {
			disk = d.Smart.CritC.Or(disk)
			if d.Kind == hw.HDD {
				disk = d.Smart.CritC.Or(65)
			}
		}
	}
	return overheat{Disk, "накопитель"}, check(Disk, s.DiskTempC, disk)
}

func sleep(ctx context.Context, d time.Duration) {
	select {
	case <-ctx.Done():
	case <-time.After(d):
	}
}

// thin прореживает запись датчиков, сохраняя начало и конец.
func thin(p []Point, n int) []Point {
	if len(p) <= n {
		return p
	}
	out := make([]Point, 0, n)
	for i := range n {
		out = append(out, p[i*(len(p)-1)/(n-1)])
	}
	return out
}

func median(v []float64) hw.Num {
	if len(v) == 0 {
		return hw.None
	}
	s := append([]float64(nil), v...)
	sort.Float64s(s)
	if n := len(s); n%2 == 0 {
		return hw.Num((s[n/2-1] + s[n/2]) / 2)
	}
	return hw.Num(s[len(s)/2])
}

func avg(v []float64) float64 {
	if len(v) == 0 {
		return 0
	}
	t := 0.0
	for _, x := range v {
		t += x
	}
	return t / float64(len(v))
}

// --- Процессор ---

func (r *run) runCPU(ctx context.Context) error {
	secs := float64(r.opts.Seconds)
	r.total = 2 + 5 + secs + 1
	c := &CPUResult{PeakMHz: hw.None, StartMHz: hw.None, SustainedMHz: hw.None, FastMHz: hw.None, EffMHz: hw.None, BaseMHz: hw.None, HoldTempC: hw.None}
	r.mu.Lock()
	r.res.CPU = c
	r.mu.Unlock()

	r.enter(phase{id: "single", title: "Одно ядро", note: "Ищу самое быстрое ядро и его предельную частоту", unit: "", seconds: 5})
	one := bench.MeasureSingle(ctx, r.inv.CPU, 4*time.Second)
	c.PeakMHz, c.SingleRender, c.Errors = one.PeakMHz, one.Render, one.Errors
	r.setClock(one.PeakMHz)
	if ctx.Err() != nil {
		return nil
	}
	load := bench.StartLoad(ctx, r.inv.CPU, bench.Render)
	defer load.Stop()
	defer r.setClock(hw.None)
	hold := min(max(secs*0.2, 12), 60)
	steps := []struct {
		id, title, note string
		work            bench.Work
		secs            float64
	}{
		{"render", "Все ядра", "Трассирую лучи на всех ядрах сразу", bench.Render, 6},
		{"crypto", "Шифрование", "Шифрую данные и проверяю отпечатки", bench.Crypto, 3},
		{"pack", "Сжатие", "Сжимаю текст и сверяю распакованное", bench.Pack, 3},
		{"vector", "Векторная арифметика", "Самая горячая нагрузка: проверяю каждый разряд", bench.Vector, 4},
		{"soak", "Прокаливание", "Чередую все нагрузки, пока температура не установится", bench.Mixed, secs - 16 - hold},
		{"hold", "Выдержка", "Смотрю, какую частоту процессор держит прогретым", bench.Render, hold},
	}
	for _, s := range steps {
		if s.secs < 1 {
			continue
		}
		unit := ""
		if s.work >= 0 {
			unit = bench.Works[s.work].Unit
		}
		load.Switch(s.work)
		load.Stats()
		r.enter(phase{id: s.id, title: s.title, note: s.note, unit: unit, seconds: s.secs})
		var rate, mhz, fast, eff, share, temp []float64
		for end := time.Now().Add(time.Duration(s.secs * float64(time.Second))); time.Until(end) > 200*time.Millisecond && ctx.Err() == nil; {
			sleep(ctx, time.Second)
			st := load.Stats()
			if ctx.Err() != nil {
				break
			}
			r.setErrors(CPU, one.Errors+st.Errors)
			c.Errors = one.Errors + st.Errors
			r.setClock(st.CoreMHz)
			if !c.StartMHz.Known() {
				c.StartMHz = st.CoreMHz
			}
			if s.work >= 0 {
				v := hw.Num(st.Rate[s.work])
				rate = append(rate, float64(v))
				r.setRate(func() hw.Num { return v })
			}
			if st.CoreMHz.Known() {
				mhz = append(mhz, float64(st.CoreMHz))
			}
			if st.FastMHz.Known() {
				fast = append(fast, float64(st.FastMHz))
			}
			if st.EffMHz.Known() {
				eff = append(eff, float64(st.EffMHz))
			}
			c.BaseMHz = st.BaseMHz
			share = append(share, st.Share)
			// Датчики опрашивает watch: на Mac один опрос занимает больше
			// секунды, и второй растянул бы испытание вдвое.
			if t := r.temp(); t.Known() {
				temp = append(temp, float64(t))
			}
		}
		// Первая секунда после смены нагрузки — переходный процесс.
		if len(rate) > 2 {
			rate = rate[1:]
		}
		switch s.id {
		case "crypto":
			c.Crypto = avg(rate)
		case "pack":
			c.Pack = avg(rate)
		case "vector":
			c.Vector = avg(rate)
		case "hold":
			if ctx.Err() == nil {
				c.SustainedMHz, c.FastMHz, c.EffMHz = median(mhz), median(fast), median(eff)
				c.Render, c.Share, c.HoldTempC = avg(rate), avg(share), median(temp)
				// Время, которое забрали другие программы, к железу не
				// относится: на свободном компьютере скорость была бы выше.
				c.Score = c.Render / max(c.Share, 0.5) * bench.RenderScale
			}
		}
	}
	return nil
}

// --- Память ---

func (r *run) freeRAM(s hw.Sample) int64 {
	return int64(float64(r.inv.RAM.Total) * (1 - s.RAMUsed.Or(60)/100))
}

// takeRAM возвращает свободную память и назначает остаток, который испытание
// обязано сохранить. Себе оно берёт не больше половины, но остальное могут
// занять другие программы, и тогда система закроет какую-нибудь из них.
func (r *run) takeRAM(s hw.Sample) int64 {
	free := r.freeRAM(s)
	r.mu.Lock()
	r.floor = min(free/4, 512<<20)
	r.mu.Unlock()
	return free
}

func (r *run) runRAM(ctx context.Context, s hw.Sample) error {
	secs := float64(r.opts.Seconds)
	free := r.takeRAM(s)
	// Система не должна начать выгружать программы на диск: остаётся запас.
	size := min(free/2, 16<<30)
	size = max(min(size, free-(3<<29)), 64<<20)
	r.total = 2 + 6 + max(secs, float64(size)/2e9*5)
	m := &RAMResult{ReadGBs: hw.None, WriteGBs: hw.None, LatencyNs: hw.None}
	r.mu.Lock()
	r.res.RAM = m
	r.mu.Unlock()
	r.enter(phase{id: "speed", title: "Пропускная способность", note: "Читаю и пишу память всеми ядрами", seconds: 5})
	sp := bench.MeasureRAM(ctx, r.inv.CPU, free, 5*time.Second)
	m.ReadGBs, m.WriteGBs, m.LatencyNs = sp.ReadGBs, sp.WriteGBs, sp.LatencyNs
	if ctx.Err() != nil {
		return nil
	}
	c := bench.CheckRAM(ctx, r.inv.CPU, size, time.Duration(secs*float64(time.Second)), func(name string, c bench.RAMCheck) {
		r.setErrors(RAM, int(min(c.Errors, math.MaxInt32)))
		r.enter(phase{id: "pattern", title: "Узоры", note: "Записываю и сверяю " + name, seconds: secs})
	})
	m.Checked, m.Passes, m.Errors = c.Bytes, c.Passes, c.Errors
	return nil
}

// --- Накопитель ---

func (r *run) disk() (hw.Disk, bool) {
	for _, d := range r.inv.Disks {
		if d.ID == r.opts.Target || r.opts.Target == "" {
			return d, true
		}
	}
	return hw.Disk{}, false
}

func (r *run) runDisk(ctx context.Context, quiet hw.Sample) error {
	d, ok := r.disk()
	if !ok {
		return errors.New("такого накопителя нет")
	}
	r.mu.Lock()
	r.res.Target = d.ID
	r.opts.Target = d.ID
	r.mu.Unlock()
	dir, at, ok := workDir(d)
	if !ok {
		return errors.New("на накопителе нет раздела, доступного для записи")
	}
	share := hw.None
	if at.Total > 0 {
		share = hw.Num(float64(at.Free) / float64(at.Total))
	}
	bench.CleanLeftovers(dir)
	size := int64(1 << 30)
	if d.Kind == hw.HDD || d.Kind == hw.Flash || d.Kind == hw.Drive {
		size = 256 << 20
	}
	r.total = 2 + 8 + float64(r.opts.Seconds)
	out := &DiskResult{ID: d.ID, SeqRead: hw.None, SeqWrite: hw.None, Rand4K: hw.None, LatencyUs: hw.None, FreeShare: share, Foreign: hw.Num(foreign(quiet))}
	r.mu.Lock()
	r.res.Disk = out
	r.mu.Unlock()
	notes := map[string][2]string{
		"Разметка":         {"layout", "Занимаю место под пробный файл"},
		"Запись":           {"write", "Пишу большими блоками мимо кэша"},
		"Чтение":           {"read", "Читаю большими блоками мимо кэша"},
		"Случайное чтение": {"random", "Прыгаю по файлу блоками по 4 КБ"},
	}
	last := ""
	var mu sync.Mutex
	v, err := bench.MeasureDisk(ctx, bench.DiskOptions{Dir: dir, Size: size, Free: at.Free, Rand: time.Duration(max(float64(r.opts.Seconds)/2, 2) * float64(time.Second)),
		Progress: func(name string, _, mbps float64) {
			mu.Lock()
			defer mu.Unlock()
			if name != last {
				last = name
				r.enter(phase{id: notes[name][0], title: name, note: notes[name][1], unit: "МБ/с", seconds: 3})
			}
			if mbps > 0 {
				r.setRate(func() hw.Num { return hw.Num(mbps) })
			}
		}})
	*out = DiskResult{ID: d.ID, SeqRead: v.SeqRead, SeqWrite: v.SeqWrite, Rand4K: v.Rand4K, LatencyUs: v.Latency, Written: v.Written, Mismatches: v.Mismatches, Direct: v.Direct, FreeShare: share, Foreign: out.Foreign}
	r.setErrors(Disk, v.Mismatches)
	if ctx.Err() != nil {
		return nil
	}
	if errors.Is(err, bench.ErrNoSpace) {
		return errors.New("на накопителе мало места для пробного файла: освободите хотя бы 256 МБ")
	}
	return err
}

// --- Видеоядро ---

// runGPU ждёт показаний от окна: само видеоядро нагружает WebGL.
func (r *run) runGPU(ctx context.Context, secs float64) error {
	g := &GPUResult{PeakMHz: hw.None, SustainedMHz: hw.None, TempC: hw.None, CPUTempC: hw.None, Load: hw.None}
	r.mu.Lock()
	r.res.GPU = g
	if r.opts.Kind == GPU {
		r.total = 2 + 3 + secs
	}
	r.mu.Unlock()
	if r.opts.Kind == GPU {
		r.enter(phase{id: "gpu", title: "Видеоядро", note: "Рисую тяжёлые кадры и сверяю их с эталоном", unit: "млрд операций/с", seconds: secs})
	}
	var rates []float64
	timeout := time.NewTimer(25 * time.Second) // первая сборка шейдеров бывает долгой
	defer timeout.Stop()
	from := time.Now()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-timeout.C:
			if len(rates) == 0 {
				return errors.New("окно программы не начало рисовать: проверьте, включено ли аппаратное ускорение браузера")
			}
			return errors.New("окно программы перестало отвечать")
		case v := <-r.gpu:
			timeout.Reset(15 * time.Second)
			if v.Error != "" {
				return errors.New(v.Error)
			}
			if v.Renderer != "" {
				g.Renderer, g.Software = v.Renderer, v.Software
			}
			if v.Rate > 0 {
				rates = append(rates, v.Rate)
				if r.opts.Kind == GPU {
					r.setRate(func() hw.Num { return hw.Num(v.Rate) })
				}
			}
			g.Artifacts, g.Frames = max(g.Artifacts, v.Artifacts), max(g.Frames, v.Frames)
			r.setErrors(GPU, g.Artifacts)
			if v.Done || time.Since(from).Seconds() > secs+30 {
				r.finishGPU(g, rates)
				return nil
			}
		}
	}
}

func (r *run) finishGPU(g *GPUResult, rates []float64) {
	r.mu.Lock()
	defer r.mu.Unlock()
	var track []Point
	for _, p := range r.res.Track {
		if p.Phase == "gpu" || p.Phase == "all" {
			track = append(track, p)
			if p.GPUMHz.Or(0) > 0 && (!g.PeakMHz.Known() || p.GPUMHz > g.PeakMHz) {
				g.PeakMHz = p.GPUMHz
			}
		}
	}
	// Установившийся режим — последняя треть.
	tail := func(f func(Point) hw.Num) hw.Num {
		var v []float64
		for _, p := range track[len(track)*2/3:] {
			if x := f(p); x.Known() {
				v = append(v, float64(x))
			}
		}
		return median(v)
	}
	if len(track) > 2 {
		g.SustainedMHz = tail(func(p Point) hw.Num {
			if p.GPUMHz == 0 {
				return hw.None // датчик застал видеоядро между кадрами
			}
			return p.GPUMHz
		})
		g.TempC, g.CPUTempC = tail(func(p Point) hw.Num { return p.GPUTempC }), tail(func(p Point) hw.Num { return p.CPUTempC })
		g.Load = tail(func(p Point) hw.Num { return p.GPULoad })
	}
	if n := len(rates); n > 0 {
		g.StartRate = avg(rates[:max(n/5, 1)])
		g.EndRate = avg(rates[n*2/3:])
		g.Score = g.EndRate * bench.GPUScale
	}
}

// --- Компьютер целиком ---

// runFull нагружает всё сразу. Частоты здесь ниже, чем в отдельных
// испытаниях: процессор и видеоядро делят питание и охлаждение. Поэтому
// общее испытание отвечает на другой вопрос: не ошибается ли компьютер и не
// перегревается ли под полной нагрузкой.
func (r *run) runFull(ctx context.Context, s hw.Sample) error {
	secs := float64(r.opts.Seconds)
	r.total = 2 + secs + 3
	r.enter(phase{id: "all", title: "Полная нагрузка", note: "Процессор, память, накопитель и видеоядро работают одновременно", unit: "", seconds: secs})
	limit, stop := context.WithTimeout(ctx, time.Duration(secs*float64(time.Second)))
	defer stop()
	c := &CPUResult{PeakMHz: hw.None, StartMHz: hw.None, SustainedMHz: hw.None, FastMHz: hw.None, EffMHz: hw.None, BaseMHz: hw.None, HoldTempC: hw.None}
	m := &RAMResult{ReadGBs: hw.None, WriteGBs: hw.None, LatencyNs: hw.None}
	d := &DiskResult{SeqRead: hw.None, SeqWrite: hw.None, Rand4K: hw.None, LatencyUs: hw.None, FreeShare: hw.None}
	r.mu.Lock()
	r.res.CPU, r.res.RAM, r.res.Disk = c, m, d
	r.mu.Unlock()
	var wg sync.WaitGroup
	fail := make(chan error, 3)
	spawn := func(f func() error) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := f(); err != nil {
				fail <- err
			}
		}()
	}
	load := bench.StartLoad(limit, r.inv.CPU, bench.Mixed)
	defer load.Stop()
	defer r.setClock(hw.None)
	free := r.takeRAM(s)
	spawn(func() error {
		k := bench.CheckRAM(limit, r.inv.CPU, max(min(free/4, 4<<30), 64<<20), time.Duration(secs*float64(time.Second)), func(_ string, k bench.RAMCheck) {
			r.setErrors(RAM, int(min(k.Errors, math.MaxInt32)))
		})
		m.Checked, m.Passes, m.Errors = k.Bytes, k.Passes, k.Errors
		return nil
	})
	if disk, ok := r.disk(); ok {
		if dir, space, ok := workDir(disk); ok {
			d.ID = disk.ID
			spawn(func() error {
				v, err := bench.SoakDisk(limit, bench.DiskOptions{Dir: dir, Size: 256 << 20, Free: space.Free})
				d.Written, d.Mismatches, d.SeqRead, d.Direct = v.Written, v.Mismatches, v.SeqRead, v.Direct
				r.setErrors(Disk, v.Mismatches)
				if errors.Is(err, bench.ErrNoSpace) {
					return nil // остальные части проверить всё равно можно
				}
				return err
			})
		}
	}
	if r.env.Window() {
		spawn(func() error { return r.runGPU(ctx, secs) })
	}
	var mhz []float64
	for limit.Err() == nil {
		sleep(limit, time.Second)
		st := load.Stats()
		if limit.Err() != nil {
			break
		}
		r.setClock(st.CoreMHz)
		if st.CoreMHz.Known() {
			mhz = append(mhz, float64(st.CoreMHz))
		}
		if !c.StartMHz.Known() {
			c.StartMHz = st.CoreMHz
		}
		c.BaseMHz, c.Errors = st.BaseMHz, st.Errors
		r.setErrors(CPU, st.Errors)
	}
	load.Stop()
	wg.Wait()
	if n := len(mhz); n > 0 {
		c.SustainedMHz = median(mhz[n*2/3:])
	}
	select {
	case err := <-fail:
		return err
	default:
		return nil
	}
}
