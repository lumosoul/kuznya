package probe

import (
	"encoding/binary"
	"reflect"
	"testing"
	"time"

	"kuznya/internal/hw"
)

func le(v ...uint32) []byte {
	var b []byte
	for _, x := range v {
		b = binary.LittleEndian.AppendUint32(b, x)
	}
	return b
}

func TestTopology(t *testing.T) {
	rec := func(kind uint32, body []byte) []byte { return append(le(kind, uint32(8+len(body))), body...) }
	core := func(class byte, mask uint64) []byte {
		b := make([]byte, 24)
		b[1] = class
		binary.LittleEndian.PutUint16(b[22:], 1)
		b = binary.LittleEndian.AppendUint64(b, mask)
		return rec(0, append(b, make([]byte, 8)...))
	}
	cache := func(level byte, size, typ uint32) []byte {
		b := make([]byte, 48)
		b[0] = level
		binary.LittleEndian.PutUint32(b[4:], size)
		binary.LittleEndian.PutUint32(b[8:], typ)
		return rec(2, b)
	}
	var b []byte
	for _, x := range [][]byte{core(1, 3), core(1, 12), core(0, 16), core(0, 32), core(0, 64), rec(3, make([]byte, 40)), cache(1, 49152, 2), cache(2, 1310720, 0), cache(2, 1310720, 0), cache(2, 2097152, 0), cache(3, 25165824, 0)} {
		b = append(b, x...)
	}
	got := parseTopology(b)
	if len(got.logical) != 7 || got.logical[1].Core != 0 || got.logical[2].Core != 1 || got.logical[3].Eff || !got.logical[4].Eff || got.logical[6].Core != 4 {
		t.Errorf("карта потоков: %+v", got.logical)
	}
	got.logical = nil
	if want := (cpuTopology{packages: 1, cores: 5, threads: 7, pCores: 2, eCores: 3, l2: 1310720*2 + 2097152, l3: 25165824}); !reflect.DeepEqual(got, want) {
		t.Errorf("получено %+v, ожидалось %+v", got, want)
	}
	parseTopology(b[:len(b)-5]) // обрезанный ответ не должен ронять программу
	// 128 потоков: две группы по 64, у каждой своя маска.
	var big []byte
	for i := range 64 {
		x := core(1, 3<<(i%32*2))
		x[8+24+8] = byte(i / 32)
		big = append(big, x...)
	}
	if got := parseTopology(big); got.cores != 64 || got.threads != 128 || len(got.logical) != 128 || got.logical[127].ID != 127 || got.logical[127].Core != 63 || got.logical[64].Core != 32 {
		t.Errorf("две группы: %d ядер, %d потоков, в карте %d", got.cores, got.threads, len(got.logical))
	}
	parseTopology(le(0, 0))
}

// Канал SATA из ответа накопителя на IDENTIFY: слова 76 и 77.
func TestATALink(t *testing.T) {
	id := func(w76, w77 uint16) []byte {
		b := make([]byte, 512)
		binary.LittleEndian.PutUint16(b[152:], w76)
		binary.LittleEndian.PutUint16(b[154:], w77)
		return b
	}
	for name, x := range map[string]struct {
		b    []byte
		want float64
	}{
		"6 Гбит/с": {id(0x850e, 0x0006), 6}, "порт 3 Гбит/с": {id(0x850e, 0x0004), 3}, "первое поколение": {id(0x0002, 0x0002), 1.5},
		"скорость не названа": {id(0x850e, 0), 0}, "не SATA": {id(0xffff, 0xffff), 0}, "пусто": {make([]byte, 512), 0}, "обрезано": {make([]byte, 100), 0},
	} {
		if got := parseATALink(x.b); got != x.want {
			t.Errorf("%s: %v, ожидалось %v", name, got, x.want)
		}
	}
}

