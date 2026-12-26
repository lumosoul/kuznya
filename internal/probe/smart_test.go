package probe

import (
	"encoding/binary"
	"math"
	"testing"

	"kuznya/internal/hw"
)

func nvmePage() []byte {
	b := make([]byte, 512)
	binary.LittleEndian.PutUint16(b[1:], 331)
	b[3], b[4], b[5] = 97, 10, 23
	binary.LittleEndian.PutUint64(b[32:], 1000)
	binary.LittleEndian.PutUint64(b[48:], 2000)
	binary.LittleEndian.PutUint64(b[112:], 321)
	binary.LittleEndian.PutUint64(b[128:], 4567)
	binary.LittleEndian.PutUint64(b[144:], 12)
	binary.LittleEndian.PutUint64(b[160:], 3)
	binary.LittleEndian.PutUint32(b[192:], 40)
	binary.LittleEndian.PutUint32(b[196:], 2)
	return b
}

func TestNVMeLog(t *testing.T) {
	s, ok := parseNVMeLog(nvmePage())
	if !ok {
		t.Fatal("страница не распознана")
	}
	near(t, "остаток ресурса", s.LifeLeft, 77)
	near(t, "запас", s.Spare, 97)
	near(t, "температура", s.TempC, 57.85)
	near(t, "прочитано", s.Read, 512e6)
	near(t, "записано", s.Written, 1024e6)
	near(t, "часы", s.Hours, 4567)
	near(t, "ошибки", s.MediaErrors, 3)
	near(t, "минуты перегрева", s.HotMin, 42)
	if s.Failing {
		t.Error("исправный накопитель объявлен неисправным")
	}
	worn := nvmePage()
	worn[5] = 140 // ресурс перерасходован: счётчик идёт выше 100
	if s, _ := parseNVMeLog(worn); s.LifeLeft != 0 {
		t.Errorf("перерасход: %v", s.LifeLeft)
	}
	for bit, failing := range map[byte]bool{1: true, 2: false, 4: true, 8: true} {
		p := nvmePage()
		p[0] = bit
		if s, _ := parseNVMeLog(p); s.Failing != failing || s.Warning == "" {
			t.Errorf("предупреждение %d: %+v", bit, s)
		}
	}
	if _, ok := parseNVMeLog(make([]byte, 512)); ok {
		t.Error("пустая страница принята за данные")
	}
	// Диск облачной виртуальной машины: температура есть, остальное нули.
	cloud := make([]byte, 512)
	binary.LittleEndian.PutUint16(cloud[1:], 323)
	if s, ok := parseNVMeLog(cloud); ok || s.Spare.Known() {
		t.Errorf("пустые счётчики приняты за износ: %+v", s)
	}
	if s, ok := parseUDisksNVMe([]byte(`{"data":[{"avail_spare":{"type":"y","data":0},"spare_thresh":{"type":"y","data":0},"percent_used":{"type":"y","data":0},"total_data_read":{"type":"t","data":0},"total_data_written":{"type":"t","data":0},"power_cycles":{"type":"t","data":0}}]}`)); ok || s.Spare.Known() {
		t.Errorf("пустые счётчики UDisks2 приняты за износ: %+v", s)
	}
	if _, ok := parseNVMeLog(nil); ok {
		t.Error("отсутствие ответа принято за данные")
	}
}

func attr(id, value, thresh int, raw uint64) ataAttr {
	return ataAttr{id: id, value: value, thresh: thresh, raw: raw}
}

func ataSector(attrs ...ataAttr) (data, th []byte) {
	data, th = make([]byte, 512), make([]byte, 512)
	for i, a := range attrs {
		e := data[2+i*12:]
		e[0], e[3], e[4] = byte(a.id), byte(a.value), byte(a.value)
		for j := range 6 {
			e[5+j] = byte(a.raw >> (8 * j))
		}
		th[2+i*12], th[3+i*12] = byte(a.id), byte(a.thresh)
	}
	return
}

