package probe

import (
	"context"
	"encoding/binary"
	"fmt"
	"os"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"

	"kuznya/internal/cpuid"
	"kuznya/internal/hw"
)

var (
	kernel32 = windows.NewLazySystemDLL("kernel32.dll")
	powrprof = windows.NewLazySystemDLL("powrprof.dll")
	dxgi     = windows.NewLazySystemDLL("dxgi.dll")
	gdi32    = windows.NewLazySystemDLL("gdi32.dll")
	pdh      = windows.NewLazySystemDLL("pdh.dll")
	cfgmgr   = windows.NewLazySystemDLL("cfgmgr32.dll")

	procGetSystemFirmwareTable = kernel32.NewProc("GetSystemFirmwareTable")
	procGetLogicalProcInfoEx   = kernel32.NewProc("GetLogicalProcessorInformationEx")
	procGlobalMemoryStatusEx   = kernel32.NewProc("GlobalMemoryStatusEx")
	procGetSystemTimes         = kernel32.NewProc("GetSystemTimes")
	procGetSystemPowerStatus   = kernel32.NewProc("GetSystemPowerStatus")
	procSetThreadAffinityMask  = kernel32.NewProc("SetThreadAffinityMask")
	procGetCurrentThread       = kernel32.NewProc("GetCurrentThread")
	procCallNtPower            = powrprof.NewProc("CallNtPowerInformation")
	procActiveScheme           = powrprof.NewProc("PowerGetActiveScheme")
	procReadAC                 = powrprof.NewProc("PowerReadACValueIndex")
	procLocalFree              = kernel32.NewProc("LocalFree")
	procCreateDXGIFactory1     = dxgi.NewProc("CreateDXGIFactory1")
	procOpenAdapterFromLuid    = gdi32.NewProc("D3DKMTOpenAdapterFromLuid")
	procQueryAdapterInfo       = gdi32.NewProc("D3DKMTQueryAdapterInfo")
	procCloseAdapter           = gdi32.NewProc("D3DKMTCloseAdapter")
	procPdhOpenQuery           = pdh.NewProc("PdhOpenQueryW")
	procPdhAddEnglishCounter   = pdh.NewProc("PdhAddEnglishCounterW")
	procPdhCollect             = pdh.NewProc("PdhCollectQueryData")
	procPdhGetArray            = pdh.NewProc("PdhGetFormattedCounterArrayW")
	procCMLocate               = cfgmgr.NewProc("CM_Locate_DevNodeW")
	procCMParent               = cfgmgr.NewProc("CM_Get_Parent")
	procCMDeviceID             = cfgmgr.NewProc("CM_Get_Device_IDW")
	procCMNodeProp             = cfgmgr.NewProc("CM_Get_DevNode_PropertyW")
	procCMIfaceProp            = cfgmgr.NewProc("CM_Get_Device_Interface_PropertyW")
)

type windowsProbe struct {
	run Runner

	mu       sync.Mutex
	pdhReady bool
	query    uintptr
	counters map[string]uintptr
	prevIdle uint64
	prevAll  uint64
	luid     *windows.LUID
	packs    []string           // аккумуляторы: у некоторых ThinkPad их два
	nominal  map[string]float64 // номинальная частота потоков, МГц; ключ — имя в счётчиках
}

// New возвращает доступ к железу этого компьютера.
func New() Prober { return &windowsProbe{run: runCommand} }

func (p *windowsProbe) Inventory(ctx context.Context) (hw.Inventory, error) {
	inv := hw.Inventory{GPUs: []hw.GPU{}, Disks: []hw.Disk{}, Batteries: []hw.Battery{}, Gaps: []hw.Gap{}}
	sm := parseSMBIOS(firmwareTable())
	inv.Batteries = p.batteries()
	inv.Machine = winMachine(sm, len(inv.Batteries) > 0)
	inv.CPU = p.cpu(ctx)
	inv.CPU.ZoneTemp = true
	inv.RAM = winRAM(sm)
	limitBus(inv.CPU.Name, &inv.RAM)
	inv.GPUs = p.gpus(ctx)
	inv.Disks = distinct(p.disks())
	if inv.CPU.Name == "" {
		return inv, fmt.Errorf("Windows не сообщила имя процессора")
	}
	if len(inv.RAM.Modules) == 0 {
		inv.Gaps = append(inv.Gaps, hw.Gap{What: "Тип и скорость памяти", Why: "Прошивка не отдала таблицу модулей"})
	}
	inv.Gaps = append(inv.Gaps, hw.Gap{What: "Точная температура ядер процессора", Why: "Windows показывает программам без драйвера только общую термозону платы"})
	for _, d := range inv.Disks {
		g := hw.Gap{What: "Самодиагностика накопителя " + d.Model}
		switch {
		case d.Smart.Available || d.Kind == hw.Flash || d.Bus == "виртуальный":
			continue
		case d.Bus == "USB":
			g.Why = "Переходники USB не передают её Windows"
		case d.Kind == hw.NVMe: // права администратора здесь не помогают
			g.Why = "Драйвер накопителя её не передаёт. Обычно это Intel RST или VMD, то есть режим RAID в настройках BIOS"
		default:
			g.Why, g.Fix = "Драйвер накопителя не ответил на запрос SMART", "Посмотрите в терминале, открытом от имени администратора: kuznya-cli scan"
		}
		inv.Gaps = append(inv.Gaps, g)
	}
	return inv, nil
}

func firmwareTable() []byte {
	const rsmb = 0x52534D42
	n, _, _ := procGetSystemFirmwareTable.Call(rsmb, 0, 0, 0)
	if n < 8 {
		return nil
	}
	b := make([]byte, n)
	n, _, _ = procGetSystemFirmwareTable.Call(rsmb, 0, uintptr(unsafe.Pointer(&b[0])), uintptr(len(b)))
	if n < 8 || int(n) > len(b) {
		return nil
	}
	l := int(u32(b, 4))
	return b[8:min(8+l, int(n))]
}