func TestStorageDevice(t *testing.T) {
	b := append(le(40, 200, 0, 36, 45, 70, 80, 17), make([]byte, 4)...)
	b = append(b, []byte("NVMe    \x00Samsung SSD 990 PRO 1TB\x004B2QJXD7\x00  S6Z1NJ0W  \x00")...)
	d, ok := parseStorageDevice(b)
	if !ok || d.name() != "Samsung SSD 990 PRO 1TB" {
		t.Fatalf("%+v", d)
	}
	if k, bus := d.diskKind(hw.SATASSD); k != hw.NVMe || bus != "NVMe" {
		t.Errorf("%v %v", k, bus)
	}
	d.bus = 8 // тот же накопитель за драйвером Intel RST
	if k, bus := d.diskKind(hw.Drive); k != hw.NVMe || bus != "RAID" {
		t.Errorf("за Intel RST: %v %v", k, bus)
	}
	spins, solid, trims := append(le(1, 12), 1, 0, 0, 0), append(le(1, 12), 0, 0, 0, 0), append(le(1, 12), 1, 0, 0, 0)
	for _, c := range []struct {
		d          winDevice
		seek, trim []byte
		kind       hw.DiskKind
		bus, name  string
	}{
		{winDevice{vendor: "ATA", product: "ST4000DM004-2CV104", bus: 11}, spins, nil, hw.HDD, "SATA", "ST4000DM004-2CV104"},
		{winDevice{product: "CT1000MX500SSD1", bus: 11}, solid, trims, hw.SATASSD, "SATA", "CT1000MX500SSD1"},
		{winDevice{vendor: "Kingston", product: "DataTraveler 3.0", bus: 7, removable: true}, nil, nil, hw.Flash, "USB", "Kingston DataTraveler 3.0"},
		{winDevice{vendor: "Samsung", product: "Portable SSD T7", bus: 7}, nil, trims, hw.SATASSD, "USB", "Samsung Portable SSD T7"},
		{winDevice{vendor: "WD", product: "Elements 25A3", bus: 7}, nil, solid, hw.Drive, "USB", "WD Elements 25A3"},
		{winDevice{vendor: "Msft", product: "Storage Space", bus: 16}, nil, trims, hw.SATASSD, "виртуальный", "Msft Storage Space"},
	} {
		if k, bus := c.d.diskKind(medium(c.seek, c.trim)); k != c.kind || bus != c.bus || c.d.name() != c.name {
			t.Errorf("%+v: %v %v %q", c.d, k, bus, c.d.name())
		}
	}
	if _, ok := parseStorageDevice(nil); ok {
		t.Error("пустой ответ принят за данные")
	}
}

func TestBatteryInfo(t *testing.T) {
	info := le(0x80000000, 1, 0, 57000, 48500, 2000, 4000, 0, 213)
	copy(info[8:], "LiP")
	b, ok := parseBatteryInfo(info, le(2, 24250, 11800, 0xFFFFD8F0))
	if !ok {
		t.Fatal("не распознано")
	}
	near(t, "паспортная ёмкость", b.DesignWh, 57)
	near(t, "ёмкость", b.FullWh, 48.5)
	near(t, "заряд", b.Percent, 50)
	near(t, "расход", b.PowerW, 10)
	near(t, "циклы", b.Cycles, 213)
	if b.State != "discharging" || b.Chemistry != "Li-poly" || b.Plugged {
		t.Errorf("%+v", b)
	}
	// Зарядка подключена, но её не хватает, и батарея помогает.
	if b, _ = parseBatteryInfo(info, le(3, 24250, 11800, 0xFFFFD8F0)); !b.Plugged {
		t.Error("подключённая зарядка не замечена")
	}
	for _, caps := range []uint32{0x20000000, 0xA0000000} {
		if _, ok := parseBatteryInfo(le(caps, 1, 0, 57000, 48500, 0, 0, 0, 0), nil); ok {
			t.Errorf("батарея бесперебойника %x принята за батарею компьютера", caps)
		}
	}
	if b, ok := parseBatteryInfo(le(0xC0000000, 1, 0, 100, 90, 0, 0, 0, 0), nil); !ok || b.DesignWh.Known() || b.FullWh.Known() || b.Health != 90 {
		t.Errorf("относительные единицы: %+v", b)
	}
}

func TestWindowsName(t *testing.T) {
	for _, c := range []struct {
		p, d  string
		build int
		want  string
	}{
		{"Windows 10 Pro", "24H2", 26100, "Windows 11 Pro 24H2"}, {"Windows 10 Home", "22H2", 19045, "Windows 10 Home 22H2"},
		{"Windows Server 2025 Standard Evaluation", "24H2", 26100, "Windows Server 2025 Standard Evaluation 24H2"}, {"", "", 0, "Windows"},
	} {
		if got := windowsName(c.p, c.d, c.build); got != c.want {
			t.Errorf("%q, ожидалось %q", got, c.want)
		}
	}
}

