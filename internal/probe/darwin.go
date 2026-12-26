package probe

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"kuznya/internal/hw"
)

// darwinProbe собирает данные штатными утилитами macOS: sysctl,
// system_profiler, ioreg, pmset, vm_stat. Их вывод разбирается обычным кодом,
// поэтому весь путь проверяется на сохранённых образцах на любой ОС.
type darwinProbe struct {
	run  Runner
	arch string

	mu    sync.Mutex
	prev  darwinCounters
	fresh time.Time // когда последний раз читали медленные показатели
	slow  hw.Sample
}

type darwinCounters struct {
	at          time.Time
	read, write float64
}

func newDarwinProbe(run Runner) *darwinProbe { return &darwinProbe{run: run, arch: runtime.GOARCH} }

func (p *darwinProbe) out(ctx context.Context, name string, args ...string) string {
	b, err := p.run(ctx, name, args...)
	if err != nil {
		return ""
	}
	return string(b)
}

// appleClocks — предельная частота производительных ядер, МГц. macOS на чипах
// Apple её не сообщает.
var appleClocks = map[string]float64{
	"m1": 3204, "m1 pro": 3228, "m1 max": 3228, "m1 ultra": 3228,
	"m2": 3504, "m2 pro": 3504, "m2 max": 3696, "m2 ultra": 3696,
	"m3": 4056, "m3 pro": 4056, "m3 max": 4056, "m3 ultra": 4056,
	"m4": 4464, "m4 pro": 4512, "m4 max": 4512,
	"m5": 4608, "m5 pro": 4608, "m5 max": 4608, "a18 pro": 4044,
}

// appleMemory — пропускная способность единой памяти по паспорту чипа, ГБ/с.
// Известна лишь для чипов, где она одинакова у всех вариантов.
var appleMemory = map[string]struct {
	mts  float64
	bits int
}{
	"m1": {4266, 128}, "m1 pro": {6400, 256}, "m1 max": {6400, 512}, "m1 ultra": {6400, 1024},
	"m2": {6400, 128}, "m2 pro": {6400, 256}, "m2 max": {6400, 512}, "m2 ultra": {6400, 1024},
	"m3": {6400, 128}, "m3 pro": {6400, 192}, "m3 ultra": {6400, 1024},
	"m4": {7500, 128}, "m4 pro": {8533, 256},
	"m5": {9600, 128}, "m5 pro": {9600, 256},
}

// appleCores — виды ядер, как их называет ядро macOS (hw.perflevelN.name).
var appleCores = map[string]string{"Super": "сверхбыстрые", "Performance": "производительные", "Efficiency": "экономичные"}

func parseSysctl(s string) map[string]string {
	m := map[string]string{}
	for _, l := range strings.Split(s, "\n") {
		k, v, ok := strings.Cut(l, ":")
		if ok {
			m[strings.TrimSpace(k)] = strings.TrimSpace(v)
		}
	}
	return m
}

var reBootSec = regexp.MustCompile(`sec = (\d+)`)