func TestATATable(t *testing.T) {
	d, th := ataSector(attr(5, 100, 10, 0), attr(9, 97, 0, 12345), attr(177, 93, 0, 71), attr(241, 99, 0, 60_000_000_000), attr(194, 66, 0, 34), attr(187, 100, 0, 7))
	s, ok := ataToSmart(parseATATable(d, th), true)
	if !ok {
		t.Fatal("таблица не распознана")
	}
	near(t, "ресурс Samsung", s.LifeLeft, 93)
	near(t, "записано", s.Written, 60e9*512)
	near(t, "часы", s.Hours, 12345)
	near(t, "температура", s.TempC, 34)
	if s.MediaErrors.Known() {
		t.Error("187 у SSD трактуется по-разному, его нельзя выдавать за ошибки")
	}
	d, th = ataSector(attr(5, 8, 10, 4000), attr(9, 50, 0, 60*40000), attr(197, 100, 0, 16), attr(198, 100, 0, 16))
	s, _ = ataToSmart(parseATATable(d, th), false)
	if !s.Failing || s.Warning == "" {
		t.Error("показатель ниже порога — это отказ")
	}
	near(t, "часы из минут", s.Hours, 40000)
	near(t, "нестабильные", s.Pending, 16)
	if s.LifeLeft.Known() {
		t.Error("у жёсткого диска нет ресурса ячеек")
	}
	if _, ok := ataToSmart(parseATATable(make([]byte, 512), nil), true); ok {
		t.Error("пустая таблица принята за данные")
	}
	if parseATATable(make([]byte, 10), nil) != nil {
		t.Error("обрезанный ответ принят за данные")
	}
}

// Показатели настоящих накопителей из базы linuxhw/SMART. Число в конце —
// остаток по стандартной статистике того же накопителя.
func TestSSDLife(t *testing.T) {
	type v struct{ id, value, raw int }
	for name, x := range map[string]struct {
		attrs []v
		want  hw.Num
	}{
		"Samsung 850 PRO":           {[]v{{5, 100, 0}, {177, 96, 213}, {235, 99, 165}}, 96},
		"новый Samsung":             {[]v{{177, 100, 1}, {235, 99, 12}}, 100},
		"Crucial MX500":             {[]v{{173, 84, 365}, {202, 84, 16}, {246, 100, 21377168770}}, 84},
		"UMIS считает расход":       {[]v{{202, 7, 0}}, 93},
		"Kingston A400, новый":      {[]v{{169, 100, 0}, {173, 100, 0}, {231, 2, 98}, {233, 100, 9952}}, 98},
		"Kingston A400":             {[]v{{231, 100, 83}, {233, 100, 9952}}, 83},
		"Kingston UV400":            {[]v{{177, 40, 1800}, {231, 40, 60}, {233, 100, 0}}, 40},
		"SandForce":                 {[]v{{177, 0, 3}, {230, 100, 100}, {231, 75, 0}, {233, 0, 113191}}, 75},
		"Silicon Motion":            {[]v{{169, 100, 76}, {177, 100, 0}, {232, 100, 100}, {245, 100, 2609234}}, 76},
		"плохие блоки, не ресурс":   {[]v{{168, 100, 0}, {169, 100, 38}, {170, 100, 24}, {218, 100, 0}, {245, 100, 91}}, hw.None},
		"SK hynix SC311":            {[]v{{177, 100, 40}, {233, 3, 97}}, 97},
		"Intel S3500":               {[]v{{226, 100, 65535}, {232, 100, 0}, {233, 89, 0}}, 89},
		"WD Blue":                   {[]v{{173, 100, 57}, {230, 100, 0x0b << 24}, {232, 100, 100}, {233, 100, 5000}}, 89},
		"SanDisk U110":              {[]v{{173, 100, 2076}, {230, 100, 6920}, {232, 100, 0}}, 31},
		"SanDisk X300":              {[]v{{173, 100, 583}, {230, 100, 4897}, {233, 100, 9000}}, 81},
		"Toshiba HG6":               {[]v{{169, 100, 100}, {170, 100, 0}, {173, 161, 36451488287472}}, 61},
		"Apple SM0256F":             {[]v{{173, 117, 9998848100702}, {174, 99, 38793990}, {175, 99, 43683071}}, 17},
		"Lite-On":                   {[]v{{173, 75, 503}}, 75},
		"счёт от единицы":           {[]v{{173, 1, 9998848100702}}, hw.None},
		"сотня без счёта":           {[]v{{173, 100, 0}, {177, 100, 0}, {233, 100, 0}}, hw.None},
		"ни одного нужного":         {[]v{{5, 100, 0}, {9, 100, 1200}}, hw.None},
		"израсходован до конца":     {[]v{{230, 100, 100 << 24}}, 0},
		"SanDisk сверх 3000 циклов": {[]v{{173, 100, 3400}, {230, 100, 11333}}, 0},
	} {
		var a []ataAttr
		for _, q := range x.attrs {
			a = append(a, attr(q.id, q.value, 0, uint64(q.raw)))
		}
		if got := ssdLife(a); got != x.want && !(math.IsNaN(float64(got)) && math.IsNaN(float64(x.want))) {
			t.Errorf("%s: %v, ожидалось %v", name, got, x.want)
		}
	}
}