// Журнал от новых записей к старым. Времена у пробуждений такие, какими их
// пишет настоящая Windows: 107 — почти миг засыпания, а верное время лежит в
// событиях с номером 1. Имя компьютера записано в кодировке cp1251.
const winEventsXML = `<Event xmlns='http://schemas.microsoft.com/win/2004/08/events/event'><System><Provider Name='EventLog'/><EventID Qualifiers='32768'>6005</EventID><TimeCreated SystemTime='2026-05-03T08:00:05.1234567Z'/><Computer>` + "\xc8\xe2\xe0\xed-\xcf\xca" + `</Computer></System><EventData><Binary>EA07</Binary></EventData></Event>
<Event xmlns='http://schemas.microsoft.com/win/2004/08/events/event'><System><Provider Name='EventLog'/><EventID Qualifiers='32768'>6008</EventID><TimeCreated SystemTime='2026-05-03T08:00:05.0000000Z'/></System><EventData><Data>12:30:00</Data><Data>‎02.‎05.‎2026</Data><Binary>EA070500060002000C001E0000000000EA070500060002000C001E0000000000</Binary></EventData></Event>
<Event xmlns='http://schemas.microsoft.com/win/2004/08/events/event'><System><Provider Name='EventLog'/><EventID Qualifiers='32768'>6005</EventID><TimeCreated SystemTime='2026-05-02T10:00:00.0000000Z'/></System></Event>
<Event xmlns='http://schemas.microsoft.com/win/2004/08/events/event'><System><Provider Name='EventLog'/><EventID Qualifiers='32768'>6006</EventID><TimeCreated SystemTime='2026-05-01T20:00:00.0000000Z'/></System></Event>
<Event xmlns='http://schemas.microsoft.com/win/2004/08/events/event'><System><Provider Name='Microsoft-Windows-Power-Troubleshooter' Guid='{cdc05e28-c449-49c6-b9d2-88cf761644df}'/><EventID>1</EventID><TimeCreated SystemTime='2026-05-01T18:00:03.0000000Z'/></System><EventData><Data Name='SleepTime'>2026-05-01T12:00:00.2241464Z</Data><Data Name='WakeTime'>2026-05-01T18:00:01.9495931Z</Data><Data Name='WakeSourceType'>0</Data></EventData></Event>
<Event xmlns='http://schemas.microsoft.com/win/2004/08/events/event'><System><Provider Name='Microsoft-Windows-Kernel-General' Guid='{a68ca8b7-004f-d7b6-a698-07e2de0f1f5d}'/><EventID>1</EventID><TimeCreated SystemTime='2026-05-01T18:00:00.5000000Z'/></System><EventData><Data Name='NewTime'>2026-05-01T18:00:00.5000000Z</Data><Data Name='OldTime'>2026-05-01T12:00:01.8266872Z</Data><Data Name='Reason'>2</Data></EventData></Event>
<Event xmlns='http://schemas.microsoft.com/win/2004/08/events/event'><System><Provider Name='Microsoft-Windows-Kernel-Power' Guid='{331c3b3a-2005-44c2-ac5e-77220c37d6b4}'/><EventID>107</EventID><TimeCreated SystemTime='2026-05-01T12:00:01.7000000Z'/></System></Event>
<Event xmlns='http://schemas.microsoft.com/win/2004/08/events/event'><System><Provider Name='Microsoft-Windows-Kernel-Power' Guid='{331c3b3a-2005-44c2-ac5e-77220c37d6b4}'/><EventID>42</EventID><TimeCreated SystemTime='2026-05-01T12:00:00.0000000Z'/></System></Event>
<Event xmlns='http://schemas.microsoft.com/win/2004/08/events/event'><System><Provider Name='Microsoft-Windows-Kernel-General' Guid='{a68ca8b7-004f-d7b6-a698-07e2de0f1f5d}'/><EventID>1</EventID><TimeCreated SystemTime='2026-05-01T10:00:00.0000000Z'/></System><EventData><Data Name='NewTime'>2026-05-01T10:00:00.0000000Z</Data><Data Name='OldTime'>2026-05-01T09:58:00.0000000Z</Data><Data Name='Reason'>1</Data></EventData></Event>
<Event xmlns='http://schemas.microsoft.com/win/2004/08/events/event'><System><Provider Name='EventLog'/><EventID Qualifiers='32768'>6005</EventID><TimeCreated SystemTime='2026-05-01T09:00:00.0000000Z'/></System></Event>`