func regString(path, name string) string {
	k, err := registry.OpenKey(registry.LOCAL_MACHINE, path, registry.QUERY_VALUE)
	if err != nil {
		return ""
	}
	defer k.Close()
	s, _, err := k.GetStringValue(name)
	if err != nil {
		if l, _, err := k.GetStringsValue(name); err == nil && len(l) > 0 {
			return strings.TrimSpace(l[0])
		}
		return ""
	}
	return strings.TrimSpace(s)
}

func regInt(path, name string) uint64 {
	k, err := registry.OpenKey(registry.LOCAL_MACHINE, path, registry.QUERY_VALUE)
	if err != nil {
		return 0
	}
	defer k.Close()
	v, _, _ := k.GetIntegerValue(name)
	return v
}

func winMachine(sm smbios, battery bool) hw.Machine {
	const bios = `HARDWARE\DESCRIPTION\System\BIOS`
	v := windows.RtlGetVersion()
	cur := `SOFTWARE\Microsoft\Windows NT\CurrentVersion`
	m := hw.Machine{
		Vendor: firstNonEmpty(sm.vendor, cleanDMI(regString(bios, "SystemManufacturer"))), Model: firstNonEmpty(sm.product, cleanDMI(regString(bios, "SystemProductName"))),
		Board: firstNonEmpty(sm.board, cleanDMI(regString(bios, "BaseBoardProduct"))), BIOS: firstNonEmpty(sm.bios, regString(bios, "BIOSVersion")),
		BIOSDate: firstNonEmpty(sm.biosDay, regString(bios, "BIOSReleaseDate")), Platform: "windows", Arch: runtime.GOARCH,
		OS: windowsName(regString(cur, "ProductName"), regString(cur, "DisplayVersion"), int(v.BuildNumber)), Kernel: fmt.Sprintf("%d.%d.%d", v.MajorVersion, v.MinorVersion, v.BuildNumber),
		BootTime: time.Now().Add(-windows.DurationSinceBoot()), Form: machineForm(sm.chassis),
	}
	if strings.EqualFold(m.Vendor, "LENOVO") {
		m.Model = firstNonEmpty(sm.version, cleanDMI(regString(bios, "SystemVersion")), m.Model)
	}
	if m.Model == "" {
		m.Model = m.Board
	}
	m.Virtual = isVirtual(m.Vendor, m.Model, sm.biosVendor)
	switch {
	case m.Virtual:
		m.Form = hw.Virtual
	case m.Form == "" && battery:
		m.Form = hw.Laptop
	case m.Form == "":
		m.Form = hw.Desktop
	}
	return m
}

func (p *windowsProbe) cpu(ctx context.Context) hw.CPU {
	const key = `HARDWARE\DESCRIPTION\System\CentralProcessor\0`
	c := hw.CPU{Name: firstNonEmpty(cpuid.Brand(), regString(key, "ProcessorNameString")), Vendor: regString(key, "VendorIdentifier"),
		BaseMHz: hw.None, BoostMHz: hw.None, TjMax: hw.None, TempC: hw.None, ThrottleCount: hw.None, ThrottleSec: hw.None}
	var n uint32
	procGetLogicalProcInfoEx.Call(0xffff, 0, uintptr(unsafe.Pointer(&n)))
	if n > 0 {
		b := make([]byte, n)
		if ok, _, _ := procGetLogicalProcInfoEx.Call(0xffff, uintptr(unsafe.Pointer(&b[0])), uintptr(unsafe.Pointer(&n))); ok != 0 {
			t := parseTopology(b[:n])
			c.Sockets, c.Cores, c.Threads, c.Kinds, c.CacheL2, c.CacheL3 = t.packages, t.cores, t.threads, hw.Hybrid(t.pCores, t.eCores), t.l2, t.l3
			c.Map = t.logical
		}
	}
	c.Sockets, c.Threads = max(c.Sockets, 1), max(c.Threads, runtime.NumCPU())
	if c.Cores == 0 {
		c.Cores = c.Threads
	}
	// Номинальная частота по данным диспетчера питания.
	type ppi struct{ Number, MaxMhz, CurrentMhz, MhzLimit, MaxIdle, CurIdle uint32 }
	pi := make([]ppi, c.Threads)
	if r, _, _ := procCallNtPower.Call(11, 0, 0, uintptr(unsafe.Pointer(&pi[0])), uintptr(len(pi))*unsafe.Sizeof(pi[0])); r == 0 {
		base, nominal := map[int]hw.Num{}, map[string]float64{}
		for _, x := range pi {
			if x.MaxMhz == 0 {
				continue
			}
			base[int(x.Number)] = hw.Num(x.MaxMhz)
			nominal[fmt.Sprintf("0,%d", x.Number)] = float64(x.MaxMhz)
			if !c.BaseMHz.Known() || hw.Num(x.MaxMhz) > c.BaseMHz {
				c.BaseMHz = hw.Num(x.MaxMhz)
			}
		}
		for i := range c.Map {
			if b, ok := base[c.Map[i].ID]; ok {
				c.Map[i].BaseMHz = b
			}
		}
		p.mu.Lock()
		p.nominal = nominal
		p.mu.Unlock()
	}
	if !c.BaseMHz.Known() {
		if v := regInt(key, "~MHz"); v > 0 {
			c.BaseMHz = hw.Num(v)
		}
	}
	if b := cpuidBoost(c.Threads); b > 0 {
		c.BoostMHz, c.ClockSrc = hw.Num(b), "сам процессор (CPUID)"
	} else if c.Vendor != "AuthenticAMD" { // у AMD там не частота, а место ядра в ряду остальных
		b, err := p.run(ctx, "wevtutil", "qe", "System", `/q:*[System[Provider[@Name='Microsoft-Windows-Kernel-Processor-Power'] and (EventID=55)]]`, "/f:xml", "/rd:true", "/c:"+strconv.Itoa(min(c.Threads, 64)))
		if _, top := winCPUClocks(parseWinEvents(b)); err == nil && top.Known() {
			c.BoostMHz, c.ClockSrc = top, "журнал Windows (событие 55)"
		}
	}
	c.Limit = powerLimit()
	return c
}

