package probe

import (
	"encoding/binary"
	"math/bits"
	"sort"
	"strconv"
	"strings"
	"unicode/utf16"

	"kuznya/internal/hw"
)

// Разбор двоичных ответов Windows. Сами запросы делает platform_windows.go, а
// разбор вынесен сюда, чтобы проверять его тестами на любой ОС.

func u32(b []byte, off int) uint32 {
	if off < 0 || off+4 > len(b) {
		return 0
	}
	return binary.LittleEndian.Uint32(b[off:])
}

func u16s(b []byte, off int) uint16 {
	if off < 0 || off+2 > len(b) {
		return 0
	}
	return binary.LittleEndian.Uint16(b[off:])
}

func utf16z(w []uint16) string {
	for i, c := range w {
		if c == 0 {
			w = w[:i]
			break
		}
	}
	return strings.TrimSpace(string(utf16.Decode(w)))
}

// cpuTopology — строение процессора по GetLogicalProcessorInformationEx.
type cpuTopology struct {
	packages, cores, threads int
	pCores, eCores           int
	l2, l3                   int64
	logical                  []hw.Thread
}

func parseTopology(b []byte) cpuTopology {
	var t cpuTopology
	classes := map[byte]int{}
	class := map[int]byte{}
	for len(b) >= 8 {
		kind, size := u32(b, 0), int(u32(b, 4))
		if size < 8 || size > len(b) {
			break
		}
		r := b[8:size]
		switch kind {
		case 0: // ядро
			if len(r) < 24 {
				break
			}
			t.cores++
			classes[r[1]]++
			for i := range int(u16s(r, 22)) {
				o := 24 + i*16
				if o+10 > len(r) {
					break
				}
				// Больше 64 потоков Windows делит на группы, в каждой свой счёт.
				mask := binary.LittleEndian.Uint64(r[o:])
				t.threads += bits.OnesCount64(mask)
				for ; mask != 0; mask &= mask - 1 {
					id := int(u16s(r, o+8))*64 + bits.TrailingZeros64(mask)
					class[id] = r[1]
					t.logical = append(t.logical, hw.Thread{ID: id, Core: t.cores - 1, BaseMHz: hw.None, BoostMHz: hw.None})
				}
			}
		case 3: // корпус
			t.packages++
		case 2: // кэш
			if len(r) < 12 || u32(r, 8) == 1 { // кэш команд не считаем
				break
			}
			switch r[0] {
			case 2:
				t.l2 += int64(u32(r, 4))
			case 3:
				t.l3 += int64(u32(r, 4))
			}
		}
		b = b[size:]
	}
	if len(classes) > 1 {
		best := byte(0)
		for c := range classes {
			best = max(best, c)
		}
		t.pCores = classes[best]
		t.eCores = t.cores - t.pCores
		for i := range t.logical {
			t.logical[i].Eff = class[t.logical[i].ID] < best
		}
	}
	sort.Slice(t.logical, func(i, j int) bool { return t.logical[i].ID < t.logical[j].ID })
	return t
}

// windowsName исправляет имя системы: в реестре Windows 11 осталось
// «Windows 10».
func windowsName(product, display string, build int) string {
	if build >= 22000 && build < 26100 || build >= 26100 && !strings.Contains(product, "Server") {
		product = strings.Replace(product, "Windows 10", "Windows 11", 1)
	}
	if product == "" {
		product = "Windows"
	}
	return strings.TrimSpace(product + " " + display)
}

// winDevice — ответ StorageDeviceProperty.
type winDevice struct {
	vendor, product, serial string
	bus                     uint32
	removable               bool
}

func parseStorageDevice(b []byte) (winDevice, bool) {
	if len(b) < 36 {
		return winDevice{}, false
	}
	str := func(off int) string {
		o := int(u32(b, off))
		if o == 0 || o >= len(b) {
			return ""
		}
		e := o
		for e < len(b) && b[e] != 0 {
			e++
		}
		return strings.TrimSpace(string(b[o:e]))
	}
	return winDevice{vendor: str(12), product: str(16), serial: str(24), bus: u32(b, 28), removable: b[10] != 0}, true
}

// parseATALink достаёт из ответа накопителя скорость, о которой он договорился
// с портом SATA, Гбит/с.
func parseATALink(id []byte) float64 {
	if can := u16s(id, 152); can == 0 || can == 0xffff {
		return 0 // это не SATA
	}
	return map[uint16]float64{1: 1.5, 2: 3, 3: 6}[u16s(id, 154)>>1&7]
}