func sessionHours(t *testing.T, xml string, now time.Time, want []hw.Session, hours []float64) {
	t.Helper()
	ss := buildSessions(winPower(parseWinEvents([]byte(xml)), time.UTC), now)
	if len(ss) != len(want) {
		t.Fatalf("сеансов %d: %+v", len(ss), ss)
	}
	for i, w := range want {
		if d := ss[i].Duration().Hours(); d < hours[i]-0.01 || d > hours[i]+0.01 || ss[i].Wake != w.Wake || ss[i].Crash != w.Crash {
			t.Errorf("сеанс %d: %+v, ожидалось %v ч, %+v", i, ss[i], hours[i], w)
		}
	}
}

func TestWindowsSessions(t *testing.T) {
	sessionHours(t, winEventsXML, time.Date(2026, 5, 3, 10, 0, 5, 0, time.UTC),
		[]hw.Session{{}, {Wake: true}, {Crash: true}, {}}, []float64{3, 2, 2.5, 2})
}

// «Быстрый запуск»: выключение записано как засыпание, а после включения
// журнал не сообщает ничего, кроме сверки часов.
func TestWindowsFastStartup(t *testing.T) {
	const x = `<Event><System><EventID>1</EventID><TimeCreated SystemTime='2026-01-22T21:51:27.5000000Z'/></System><EventData><Data Name="NewTime">2026-01-22T21:51:27.5000000Z</Data><Data Name="OldTime">2026-01-21T13:38:19.2227955Z</Data><Data Name="Reason">2</Data></EventData></Event>
<Event><System><EventID>107</EventID><TimeCreated SystemTime='2026-01-21T13:38:19.0000000Z'/></System></Event>
<Event><System><EventID>42</EventID><TimeCreated SystemTime='2026-01-21T13:38:18.0000000Z'/></System><EventData><Data Name="TargetState">6</Data><Data Name="EffectiveState">5</Data><Data Name="Reason">4</Data></EventData></Event>
<Event><System><EventID>6005</EventID><TimeCreated SystemTime='2026-01-21T09:38:18.0000000Z'/></System></Event>`
	sessionHours(t, x, time.Date(2026, 1, 22, 22, 51, 27, 0, time.UTC), []hw.Session{{}, {Wake: true}}, []float64{4, 1})
}

// Ночью ноутбук просыпается на секунду, чтобы из сна уйти в гибернацию. Это не
// сеанс работы.
func TestWindowsSleepToHibernate(t *testing.T) {
	const x = `<Event><System><EventID>1</EventID><TimeCreated SystemTime='2026-03-02T08:00:12Z'/></System><EventData><Data Name="NewTime">2026-03-02T08:00:12Z</Data><Data Name="OldTime">2026-03-02T02:00:01Z</Data><Data Name="Reason">2</Data></EventData></Event>
<Event><System><EventID>42</EventID><TimeCreated SystemTime='2026-03-02T02:00:01Z'/></System></Event>
<Event><System><EventID>1</EventID><TimeCreated SystemTime='2026-03-02T02:00:00Z'/></System><EventData><Data Name="NewTime">2026-03-02T02:00:00Z</Data><Data Name="OldTime">2026-03-01T23:00:00Z</Data><Data Name="Reason">2</Data></EventData></Event>
<Event><System><EventID>42</EventID><TimeCreated SystemTime='2026-03-01T23:00:00Z'/></System></Event>
<Event><System><EventID>6005</EventID><TimeCreated SystemTime='2026-03-01T20:00:00Z'/></System></Event>`
	sessionHours(t, x, time.Date(2026, 3, 2, 8, 0, 42, 0, time.UTC), []hw.Session{{}, {Wake: true}}, []float64{3, 0})
}

// Современный режим ожидания: у засыпания и пробуждения свои события, и часы
// при этом не останавливаются. Дремота в несколько секунд сеанс не теряет.
func TestWindowsModernStandby(t *testing.T) {
	const x = `<Event><System><EventID>1</EventID><TimeCreated SystemTime='2026-02-01T14:00:05Z'/></System><EventData><Data Name="NewTime">2026-02-01T14:00:05Z</Data><Data Name="OldTime">2026-02-01T14:00:01Z</Data><Data Name="Reason">2</Data></EventData></Event>
<Event><System><EventID>42</EventID><TimeCreated SystemTime='2026-02-01T14:00:00Z'/></System></Event>
<Event><System><EventID>507</EventID><TimeCreated SystemTime='2026-02-01T13:00:00Z'/></System></Event>
<Event><System><EventID>506</EventID><TimeCreated SystemTime='2026-02-01T10:00:00Z'/></System></Event>
<Event><System><EventID>6005</EventID><TimeCreated SystemTime='2026-02-01T08:00:00Z'/></System></Event>`
	sessionHours(t, x, time.Date(2026, 2, 1, 16, 0, 5, 0, time.UTC), []hw.Session{{}, {Wake: true}, {Wake: true}}, []float64{2, 1, 2})
}

