package trial

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"kuznya/internal/hw"
)

// stand — испытательный стенд с поддельными датчиками.
type stand struct {
	mu     sync.Mutex
	sample hw.Sample
	inv    hw.Inventory
	limit  string // что скажет перечитанная настройка
	window bool
	events []Event
	engine *Engine
	onDone func()
}

func newStand() *stand {
	s := &stand{sample: hw.EmptySample(time.Now()), window: true}
	s.sample.CPUTempC, s.sample.CPULoad, s.sample.GPUMHz, s.sample.GPUTempC, s.sample.GPULoad, s.sample.Throttles, s.sample.RAMUsed = 50, 3, 1200, 60, 99, 7, 50
	s.inv = hw.Inventory{CPU: hw.CPU{TjMax: 95, BoostMHz: hw.None, BaseMHz: hw.None}, GPUs: []hw.GPU{{ID: "g", LimitC: 90}}, RAM: hw.RAM{Total: 1 << 30}}
	s.engine = NewEngine(Env{
		Inventory: func(context.Context) (hw.Inventory, error) { return s.inv, nil },
		Sample:    func(context.Context) hw.Sample { s.mu.Lock(); defer s.mu.Unlock(); return s.sample },
		Window:    func() bool { return s.window },
		Limit:     func(context.Context) string { return s.limit },
		Emit: func(e Event) {
			s.mu.Lock()
			s.events = append(s.events, e)
			s.mu.Unlock()
			if e.Result != nil && s.onDone != nil {
				s.onDone()
			}
		},
	})
	return s
}

func (s *stand) set(f func(*hw.Sample)) { s.mu.Lock(); f(&s.sample); s.mu.Unlock() }