// medium определяет, есть ли у накопителя механика, по ответам на два
// запроса: о задержке поиска и о поддержке TRIM. Мост USB и массив RAID могут
// не ответить ни на один, тогда тип остаётся неизвестным.
func medium(seek, trim []byte) hw.DiskKind {
	switch {
	case len(seek) >= 9 && seek[8] != 0:
		return hw.HDD
	case len(seek) >= 9, len(trim) >= 9 && trim[8] != 0:
		return hw.SATASSD
	}
	return hw.Drive
}

// diskKind уточняет тип накопителя по шине.
func (d winDevice) diskKind(k hw.DiskKind) (hw.DiskKind, string) {
	// Драйверы Intel RST и VMD прячут шину NVMe за RAID, но в поле изготовителя
	// остаётся её имя.
	if d.bus == 17 {
		return hw.NVMe, "NVMe"
	}
	if strings.EqualFold(d.vendor, "NVMe") {
		k = hw.NVMe
	}
	switch d.bus {
	case 3, 11:
		return k, "SATA"
	case 7:
		if k != hw.HDD && d.removable {
			return hw.Flash, "USB"
		}
		return k, "USB"
	case 12, 13:
		return hw.Flash, "eMMC/SD"
	case 19:
		return hw.Flash, "UFS"
	case 9, 14, 15, 16: // сетевой диск, образ, дисковое пространство Windows
		return k, "виртуальный"
	case 8:
		return k, "RAID"
	}
	return k, "SCSI"
}

// name складывает торговое имя. У NVMe в поле изготовителя пишут слово
// «NVMe», у SATA — «ATA»: это не имя.
func (d winDevice) name() string {
	switch strings.ToUpper(d.vendor) {
	case "", "NVME", "ATA", "(STANDARD DISK DRIVES)":
		return d.product
	}
	if strings.HasPrefix(strings.ToLower(d.product), strings.ToLower(d.vendor)) {
		return d.product
	}
	return strings.TrimSpace(d.vendor + " " + d.product)
}

// parseBatteryInfo разбирает BATTERY_INFORMATION и BATTERY_STATUS.
func parseBatteryInfo(info, status []byte) (hw.Battery, bool) {
	b := hw.Battery{DesignWh: hw.None, FullWh: hw.None, NowWh: hw.None, Cycles: hw.None, RatedCyc: hw.None, Percent: hw.None,
		PowerW: hw.None, VoltageV: hw.None, TempC: hw.None, LimitPct: hw.None}
	if len(info) < 36 {
		return b, false
	}
	const (
		system    = 0x80000000
		relative  = 0x40000000
		shortTerm = 0x20000000
	)
	caps := u32(info, 0)
	if caps&system == 0 || caps&shortTerm != 0 {
		return b, false // батарея мыши или бесперебойника, а не компьютера
	}
	b.Chemistry = strings.TrimRight(string(info[8:12]), "\x00 ")
	switch strings.ToUpper(b.Chemistry) {
	case "LION", "LI-I":
		b.Chemistry = "Li-ion"
	case "LIP", "LIPO":
		b.Chemistry = "Li-poly"
	}
	mwh := func(v uint32) hw.Num {
		if v == 0 || v == 0xFFFFFFFF || caps&relative != 0 {
			return hw.None
		}
		return hw.Num(float64(v) / 1000)
	}
	design, full := u32(info, 12), u32(info, 16)
	b.DesignWh, b.FullWh = mwh(design), mwh(full)
	if caps&relative != 0 && design > 0 && full > 0 && full <= 2*design {
		b.Health = 100 * float64(full) / float64(design)
	}
	if c := u32(info, 32); c > 0 && c < 100000 {
		b.Cycles = hw.Num(c)
	}
	if len(status) >= 16 {
		st, now, mv, rate := u32(status, 0), u32(status, 4), u32(status, 8), int32(u32(status, 12))
		b.NowWh = mwh(now)
		b.Plugged = st&1 != 0 // BATTERY_POWER_ON_LINE
		if f := u32(info, 16); f > 0 && now != 0xFFFFFFFF {
			b.Percent = hw.Num(min(100*float64(now)/float64(f), 100))
		}
		if mv > 0 && mv != 0xFFFFFFFF {
			b.VoltageV = hw.Num(float64(mv) / 1000)
		}
		if uint32(rate) != 0x80000000 && caps&relative == 0 {
			b.PowerW = hw.Num(max(float64(rate), -float64(rate)) / 1000)
		}
		switch {
		case st&4 != 0:
			b.State = "charging"
		case st&2 != 0:
			b.State = "discharging"
		case b.Percent.Or(0) > 97:
			b.State = "full"
		default:
			b.State = "idle"
		}
	}
	return b, b.DesignWh.Known() || b.FullWh.Known() || b.Health > 0
}