func TestWindowsCPUClocks(t *testing.T) {
	const x = `<Event xmlns='http://schemas.microsoft.com/win/2004/08/events/event'><System><Provider Name='Microsoft-Windows-Kernel-Processor-Power'/><EventID>55</EventID></System><EventData><Data Name='Group'>0</Data><Data Name='Number'>3</Data><Data Name='IdleStateCount'>2</Data><Data Name='PerformanceStateType'>3</Data><Data Name='NominalFrequency'>3701</Data><Data Name='MaximumPerformancePercent'>125</Data><Data Name='MinimumPerformancePercent'>59</Data><Data Name='MinimumThrottlePercent'>15</Data></EventData></Event>`
	n, b := winCPUClocks(parseWinEvents([]byte(x)))
	near(t, "номинал", n, 3701)
	near(t, "предел", b, 4626.25)
	if n, b := winCPUClocks(nil); n.Known() || b.Known() {
		t.Error("без событий частоты неизвестны")
	}
}

func TestSmallWindowsParsers(t *testing.T) {
	node := make([]byte, 56)
	binary.LittleEndian.PutUint64(node[8:], 1_350_000_000)
	binary.LittleEndian.PutUint64(node[16:], 2_100_000_000)
	c, m := parseNodePerf(node)
	near(t, "частота", c, 1350)
	near(t, "предел", m, 2100)
	ad := make([]byte, 64)
	binary.LittleEndian.PutUint32(ad[48:], 1500)
	binary.LittleEndian.PutUint32(ad[56:], 635)
	tc, fan := parseAdapterPerf(ad)
	near(t, "температура", tc, 63.5)
	near(t, "вентилятор", fan, 1500)
	if tc, _ := parseAdapterPerf(make([]byte, 64)); tc.Known() {
		t.Error("ноль — это отсутствие датчика, а не 0 °C")
	}
	ext := append(le(2, 0), append(append(le(0, 0), make([]byte, 16)...), append(le(3, 0), make([]byte, 16)...)...)...)
	if got := parseVolumeExtents(ext); len(got) != 2 || got[0] != 0 || got[1] != 3 {
		t.Errorf("тома: %v", got)
	}
	near(t, "термозона", pickThermal([]float64{300.95, 329.15}), 56)
	if pickThermal([]float64{300.95}).Known() {
		t.Error("заглушка 27,8 °C принята за температуру")
	}
	near(t, "загрузка видеоядра", gpuEngineLoad([]string{"pid_1_luid_0x0_0xA_phys_0_eng_0_engtype_3D", "pid_2_luid_0x0_0xA_phys_0_eng_0_engtype_3D", "pid_2_luid_0x0_0xA_phys_0_eng_3_engtype_VideoDecode"}, []float64{30, 25, 40}, ""), 55)
	// Встроенное видеоядро занято сильнее, но нужна загрузка отдельной карты.
	two := []string{"pid_1_luid_0x00000000_0x0000D1F2_phys_0_eng_0_engtype_3D", "pid_1_luid_0x00000000_0x0000C2A1_phys_0_eng_0_engtype_3D"}
	near(t, "загрузка выбранной карты", gpuEngineLoad(two, []float64{12, 80}, "0x00000000_0x0000d1f2_"), 12)
	if gpuEngineLoad(two, []float64{12, 80}, "0x00000000_0x00000001_").Known() {
		t.Error("загрузка чужой карты принята за свою")
	}
	caps := func(top, warn uint32) []byte { return append(make([]byte, 28), le(top, warn, 0)...) }
	near(t, "порог GeForce", parseAdapterCaps(caps(0, 830)), 83)
	near(t, "порог целыми градусами", parseAdapterCaps(caps(0, 87)), 87)
	if v := parseAdapterCaps(caps(110, 0)); v.Known() {
		t.Errorf("предел горячей точки Radeon принят за порог датчика: %v", v)
	}
	if v, d := venDev(`PCI\VEN_10DE&DEV_2206&SUBSYS_38971462&REV_A1`); v != 0x10de || d != 0x2206 {
		t.Errorf("%x %x", v, d)
	}
}