// Настройки схемы питания. Парные относятся к двум видам ядер: у гибридных
// процессоров первая управляет экономичными, вторая — производительными.
var (
	subProcessor  = windows.GUID{Data1: 0x54533251, Data2: 0x82be, Data3: 0x4824, Data4: [8]byte{0x96, 0xc1, 0x47, 0xb6, 0x0b, 0x74, 0x0d, 0x00}}
	setBoostState = windows.GUID{Data1: 0xbe337238, Data2: 0x0d82, Data3: 0x4146, Data4: [8]byte{0xa9, 0x60, 0x4f, 0x37, 0x49, 0xd4, 0x70, 0xc7}}
	setMaxState   = [2]windows.GUID{
		{Data1: 0xbc5038f7, Data2: 0x23e0, Data3: 0x4960, Data4: [8]byte{0x96, 0xda, 0x33, 0xab, 0xaf, 0x59, 0x35, 0xec}},
		{Data1: 0xbc5038f7, Data2: 0x23e0, Data3: 0x4960, Data4: [8]byte{0x96, 0xda, 0x33, 0xab, 0xaf, 0x59, 0x35, 0xed}},
	}
	setMaxMHz = [2]windows.GUID{
		{Data1: 0x75b0ae3f, Data2: 0xbce0, Data3: 0x45a7, Data4: [8]byte{0x8c, 0x89, 0xc9, 0x61, 0x1c, 0x25, 0xe1, 0x00}},
		{Data1: 0x75b0ae3f, Data2: 0xbce0, Data3: 0x45a7, Data4: [8]byte{0x8c, 0x89, 0xc9, 0x61, 0x1c, 0x25, 0xe1, 0x01}},
	}
)

// powerLimit ищет настройки электропитания, которые ограничивают частоту.
func powerLimit() string {
	if ps, ok := powerStatus(); ok && ps.Saver == 1 {
		return "включён режим экономии заряда"
	}
	var scheme *windows.GUID
	if r, _, _ := procActiveScheme.Call(0, uintptr(unsafe.Pointer(&scheme))); r != 0 || scheme == nil {
		return ""
	}
	defer procLocalFree.Call(uintptr(unsafe.Pointer(scheme)))
	read := func(setting *windows.GUID) (uint32, bool) {
		var v uint32
		r, _, _ := procReadAC.Call(0, uintptr(unsafe.Pointer(scheme)), uintptr(unsafe.Pointer(&subProcessor)), uintptr(unsafe.Pointer(setting)), uintptr(unsafe.Pointer(&v)))
		return v, r == 0
	}
	for i := range setMaxState {
		if v, ok := read(&setMaxState[i]); ok && v < 100 {
			return fmt.Sprintf("в схеме питания процессор ограничен до %d %%", v)
		}
	}
	for i := range setMaxMHz {
		if v, ok := read(&setMaxMHz[i]); ok && v > 0 {
			return fmt.Sprintf("в схеме питания процессор ограничен до %d МГц", v)
		}
	}
	if v, ok := read(&setBoostState); ok && v == 0 {
		return "в схеме питания выключен турбо-режим"
	}
	return ""
}

type sysPower struct {
	AC, Flag, Percent, Saver byte
	Life, Full               uint32
}

func powerStatus() (sysPower, bool) {
	var ps sysPower
	r, _, _ := procGetSystemPowerStatus.Call(uintptr(unsafe.Pointer(&ps)))
	return ps, r != 0
}