func TestATACounters(t *testing.T) {
	d, th := ataSector(attr(5, 100, 5, 65537), attr(190, 41, 45, 59), attr(197, 100, 0, 0xffffffff), attr(198, 100, 0, 0xffffffffffff))
	s, _ := ataToSmart(parseATATable(d, th), false)
	if s.Failing || s.Warning != "" {
		t.Errorf("нагрев принят за отказ: %q", s.Warning)
	}
	near(t, "переназначено у Hitachi", s.Reallocated, 1)
	if s.Pending.Known() || s.Uncorrectable.Known() {
		t.Errorf("минус единица принята за счётчик: %v, %v", s.Pending, s.Uncorrectable)
	}
}

func TestSmartctlNVMe(t *testing.T) {
	s, _, ok := parseSmartctl([]byte(`{"model_name":"Samsung SSD 990 PRO 1TB","smart_status":{"passed":false},"nvme_smart_health_information_log":{"critical_warning":4,"temperature":44,"available_spare":100,"available_spare_threshold":10,"percentage_used":3,"data_units_read":10,"data_units_written":20,"power_cycles":7,"power_on_hours":900,"unsafe_shutdowns":2,"media_errors":0,"warning_temp_time":0,"critical_comp_time":0}}`))
	if !ok || !s.Failing || s.LifeLeft != 97 || s.Written != 20*512000 || s.Source != "smartctl" {
		t.Errorf("%+v", s)
	}
	if _, _, ok := parseSmartctl([]byte(`{"smartctl":{"exit_status":2,"messages":[{"string":"Permission denied"}]}}`)); ok {
		t.Error("отказ в доступе принят за данные")
	}
	if _, _, ok := parseSmartctl([]byte("мусор")); ok {
		t.Error("мусор принят за данные")
	}
}

func TestUDisksATA(t *testing.T) {
	// (id, имя, флаги, значение, худшее, порог, в единицах, тип единиц, …).
	// Записанный объём libatasmart отдаёт в мегабайтах, считая единицей 32 МБ,
	// а для незнакомых ей атрибутов вместо сырого значения стоит нуль.
	const s = `{"type":"a(ysqiiixia{sv})","data":[[[9,"power-on-hours",50,92,92,0,122400000000,2,{}],[190,"airflow-temperature-celsius",50,68,49,0,305150,4,{}],[174,"attribute-174",50,100,100,0,0,0,{}],[177,"wear-leveling-count",19,88,88,0,240,1,{}],[241,"total-lbas-written",50,99,99,0,1342177280000,7,{}]]]}`
	r, ok := parseUDisksATA([]byte(s), true)
	if !ok {
		t.Fatal("ответ не распознан")
	}
	near(t, "часы", r.Hours, 34000)
	near(t, "температура", r.TempC, 32)
	near(t, "ресурс", r.LifeLeft, 88)
	near(t, "записано", r.Written, 4e10*512)
	if r.UnsafeShutdowns.Known() {
		t.Errorf("неизвестное число отключений показано как %v", r.UnsafeShutdowns)
	}
	// Kingston A400: остаток лежит в сыром значении, а его служба пересчитала
	// в «температуру».
	const a400 = `{"data":[[[231,"temperature-celsius",50,2,2,0,371150,4,{}],[233,"power-on-seconds-2",50,100,100,0,0,0,{}]]]}`
	r, _ = parseUDisksATA([]byte(a400), true)
	near(t, "ресурс Kingston", r.LifeLeft, 98)
	// WD Blue: сырое значение 230 служба не сообщает, значит, ресурс неизвестен.
	const wd = `{"data":[[[173,"attribute-173",50,100,100,0,0,0,{}],[230,"head-amplitude",50,100,100,0,0,0,{}],[232,"endurance-remaining",50,100,100,4,100,6,{}],[233,"power-on-seconds-2",50,100,100,0,0,0,{}]]]}`
	if r, _ = parseUDisksATA([]byte(wd), true); r.LifeLeft.Known() {
		t.Errorf("ресурс WD угадан: %v", r.LifeLeft)
	}
}

func TestAMDIntegrated(t *testing.T) {
	for n, want := range map[string]bool{"AMD Radeon(TM) Graphics": true, "AMD Radeon RX 6800 XT": false, "AMD Radeon 780M Graphics": true, "Radeon RX Vega 64": false,
		"AMD Radeon Vega 8 Graphics": true, "AMD Radeon(TM) RX Vega 10 Graphics": true, "AMD Radeon RX Vega 11 Graphics": true, "Radeon RX Vega": false, "AMD Radeon RX Vega 56": false,
		"Radeon Pro W6800": false, "Advanced Micro Devices, Inc. [AMD/ATI] Raphael": true} {
		if got := reAMDIntegrated.MatchString(n); got != want {
			t.Errorf("%s: встроенная = %v", n, got)
		}
	}
}

var _ = hw.None