func (p *darwinProbe) Inventory(ctx context.Context) (hw.Inventory, error) {
	inv := hw.Inventory{GPUs: []hw.GPU{}, Disks: []hw.Disk{}, Batteries: []hw.Battery{}, Gaps: []hw.Gap{}}
	sc := parseSysctl(p.out(ctx, "sysctl", "hw", "machdep.cpu", "kern.boottime", "kern.osproductversion", "kern.osrelease", "kern.hv_vmm_present"))
	if len(sc) == 0 {
		return inv, fmt.Errorf("команда sysctl не ответила")
	}
	geti := func(k string) int { v, _ := strconv.Atoi(sc[k]); return v }
	sp := p.profile(ctx, "SPHardwareDataType", "SPMemoryDataType", "SPDisplaysDataType", "SPNVMeDataType", "SPSerialATADataType", "SPPowerDataType", "SPStorageDataType")
	if len(sp["SPHardwareDataType"]) == 0 {
		// Без этого ответа MacBook сошёл бы за настольный компьютер без
		// аккумулятора. Лучше оставить прежние сведения.
		return inv, fmt.Errorf("команда system_profiler не ответила")
	}

	m := &inv.Machine
	*m = hw.Machine{Vendor: "Apple", Model: sc["hw.model"], Platform: "darwin", Arch: p.arch, Kernel: "Darwin " + sc["kern.osrelease"],
		OS: strings.TrimSpace("macOS " + sc["kern.osproductversion"]), Virtual: sc["kern.hv_vmm_present"] == "1"}
	if h := first(sp["SPHardwareDataType"]); h != nil {
		if n := str(h, "machine_name"); n != "" {
			m.Model = strings.TrimSuffix(n+" ("+sc["hw.model"]+")", " ()")
		}
		m.BIOS = str(h, "boot_rom_version")
	}
	switch l := strings.ToLower(m.Model); {
	case m.Virtual:
		m.Form = hw.Virtual
	case strings.Contains(l, "macbook"):
		m.Form = hw.Laptop
	case strings.Contains(l, "imac"):
		m.Form = hw.AllInOne
	case strings.Contains(l, "mini"), strings.Contains(l, "studio"):
		m.Form = hw.Mini
	default:
		m.Form = hw.Desktop
	}
	if b := reBootSec.FindStringSubmatch(sc["kern.boottime"]); b != nil {
		s, _ := strconv.ParseInt(b[1], 10, 64)
		m.BootTime = time.Unix(s, 0)
	}

	c := &inv.CPU
	*c = hw.CPU{Name: sc["machdep.cpu.brand_string"], Vendor: firstNonEmpty(sc["machdep.cpu.vendor"], "Apple"), Sockets: max(geti("hw.packages"), 1),
		Cores: max(geti("hw.physicalcpu"), 1), Threads: max(geti("hw.logicalcpu"), 1), BaseMHz: hw.None, BoostMHz: hw.None, TjMax: hw.None, TempC: hw.None,
		ThrottleCount: hw.None, ThrottleSec: hw.None}
	if levels := geti("hw.nperflevels"); levels >= 2 {
		for i := range levels {
			k := fmt.Sprintf("hw.perflevel%d.", i)
			name := appleCores[sc[k+"name"]]
			if name == "" { // macOS 12 и старше видов не называет
				name = []string{"производительные", "экономичные"}[min(i, 1)]
			}
			c.Kinds = append(c.Kinds, hw.CoreKind{Name: name, Count: geti(k + "physicalcpu")})
		}
	}
	l2, _ := strconv.ParseInt(firstNonEmpty(sc["hw.perflevel0.l2cachesize"], sc["hw.l2cachesize"]), 10, 64)
	l3, _ := strconv.ParseInt(sc["hw.l3cachesize"], 10, 64)
	c.CacheL2, c.CacheL3 = l2, l3
	chip := strings.ToLower(strings.TrimPrefix(c.Name, "Apple "))
	if f, ok := appleClocks[chip]; ok {
		c.BoostMHz, c.ClockSrc = hw.Num(f), "паспорт чипа Apple"
	}
	if f := posNum(sc["hw.cpufrequency_max"]); f.Known() {
		c.BaseMHz = f / 1e6 // на Intel здесь базовая частота
	}

	if reLowPower.MatchString(p.out(ctx, "pmset", "-g")) {
		c.Limit = "включён режим энергосбережения macOS"
	}

	inv.GPUs = darwinGPUs(sp["SPDisplaysDataType"], c.Name)
	inv.RAM = darwinRAM(sp["SPMemoryDataType"], chip)
	if t := posNum(sc["hw.memsize"]); t.Known() {
		inv.RAM.Total = int64(t)
	}
	inv.Disks = distinct(p.disks(ctx, sp))
	if m.Form == hw.Laptop {
		if b, ok := darwinBattery(p.out(ctx, "ioreg", "-rln", "AppleSmartBattery", "-w0"), sp["SPPowerDataType"]); ok {
			inv.Batteries = append(inv.Batteries, b)
		}
	}
	blind := false
	for _, d := range inv.Disks {
		blind = blind || !d.Smart.LifeLeft.Known() && d.Kind != hw.HDD
	}
	if blind {
		inv.Gaps = append(inv.Gaps, hw.Gap{What: "Ресурс накопителя", Why: "macOS сообщает только общий вердикт SMART без остатка ресурса", Fix: "Установите smartmontools: brew install smartmontools"})
	}
	inv.Gaps = append(inv.Gaps, hw.Gap{What: "Температура процессора", Why: "macOS показывает её только программам с правами root", Fix: ""})
	return inv, nil
}

