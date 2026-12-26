// Package trial проводит испытания: нагружает железо, следит за датчиками,
// останавливает нагрузку при перегреве и собирает результат.
//
// Испытание только измеряет. Что означают числа — износ, класс или редкость, —
// решают другие пакеты.
package trial

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"sync"
	"time"

	"kuznya/internal/hw"
)

// Kind — что испытывается.
type Kind string

const (
	CPU  Kind = "cpu"
	GPU  Kind = "gpu"
	RAM  Kind = "ram"
	Disk Kind = "disk"
	Full Kind = "full" // всё сразу
)

// Options — заказ на испытание.
type Options struct {
	Kind    Kind   `json:"kind"`
	Target  string `json:"target,omitempty"` // какой накопитель или видеоядро
	Seconds int    `json:"seconds"`          // длительность нагрузки
}

// Point — показания датчиков во время испытания.
type Point struct {
	T         float64 `json:"t"` // секунд от начала
	Phase     string  `json:"phase"`
	CPUMHz    hw.Num  `json:"cpuMHz"`
	CPUTempC  hw.Num  `json:"cpuTempC"`
	GPUMHz    hw.Num  `json:"gpuMHz"`
	GPUTempC  hw.Num  `json:"gpuTempC"`
	GPULoad   hw.Num  `json:"gpuLoad"`
	DiskTempC hw.Num  `json:"diskTempC"`
	FanRPM    hw.Num  `json:"fanRPM"`
	Rate      hw.Num  `json:"rate"` // скорость работы в единицах фазы
}

// Event — сообщение о ходе испытания.
type Event struct {
	Trial   string  `json:"trial"`
	Kind    Kind    `json:"kind"`
	Target  string  `json:"target,omitempty"`
	Phase   string  `json:"phase"`
	Title   string  `json:"title"`
	Note    string  `json:"note,omitempty"`
	Unit    string  `json:"unit,omitempty"` // единицы скорости
	Seconds float64 `json:"seconds"`        // длительность фазы
	Frac    float64 `json:"frac"`           // готовность испытания, 0…1
	Left    float64 `json:"left"`           // осталось секунд
	Errors  int     `json:"errors"`
	Point   *Point  `json:"point,omitempty"`
	Result  *Result `json:"result,omitempty"`
}

// Status — чем закончилось испытание.
type Status string

const (
	Done     Status = "done"
	Stopped  Status = "stopped"  // остановил владелец
	Overheat Status = "overheat" // остановлено защитой
	Failed   Status = "failed"
)

// Result — итог испытания.
type Result struct {
	ID        string    `json:"id"`
	Kind      Kind      `json:"kind"`
	Target    string    `json:"target,omitempty"`
	Time      time.Time `json:"time"`
	Seconds   float64   `json:"seconds"`
	Status    Status    `json:"status"`
	Reason    string    `json:"reason,omitempty"`
	Hot       Kind      `json:"hot,omitempty"` // что перегрелось, если остановила защита
	OnBattery bool      `json:"onBattery,omitempty"`
	Limit     string    `json:"limit,omitempty"` // настройка, ограничившая частоту
	Noise     hw.Num    `json:"noise"`           // чужая загрузка процессора перед началом, %
	StartTemp hw.Num    `json:"startTempC"`      // температура процессора перед началом
	Machine   string    `json:"machine,omitempty"`

	CPU  *CPUResult  `json:"cpu,omitempty"`
	RAM  *RAMResult  `json:"ram,omitempty"`
	Disk *DiskResult `json:"disk,omitempty"`
	GPU  *GPUResult  `json:"gpu,omitempty"`

	MaxCPUTempC  hw.Num  `json:"maxCpuTempC"`
	MaxGPUTempC  hw.Num  `json:"maxGpuTempC"`
	MaxDiskTempC hw.Num  `json:"maxDiskTempC"`
	MaxFanRPM    hw.Num  `json:"maxFanRPM"`
	Throttles    hw.Num  `json:"throttles"` // сколько раз процессор сбросил частоту
	Track        []Point `json:"track,omitempty"`
}

// Faults — сколько ошибок нашло испытание во всех деталях вместе.
func (r Result) Faults() int64 {
	var n int64
	if r.CPU != nil {
		n += int64(r.CPU.Errors)
	}
	if r.RAM != nil {
		n += r.RAM.Errors
	}
	if r.Disk != nil {
		n += int64(r.Disk.Mismatches)
	}
	if r.GPU != nil {
		n += int64(r.GPU.Artifacts)
	}
	return n
}

