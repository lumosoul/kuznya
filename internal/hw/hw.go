// Package hw описывает железо: что нашли в компьютере, какие показатели
// сообщило само устройство и какие заводские значения известны.
package hw

import (
	"encoding/json"
	"math"
	"time"
)

// Num — число, которого может не быть. Отсутствующее значение пишется в JSON
// как null, чтобы «нет данных» нельзя было спутать с нулём.
type Num float64

// None — нет данных.
var None = Num(math.NaN())

// Known сообщает, есть ли значение.
func (n Num) Known() bool { return !math.IsNaN(float64(n)) && !math.IsInf(float64(n), 0) }

// Or возвращает значение или запасной вариант.
func (n Num) Or(v float64) float64 {
	if n.Known() {
		return float64(n)
	}
	return v
}

func (n Num) MarshalJSON() ([]byte, error) {
	if !n.Known() {
		return []byte("null"), nil
	}
	return json.Marshal(float64(n))
}

func (n *Num) UnmarshalJSON(b []byte) error {
	if string(b) == "null" {
		*n = None
		return nil
	}
	return json.Unmarshal(b, (*float64)(n))
}

// Inventory — всё найденное железо.
type Inventory struct {
	Machine   Machine   `json:"machine"`
	CPU       CPU       `json:"cpu"`
	GPUs      []GPU     `json:"gpus"`
	RAM       RAM       `json:"ram"`
	Disks     []Disk    `json:"disks"`
	Batteries []Battery `json:"batteries"`
	// Gaps — что узнать не удалось и как это исправить. Показывается
	// владельцу: молчаливый пропуск выглядел бы как «всё в порядке».
	Gaps []Gap `json:"gaps"`
}

// Gap — пробел в данных.
type Gap struct {
	What string `json:"what"`
	Why  string `json:"why"`
	Fix  string `json:"fix,omitempty"`
}

// Form — исполнение компьютера.
type Form string

const (
	Laptop   Form = "laptop"
	Desktop  Form = "desktop"
	AllInOne Form = "aio"
	Mini     Form = "mini"
	Server   Form = "server"
	Tablet   Form = "tablet"
	Virtual  Form = "vm"
)

// Machine — компьютер в целом.
type Machine struct {
	Vendor   string    `json:"vendor"`
	Model    string    `json:"model"`
	Form     Form      `json:"form"`
	Board    string    `json:"board,omitempty"`
	BIOS     string    `json:"bios,omitempty"`
	BIOSDate string    `json:"biosDate,omitempty"`
	OS       string    `json:"os"`       // «Ubuntu 26.04 LTS»
	Platform string    `json:"platform"` // linux, windows, darwin
	Kernel   string    `json:"kernel,omitempty"`
	Arch     string    `json:"arch"`
	BootTime time.Time `json:"bootTime"`
	Virtual  bool      `json:"virtual"`
}

// CPU — процессор.
type CPU struct {
	Name    string `json:"name"`
	Vendor  string `json:"vendor,omitempty"`
	Sockets int    `json:"sockets"`
	Cores   int    `json:"cores"`
	Threads int    `json:"threads"`
	// Kinds — ядра гибридного процессора по видам, от быстрых к медленным.
	// Пусто, если все ядра одинаковы.
	Kinds    []CoreKind `json:"kinds,omitempty"`
	BaseMHz  Num        `json:"baseMHz"`  // заводская базовая частота
	BoostMHz Num        `json:"boostMHz"` // заводская предельная частота
	ClockSrc string     `json:"clockSrc,omitempty"`
	TjMax    Num        `json:"tjMax"` // заводской предел температуры, °C
	TempC    Num        `json:"tempC"`
	CacheL2  int64      `json:"cacheL2,omitempty"` // байт, суммарно
	CacheL3  int64      `json:"cacheL3,omitempty"`
	// Сколько раз с момента включения процессор сбрасывал частоту из-за
	// перегрева и сколько времени это заняло.
	ThrottleCount Num `json:"throttleCount"`
	ThrottleSec   Num `json:"throttleSec"`
	// ZoneTemp означает, что датчик стоит на плате: ядра могут быть заметно
	// горячее его показаний.
	ZoneTemp bool `json:"zoneTemp,omitempty"`
	// Limit объясняет, какая настройка системы не даёт процессору работать на
	// полной частоте. Пока она включена, частота ничего не говорит об износе.
	Limit string `json:"limit,omitempty"`
	// Map описывает каждый логический процессор. Пусто, если система не
	// рассказывает о строении процессора или не даёт закреплять потоки.
	Map []Thread `json:"map,omitempty"`
}

// CoreKind — ядра одного вида.
type CoreKind struct {
	Name  string `json:"name"` // «производительные»
	Count int    `json:"count"`
}

// Hybrid описывает процессор с ядрами двух видов. Если экономичных нет,
// процессор обычный.
func Hybrid(fast, eco int) []CoreKind {
	if fast <= 0 || eco <= 0 {
		return nil
	}
	return []CoreKind{{"производительные", fast}, {"экономичные", eco}}
}