// profile спрашивает system_profiler. Когда компьютер занят, а «Кузня» собирает
// статистику в фоне, ответ идёт дольше обычного.
func (p *darwinProbe) profile(ctx context.Context, types ...string) map[string][]map[string]any {
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	sp := map[string][]map[string]any{}
	_ = json.Unmarshal([]byte(p.out(ctx, "system_profiler", append([]string{"-json"}, types...)...)), &sp)
	return sp
}

func first(l []map[string]any) map[string]any {
	if len(l) == 0 {
		return nil
	}
	return l[0]
}

func str(m map[string]any, k string) string {
	switch v := m[k].(type) {
	case string:
		return strings.TrimSpace(v)
	case float64:
		return strconv.FormatFloat(v, 'f', -1, 64)
	}
	return ""
}

func items(m map[string]any) []map[string]any {
	var out []map[string]any
	l, _ := m["_items"].([]any)
	for _, x := range l {
		if t, ok := x.(map[string]any); ok {
			out = append(out, t)
		}
	}
	return out
}

func darwinGPUs(l []map[string]any, cpu string) []hw.GPU {
	out := []hw.GPU{}
	for _, d := range l {
		g := hw.GPU{Name: firstNonEmpty(str(d, "sppci_model"), str(d, "_name")), MaxMHz: hw.None, MHz: hw.None, TempC: hw.None, LimitC: hw.None, Load: hw.None}
		if g.Name == "" {
			continue
		}
		g.Cores, _ = strconv.Atoi(str(d, "sppci_cores"))
		g.Integrated = str(d, "sppci_bus") == "spdisplays_builtin"
		v := strings.ToLower(str(d, "spdisplays_vendor"))
		switch {
		case strings.Contains(v, "apple"):
			g.Vendor = "Apple"
		case strings.Contains(v, "amd"):
			g.Vendor = "AMD"
		case strings.Contains(v, "intel"):
			g.Vendor = "Intel"
		case strings.Contains(v, "nvidia"):
			g.Vendor = "NVIDIA"
		}
		// У видеоядра виртуальной машины записаны считаные мегабайты: это не
		// видеопамять.
		if v := parseSize(str(d, "spdisplays_vram")); v >= 64<<20 {
			g.VRAM = v
		}
		if w, err := strconv.Atoi(strings.TrimPrefix(str(d, "spdisplays_pcie_width"), "x")); err == nil {
			g.Link.Width = w
		}
		g.ID = stableID("gpu", g.Name, strconv.Itoa(len(out)))
		out = append(out, g)
	}
	sort.SliceStable(out, func(i, j int) bool { return !out[i].Integrated && out[j].Integrated })
	return out
}

var reSize = regexp.MustCompile(`(?i)([\d.,]+)\s*(KB|MB|GB|TB)`)

// parseSize разбирает «16 GB», «1536 MB».
func parseSize(s string) int64 {
	m := reSize.FindStringSubmatch(s)
	if m == nil {
		return 0
	}
	v, err := strconv.ParseFloat(strings.ReplaceAll(m[1], ",", "."), 64)
	if err != nil {
		return 0
	}
	shift := map[string]uint{"KB": 10, "MB": 20, "GB": 30, "TB": 40}[strings.ToUpper(m[2])]
	return int64(v * float64(int64(1)<<shift))
}