// CPUResult — измерения процессора.
type CPUResult struct {
	PeakMHz      hw.Num  `json:"peakMHz"`      // лучшая частота одного ядра
	StartMHz     hw.Num  `json:"startMHz"`     // средняя частота ядер в начале нагрузки
	SustainedMHz hw.Num  `json:"sustainedMHz"` // средняя частота ядер в конце
	FastMHz      hw.Num  `json:"fastMHz"`      // то же отдельно по типам ядер
	EffMHz       hw.Num  `json:"effMHz"`
	BaseMHz      hw.Num  `json:"baseMHz"` // заводская база, средняя по тем же ядрам
	SingleRender float64 `json:"singleRender"`
	Render       float64 `json:"render"` // установившаяся скорость, млн лучей/с
	Vector       float64 `json:"vector"`
	Crypto       float64 `json:"crypto"`
	Pack         float64 `json:"pack"`
	Score        float64 `json:"score"` // в шкале каталога
	Errors       int     `json:"errors"`
	HoldTempC    hw.Num  `json:"holdTempC"` // температура, на которой держалась установившаяся частота
	Share        float64 `json:"share"`     // какую долю времени процессор достался испытанию, 0…1
}

// RAMResult — измерения памяти.
type RAMResult struct {
	ReadGBs   hw.Num `json:"readGBs"`
	WriteGBs  hw.Num `json:"writeGBs"`
	LatencyNs hw.Num `json:"latencyNs"`
	Checked   int64  `json:"checked"` // байт
	Passes    int    `json:"passes"`
	Errors    int64  `json:"errors"`
}

// DiskResult — измерения накопителя.
type DiskResult struct {
	ID         string  `json:"id"`      // какой накопитель испытывался
	SeqRead    hw.Num  `json:"seqRead"` // МБ/с
	SeqWrite   hw.Num  `json:"seqWrite"`
	Rand4K     hw.Num  `json:"rand4k"`
	LatencyUs  hw.Num  `json:"latencyUs"`
	Written    float64 `json:"written"` // сколько байт записало само испытание
	Mismatches int     `json:"mismatches"`
	Direct     bool    `json:"direct"`
	FreeShare  hw.Num  `json:"freeShare"` // доля свободного места на разделе, 0…1
	Foreign    hw.Num  `json:"foreign"`   // сколько МБ/с читали и писали другие программы перед замером
}

// GPUResult — измерения видеоядра.
type GPUResult struct {
	Renderer     string  `json:"renderer"`
	Software     bool    `json:"software"` // рисовал процессор, а не видеоядро
	PeakMHz      hw.Num  `json:"peakMHz"`
	SustainedMHz hw.Num  `json:"sustainedMHz"`
	StartRate    float64 `json:"startRate"` // млрд операций/с
	EndRate      float64 `json:"endRate"`
	Artifacts    int     `json:"artifacts"`
	Frames       int     `json:"frames"`
	Score        float64 `json:"score"` // в шкале каталога
	// Показания последней трети испытания: по ним видно, что сдержало частоту.
	TempC    hw.Num `json:"tempC"`
	CPUTempC hw.Num `json:"cpuTempC"`
	Load     hw.Num `json:"load"` // занятость того видеоядра, за которым следят датчики
}

// GPUReport — сообщение от окна программы, которое рисует нагрузку для
// видеоядра.
type GPUReport struct {
	Trial     string  `json:"trial"`
	Rate      float64 `json:"rate"`
	Frames    int     `json:"frames"`
	Artifacts int     `json:"artifacts"`
	Renderer  string  `json:"renderer"`
	Software  bool    `json:"software"`
	Done      bool    `json:"done"`
	Error     string  `json:"error,omitempty"`
}

// Env — всё, что нужно испытаниям от остальной программы.
type Env struct {
	Inventory func(context.Context) (hw.Inventory, error)
	Sample    func(context.Context) hw.Sample
	Emit      func(Event)
	// Awake удерживает компьютер от сна, пока не вызовут возвращённую функцию.
	Awake func() func()
	// Window сообщает, открыто ли окно программы: без него видеоядро
	// нагрузить нечем.
	Window func() bool
	// Limit перечитывает настройку, которая ограничивает частоту. Служба
	// thermald на ходу выключает турбо-режим и включает его обратно, поэтому
	// настройкой считается лишь то, что не изменилось за всё испытание.
	Limit func(context.Context) string
}