// Thread — логический процессор.
type Thread struct {
	ID       int  `json:"id"`
	Core     int  `json:"core"`          // у потоков одного ядра номер общий
	Eff      bool `json:"eff,omitempty"` // энергоэффективное ядро
	BaseMHz  Num  `json:"baseMHz"`
	BoostMHz Num  `json:"boostMHz"`
}

// GPU — видеоядро.
type GPU struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	Vendor     string `json:"vendor,omitempty"`
	Integrated bool   `json:"integrated"`
	Cores      int    `json:"cores,omitempty"` // для чипов Apple
	VRAM       int64  `json:"vram,omitempty"`  // байт
	Driver     string `json:"driver,omitempty"`
	MaxMHz     Num    `json:"maxMHz"` // заводская предельная частота
	MHz        Num    `json:"mhz"`
	TempC      Num    `json:"tempC"`
	LimitC     Num    `json:"limitC"`
	Load       Num    `json:"load"`
	Link       Link   `json:"link"`
}

// Link — соединение PCI Express или SATA: как подключено сейчас и что
// возможно.
type Link struct {
	Gen      int     `json:"gen,omitempty"`
	Width    int     `json:"width,omitempty"`
	MaxGen   int     `json:"maxGen,omitempty"`
	MaxWidth int     `json:"maxWidth,omitempty"`
	SATA     float64 `json:"sata,omitempty"` // скорость канала SATA, Гбит/с
}

// RAM — оперативная память.
type RAM struct {
	Total     int64  `json:"total"` // байт
	Type      string `json:"type"`  // DDR5, LPDDR4X…
	Soldered  bool   `json:"soldered"`
	RatedMTs  Num    `json:"ratedMTs"`  // паспортная скорость микросхем
	ActualMTs Num    `json:"actualMTs"` // на какой скорости работают сейчас
	BusBits   int    `json:"busBits"`   // ширина шины, бит (0 — неизвестна)
	BusSure   bool   `json:"busSure"`   // ширина известна точно, а не оценена
	// GPUBus — такую широкую шину целиком загружает только видеоядро.
	// Процессор читает медленнее, и это не износ.
	GPUBus     bool     `json:"gpuBus,omitempty"`
	Modules    []Module `json:"modules"`
	ECCErrors  Num      `json:"eccErrors"`  // исправленные ошибки ECC, если их считает ОС
	ECCUncorr  Num      `json:"eccUncorr"`  // неисправленные ошибки ECC
	SlotsTotal int      `json:"slotsTotal"` // 0 — неизвестно
}

// Module — планка или микросхема памяти.
type Module struct {
	Slot      string `json:"slot"`
	Bank      string `json:"bank,omitempty"`
	Size      int64  `json:"size"`
	Type      string `json:"type,omitempty"`
	Form      string `json:"form,omitempty"`
	RatedMTs  Num    `json:"ratedMTs"`
	ActualMTs Num    `json:"actualMTs"`
	Maker     string `json:"maker,omitempty"`
	Part      string `json:"part,omitempty"`
}

// DiskKind — тип накопителя.
type DiskKind string

const (
	NVMe    DiskKind = "nvme"
	SATASSD DiskKind = "ssd"
	HDD     DiskKind = "hdd"
	Flash   DiskKind = "flash" // eMMC, SD, USB-накопители
	Drive   DiskKind = "drive" // есть ли механика, выяснить не удалось
)

// Disk — накопитель.
type Disk struct {
	ID     string   `json:"id"` // стабильный идентификатор без серийного номера
	Device string   `json:"device"`
	Model  string   `json:"model"`
	Kind   DiskKind `json:"kind"`
	Bus    string   `json:"bus,omitempty"`
	Size   int64    `json:"size"`
	RPM    int      `json:"rpm,omitempty"`
	System bool     `json:"system"` // на нём установлена текущая ОС
	Link   Link     `json:"link"`
	Mounts []Mount  `json:"mounts"`
	Smart  Smart    `json:"smart"`
}

// Mount — смонтированный раздел.
type Mount struct {
	Path  string `json:"path"`
	FS    string `json:"fs,omitempty"`
	Total int64  `json:"total"`
	Free  int64  `json:"free"`
	// Same — ещё одна точка подключения уже перечисленного места: подтом
	// btrfs, второй том APFS в общем контейнере. Объём у них общий.
	Same bool `json:"same,omitempty"`
}