func darwinRAM(l []map[string]any, chip string) hw.RAM {
	r := hw.RAM{RatedMTs: hw.None, ActualMTs: hw.None, ECCErrors: hw.None, ECCUncorr: hw.None, Modules: []hw.Module{}}
	apple := false
	for _, g := range l {
		r.Soldered = r.Soldered || str(g, "is_memory_upgradeable") == "No"
		for _, d := range items(g) {
			size := parseSize(str(d, "dimm_size"))
			r.SlotsTotal++
			if size == 0 {
				continue
			}
			sp := posNum(strings.Fields(str(d, "dimm_speed") + " 0")[0])
			kind, _, _ := strings.Cut(str(d, "dimm_type"), " ") // «DDR4 R-DIMM»
			r.Modules = append(r.Modules, hw.Module{Slot: str(d, "_name"), Size: size, Type: kind, RatedMTs: sp, ActualMTs: sp,
				Maker: memMaker(str(d, "dimm_manufacturer")), Part: memPart(str(d, "dimm_part_number"))})
		}
		if t := str(g, "dimm_type"); t != "" { // чипы Apple: память в корпусе процессора
			if t == "unknown" { // так отвечает виртуальная машина
				t = ""
			}
			r.Type, r.Soldered, apple = t, true, true
			sz := parseSize(str(g, "SPMemoryDataType"))
			r.Modules = append(r.Modules, hw.Module{Slot: "В корпусе чипа", Size: sz, Type: t, Maker: memMaker(str(g, "dimm_manufacturer")), RatedMTs: hw.None, ActualMTs: hw.None})
		}
	}
	summarizeRAM(&r)
	if a, ok := appleMemory[chip]; ok {
		r.RatedMTs, r.ActualMTs, r.BusBits, r.BusSure = hw.Num(a.mts), hw.Num(a.mts), a.bits, true
		// M2 Pro добавлен с запасом: его процессор ненамного быстрее M1 Pro, а
		// тот не занимает и 60 % шины.
		r.GPUBus = a.bits >= 512 || chip == "m1 pro" || chip == "m2 pro"
	} else if apple {
		r.BusBits = 0 // у чипов Apple шина от 128 до 1024 бит: гадать не о чем
	}
	return r
}

