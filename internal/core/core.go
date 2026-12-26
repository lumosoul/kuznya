// Package core связывает части программы: датчики, историю, испытания и
// предметы. Им пользуются и окно, и командная строка.
package core

import (
	"context"
	"sync"
	"time"

	"kuznya/internal/autostart"
	"kuznya/internal/awake"
	"kuznya/internal/condition"
	"kuznya/internal/hw"
	"kuznya/internal/journal"
	"kuznya/internal/market"
	"kuznya/internal/probe"
	"kuznya/internal/rating"
	"kuznya/internal/smith"
	"kuznya/internal/trial"
)

// Core — работающая программа.
type Core struct {
	Version string

	prober  probe.Prober
	store   *journal.Store
	catalog *market.Catalog
	engine  *trial.Engine

	inv     cached[hw.Inventory]
	history history
	// HistoryWait — сколько State ждёт журнал включений. Ноль означает «сколько
	// понадобится». Окно ждать не может: на Mac журнал читается до десяти секунд.
	HistoryWait time.Duration

	sampleMu sync.Mutex
	sample   hw.Sample
	collects bool // эта копия программы записывает статистику

	hubMu   sync.Mutex
	subs    map[chan Message]bool
	windows int
}

// Message — событие для подписчиков.
type Message struct {
	Type string // trial, sample, history
	Data any
}

// New собирает программу из частей.
func New(version string, p probe.Prober, s *journal.Store, c *market.Catalog) *Core {
	k := &Core{Version: version, prober: p, store: s, catalog: c, subs: map[chan Message]bool{}}
	k.inv = cached[hw.Inventory]{life: 45 * time.Second, load: p.Inventory}
	k.history = history{load: p.Sessions, late: func() { k.publish(Message{"history", nil}) }}
	k.engine = trial.NewEngine(trial.Env{
		Inventory: k.Inventory,
		Sample:    k.Sample,
		Emit: func(e trial.Event) {
			// Предметы собираются с учётом результата, поэтому сначала он
			// попадает в историю, а потом о нём узнаёт окно.
			if e.Result != nil {
				k.finish(*e.Result)
			}
			k.publish(Message{"trial", e})
		},
		Window: func() bool { k.hubMu.Lock(); defer k.hubMu.Unlock(); return k.windows > 0 },
		Awake:  awake.Hold,
		Limit: func(ctx context.Context) string {
			k.inv.drop()
			inv, _ := k.Inventory(ctx)
			return inv.CPU.Limit
		},
	})
	return k
}

// cached хранит результат медленного запроса и обновляет его, когда устареет.
type cached[T any] struct {
	mu   sync.Mutex
	life time.Duration
	load func(context.Context) (T, error)
	val  T
	at   time.Time
}

func (c *cached[T]) get(ctx context.Context) (T, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.at.IsZero() && time.Since(c.at) < c.life {
		return c.val, nil
	}
	v, err := c.load(ctx)
	if err != nil {
		if !c.at.IsZero() {
			return c.val, nil // лучше чуть устаревшие данные, чем никаких
		}
		return v, err
	}
	c.val, c.at = v, time.Now()
	return v, nil
}

func (c *cached[T]) drop() {
	c.mu.Lock()
	c.at = time.Time{}
	c.mu.Unlock()
}

// Inventory возвращает состав компьютера.
func (k *Core) Inventory(ctx context.Context) (hw.Inventory, error) { return k.inv.get(ctx) }

// Refresh заставляет опросить железо заново.
func (k *Core) Refresh() {
	k.inv.drop()
	k.history.drop()
}

// Sample снимает показания датчиков. Несколько потребителей получают один и
// тот же свежий замер: датчики незачем опрашивать дважды в одно мгновение.
func (k *Core) Sample(ctx context.Context) hw.Sample {
	k.sampleMu.Lock()
	defer k.sampleMu.Unlock()
	if !k.sample.Time.IsZero() && time.Since(k.sample.Time) < 400*time.Millisecond {
		return k.sample
	}
	k.sample = k.prober.Sample(ctx)
	if k.collects {
		_ = k.store.Observe(k.sample)
	}
	return k.sample
}