// Smart — самодиагностика накопителя, приведённая к общему виду.
type Smart struct {
	Available bool   `json:"available"`
	Source    string `json:"source,omitempty"`
	Failing   bool   `json:"failing"` // накопитель сам сообщает об отказе
	Warning   string `json:"warning,omitempty"`
	// Ресурс.
	LifeLeft       Num `json:"lifeLeft"` // остаток ресурса ячеек, %
	Spare          Num `json:"spare"`    // запас резервных блоков, %
	SpareThreshold Num `json:"spareThreshold"`
	// Статистика использования.
	Hours           Num `json:"hours"`
	PowerCycles     Num `json:"powerCycles"`
	UnsafeShutdowns Num `json:"unsafeShutdowns"`
	Written         Num `json:"written"` // байт
	Read            Num `json:"read"`    // байт
	// Неисправности.
	MediaErrors   Num `json:"mediaErrors"`
	Reallocated   Num `json:"reallocated"`   // переназначенные секторы
	ReallocNorm   Num `json:"reallocNorm"`   // запас по ним, % (нормировка производителя)
	Pending       Num `json:"pending"`       // нестабильные секторы
	Uncorrectable Num `json:"uncorrectable"` // нечитаемые секторы
	CRCErrors     Num `json:"crcErrors"`     // ошибки интерфейса (обычно кабель)
	SpinRetry     Num `json:"spinRetry"`
	LoadCycles    Num `json:"loadCycles"`
	// Температура.
	TempC  Num `json:"tempC"`
	WarnC  Num `json:"warnC"` // заводские пороги
	CritC  Num `json:"critC"`
	HotMin Num `json:"hotMin"` // минут выше порога за всю жизнь
}

// NoSmart — пустая самодиагностика: все поля неизвестны.
func NoSmart() Smart {
	return Smart{
		LifeLeft: None, Spare: None, SpareThreshold: None, Hours: None, PowerCycles: None, UnsafeShutdowns: None,
		Written: None, Read: None, MediaErrors: None, Reallocated: None, ReallocNorm: None, Pending: None,
		Uncorrectable: None, CRCErrors: None, SpinRetry: None, LoadCycles: None, TempC: None, WarnC: None,
		CritC: None, HotMin: None,
	}
}

// Battery — аккумулятор.
type Battery struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Maker     string `json:"maker,omitempty"`
	Chemistry string `json:"chemistry,omitempty"`
	DesignWh  Num    `json:"designWh"` // заводская ёмкость
	FullWh    Num    `json:"fullWh"`   // ёмкость при полном заряде сейчас
	NowWh     Num    `json:"nowWh"`
	Cycles    Num    `json:"cycles"`
	RatedCyc  Num    `json:"ratedCycles"` // ресурс по паспорту, если известен
	Percent   Num    `json:"percent"`
	Source    string `json:"source,omitempty"` // кто сообщил нынешнюю ёмкость
	State     string `json:"state,omitempty"`  // charging, discharging, full, idle
	Plugged   bool   `json:"plugged"`          // подключено внешнее питание
	PowerW    Num    `json:"powerW"`
	VoltageV  Num    `json:"voltageV"`
	TempC     Num    `json:"tempC"`
	LimitPct  Num    `json:"limitPct"` // ограничение заряда, если включено
	// Health — % заводской ёмкости. Заполняется, только когда самих ёмкостей
	// аккумулятор не сообщает.
	Health float64 `json:"health,omitempty"`
}

// Sample — один замер телеметрии.
type Sample struct {
	Time      time.Time `json:"t"`
	CPULoad   Num       `json:"cpuLoad"` // %
	CPUMHz    Num       `json:"cpuMHz"`  // самая высокая частота среди ядер
	CPUTempC  Num       `json:"cpuTempC"`
	GPULoad   Num       `json:"gpuLoad"`
	GPUMHz    Num       `json:"gpuMHz"`
	GPUTempC  Num       `json:"gpuTempC"`
	RAMUsed   Num       `json:"ramUsed"`  // %
	DiskRead  Num       `json:"diskRead"` // байт/с, все накопители
	DiskWrite Num       `json:"diskWrite"`
	DiskTempC Num       `json:"diskTempC"`
	Battery   Num       `json:"battery"` // %
	PowerW    Num       `json:"powerW"`  // потребление от батареи
	FanRPM    Num       `json:"fanRPM"`
	Throttles Num       `json:"throttles"` // счётчик сбросов частоты
	OnBattery bool      `json:"onBattery"` // питание от батареи
}

// EmptySample — замер без единого показателя.
func EmptySample(t time.Time) Sample {
	return Sample{
		Time: t, CPULoad: None, CPUMHz: None, CPUTempC: None, GPULoad: None, GPUMHz: None, GPUTempC: None, RAMUsed: None,
		DiskRead: None, DiskWrite: None, DiskTempC: None, Battery: None, PowerW: None, FanRPM: None, Throttles: None,
	}
}

// Session — один сеанс работы: от включения или пробуждения до выключения или
// сна. Время во сне работой не считается.
type Session struct {
	Start time.Time `json:"start"`
	End   time.Time `json:"end"`
	Wake  bool      `json:"wake"`  // начался с пробуждения, а не с включения
	Crash bool      `json:"crash"` // питание пропало без завершения работы
}

// Duration возвращает длительность сеанса.
func (s Session) Duration() time.Duration { return max(s.End.Sub(s.Start), 0) }