func (p *darwinProbe) disks(ctx context.Context, sp map[string][]map[string]any) []hw.Disk {
	out := []hw.Disk{}
	// Диск в корпусе Thunderbolt система перечисляет наравне с внутренними:
	// отличить его можно только по разделам.
	outside := map[string]bool{}
	for _, v := range sp["SPStorageDataType"] {
		pd, _ := v["physical_drive"].(map[string]any)
		if n := str(pd, "device_name"); n != "" { // у образов дисков имени нет
			was, seen := outside[n]
			outside[n] = str(pd, "is_internal_disk") == "no" && (was || !seen)
		}
	}
	add := func(d map[string]any, bus string, link hw.Link) {
		name := firstNonEmpty(str(d, "device_model"), str(d, "_name"))
		// Без имени устройства — это оптический привод или пустой порт.
		if str(d, "removable_media") == "yes" || str(d, "bsd_name") == "" || outside[name] {
			return
		}
		x := hw.Disk{Device: "/dev/" + str(d, "bsd_name"), Model: name, Bus: bus, Kind: hw.NVMe, Link: link,
			Smart: hw.NoSmart(), Mounts: []hw.Mount{}}
		if v, ok := d["size_in_bytes"].(float64); ok {
			x.Size = int64(v)
		}
		if bus == "SATA" {
			x.Kind = hw.SATASSD
			if strings.EqualFold(str(d, "spsata_medium_type"), "rotational") {
				x.Kind = hw.HDD
				x.RPM, _ = strconv.Atoi(str(d, "spsata_rotational_rate"))
			}
		}
		x.ID = stableID("disk", x.Model, str(d, "device_serial"), strconv.FormatInt(x.Size, 10))
		if b, err := p.run(ctx, "smartctl", "-j", "-a", x.Device); err == nil {
			if s, rpm, ok := parseSmartctl(b); ok {
				x.Smart = s
				x.RPM = max(x.RPM, rpm)
			}
		}
		if st := str(d, "smart_status"); st != "" && !x.Smart.Available {
			x.Smart.Available, x.Smart.Source = true, "system_profiler"
			if !strings.EqualFold(st, "verified") && !strings.Contains(strings.ToLower(st), "not supported") {
				x.Smart.Failing, x.Smart.Warning = true, "macOS сообщает: "+st
			}
		}
		out = append(out, x)
	}
	for _, c := range sp["SPNVMeDataType"] {
		for _, d := range items(c) {
			add(d, "NVMe", nvmeLink(str(d, "spnvme_linkspeed"), str(d, "spnvme_linkwidth")))
		}
	}
	for _, c := range sp["SPSerialATADataType"] {
		for _, d := range items(c) {
			add(d, "SATA", hw.Link{SATA: float64(posNum(strings.Fields(str(c, "spsata_negotiatedlinkspeed") + " 0")[0]).Or(0))})
		}
	}
	// Диск виртуальной машины система показывает только через его разделы и
	// часто не называет.
	for _, v := range sp["SPStorageDataType"] {
		pd, _ := v["physical_drive"].(map[string]any)
		if len(out) == 0 && str(pd, "is_internal_disk") == "yes" {
			x := hw.Disk{Device: "/dev/disk0", Model: firstNonEmpty(str(pd, "device_name"), "Встроенный диск"), Bus: str(pd, "protocol"), Kind: hw.SATASSD, Smart: hw.NoSmart(), Mounts: []hw.Mount{}}
			if strings.EqualFold(str(pd, "medium_type"), "rotational") {
				x.Kind = hw.HDD
			}
			if f, ok := v["size_in_bytes"].(float64); ok {
				x.Size = int64(f)
			}
			x.ID = stableID("disk", x.Model, "", strconv.FormatInt(x.Size, 10))
			out = append(out, x)
		}
	}
	pools := map[string]bool{}
	for _, v := range sp["SPStorageDataType"] {
		pd, _ := v["physical_drive"].(map[string]any)
		mp, name := str(v, "mount_point"), str(pd, "device_name")
		if mp == "" || str(pd, "is_internal_disk") == "no" {
			continue
		}
		for i := range out {
			// Старые macOS имени накопителя не сообщают, но если он один,
			// ошибиться нельзя.
			if name == "" && len(out) > 1 || !strings.HasPrefix(out[i].Model, name) {
				continue
			}
			m := hw.Mount{Path: mp, FS: str(v, "file_system")}
			if f, ok := v["size_in_bytes"].(float64); ok {
				m.Total = int64(f)
			}
			if f, ok := v["free_space_in_bytes"].(float64); ok {
				m.Free = int64(f)
			}
			// Тома APFS делят место одного контейнера: disk3s1, disk3s5.
			if c := reContainer.FindString(str(v, "bsd_name")); c != "" && strings.Contains(m.FS, "APFS") {
				m.Same = pools[c]
				pools[c] = true
			}
			out[i].Mounts = append(out[i].Mounts, m)
			out[i].System = out[i].System || mp == "/"
			break
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].System && !out[j].System })
	return out
}

var reContainer = regexp.MustCompile(`^disk\d+`)

// nvmeLink разбирает «8.0 GT/s» и «x4».
func nvmeLink(speed, width string) hw.Link {
	gen := map[string]int{"2.5": 1, "5.0": 2, "8.0": 3, "16.0": 4, "32.0": 5, "64.0": 6}[strings.Fields(speed + " -")[0]]
	w, err := strconv.Atoi(strings.TrimPrefix(width, "x"))
	if gen == 0 || err != nil || w <= 0 {
		return hw.Link{} // чипы Apple скорость своего накопителя не сообщают
	}
	return hw.Link{Gen: gen, Width: w}
}

// ioNode — узел из вывода ioreg: класс и свойства верхнего уровня. Вложенные
// словари ioreg пишет в одну строку, их разбирает ioDict.
type ioNode struct {
	class string
	props map[string]string
}

func parseIoreg(s string) []ioNode {
	var out []ioNode
	for _, l := range strings.Split(s, "\n") {
		l = strings.TrimLeft(l, " |")
		if head, ok := strings.CutPrefix(l, "+-o "); ok {
			_, c, _ := strings.Cut(head, "<class ")
			c, _, _ = strings.Cut(c, ",")
			out = append(out, ioNode{c, map[string]string{}})
			continue
		}
		k, v, ok := strings.Cut(l, " = ")
		if ok && len(out) > 0 && strings.HasPrefix(k, `"`) {
			out[len(out)-1].props[strings.Trim(k, `"`)] = strings.TrimSpace(v)
		}
	}
	return out
}