// Engine выполняет испытания по одному.
type Engine struct {
	env Env
	mu  sync.Mutex
	cur *run
}

// NewEngine создаёт исполнителя.
func NewEngine(env Env) *Engine {
	if env.Emit == nil {
		env.Emit = func(Event) {}
	}
	if env.Awake == nil {
		env.Awake = func() func() { return func() {} }
	}
	if env.Window == nil {
		env.Window = func() bool { return false }
	}
	if env.Limit == nil {
		env.Limit = func(context.Context) string { return "" }
	}
	return &Engine{env: env}
}

var (
	// ErrBusy — испытание уже идёт.
	ErrBusy = errors.New("испытание уже идёт")
	// ErrWindow — видеоядро нагружает окно программы, а оно закрыто.
	ErrWindow = errors.New("видеоядро испытывается в окне программы: откройте его")

	errStopped = errors.New("остановлено владельцем")
	errMemory  = errors.New("свободная память заканчивается, и она нужнее другим программам")
)

// overheat — причина остановки защитой.
type overheat struct {
	part Kind
	what string
}

func (o overheat) Error() string {
	return o.what + " горячее заводского предела"
}

// Busy сообщает, какое испытание идёт сейчас.
func (e *Engine) Busy() (Event, bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.cur == nil {
		return Event{}, false
	}
	return e.cur.event(), true
}

// Run проводит испытание и возвращает результат. Ошибка означает, что
// испытание не началось; всё, что случилось позже, описано в результате.
func (e *Engine) Run(ctx context.Context, o Options) (Result, error) {
	o.Seconds = min(max(o.Seconds, minSeconds[o.Kind]), 3600)
	if _, ok := minSeconds[o.Kind]; !ok {
		return Result{}, fmt.Errorf("неизвестное испытание %q", o.Kind)
	}
	if o.Kind == GPU && !e.env.Window() {
		return Result{}, ErrWindow
	}
	inv, err := e.env.Inventory(ctx)
	// В macOS и Windows опрос прерывается вместе с испытанием. Тогда это не
	// сбой опроса, а остановка: дальше она оформится обычным порядком.
	if err != nil && ctx.Err() == nil {
		return Result{}, err
	}
	var id [6]byte
	_, _ = rand.Read(id[:])
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	r := &run{env: e.env, inv: inv, opts: o, cancel: cancel, gpu: make(chan GPUReport, 64), started: time.Now(),
		res: Result{ID: hex.EncodeToString(id[:]), Kind: o.Kind, Target: o.Target, Time: time.Now(), Limit: inv.CPU.Limit, Noise: hw.None, StartTemp: hw.None,
			MaxCPUTempC: hw.None, MaxGPUTempC: hw.None, MaxDiskTempC: hw.None, MaxFanRPM: hw.None, Throttles: hw.None}}
	e.mu.Lock()
	if e.cur != nil {
		e.mu.Unlock()
		return Result{}, ErrBusy
	}
	e.cur = r
	e.mu.Unlock()
	res := r.execute(ctx)
	if res.Limit != "" && e.env.Limit(context.WithoutCancel(ctx)) != res.Limit {
		res.Limit = ""
	}
	// Место освобождается до сообщения об итоге: получив его, окно сразу
	// запускает следующее испытание из очереди.
	e.mu.Lock()
	e.cur = nil
	e.mu.Unlock()
	e.env.Emit(Event{Trial: res.ID, Kind: o.Kind, Target: res.Target, Phase: "done", Title: "Испытание окончено", Frac: 1, Result: &res})
	return res, nil
}

// Stop останавливает текущее испытание.
func (e *Engine) Stop() bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.cur == nil {
		return false
	}
	e.cur.cancel(errStopped)
	return true
}

// Report принимает показания видеоядра от окна программы.
func (e *Engine) Report(g GPUReport) bool {
	e.mu.Lock()
	r := e.cur
	e.mu.Unlock()
	if r == nil || r.res.ID != g.Trial {
		return false
	}
	select {
	case r.gpu <- g:
	default: // окно шлёт показания чаще, чем они нужны
	}
	return true
}