// cpuidBoost опрашивает каждое ядро: у гибридных процессоров частоты разные.
func cpuidBoost(threads int) int {
	if _, b := cpuid.Clocks(); b == 0 {
		return 0
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	th, _, _ := procGetCurrentThread.Call()
	best := 0
	var old uintptr
	for i := range min(threads, 64) {
		prev, _, _ := procSetThreadAffinityMask.Call(th, uintptr(1)<<i)
		if prev == 0 {
			continue
		}
		if old == 0 {
			old = prev
		}
		_, b := cpuid.Clocks()
		best = max(best, b)
	}
	if old != 0 {
		procSetThreadAffinityMask.Call(th, old)
	}
	return best
}

type memStatus struct {
	Length, Load                               uint32
	TotalPhys, AvailPhys, TotalPage, AvailPage uint64
	TotalVirtual, AvailVirtual, AvailExtended  uint64
}

func memoryStatus() memStatus {
	m := memStatus{}
	m.Length = uint32(unsafe.Sizeof(m))
	procGlobalMemoryStatusEx.Call(uintptr(unsafe.Pointer(&m)))
	return m
}

func winRAM(sm smbios) hw.RAM {
	r := hw.RAM{Total: int64(memoryStatus().TotalPhys), Modules: sm.modules, SlotsTotal: sm.slots, Soldered: sm.soldered,
		ECCErrors: hw.None, ECCUncorr: hw.None}
	if r.Modules == nil {
		r.Modules = []hw.Module{}
	}
	summarizeRAM(&r)
	return r
}

// --- Видеоядра ---

type dxgiDesc struct {
	Description                                   [128]uint16
	Vendor, Device, SubSys, Revision              uint32
	DedicatedVideo, DedicatedSystem, SharedSystem uintptr
	Luid                                          windows.LUID
	Flags                                         uint32
}

type comObject struct{ vtbl *[32]uintptr }

// call вызывает метод объекта COM по его номеру. Пометка удерживает на месте
// переменные, адреса которых переданы числами: иначе стек горутины мог бы
// переехать, а Windows записала бы ответ по старому адресу.
//
//go:uintptrescapes
func (o *comObject) call(i int, args ...uintptr) uintptr {
	r, _, _ := syscall.SyscallN(o.vtbl[i], append([]uintptr{uintptr(unsafe.Pointer(o))}, args...)...)
	return r
}

func dxgiAdapters() []dxgiDesc {
	if procCreateDXGIFactory1.Find() != nil {
		return nil
	}
	iid := windows.GUID{Data1: 0x770aae78, Data2: 0xf26f, Data3: 0x4dba, Data4: [8]byte{0xa8, 0x29, 0x25, 0x3c, 0x83, 0xd1, 0xb3, 0x87}}
	var f *comObject
	if r, _, _ := procCreateDXGIFactory1.Call(uintptr(unsafe.Pointer(&iid)), uintptr(unsafe.Pointer(&f))); r != 0 || f == nil {
		return nil
	}
	defer f.call(2)
	var out []dxgiDesc
	for i := range 16 {
		var a *comObject
		if r := f.call(12, uintptr(i), uintptr(unsafe.Pointer(&a))); r != 0 || a == nil {
			break
		}
		var d dxgiDesc
		if a.call(10, uintptr(unsafe.Pointer(&d))) == 0 {
			out = append(out, d)
		}
		a.call(2)
	}
	return out
}

// kmt — видеокарта, открытая для запросов к ядру Windows. Диспетчер задач
// спрашивает её так же.
type kmt uint32

func openKMT(luid windows.LUID) (kmt, bool) {
	if procOpenAdapterFromLuid.Find() != nil || procQueryAdapterInfo.Find() != nil {
		return 0, false
	}
	q := struct {
		Luid   windows.LUID
		Handle uint32
	}{Luid: luid}
	r, _, _ := procOpenAdapterFromLuid.Call(uintptr(unsafe.Pointer(&q)))
	return kmt(q.Handle), r == 0
}

func (k kmt) close() { procCloseAdapter.Call(uintptr(unsafe.Pointer(&k))) }

// ask отправляет запрос; size — точный размер ответа, другой ядро отвергает.
func (k kmt) ask(kind uint32, size int) []byte {
	b := make([]uint64, (size+7)/8)
	q := struct {
		Handle, Type uint32
		Data         unsafe.Pointer
		Size         uint32
	}{uint32(k), kind, unsafe.Pointer(&b[0]), uint32(size)}
	if r, _, _ := procQueryAdapterInfo.Call(uintptr(unsafe.Pointer(&q))); r != 0 {
		return nil
	}
	return unsafe.Slice((*byte)(unsafe.Pointer(&b[0])), size)
}

// virtualScreen узнаёт виртуальный экран (Parsec, Quest Link, док-станцию
// DisplayLink): Windows показывает его второй копией настоящей видеокарты.
func virtualScreen(luid windows.LUID) bool {
	k, ok := openKMT(luid)
	if !ok {
		return false
	}
	defer k.close()
	return u32(k.ask(15, 4), 0)&(1<<6) != 0 // D3DKMT_ADAPTERTYPE, IndirectDisplayDevice
}

func kmtQuery(luid windows.LUID) (gpuPerf, bool) {
	g := gpuPerf{hw.None, hw.None, hw.None, hw.None, hw.None}
	k, ok := openKMT(luid)
	if !ok {
		return g, false
	}
	defer k.close()
	g.mhz, g.maxMHz = parseNodePerf(k.ask(61, 56))
	g.tempC, g.fan = parseAdapterPerf(k.ask(62, 64))
	g.limitC = parseAdapterCaps(k.ask(63, 40))
	return g, g.mhz.Known() || g.tempC.Known() || g.maxMHz.Known()
}

func (p *windowsProbe) gpus(ctx context.Context) []hw.GPU {
	out := []hw.GPU{}
	links, drivers := displayLinks()
	nv := queryNvidiaSMI(ctx, p.run)
	seen := map[windows.LUID]bool{}
	for _, d := range dxgiAdapters() {
		if d.Flags&2 != 0 || seen[d.Luid] || virtualScreen(d.Luid) { // 2 — программный адаптер
			continue
		}
		seen[d.Luid] = true
		id := [2]uint32{d.Vendor, d.Device}
		g := hw.GPU{ID: stableID("gpu", strconv.Itoa(len(out)), fmt.Sprint(id)), Name: utf16z(d.Description[:]), VRAM: int64(d.DedicatedVideo),
			Link: links[id], Driver: drivers[id], MaxMHz: hw.None, MHz: hw.None, TempC: hw.None, LimitC: hw.None, Load: hw.None}
		switch d.Vendor {
		case 0x10de:
			g.Vendor = "NVIDIA"
		case 0x1002, 0x1022:
			g.Vendor = "AMD"
		case 0x8086:
			g.Vendor = "Intel"
		case 0x5143, 0x4d4f4351:
			g.Vendor = "Qualcomm"
		}
		g.Integrated = d.DedicatedVideo < 1<<30 && d.Vendor != 0x10de || reAMDIntegrated.MatchString(g.Name)
		if k, ok := kmtQuery(d.Luid); ok {
			g.MaxMHz, g.MHz, g.TempC, g.LimitC = k.maxMHz, k.mhz, k.tempC, k.limitC
		}
		for _, n := range nv {
			if g.Vendor == "NVIDIA" && strings.EqualFold(n.Name, g.Name) {
				g.MaxMHz, g.MHz, g.TempC, g.Load, g.Driver = n.MaxMHz, n.MHz, n.TempC, n.Load, n.Driver
			}
		}
		out = append(out, g)
		if len(out) == 1 || !g.Integrated && out[0].Integrated {
			l := d.Luid
			p.mu.Lock()
			p.luid = &l
			p.mu.Unlock()
		}
	}
	if len(out) == 0 {
		// Без DXGI (серверная Windows) остаётся реестр.
		const class = `SYSTEM\CurrentControlSet\Control\Class\{4d36e968-e325-11ce-bfc1-08002be10318}\`
		for i := range 4 {
			k := fmt.Sprintf("%s%04d", class, i)
			if n := regString(k, "DriverDesc"); n != "" && !strings.Contains(n, "Basic") {
				out = append(out, hw.GPU{ID: stableID("gpu", n), Name: n, VRAM: int64(regInt(k, "HardwareInformation.qwMemorySize")), Driver: regString(k, "DriverVersion"),
					MaxMHz: hw.None, MHz: hw.None, TempC: hw.None, LimitC: hw.None, Load: hw.None})
			}
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return !out[i].Integrated && out[j].Integrated })
	return out
}

// --- Дерево устройств ---

type devPropKey struct {
	fmtid windows.GUID
	pid   uint32
}

var (
	pciProps      = windows.GUID{Data1: 0x3ab22e31, Data2: 0x8264, Data3: 0x4b4e, Data4: [8]byte{0x9a, 0xf5, 0xa8, 0xd2, 0xd8, 0xe3, 0x3e, 0x62}}
	keyInstanceID = devPropKey{windows.GUID{Data1: 0x78c34fc8, Data2: 0x104a, Data3: 0x4aca, Data4: [8]byte{0x9e, 0xa4, 0x52, 0x4d, 0x52, 0x99, 0x6e, 0x57}}, 256}
	guidDisk      = windows.GUID{Data1: 0x53f56307, Data2: 0xb6bf, Data3: 0x11d0, Data4: [8]byte{0x94, 0xf2, 0x00, 0xa0, 0xc9, 0x1e, 0xfb, 0x8b}}
	guidBattery   = windows.GUID{Data1: 0x72631e54, Data2: 0x78a4, Data3: 0x11d0, Data4: [8]byte{0xbc, 0xf7, 0x00, 0xaa, 0x00, 0xb7, 0xb3, 0x2a}}
	guidDisplay   = windows.GUID{Data1: 0x4d36e968, Data2: 0xe325, Data3: 0x11ce, Data4: [8]byte{0xbf, 0xc1, 0x08, 0x00, 0x2b, 0xe1, 0x03, 0x18}}
)

func nodeUint(node uint32, pid uint32) int {
	key := devPropKey{pciProps, pid}
	var typ, val uint32
	size := uint32(4)
	if r, _, _ := procCMNodeProp.Call(uintptr(node), uintptr(unsafe.Pointer(&key)), uintptr(unsafe.Pointer(&typ)), uintptr(unsafe.Pointer(&val)), uintptr(unsafe.Pointer(&size)), 0); r != 0 {
		return 0
	}
	return int(val)
}

// nodeLink читает соединение PCI Express; идёт вверх по дереву, пока не
// найдёт устройство PCI с этими свойствами.
func nodeLink(node uint32) hw.Link {
	for range 4 {
		if w := nodeUint(node, 10); w > 0 && w <= 64 {
			return hw.Link{Gen: nodeUint(node, 9), Width: w, MaxGen: nodeUint(node, 11), MaxWidth: nodeUint(node, 12)}
		}
		if node = parentNode(node); node == 0 {
			break
		}
	}
	return hw.Link{}
}

func parentNode(node uint32) uint32 {
	var up uint32
	if r, _, _ := procCMParent.Call(uintptr(unsafe.Pointer(&up)), uintptr(node), 0); r != 0 {
		return 0
	}
	return up
}

func nodeID(node uint32) string {
	id := make([]uint16, 201) // MAX_DEVICE_ID_LEN и ноль в конце
	if r, _, _ := procCMDeviceID.Call(uintptr(node), uintptr(unsafe.Pointer(&id[0])), uintptr(len(id)), 0); r != 0 {
		return ""
	}
	return utf16z(id)
}

// cardLink читает соединение видеокарты с платой. У Radeon и Arc видеоядро
// стоит за мостом внутри самой карты, и его собственное соединение ничего не
// говорит о разъёме: нужен верхний порт этого моста.
func cardLink(node uint32) hw.Link {
	link := nodeLink(node)
	ven, _ := venDev(nodeID(node))
	for range 2 {
		if node = parentNode(node); node == 0 {
			break
		}
		if v, _ := venDev(nodeID(node)); v != ven {
			break
		}
		if nodeUint(node, 1) == 9 { // PciExpressUpstreamSwitchPort
			return nodeLink(node)
		}
	}
	return link
}

func displayLinks() (map[[2]uint32]hw.Link, map[[2]uint32]string) {
	links, drivers := map[[2]uint32]hw.Link{}, map[[2]uint32]string{}
	set, err := windows.SetupDiGetClassDevsEx(&guidDisplay, "", 0, windows.DIGCF_PRESENT, 0, "")
	if err != nil {
		return links, drivers
	}
	defer set.Close()
	for i := range 16 {
		d, err := set.EnumDeviceInfo(i)
		if err != nil {
			break
		}
		v, err := set.DeviceRegistryProperty(d, windows.SPDRP_HARDWAREID)
		if err != nil {
			continue
		}
		ids, _ := v.([]string)
		if len(ids) == 0 {
			continue
		}
		ven, dev := venDev(ids[0])
		k := [2]uint32{ven, dev}
		links[k] = cardLink(uint32(d.DevInst))
		if v, err := set.DeviceRegistryProperty(d, windows.SPDRP_DRIVER); err == nil {
			if s, ok := v.(string); ok {
				drivers[k] = regString(`SYSTEM\CurrentControlSet\Control\Class\`+s, "DriverVersion")
			}
		}
	}
	return links, drivers
}

// --- Накопители ---

func openDevice(path string, access uint32) (windows.Handle, error) {
	n, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return 0, err
	}
	return windows.CreateFile(n, access, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE, nil, windows.OPEN_EXISTING, 0, 0)
}

func ioctl(h windows.Handle, code uint32, in []byte, size int) []byte {
	out := make([]byte, size)
	var n uint32
	var ip *byte
	if len(in) > 0 {
		ip = &in[0]
	}
	if err := windows.DeviceIoControl(h, code, ip, uint32(len(in)), &out[0], uint32(size), &n, nil); err != nil {
		return nil
	}
	return out[:n]
}

const (
	ioctlQueryProperty   = 0x2D1400
	ioctlPredictFailure  = 0x2D1100
	ioctlDeviceNumber    = 0x2D1080
	ioctlDriveGeometryEx = 0x700A0
	ioctlVolumeExtents   = 0x560000
	ioctlSmartReceive    = 0x7C088
)

func storageProperty(h windows.Handle, id uint32, size int) []byte {
	q := make([]byte, 12)
	q[0] = byte(id)
	return ioctl(h, ioctlQueryProperty, q, size)
}

// askDrive задаёт накопителю вопрос на его собственном языке, NVMe или ATA.
// Прав администратора такой запрос не требует.
func askDrive(h windows.Handle, prop, protocol, kind, page uint32) []byte {
	b := make([]byte, 8+40+512)
	for off, v := range map[int]uint32{0: prop, 8: protocol, 12: kind, 16: page, 24: 40, 28: 512} {
		binary.LittleEndian.PutUint32(b[off:], v)
	}
	var n uint32
	if windows.DeviceIoControl(h, ioctlQueryProperty, &b[0], uint32(len(b)), &b[0], uint32(len(b)), &n, nil) != nil {
		return nil
	}
	off := 8 + int(u32(b, 24))
	if off < 48 || off+200 > int(n) {
		return nil
	}
	return b[off:n]
}

func nvmeHealth(h windows.Handle) (hw.Smart, bool) {
	for _, prop := range []uint32{50, 49} { // свойство диска, затем адаптера
		if s, ok := parseNVMeLog(askDrive(h, prop, 3, 2, 2)); ok { // страница SMART / Health Information
			s.Source = "драйвер NVMe Windows"
			return s, true
		}
	}
	return hw.NoSmart(), false
}

func ataHealth(h windows.Handle, disk int, ssd bool) (hw.Smart, bool) {
	if b := ioctl(h, ioctlPredictFailure, nil, 516); len(b) >= 4 {
		s, ok := ataToSmart(parseATATable(b[4:], nil), ssd)
		failing := u32(b, 0) != 0
		// У дисков SAS таблицы атрибутов нет, но предупреждение об отказе есть.
		if ok || failing {
			s.Available, s.Source = true, "драйвер накопителя Windows"
			if failing {
				s.Failing, s.Warning = true, "накопитель сообщает о скором отказе"
			}
			return s, true
		}
	}
	// Прямой запрос требует прав администратора.
	rw, err := openDevice(fmt.Sprintf(`\\.\PhysicalDrive%d`, disk), windows.GENERIC_READ|windows.GENERIC_WRITE)
	if err != nil {
		return hw.NoSmart(), false
	}
	defer windows.CloseHandle(rw)
	read := func(feature byte) []byte {
		// SENDCMDINPARAMS: размер буфера, регистры, номер диска.
		in := make([]byte, 33)
		in[0], in[1] = 0x00, 0x02
		in[4], in[5], in[6], in[7], in[8], in[9], in[10] = feature, 1, 1, 0x4F, 0xC2, 0xA0, 0xB0
		in[12] = byte(disk)
		b := ioctl(rw, ioctlSmartReceive, in, 16+512)
		if len(b) < 16+512 {
			return nil
		}
		return b[16:]
	}
	s, ok := ataToSmart(parseATATable(read(0xD0), read(0xD1)), ssd)
	s.Source = "запрос ATA SMART"
	return s, ok
}

func (p *windowsProbe) disks() []hw.Disk {
	out := []hw.Disk{}
	mounts := winMounts()
	links := diskLinks()
	sys := strings.ToUpper(os.Getenv("SystemDrive"))
	for i := range 32 {
		h, err := openDevice(fmt.Sprintf(`\\.\PhysicalDrive%d`, i), 0)
		if err != nil {
			continue
		}
		func() {
			defer windows.CloseHandle(h)
			d, ok := parseStorageDevice(storageProperty(h, 0, 1024))
			if !ok {
				return
			}
			x := hw.Disk{Device: fmt.Sprintf("PhysicalDrive%d", i), Model: d.name(), Smart: hw.NoSmart(), Mounts: []hw.Mount{}}
			x.Kind, x.Bus = d.diskKind(medium(storageProperty(h, 7, 12), storageProperty(h, 8, 12)))
			if x.Kind == hw.NVMe { // у остальных нашлось бы соединение контроллера
				x.Link = links[i]
			}
			if g := ioctl(h, ioctlDriveGeometryEx, nil, 256); len(g) >= 32 {
				x.Size = int64(u32(g, 24)) | int64(u32(g, 28))<<32
			}
			if x.Size == 0 || x.Kind == hw.Flash && d.removable {
				return
			}
			if x.Model == "" {
				x.Model = x.Device
			}
			x.ID = stableID("disk", x.Model, d.serial, strconv.FormatInt(x.Size, 10))
			if x.Kind == hw.NVMe {
				x.Smart, _ = nvmeHealth(h)
				// Пороги температуры накопитель сообщает отдельно.
				if t := storageProperty(h, 52, 512); len(t) >= 12 {
					if c := int(int16(u16s(t, 8))); c > 30 && c < 130 {
						x.Smart.CritC = hw.Num(c)
					}
					if w := int(int16(u16s(t, 10))); w > 30 && w < 130 {
						x.Smart.WarnC = hw.Num(w)
					}
				}
			} else if x.Bus == "SATA" || x.Bus == "RAID" || x.Bus == "SCSI" {
				x.Smart, _ = ataHealth(h, i, x.Kind != hw.HDD)
				x.Link.SATA = parseATALink(askDrive(h, 50, 2, 1, 0)) // IDENTIFY
			}
			for _, m := range mounts[i] {
				x.System = x.System || strings.HasPrefix(strings.ToUpper(m.Path), sys) && sys != ""
				x.Mounts = append(x.Mounts, m)
			}
			out = append(out, x)
		}()
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].System && !out[j].System })
	return out
}

func winMounts() map[int][]hw.Mount {
	out := map[int][]hw.Mount{}
	mask, err := windows.GetLogicalDrives()
	if err != nil {
		return out
	}
	for i := range 26 {
		if mask&(1<<i) == 0 {
			continue
		}
		letter := string(rune('A'+i)) + ":"
		root, _ := windows.UTF16PtrFromString(letter + `\`)
		if windows.GetDriveType(root) != windows.DRIVE_FIXED {
			continue
		}
		h, err := openDevice(`\\.\`+letter, 0)
		if err != nil {
			continue
		}
		ext := parseVolumeExtents(ioctl(h, ioctlVolumeExtents, nil, 1024))
		windows.CloseHandle(h)
		m := hw.Mount{Path: letter + `\`}
		var free, total, all uint64
		if windows.GetDiskFreeSpaceEx(root, &free, &total, &all) == nil {
			m.Total, m.Free = int64(total), int64(free)
		}
		fs := make([]uint16, 32)
		if windows.GetVolumeInformation(root, nil, 0, nil, nil, nil, &fs[0], uint32(len(fs))) == nil {
			m.FS = utf16z(fs)
		}
		for _, d := range ext {
			out[d] = append(out[d], m)
		}
	}
	return out
}

func diskLinks() map[int]hw.Link {
	out := map[int]hw.Link{}
	list, err := windows.CM_Get_Device_Interface_List("", &guidDisk, 0)
	if err != nil {
		return out
	}
	for _, path := range list {
		if path == "" {
			continue
		}
		h, err := openDevice(path, 0)
		if err != nil {
			continue
		}
		num := ioctl(h, ioctlDeviceNumber, nil, 12)
		windows.CloseHandle(h)
		if len(num) < 12 {
			continue
		}
		wp, _ := windows.UTF16PtrFromString(path)
		id := make([]uint16, 512)
		size, typ := uint32(len(id)*2), uint32(0)
		if r, _, _ := procCMIfaceProp.Call(uintptr(unsafe.Pointer(wp)), uintptr(unsafe.Pointer(&keyInstanceID)), uintptr(unsafe.Pointer(&typ)), uintptr(unsafe.Pointer(&id[0])), uintptr(unsafe.Pointer(&size)), 0); r != 0 {
			continue
		}
		var node uint32
		if r, _, _ := procCMLocate.Call(uintptr(unsafe.Pointer(&node)), uintptr(unsafe.Pointer(&id[0])), 0); r != 0 {
			continue
		}
		out[int(u32(num, 4))] = nodeLink(node)
	}
	return out
}

// --- Батареи ---

func batteryPaths() []string {
	l, err := windows.CM_Get_Device_Interface_List("", &guidBattery, 0)
	if err != nil {
		return nil
	}
	var out []string
	for _, s := range l {
		if s != "" {
			out = append(out, s)
		}
	}
	return out
}

func readBattery(path string) (hw.Battery, bool) {
	const (
		qTag    = 0x294040
		qInfo   = 0x294044
		qStatus = 0x29404C
	)
	h, err := openDevice(path, windows.GENERIC_READ|windows.GENERIC_WRITE)
	if err != nil {
		return hw.Battery{}, false
	}
	defer windows.CloseHandle(h)
	tag := ioctl(h, qTag, make([]byte, 4), 4)
	if len(tag) < 4 || u32(tag, 0) == 0 {
		return hw.Battery{}, false
	}
	ask := func(level byte, size int) []byte {
		in := make([]byte, 12)
		copy(in, tag)
		in[4] = level
		return ioctl(h, qInfo, in, size)
	}
	str := func(level byte) string {
		b := ask(level, 512)
		w := make([]uint16, len(b)/2)
		for i := range w {
			w[i] = u16s(b, i*2)
		}
		return cleanDMI(utf16z(w))
	}
	wait := make([]byte, 20)
	copy(wait, tag)
	b, ok := parseBatteryInfo(ask(0, 36), ioctl(h, qStatus, wait, 16))
	if !ok {
		return b, false
	}
	b.Name, b.Maker = firstNonEmpty(str(4), "Аккумулятор"), str(6)
	if t := ask(2, 4); len(t) == 4 {
		if k := float64(u32(t, 0)) / 10; k > 240 && k < 370 {
			b.TempC = hw.Num(k - 273.15)
		}
	}
	b.ID = stableID("bat", b.Maker, b.Name, str(8), str(7))
	return b, true
}

func (p *windowsProbe) batteries() []hw.Battery {
	out := []hw.Battery{}
	var packs []string
	for _, path := range batteryPaths() {
		if b, ok := readBattery(path); ok {
			out, packs = append(out, b), append(packs, path)
		}
	}
	p.mu.Lock()
	p.packs = packs
	p.mu.Unlock()
	return out
}

// --- Телеметрия ---

const (
	cntPerf    = `\Processor Information(*)\% Processor Performance`
	cntFreq    = `\Processor Information(*)\Processor Frequency`
	cntThermal = `\Thermal Zone Information(*)\Temperature`
	cntRead    = `\PhysicalDisk(_Total)\Disk Read Bytes/sec`
	cntWrite   = `\PhysicalDisk(_Total)\Disk Write Bytes/sec`
	cntGPU     = `\GPU Engine(*)\Utilization Percentage`
)

// openCounters открывает счётчики и отвечает, готовы ли уже скорости: их
// Windows считает по двум замерам, между которыми прошло не меньше секунды.
func (p *windowsProbe) openCounters() bool {
	if p.pdhReady {
		return true
	}
	p.pdhReady = true
	p.counters = map[string]uintptr{}
	if procPdhAddEnglishCounter.Find() != nil {
		return false
	}
	if r, _, _ := procPdhOpenQuery.Call(0, 0, uintptr(unsafe.Pointer(&p.query))); r != 0 {
		p.query = 0
		return false
	}
	for _, c := range []string{cntPerf, cntFreq, cntThermal, cntRead, cntWrite, cntGPU} {
		w, _ := windows.UTF16PtrFromString(c)
		var h uintptr
		if r, _, _ := procPdhAddEnglishCounter.Call(p.query, uintptr(unsafe.Pointer(w)), 0, uintptr(unsafe.Pointer(&h))); r == 0 {
			p.counters[c] = h
		}
	}
	return false
}

func (p *windowsProbe) counter(name string) ([]string, []float64) {
	h, ok := p.counters[name]
	if !ok {
		return nil, nil
	}
	const (
		fmtDouble = 0x200
		noCap     = 0x8000
	)
	var size, count uint32
	procPdhGetArray.Call(h, fmtDouble|noCap, uintptr(unsafe.Pointer(&size)), uintptr(unsafe.Pointer(&count)), 0)
	if size == 0 {
		return nil, nil
	}
	buf := make([]uint64, (size+7)/8+1)
	size = uint32(len(buf) * 8)
	if r, _, _ := procPdhGetArray.Call(h, fmtDouble|noCap, uintptr(unsafe.Pointer(&size)), uintptr(unsafe.Pointer(&count)), uintptr(unsafe.Pointer(&buf[0]))); r != 0 {
		return nil, nil
	}
	type item struct {
		Name   *uint16
		Status uint32
		_      uint32
		Value  float64
	}
	items := unsafe.Slice((*item)(unsafe.Pointer(&buf[0])), count)
	var names []string
	var vals []float64
	for _, it := range items {
		if it.Status > 1 || it.Name == nil {
			continue
		}
		names = append(names, windows.UTF16PtrToString(it.Name))
		vals = append(vals, it.Value)
	}
	runtime.KeepAlive(buf)
	return names, vals
}

func luidMark(l *windows.LUID) string {
	if l == nil {
		return ""
	}
	return fmt.Sprintf("0x%08x_0x%08x_", uint32(l.HighPart), l.LowPart)
}

func (p *windowsProbe) Sample(context.Context) hw.Sample {
	p.mu.Lock()
	defer p.mu.Unlock()
	s := hw.EmptySample(time.Now())
	var idle, kern, user windows.Filetime
	if r, _, _ := procGetSystemTimes.Call(uintptr(unsafe.Pointer(&idle)), uintptr(unsafe.Pointer(&kern)), uintptr(unsafe.Pointer(&user))); r != 0 {
		ft := func(f windows.Filetime) uint64 { return uint64(f.HighDateTime)<<32 | uint64(f.LowDateTime) }
		i, all := ft(idle), ft(kern)+ft(user) // время ядра уже включает простой
		if p.prevAll > 0 && all > p.prevAll {
			s.CPULoad = hw.Num(min(max(100*(1-float64(i-p.prevIdle)/float64(all-p.prevAll)), 0), 100))
		}
		p.prevIdle, p.prevAll = i, all
	}
	if m := memoryStatus(); m.TotalPhys > 0 {
		s.RAMUsed = hw.Num(100 * float64(m.TotalPhys-m.AvailPhys) / float64(m.TotalPhys))
	}
	ready := p.openCounters()
	if p.query != 0 {
		procPdhCollect.Call(p.query)
		_, tz := p.counter(cntThermal)
		s.CPUTempC = pickThermal(tz)
	}
	if p.query != 0 && ready {
		// Windows сообщает долю от номинальной частоты. Счётчик самой частоты —
		// запасной: на старых процессорах он опускается вместе с ней.
		fn, fv := p.counter(cntFreq)
		freq := map[string]float64{}
		for i, n := range fn {
			freq[n] = fv[i]
		}
		pn, pv := p.counter(cntPerf)
		for i, n := range pn {
			if strings.Contains(n, "_Total") {
				continue
			}
			base := p.nominal[n]
			if base == 0 {
				base = freq[n]
			}
			if v := hw.Num(base * pv[i] / 100); v > 0 && (!s.CPUMHz.Known() || v > s.CPUMHz) {
				s.CPUMHz = v
			}
		}
		if _, v := p.counter(cntRead); len(v) > 0 {
			s.DiskRead = hw.Num(v[0])
		}
		if _, v := p.counter(cntWrite); len(v) > 0 {
			s.DiskWrite = hw.Num(v[0])
		}
		names, vals := p.counter(cntGPU)
		s.GPULoad = gpuEngineLoad(names, vals, luidMark(p.luid))
	}
	if p.luid != nil {
		if g, ok := kmtQuery(*p.luid); ok {
			s.GPUMHz, s.GPUTempC, s.FanRPM = g.mhz, g.tempC, g.fan
		}
	}
	if ps, ok := powerStatus(); ok && ps.Percent <= 100 && ps.Flag&128 == 0 {
		s.Battery, s.OnBattery = hw.Num(ps.Percent), ps.AC == 0
	}
	for _, path := range p.packs {
		if b, ok := readBattery(path); ok && b.State == "discharging" && b.PowerW.Known() {
			s.PowerW = hw.Num(s.PowerW.Or(0) + float64(b.PowerW))
		}
	}
	return s
}

func (p *windowsProbe) Sessions(ctx context.Context) ([]hw.Session, error) {
	b, err := p.run(ctx, "wevtutil", "qe", "System",
		`/q:*[System[(Provider[@Name='EventLog'] and (EventID=6005 or EventID=6006 or EventID=6008)) or (Provider[@Name='Microsoft-Windows-Kernel-Power'] and (EventID=42 or EventID=506 or EventID=507)) or ((Provider[@Name='Microsoft-Windows-Kernel-General'] or Provider[@Name='Microsoft-Windows-Power-Troubleshooter']) and EventID=1)]]`,
		"/f:xml", "/rd:true", "/c:8000")
	if err != nil {
		return nil, fmt.Errorf("журнал Windows недоступен: %w", err)
	}
	return buildSessions(winPower(parseWinEvents(b), time.Local), time.Now()), nil
}