// ioDict разбирает словарь в одну строку: {"a"=1,"b"=(1,2),"c"={"a"=3}}.
// Берутся только ключи верхнего уровня: у вложенных имена повторяются.
func ioDict(s string) map[string]string {
	m := map[string]string{}
	depth, from, quoted := 0, 1, false
	put := func(part string) {
		if k, v, ok := strings.Cut(part, "="); ok {
			m[strings.Trim(k, `"`)] = v
		}
	}
	for i := range len(s) {
		switch c := s[i]; {
		case c == '"':
			quoted = !quoted
		case quoted:
		case strings.IndexByte("{(<", c) >= 0:
			depth++
		case strings.IndexByte("})>", c) >= 0:
			if depth--; depth == 0 {
				put(s[from:i])
				return m
			}
		case c == ',' && depth == 1:
			put(s[from:i])
			from = i + 1
		}
	}
	return m
}

// ioInt читает число ioreg; отрицательные значения записаны как uint64.
func ioInt(s string) hw.Num {
	u, err := strconv.ParseUint(strings.TrimSpace(s), 10, 64)
	if err != nil {
		if i, err := strconv.ParseInt(strings.TrimSpace(s), 10, 64); err == nil {
			return hw.Num(i)
		}
		return hw.None
	}
	return hw.Num(int64(u))
}

var reLeadNum = regexp.MustCompile(`^\d+`)

// officialHealth достаёт «Максимальную ёмкость», которую macOS показывает в
// настройках аккумулятора, в процентах от заводской.
func officialHealth(power []map[string]any) hw.Num {
	for _, x := range power {
		if h, _ := x["sppower_battery_health_info"].(map[string]any); h != nil {
			// Перед знаком процента бывает неразрывный пробел.
			return posNum(reLeadNum.FindString(str(h, "sppower_battery_health_maximum_capacity")))
		}
	}
	return hw.None
}