// phase ждёт начала фазы и возвращает код испытания.
func (s *stand) phase(t *testing.T, id string) string {
	t.Helper()
	for range 600 {
		if e, ok := s.engine.Busy(); ok && e.Phase == id {
			return e.Trial
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("фаза %q не началась", id)
	return ""
}

type outcome struct {
	r   Result
	err error
}

func (s *stand) start(o Options) <-chan outcome {
	c := make(chan outcome, 1)
	go func() { r, err := s.engine.Run(context.Background(), o); c <- outcome{r, err} }()
	return c
}

func wait(t *testing.T, c <-chan outcome) Result {
	t.Helper()
	select {
	case o := <-c:
		if o.err != nil {
			t.Fatal(o.err)
		}
		return o.r
	case <-time.After(40 * time.Second):
		t.Fatal("испытание не закончилось")
	}
	return Result{}
}

// Видеоядро нагружает окно, а исполнитель собирает его показания и датчики.
func TestGPUTrial(t *testing.T) {
	t.Parallel()
	s := newStand()
	s.inv.CPU.Limit, s.limit = "тихий режим", "" // к концу испытания ограничение исчезло
	free := false
	s.onDone = func() { _, busy := s.engine.Busy(); free = !busy }
	c := s.start(Options{Kind: GPU, Target: "g", Seconds: 15})
	id := s.phase(t, "gpu")
	if _, err := s.engine.Run(context.Background(), Options{Kind: GPU}); !errors.Is(err, ErrBusy) {
		t.Errorf("второе испытание началось: %v", err)
	}
	if s.engine.Report(GPUReport{Trial: "чужое", Rate: 1}) {
		t.Error("приняты показания чужого испытания")
	}
	for i := range 6 {
		if i == 3 {
			s.set(func(x *hw.Sample) { x.GPUMHz, x.GPUTempC, x.CPUTempC, x.Throttles = 900, 80, 70, 12 })
		}
		s.engine.Report(GPUReport{Trial: id, Rate: 800 - float64(i)*50, Frames: 100 * (i + 1), Artifacts: i / 4, Renderer: "Проба"})
		time.Sleep(1100 * time.Millisecond)
	}
	s.engine.Report(GPUReport{Trial: id, Rate: 550, Frames: 700, Done: true})
	r := wait(t, c)
	g := r.GPU
	if r.Status != Done || g == nil || g.Renderer != "Проба" || g.Frames != 700 || g.Artifacts != 1 {
		t.Fatalf("итог: %+v, %+v", r, g)
	}
	if g.PeakMHz != 1200 || g.SustainedMHz != 900 || g.TempC != 80 || g.CPUTempC != 70 || g.Load != 99 {
		t.Errorf("датчики: %+v", g)
	}
	if g.StartRate <= g.EndRate || g.EndRate > 620 || g.Score <= 0 {
		t.Errorf("скорость: %+v", g)
	}
	if r.Limit != "" {
		t.Errorf("временное ограничение осталось в итоге: %q", r.Limit)
	}
	if r.Throttles != 5 || r.MaxGPUTempC != 80 || r.MaxCPUTempC != 70 || r.Noise != 3 || len(r.Track) < 5 {
		t.Errorf("общие показания: %+v", r)
	}
	if !free {
		t.Error("окно узнало об итоге раньше, чем освободилось место для следующего испытания")
	}
	last := 0.0
	for _, e := range s.events {
		if e.Frac < last-0.02 && e.Result == nil {
			t.Errorf("готовность пошла назад: %.2f после %.2f", e.Frac, last)
		}
		last = e.Frac
	}
	if e := s.events[len(s.events)-2]; e.Errors != 1 {
		t.Errorf("ошибки не видны по ходу испытания: %+v", e)
	}
}

func TestTrialDoesNotStart(t *testing.T) {
	t.Parallel()
	s := newStand()
	if _, err := s.engine.Run(context.Background(), Options{Kind: "тостер"}); err == nil {
		t.Error("началось неизвестное испытание")
	}
	s.window = false
	if _, err := s.engine.Run(context.Background(), Options{Kind: GPU}); !errors.Is(err, ErrWindow) {
		t.Errorf("видеоядро испытывается без окна: %v", err)
	}
	if s.engine.Stop() {
		t.Error("остановлено то, чего нет")
	}
}

func TestTrialEnds(t *testing.T) {
	t.Parallel()
	for name, x := range map[string]struct {
		do     func(*stand, string)
		status Status
		reason string
	}{
		"остановил владелец":  {func(s *stand, _ string) { s.engine.Stop() }, Stopped, "остановлено"},
		"процессор перегрет":  {func(s *stand, _ string) { s.set(func(x *hw.Sample) { x.CPUTempC = 101 }) }, Overheat, "процессор горячее"},
		"видеоядро перегрето": {func(s *stand, _ string) { s.set(func(x *hw.Sample) { x.GPUTempC = 99 }) }, Overheat, "видеоядро горячее"},
		"ошибка окна":         {func(s *stand, id string) { s.engine.Report(GPUReport{Trial: id, Error: "нет WebGL"}) }, Failed, "нет WebGL"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			s := newStand()
			c := s.start(Options{Kind: GPU, Seconds: 15})
			x.do(s, s.phase(t, "gpu"))
			if r := wait(t, c); r.Status != x.status || !strings.Contains(r.Reason, x.reason) || (r.Hot != "") != (x.status == Overheat) {
				t.Errorf("%s, %q, перегрелось %q", r.Status, r.Reason, r.Hot)
			}
			if _, busy := s.engine.Busy(); busy {
				t.Error("испытание окончено, а исполнитель занят")
			}
		})
	}
}

// На заводском пределе процессор работать имеет право: он сам сбрасывает
// частоту. Останавливать нужно, только когда предел превышен и это не случайный
// всплеск датчика.
func TestTooHot(t *testing.T) {
	r := &run{inv: hw.Inventory{CPU: hw.CPU{TjMax: 95}, Disks: []hw.Disk{{System: true, Kind: hw.NVMe, Smart: hw.NoSmart()}}}}
	at := func(cpu, disk hw.Num) string {
		s := hw.EmptySample(time.Now())
		s.CPUTempC, s.DiskTempC = cpu, disk
		if o, hot := r.tooHot(s); hot {
			return o.Error()
		}
		return ""
	}
	for range 10 {
		if w := at(95, 80); w != "" {
			t.Fatalf("остановлено на пределе: %s", w)
		}
	}
	at(120, 40)
	at(120, 40)
	if at(80, 40); at(120, 40) != "" {
		t.Error("остановлено из-за всплеска")
	}
	at(120, 40)
	if at(120, 40) == "" {
		t.Error("перегрев не замечен")
	}
	at(60, 95)
	at(60, 95)
	if w := at(60, 95); !strings.Contains(w, "накопитель") {
		t.Errorf("перегрев накопителя не замечен: %q", w)
	}
}

func TestThin(t *testing.T) {
	p := make([]Point, 1000)
	for i := range p {
		p[i].T = float64(i)
	}
	q := thin(p, 240)
	if len(q) != 240 || q[0].T != 0 || q[239].T != 999 {
		t.Errorf("%d точек от %v до %v", len(q), q[0].T, q[len(q)-1].T)
	}
	if len(thin(p[:5], 240)) != 5 {
		t.Error("короткая запись изменилась")
	}
}

// Настоящая нагрузка на память: короткая, но от начала до конца.
func TestRAMTrial(t *testing.T) {
	if testing.Short() {
		t.Skip("занимает память и несколько секунд")
	}
	s := newStand()
	r := wait(t, s.start(Options{Kind: RAM, Seconds: 5}))
	if r.Status != Done || r.RAM == nil || r.RAM.Errors != 0 || r.RAM.Passes < 1 || r.RAM.Checked < 32<<20 || r.RAM.ReadGBs.Or(0) <= 0 {
		t.Errorf("%+v, %+v", r, r.RAM)
	}
	seen := map[string]bool{}
	for _, e := range s.events {
		seen[e.Phase] = true
	}
	for _, p := range []string{"calm", "speed", "pattern", "done"} {
		if !seen[p] {
			t.Errorf("не было фазы %q", p)
		}
	}
}

// Владелец передумал, пока программа ещё опрашивала железо.
func TestStoppedDuringInventory(t *testing.T) {
	s := newStand()
	mute := errors.New("команда sysctl не ответила")
	s.engine.env.Inventory = func(ctx context.Context) (hw.Inventory, error) { return hw.Inventory{}, mute }
	if _, err := s.engine.Run(t.Context(), Options{Kind: RAM}); !errors.Is(err, mute) {
		t.Errorf("настоящий сбой опроса: %v", err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if r, err := s.engine.Run(ctx, Options{Kind: RAM}); err != nil || r.Status != Stopped {
		t.Errorf("%q, %v", r.Status, err)
	}
}

// Пока шло испытание, память заняла другая программа. Надо уступить, иначе
// система закроет кого-нибудь силой.
func TestMemoryRunsOut(t *testing.T) {
	if testing.Short() {
		t.Skip("занимает память")
	}
	s := newStand()
	c := s.start(Options{Kind: RAM, Seconds: 60})
	s.phase(t, "pattern")
	s.set(func(x *hw.Sample) { x.RAMUsed = 86 }) // осталось 143 МБ из 512, это ещё терпимо
	time.Sleep(2200 * time.Millisecond)
	if _, busy := s.engine.Busy(); !busy {
		t.Fatal("испытание прервано раньше времени")
	}
	s.set(func(x *hw.Sample) { x.RAMUsed = 95 })
	from := time.Now()
	if r := wait(t, c); r.Status != Failed || !strings.Contains(r.Reason, "память заканчивается") || time.Since(from) > 4*time.Second {
		t.Errorf("%s, %q, через %v", r.Status, r.Reason, time.Since(from))
	}
}

// Накопитель начинают мерить, только когда другие программы его отпустили.
func TestWaitsForQuietDisk(t *testing.T) {
	t.Parallel()
	s := newStand()
	s.set(func(x *hw.Sample) { x.DiskWrite, x.DiskRead = 300e6, 0 })
	from := time.Now()
	c := s.start(Options{Kind: Disk, Seconds: 4})
	s.phase(t, "calm")
	time.Sleep(3500 * time.Millisecond)
	if _, busy := s.engine.Busy(); !busy {
		t.Fatal("испытание не дождалось тишины")
	}
	s.set(func(x *hw.Sample) { x.DiskWrite = 1e6 })
	r := wait(t, c)
	if d := time.Since(from); d < 3500*time.Millisecond || d > 7*time.Second {
		t.Errorf("ожидание заняло %v", d)
	}
	if r.Status != Failed || !strings.Contains(r.Reason, "накопителя нет") {
		t.Errorf("стенд без накопителя: %s, %q", r.Status, r.Reason)
	}
}