func (k *Core) setCollects(v bool) {
	k.sampleMu.Lock()
	k.collects = v
	k.sampleMu.Unlock()
}

// Watch снимает датчики с заданным шагом, пока не отменят ctx, и записывает
// статистику, если её не собирает другая копия программы.
func (k *Core) Watch(ctx context.Context, every time.Duration) {
	var release func()
	defer func() {
		if release != nil {
			k.setCollects(false)
			_ = k.store.Flush()
			release()
		}
	}()
	tick := time.NewTicker(every)
	defer tick.Stop()
	var tried, snapped, reloaded time.Time
	for {
		if release == nil && time.Since(tried) > 30*time.Second {
			tried = time.Now()
			if free, ok := k.store.Lock("collect"); ok {
				release = free
				_ = k.store.Compact(time.Now())
				k.setCollects(true)
			}
		}
		if release == nil && time.Since(reloaded) > 5*time.Minute {
			reloaded = time.Now()
			_ = k.store.Reload()
		}
		if release != nil && time.Since(snapped) > time.Hour {
			snapped = time.Now()
			if inv, err := k.Inventory(ctx); err == nil {
				_ = k.store.Snapshot(inv, time.Now())
			}
		}
		if _, busy := k.engine.Busy(); !busy {
			k.publish(Message{"sample", k.Sample(ctx)})
		}
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}

// --- Испытания ---

// Run проводит испытание и ждёт его окончания.
func (k *Core) Run(ctx context.Context, o trial.Options) (trial.Result, error) {
	return k.engine.Run(ctx, o)
}

// finish записывает итог испытания.
func (k *Core) finish(r trial.Result) {
	_ = k.store.AddTrial(r)
	// Испытание могло изменить показатели накопителя и нагреть железо.
	k.inv.drop()
}

// Stop останавливает испытание.
func (k *Core) Stop() bool { return k.engine.Stop() }

// Busy сообщает об идущем испытании.
func (k *Core) Busy() (trial.Event, bool) { return k.engine.Busy() }

// GPUReport принимает показания видеоядра от окна.
func (k *Core) GPUReport(g trial.GPUReport) bool { return k.engine.Report(g) }

// --- Подписка на события ---

// Subscribe подключает получателя событий. window означает, что это окно
// программы, которое умеет нагружать видеоядро.
func (k *Core) Subscribe(window bool) (<-chan Message, func()) {
	ch := make(chan Message, 256)
	k.hubMu.Lock()
	k.subs[ch] = true
	if window {
		k.windows++
	}
	k.hubMu.Unlock()
	var once sync.Once
	return ch, func() {
		once.Do(func() {
			k.hubMu.Lock()
			delete(k.subs, ch)
			if window {
				k.windows--
			}
			k.hubMu.Unlock()
		})
	}
}

func (k *Core) publish(m Message) {
	k.hubMu.Lock()
	defer k.hubMu.Unlock()
	for ch := range k.subs {
		select {
		case ch <- m:
		default: // получатель завис; испытание из-за него останавливаться не должно
		}
	}
}

// --- Состояние для окна и командной строки ---

// State — всё, что показывает программа.
type State struct {
	Version string         `json:"version"`
	Now     time.Time      `json:"now"`
	Machine hw.Machine     `json:"machine"`
	Forge   smith.Forge    `json:"forge"`
	Gaps    []hw.Gap       `json:"gaps"`
	Usage   journal.Usage  `json:"usage"`
	Reading bool           `json:"reading"` // журнал включений ещё читается
	Trials  []trial.Result `json:"trials"`  // от новых к старым
	Busy    *trial.Event   `json:"busy"`
	// Wear — снимки износа по устройствам, от старых к новым.
	Wear      map[string][]journal.Wear `json:"wear"`
	Limits    Limits                    `json:"limits"`
	Collector Collector                 `json:"collector"`
	Rules     Rules                     `json:"rules"`
	Sources   []market.Source           `json:"sources"`
	Built     string                    `json:"built"`
	DataDir   string                    `json:"dataDir"`
}

// Limits — заводские пределы, которые окно отмечает на графиках испытаний.
type Limits struct {
	CPUC    hw.Num `json:"cpuC"`
	BaseMHz hw.Num `json:"baseMHz"` // база, средняя по ядрам
	GPUC    hw.Num `json:"gpuC"`
	GPUMHz  hw.Num `json:"gpuMHz"`
}

func limits(inv hw.Inventory) Limits {
	l := Limits{CPUC: inv.CPU.TjMax, BaseMHz: inv.CPU.BaseMHz, GPUC: hw.None, GPUMHz: hw.None}
	seen, sum := map[int]bool{}, 0.0
	for _, t := range inv.CPU.Map {
		if !seen[t.Core] && t.BaseMHz.Known() {
			seen[t.Core] = true
			sum += float64(t.BaseMHz)
		}
	}
	if len(seen) > 0 {
		l.BaseMHz = hw.Num(sum / float64(len(seen)))
	}
	if len(inv.GPUs) > 0 {
		l.GPUC, l.GPUMHz = inv.GPUs[0].LimitC, inv.GPUs[0].MaxMHz
	}
	return l
}

// Collector — фоновый сбор статистики.
type Collector struct {
	Enabled bool   `json:"enabled"`
	Error   string `json:"error,omitempty"`
}

// Rules — пороги оценок: окно показывает их и рисует по ним шкалы.
type Rules struct {
	Rarity  []rating.RarityStep   `json:"rarity"`
	Class   []ClassRule           `json:"class"`
	Grade   []condition.GradeStep `json:"grade"`
	Example Example               `json:"example"`
}

// Example — рынок процессоров: на нём окно показывает, как работают пороги.
type Example struct {
	Curve  smith.Curve `json:"curve"`
	Median float64     `json:"median"`
}

// ClassRule — порог класса; у низшего порога нет.
type ClassRule struct {
	Class rating.Class `json:"id"`
	From  float64      `json:"from"`
}

// trialsShown — сколько последних испытаний получает окно.
const trialsShown = 60

// State собирает состояние программы.
func (k *Core) State(ctx context.Context) (State, error) {
	inv, err := k.Inventory(ctx)
	if err != nil {
		return State{}, err
	}
	now := time.Now()
	ss, read, serr := k.history.get(ctx, k.HistoryWait)
	ss = append([]hw.Session(nil), ss...)
	if n := len(ss); n > 0 {
		ss[n-1].End = now // последний сеанс — текущий
	}
	usage := journal.Summarize(ss, k.store.Hours(), now, 30)
	all := k.store.Trials()
	st := State{Version: k.Version, Now: now, Machine: inv.Machine, Gaps: append([]hw.Gap{}, inv.Gaps...), Usage: usage, Reading: !read, Trials: []trial.Result{},
		Forge:     smith.Build(smith.Input{Inventory: inv, Catalog: k.catalog, Trials: all, Usage: usage, Wear: k.store.WearOf}),
		Collector: Collector{Enabled: autostart.Enabled()}, Sources: k.catalog.File.Sources, Built: k.catalog.File.Built, DataDir: k.store.Path(),
		Rules: Rules{Rarity: rating.RaritySteps, Grade: condition.GradeSteps}}
	st.Limits, st.Wear = limits(inv), map[string][]journal.Wear{}
	for _, it := range st.Forge.Items {
		if h := k.store.WearOf(it.ID); len(h) > 0 {
			st.Wear[it.ID] = h
		}
	}
	cpus := k.catalog.Market(market.CPU)
	lo, hi, density := cpus.Density(64)
	st.Rules.Example = Example{smith.Curve{Lo: lo, Hi: hi, Density: density}, cpus.Median()}
	for _, c := range rating.ClassSteps {
		st.Rules.Class = append(st.Rules.Class, ClassRule{c.Class, max(c.From, -1)})
	}
	if serr != nil {
		st.Gaps = append(st.Gaps, hw.Gap{What: "История включений", Why: serr.Error()})
	}
	for i := len(all) - 1; i >= 0 && len(st.Trials) < trialsShown; i-- {
		st.Trials = append(st.Trials, all[i])
	}
	if e, ok := k.engine.Busy(); ok {
		st.Busy = &e
	}
	return st, nil
}

// SetCollector включает или выключает фоновый сбор статистики.
func (k *Core) SetCollector(on bool) error {
	if on {
		return autostart.Enable()
	}
	return autostart.Disable()
}