// darwinBattery разбирает «ioreg -rln AppleSmartBattery». До macOS 26 ёмкости
// лежат в самом узле, в macOS 27 — только в его словаре BatteryData, а
// температура — в дочернем узле AppleSmartBatteryPack.
func darwinBattery(ioreg string, power []map[string]any) (hw.Battery, bool) {
	var top, pack map[string]string
	banks := 0
	for _, n := range parseIoreg(ioreg) {
		switch {
		case n.class == "AppleSmartBattery" && top == nil:
			top = n.props
		case n.class == "AppleSmartBatteryPack" && pack == nil:
			pack = n.props
		case n.class == "AppleSmartBatteryBank":
			banks++
		}
	}
	data := ioDict(top["BatteryData"])
	first := func(keys ...string) hw.Num {
		for _, k := range keys {
			for _, m := range []map[string]string{top, data} {
				if v := ioInt(m[k]); v.Or(0) > 0 {
					return v
				}
			}
		}
		return hw.None
	}
	design := first("DesignCapacity")
	if !design.Known() {
		return hw.Battery{}, false
	}
	// Нынешняя ёмкость. macOS сглаживает показания контроллера и добавляет
	// его резерв, поэтому сырое число заметно ниже того, что она показывает
	// владельцу и сервису. Берём её собственное число, а сырое — лишь когда
	// другого нет.
	full, src := hw.None, ""
	if h := officialHealth(power); h.Known() {
		full, src = design*h/100, "«Максимальная ёмкость» в настройках macOS"
	} else if v := first("NominalChargeCapacity", "FullChargeCapacity", "AppleRawMaxCapacity", "MaxCapacity"); v.Or(0) > 100 {
		full = v // на чипах Apple в MaxCapacity проценты, а не ёмкость
	}
	// Номинальное напряжение считаем по числу последовательных банок.
	volt := ioInt(top["Voltage"])
	cells := float64(banks)
	if cells == 0 {
		for _, m := range []map[string]string{top, data} {
			for _, v := range strings.Split(strings.Trim(m["CellVoltage"], "()"), ",") {
				if ioInt(v).Or(0) > 0 {
					cells++
				}
			}
			if cells > 0 {
				break
			}
		}
	}
	if cells == 0 && volt.Known() {
		// У MacBook две или три банки. Две не дают больше 8,95 В, а три
		// меньше 9 В не опускаются.
		cells = 3
		if volt < 8950 {
			cells = 2
		}
	}
	wh := func(mah hw.Num) hw.Num {
		if !(mah.Or(0) > 0) || cells == 0 {
			return hw.None
		}
		return hw.Num(float64(mah) * cells * 3.82 / 1000)
	}
	// DeviceName — имя микросхемы контроллера, владельцу оно ничего не скажет.
	b := hw.Battery{Name: "Батарея MacBook", Chemistry: "Li-ion", DesignWh: wh(design), FullWh: wh(full), NowWh: hw.None, Source: src, Cycles: ioInt(top["CycleCount"]),
		RatedCyc: ioInt(top["DesignCycleCount9C"]), Percent: hw.None, PowerW: hw.None, VoltageV: scale(volt, 0.001), TempC: hw.None, LimitPct: hw.None}
	// Обе величины бывают в миллиампер-часах или в процентах, но всегда в
	// одинаковых единицах.
	if v, mx := ioInt(top["CurrentCapacity"]), ioInt(top["MaxCapacity"]); v.Known() && mx.Or(0) > 0 {
		b.Percent = hw.Num(min(100*float64(v)/float64(mx), 100))
		if b.FullWh.Known() {
			b.NowWh = b.FullWh * b.Percent / 100
		}
	}
	if a := ioInt(top["Amperage"]); a.Known() && volt.Known() {
		b.PowerW = hw.Num(math.Abs(float64(a)) * float64(volt) / 1e6)
	}
	if t := ioInt(top["Temperature"]); t.Known() {
		b.TempC = t/10 - 273.15 // десятые доли кельвина
	} else if t := ioInt(ioDict(pack["BatteryData"])["Temperature"]); t.Known() {
		b.TempC = t / 100
	}
	switch {
	case top["IsCharging"] == "Yes":
		b.State = "charging"
	case top["FullyCharged"] == "Yes":
		b.State = "full"
	case top["ExternalConnected"] == "Yes":
		b.State = "idle"
	default:
		b.State = "discharging"
	}
	b.ID, b.Plugged = stableID("bat", top["Serial"], top["BatterySerialNumber"]), top["ExternalConnected"] == "Yes"
	return b, true
}

var (
	reTopCPU    = regexp.MustCompile(`CPU usage: ([\d.]+)% user, ([\d.]+)% sys`)
	rePageSize  = regexp.MustCompile(`page size of (\d+) bytes`)
	reGPUUtil   = regexp.MustCompile(`"Device Utilization %"=(\d+)`)
	reBytesR    = regexp.MustCompile(`"Bytes \(Read\)"=(\d+)`)
	reBytesW    = regexp.MustCompile(`"Bytes \(Write\)"=(\d+)`)
	rePmsetPct  = regexp.MustCompile(`InternalBattery\S*.*?(\d+)%`) // бесперебойник в том же списке назван своим именем
	reLowPower  = regexp.MustCompile(`(?m)^\s*(?:lowpowermode|powermode)\s+1\b`)
	reSpeedLim  = regexp.MustCompile(`CPU_Speed_Limit\s*=\s*(\d+)`)
	reVMStatRow = regexp.MustCompile(`(?m)^(?:Pages )?"?([A-Za-z -]+?)"?:\s+(\d+)\.`)
)

// parseVMStat возвращает занятую память в байтах.
func parseVMStat(s string) hw.Num {
	m := rePageSize.FindStringSubmatch(s)
	if m == nil {
		return hw.None
	}
	page, _ := strconv.ParseFloat(m[1], 64)
	pages := map[string]float64{}
	for _, r := range reVMStatRow.FindAllStringSubmatch(s, -1) {
		v, _ := strconv.ParseFloat(r[2], 64)
		pages[strings.ToLower(strings.TrimSpace(r[1]))] = v
	}
	if len(pages) == 0 {
		return hw.None
	}
	return hw.Num(page * (pages["active"] + pages["wired down"] + pages["occupied by compressor"]))
}