// gpuPerf — показатели видеоядра из D3DKMT (их же рисует Диспетчер задач).
type gpuPerf struct{ mhz, maxMHz, tempC, limitC, fan hw.Num }

func parseNodePerf(b []byte) (cur, top hw.Num) {
	cur, top = hw.None, hw.None
	if len(b) < 32 {
		return
	}
	hz := func(off int) hw.Num {
		v := binary.LittleEndian.Uint64(b[off:])
		if v < 1e6 || v > 2e10 {
			return hw.None
		}
		return hw.Num(float64(v) / 1e6)
	}
	return hz(8), hz(16)
}

func parseAdapterPerf(b []byte) (tempC, fan hw.Num) {
	tempC, fan = hw.None, hw.None
	if len(b) < 64 {
		return
	}
	if t := u32(b, 56); t > 100 && t < 1500 {
		tempC = hw.Num(float64(t) / 10)
	}
	if r := u32(b, 48); r > 0 && r < 20000 {
		fan = hw.Num(r)
	}
	return
}

// parseAdapterCaps читает температуру, на которой карта начинает сбрасывать
// частоту. По документации она в десятых долях градуса, но часть драйверов
// пишет целые. Соседнее поле TemperatureMax не годится: Radeon отдаёт в нём
// предел самой горячей точки кристалла, а датчик показывает другую.
func parseAdapterCaps(b []byte) hw.Num {
	t := float64(u32(b, 32))
	if t >= 200 {
		t /= 10
	}
	if t < 60 || t > 120 {
		return hw.None
	}
	return hw.Num(t)
}

// parseVolumeExtents возвращает номера физических дисков, на которых лежит
// том.
func parseVolumeExtents(b []byte) []int {
	n := int(u32(b, 0))
	var out []int
	for i := range min(n, 32) {
		if o := 8 + i*24; o+4 <= len(b) {
			out = append(out, int(u32(b, o)))
		}
	}
	return out
}

// pickThermal выбирает температуру из термозон ACPI. Многие платы отдают
// заглушку вроде 27,8 °C, поэтому правдоподобны только нагретые зоны.
func pickThermal(kelvin []float64) hw.Num {
	best := hw.None
	for _, k := range kelvin {
		c := k - 273.15
		if c > 30 && c < 125 && (!best.Known() || hw.Num(c) > best) {
			best = hw.Num(c)
		}
	}
	return best
}

// gpuEngineLoad сводит загрузку процессов по движкам видеоядра: движки
// работают параллельно, поэтому берётся самый занятый, как в Диспетчере задач.
// luid — метка нужной видеокарты, пустая означает любую.
func gpuEngineLoad(names []string, vals []float64, luid string) hw.Num {
	sum := map[string]float64{}
	for i, n := range names {
		// pid_1234_luid_0x00000000_0x0000D1F2_phys_0_eng_0_engtype_3D
		_, k, ok := strings.Cut(strings.ToLower(n), "_luid_")
		if !ok || i >= len(vals) || !strings.HasPrefix(k, luid) {
			continue
		}
		sum[k] += vals[i]
	}
	if len(sum) == 0 {
		return hw.None
	}
	best := 0.0
	for _, v := range sum {
		best = max(best, v)
	}
	return hw.Num(min(best, 100))
}

// venDev достаёт идентификаторы из «PCI\VEN_10DE&DEV_2206&SUBSYS_…».
func venDev(id string) (ven, dev uint32) {
	id = strings.ToUpper(id)
	get := func(mark string) uint32 {
		_, t, ok := strings.Cut(id, mark)
		if !ok || len(t) < 4 {
			return 0
		}
		v, _ := strconv.ParseUint(t[:4], 16, 32)
		return uint32(v)
	}
	return get("VEN_"), get("DEV_")
}