func smStructure(typ byte, body []byte, strs ...string) []byte {
	b := append([]byte{typ, byte(4 + len(body)), 0, 0}, body...)
	for _, s := range strs {
		b = append(append(b, s...), 0)
	}
	if len(strs) == 0 {
		b = append(b, 0)
	}
	return append(b, 0)
}

func TestSMBIOS(t *testing.T) {
	mem := func(size, speed, conf uint16, form, typ byte, ext uint32) []byte {
		b := make([]byte, 0x5C-4)
		put := func(off int, v uint16) { binary.LittleEndian.PutUint16(b[off-4:], v) }
		put(0x08, 72)
		put(0x0A, 64)
		put(0x0C, size)
		b[0x0E-4], b[0x10-4], b[0x11-4], b[0x12-4] = form, 1, 2, typ
		put(0x15, speed)
		b[0x17-4], b[0x18-4], b[0x1A-4] = 3, 4, 5
		binary.LittleEndian.PutUint32(b[0x1C-4:], ext)
		put(0x20, conf)
		return b
	}
	chassis := make([]byte, 9)
	chassis[1] = 0x80 | 3
	var tbl []byte
	for _, s := range [][]byte{
		smStructure(0, append([]byte{1, 2, 0, 0}, 3, 0, 0, 0), "American Megatrends", "F13", "03/22/2024"),
		smStructure(1, []byte{1, 2, 3, 4}, "Gigabyte Technology Co., Ltd.", "B650 AORUS ELITE", "Default string", "SECRET"),
		smStructure(2, []byte{1, 2, 3, 4}, "Gigabyte", "B650 AORUS ELITE", "x.x", "SECRET"),
		smStructure(3, chassis),
		smStructure(17, mem(0x7FFF, 6000, 5600, 0x09, 0x22, 32768), "DIMM 1", "P0 CHANNEL A", "G Skill Intl", "SECRET", "F5-6000J3038F16G"),
		smStructure(17, mem(16384, 6000, 5600, 0x09, 0x22, 0), "DIMM 1", "P0 CHANNEL B", "G Skill Intl", "SECRET", "F5-6000J3038F16G"),
		smStructure(17, mem(0, 0, 0, 0x02, 0x02, 0), "DIMM 0", "P0 CHANNEL A", "Unknown", "", ""),
		smStructure(127, nil),
	} {
		tbl = append(tbl, s...)
	}
	r := parseSMBIOS(tbl)
	if r.vendor != "Gigabyte Technology Co., Ltd." || r.board != "B650 AORUS ELITE" || r.version != "" || machineForm(r.chassis) != hw.Desktop || r.bios != "F13" {
		t.Errorf("%+v", r)
	}
	if len(r.modules) != 2 || r.slots != 3 {
		t.Fatalf("модули: %+v", r.modules)
	}
	m := r.modules[0]
	if m.Size != 32<<30 || m.Type != "DDR5" || m.Part != "F5-6000J3038F16G" || m.RatedMTs != 6000 || m.ActualMTs != 5600 {
		t.Errorf("%+v", m)
	}
	ram := hw.RAM{Modules: r.modules}
	summarizeRAM(&ram)
	if ram.BusBits != 128 || ram.Total != 48<<30 || ram.ActualMTs != 5600 {
		t.Errorf("%+v", ram)
	}
	for i := range tbl { // повреждённая таблица не должна ронять программу
		parseSMBIOS(tbl[:i])
	}
}

func TestMemoryChannels(t *testing.T) {
	for _, c := range []struct{ slot, bank, want string }{
		{"Controller0-ChannelA", "BANK 0", "c0/A"}, {"Controller1-ChannelA-DIMM0", "BANK 0", "c1/A"}, {"DIMM_A2", "", "/A"}, {"DIMM 0", "P0 CHANNEL B", "/B"}, {"ChannelB-DIMM1", "BANK 3", "/B"}, {"DIMM0", "BANK 0", ""},
	} {
		if got := memChannel(c.slot, c.bank); got != c.want {
			t.Errorf("%q/%q: %q, ожидалось %q", c.slot, c.bank, got, c.want)
		}
	}
	one := hw.RAM{Modules: []hw.Module{{Slot: "DIMM_A2", Size: 8 << 30, Type: "DDR4", RatedMTs: 3200, ActualMTs: 3200}}}
	summarizeRAM(&one)
	if one.BusBits != 64 {
		t.Errorf("одна планка работает в одноканальном режиме, а не %d бит", one.BusBits)
	}
}