func parseTop(s string) hw.Num {
	m := reTopCPU.FindAllStringSubmatch(s, -1)
	if len(m) == 0 {
		return hw.None
	}
	l := m[len(m)-1] // первый замер top усреднён с момента включения
	u, _ := strconv.ParseFloat(l[1], 64)
	y, _ := strconv.ParseFloat(l[2], 64)
	return hw.Num(min(u+y, 100))
}

func (p *darwinProbe) Sample(ctx context.Context) hw.Sample {
	p.mu.Lock()
	defer p.mu.Unlock()
	now := time.Now()
	s := hw.EmptySample(now)
	s.CPULoad = parseTop(p.out(ctx, "top", "-l", "2", "-n", "0", "-s", "1"))
	total := posNum(strings.TrimSpace(p.out(ctx, "sysctl", "-n", "hw.memsize")))
	if used := parseVMStat(p.out(ctx, "vm_stat")); used.Known() && total.Known() {
		s.RAMUsed = hw.Num(min(100*float64(used)/float64(total), 100))
	}
	cur := darwinCounters{at: now}
	io := p.out(ctx, "ioreg", "-c", "IOBlockStorageDriver", "-r", "-w0")
	for _, m := range reBytesR.FindAllStringSubmatch(io, -1) {
		v, _ := strconv.ParseFloat(m[1], 64)
		cur.read += v
	}
	for _, m := range reBytesW.FindAllStringSubmatch(io, -1) {
		v, _ := strconv.ParseFloat(m[1], 64)
		cur.write += v
	}
	if dt := now.Sub(p.prev.at).Seconds(); !p.prev.at.IsZero() && dt > 0 && io != "" {
		s.DiskRead, s.DiskWrite = hw.Num(max(cur.read-p.prev.read, 0)/dt), hw.Num(max(cur.write-p.prev.write, 0)/dt)
	}
	p.prev = cur
	for _, m := range reGPUUtil.FindAllStringSubmatch(p.out(ctx, "ioreg", "-r", "-d", "1", "-w0", "-c", "IOAccelerator"), -1) {
		if v := anyNum(m[1]); !s.GPULoad.Known() || v > s.GPULoad { // из двух видеоядер работает то, что занято
			s.GPULoad = v
		}
	}
	if now.Sub(p.fresh) > 20*time.Second {
		p.fresh = now
		p.slow = hw.EmptySample(now)
		batt := p.out(ctx, "pmset", "-g", "batt")
		if m := rePmsetPct.FindStringSubmatch(batt); m != nil {
			p.slow.Battery = anyNum(m[1])
		}
		p.slow.OnBattery = strings.Contains(batt, "'Battery Power'")
		if m := reSpeedLim.FindStringSubmatch(p.out(ctx, "pmset", "-g", "therm")); m != nil {
			// Ограничение ниже 100 % означает перегрев.
			if v := anyNum(m[1]); v.Known() {
				p.slow.Throttles = 0
				if v < 100 {
					p.slow.Throttles = 1
				}
			}
		}
	}
	s.Battery, s.Throttles, s.OnBattery = p.slow.Battery, p.slow.Throttles, p.slow.OnBattery
	return s
}

func (p *darwinProbe) Sessions(ctx context.Context) ([]hw.Session, error) {
	now := time.Now()
	boot := time.Time{}
	if m := reBootSec.FindStringSubmatch(p.out(ctx, "sysctl", "kern.boottime")); m != nil {
		s, _ := strconv.ParseInt(m[1], 10, 64)
		boot = time.Unix(s, 0)
	}
	log := p.out(ctx, "pmset", "-g", "log", "-all")
	if ctx.Err() != nil { // без записей о сне весь сон сошёл бы за работу
		return nil, fmt.Errorf("macOS слишком долго читает журнал питания")
	}
	evs := macEvents(log, p.out(ctx, "last", "reboot", "shutdown"), boot, now)
	if len(evs) == 0 {
		return nil, fmt.Errorf("macOS не отдала журнал включений")
	}
	return buildSessions(evs, now), nil
}
