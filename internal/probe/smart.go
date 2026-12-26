package probe

import (
	"encoding/binary"
	"encoding/json"
	"math"
	"math/big"
	"strconv"
	"strings"

	"kuznya/internal/hw"
)

// Самодиагностика накопителей. Источники разные (UDisks2, smartctl, прямые
// запросы Windows), результат один — hw.Smart.

// le128 читает 128-битный счётчик NVMe.
func le128(b []byte) float64 {
	r := make([]byte, 16)
	for i := range 16 {
		r[15-i] = b[i]
	}
	f, _ := new(big.Float).SetInt(new(big.Int).SetBytes(r)).Float64()
	return f
}

// parseNVMeLog разбирает страницу журнала 02h (SMART / Health Information).
func parseNVMeLog(b []byte) (hw.Smart, bool) {
	s := hw.NoSmart()
	if len(b) < 192 {
		return s, false
	}
	k := float64(binary.LittleEndian.Uint16(b[1:]))
	// Нулевая страница — накопитель или эмулятор не ответил по существу.
	if k == 0 && b[3] == 0 && le128(b[128:]) == 0 {
		return s, false
	}
	s.Available = true
	if k > 0 {
		s.TempC = hw.Num(k - 273.15)
	}
	s.Spare, s.SpareThreshold = hw.Num(b[3]), hw.Num(b[4])
	s.LifeLeft = hw.Num(math.Max(0, 100-float64(b[5])))
	// Одна единица — 1000 блоков по 512 байт.
	s.Read, s.Written = hw.Num(le128(b[32:])*512000), hw.Num(le128(b[48:])*512000)
	s.PowerCycles, s.Hours = hw.Num(le128(b[112:])), hw.Num(le128(b[128:]))
	s.UnsafeShutdowns, s.MediaErrors = hw.Num(le128(b[144:])), hw.Num(le128(b[160:]))
	if len(b) >= 200 {
		s.HotMin = hw.Num(binary.LittleEndian.Uint32(b[192:]) + binary.LittleEndian.Uint32(b[196:]))
	}
	nvmeWarning(&s, b[0])
	if silent(s) {
		return hw.NoSmart(), false
	}
	return s, true
}

// silent узнаёт накопитель, который отвечает, но счётчиков не ведёт: так
// делают диски облачных виртуальных машин. Настоящий хотя бы раз включали, и
// нулевой запас блоков при нетронутом ресурсе у него невозможен.
func silent(s hw.Smart) bool {
	return s.Spare == 0 && s.LifeLeft == 100 && s.PowerCycles == 0 && !(s.Written > 0) && s.Warning == ""
}

func nvmeWarning(s *hw.Smart, w byte) {
	var msg []string
	if w&1 != 0 {
		msg = append(msg, "запасных блоков осталось меньше допустимого")
		s.Failing = true
	}
	if w&2 != 0 {
		msg = append(msg, "температура вышла за заводские пределы")
	}
	if w&4 != 0 {
		msg = append(msg, "надёжность снижена из-за ошибок ячеек")
		s.Failing = true
	}
	if w&8 != 0 {
		msg = append(msg, "накопитель перешёл в режим «только чтение»")
		s.Failing = true
	}
	if w&16 != 0 {
		msg = append(msg, "отказала защита памяти при отключении питания")
	}
	s.Warning = strings.Join(msg, "; ")
}

// ataAttr — один атрибут SMART накопителя ATA.
type ataAttr struct {
	id            int
	value, thresh int
	raw           uint64
	blind         bool // служба не сообщила сырое значение
}

// parseATATable разбирает сектор SMART READ DATA (512 байт) и, если есть,
// сектор порогов.
func parseATATable(data, thresholds []byte) []ataAttr {
	if len(data) < 362 {
		return nil
	}
	th := map[int]int{}
	if len(thresholds) >= 362 {
		for i := range 30 {
			e := thresholds[2+i*12:]
			th[int(e[0])] = int(e[1])
		}
	}
	var out []ataAttr
	for i := range 30 {
		e := data[2+i*12:]
		if e[0] == 0 {
			continue
		}
		raw := uint64(0)
		for j := range 6 {
			raw |= uint64(e[5+j]) << (8 * j)
		}
		out = append(out, ataAttr{id: int(e[0]), value: int(e[3]), thresh: th[int(e[0])], raw: raw})
	}
	return out
}

// ataToSmart приводит атрибуты к общему виду. Смысл части номеров зависит от
// производителя, поэтому берутся только те, что трактуются одинаково.
func ataToSmart(attrs []ataAttr, ssd bool) (hw.Smart, bool) {
	s := hw.NoSmart()
	if len(attrs) == 0 {
		return s, false
	}
	s.Available = true
	low32 := func(a ataAttr) hw.Num {
		n := a.raw & 0xffffffff
		// Минус единица в счётчике значит, что диск его не ведёт.
		if a.blind || n > 0xffffff00 {
			return hw.None
		}
		return hw.Num(n)
	}
	temp := func(a ataAttr) {
		t := a.raw & 0xff
		if t > 0 && t < 120 {
			s.TempC = hw.Num(t)
		}
	}
	if ssd {
		s.LifeLeft = ssdLife(attrs)
	}
	for _, a := range attrs {
		// Порог температуры — не признак отказа: диск просто нагрелся.
		if a.thresh > 0 && a.thresh < 254 && a.value > 0 && a.value <= a.thresh && a.id != 190 && a.id != 194 {
			s.Failing = true
			s.Warning = "показатель " + strconv.Itoa(a.id) + " опустился ниже заводского порога"
		}
		switch a.id {
		case 5:
			s.Reallocated = low32(a)
			// У Hitachi в старшей половине лежит число случаев, а не секторов.
			if s.Reallocated.Known() && a.raw > 0xffff {
				s.Reallocated = hw.Num(a.raw & 0xffff)
			}
			best := 100
			if a.value > 100 {
				best = 200
				if a.value > 200 {
					best = 253
				}
			}
			if a.value <= best && best > a.thresh {
				s.ReallocNorm = hw.Num(100 * float64(a.value-a.thresh) / float64(best-a.thresh))
			}
		case 9:
			h := a.raw & 0xffffffff
			// Некоторые диски считают минуты или полусекунды: больше 40 лет
			// непрерывной работы быть не может.
			if h > 350_000 {
				if m := h / 60; m < 350_000 {
					h = m
				} else {
					h = 0
				}
			}
			if h > 0 {
				s.Hours = hw.Num(h)
			}
		case 10:
			s.SpinRetry = low32(a)
		case 12:
			s.PowerCycles = low32(a)
		case 174, 192:
			if !s.UnsafeShutdowns.Known() || a.id == 174 {
				s.UnsafeShutdowns = low32(a)
			}
		case 193:
			s.LoadCycles = low32(a)
		case 194:
			temp(a)
		case 190:
			if !s.TempC.Known() {
				temp(a)
			}
		case 197:
			s.Pending = low32(a)
		case 198:
			s.Uncorrectable = low32(a)
		case 199:
			s.CRCErrors = low32(a)
		case 187:
			if !ssd && !a.blind {
				s.MediaErrors = hw.Num(a.raw & 0xffff)
			}
		}
		if !ssd {
			continue
		}
		switch a.id {
		case 241:
			// Samsung и многие другие считают записанные секторы LBA.
			w := float64(a.raw)
			switch {
			case w > 1e8:
				s.Written = hw.Num(w * 512)
			case w > 0:
				// Kingston, SandForce, Intel: счёт в гигабайтах или 32 МБ.
				s.Written = hw.None
			}
		case 242:
			if w := float64(a.raw); w > 1e8 {
				s.Read = hw.Num(w * 512)
			}
		case 246:
			// Crucial/Micron: записанные секторы.
			if !s.Written.Known() && a.raw > 1e8 {
				s.Written = hw.Num(float64(a.raw) * 512)
			}
		}
	}
	return s, true
}

// ssdLife — остаток ресурса SATA SSD в процентах. Общего смысла у номеров
// атрибутов нет: одни изготовители пишут остаток в нормированное значение,
// другие в сырое, третьи считают израсходованное. Правила проверены на 18 745
// журналах из базы linuxhw/SMART, где израсходованный ресурс накопитель
// сообщил ещё и стандартной статистикой.
func ssdLife(attrs []ataAttr) hw.Num {
	at := map[int]ataAttr{}
	for _, a := range attrs {
		at[a.id] = a
	}
	pct := func(a ataAttr) bool { return !a.blind && a.raw >= 1 && a.raw <= 100 }
	// Нормированное значение растёт от единицы вместе с износом, а остаток
	// лежит в сыром: в сумме они дают сто.
	flipped := func(a ataAttr) bool {
		sum := a.value + int(a.raw)
		return pct(a) && a.value < int(a.raw) && (sum == 100 || sum == 101)
	}
	wear := at[173]
	if a, ok := at[230]; ok { // WD и SanDisk
		// Новые модели: четвёртый байт — израсходованные проценты.
		if used := a.raw >> 24 & 0xff; a.raw > 0xffffff && used <= 100 {
			return hw.Num(100 - used)
		}
		// Прежние: ячейки рассчитаны на 3000 перезаписей, счёт им ведёт 173.
		if a.value == 100 && a.raw > 100 && a.raw <= 0xffffff && wear.raw > 0 && wear.raw <= 6000 {
			return hw.Num(math.Max(0, math.Round(100-float64(wear.raw)/30)))
		}
	}
	if a, ok := at[231]; ok { // Phison, Kingston, SandForce, Silicon Motion
		// У Kingston UV400 то же значение повторяет атрибут 177, и оно верное.
		if (a.value == 0 || a.value == 100 || flipped(a) && a.value != at[177].value) && pct(a) {
			return hw.Num(a.raw)
		}
		if a.value > 0 && a.value < 100 {
			return hw.Num(a.value)
		}
	}
	if a, ok := at[202]; ok && a.value > 0 && a.value <= 100 { // Crucial, Micron
		if a.raw == 0 && !a.blind && a.value < 50 { // UMIS считает израсходованное
			return hw.Num(100 - a.value)
		}
		return hw.Num(a.value)
	}
	if a, ok := at[233]; ok && (flipped(a) || pct(a) && int(a.raw) == a.value) { // SK hynix
		return hw.Num(a.raw)
	}
	has := func(id int) bool { _, ok := at[id]; return ok }
	life := hw.None
	for _, id := range []int{177, 233} { // Samsung, Intel
		if v := at[id].value; v > 0 && v <= 100 && (!life.Known() || hw.Num(v) < life) {
			life = hw.Num(v)
		}
	}
	// Значение 100 пишут и накопители, которые износ не считают. Samsung и
	// Intel его считают: их выдают атрибуты 235 и 226.
	if life.Or(100) < 100 || life.Known() && (has(235) || has(226)) {
		return life
	}
	switch v := wear.value; {
	case v > 100 && v < 200: // Toshiba, OCZ, JMicron: убывает от 200 до 100
		return hw.Num(v - 100)
	// Lite-On, старые Micron и SanDisk. Малое значение без большого числа
	// перезаписей скорее означает, что счёт идёт от единицы вверх.
	case v >= 20 && v < 100, v > 0 && v < 20 && wear.raw >= 1000 && wear.raw < 100_000:
		return hw.Num(v)
	}
	// Silicon Motion. У Phison и Realtek под тем же номером число плохих
	// блоков, но рядом у них есть атрибут 170.
	if a := at[169]; a.value == 100 && pct(a) && a.raw >= 20 && !has(231) && !has(170) && (has(232) || has(245)) {
		return hw.Num(a.raw)
	}
	return hw.None
}

// smartctlDoc — нужная часть вывода «smartctl -j -a».
type smartctlDoc struct {
	Device struct {
		Protocol string `json:"protocol"`
	} `json:"device"`
	Model    string `json:"model_name"`
	Rotation *int   `json:"rotation_rate"`
	Status   *struct {
		Passed bool `json:"passed"`
	} `json:"smart_status"`
	Temp struct {
		Current float64 `json:"current"`
	} `json:"temperature"`
	Hours struct {
		Hours float64 `json:"hours"`
	} `json:"power_on_time"`
	Cycles float64 `json:"power_cycle_count"`
	NVMe   *struct {
		Critical int     `json:"critical_warning"`
		Temp     float64 `json:"temperature"`
		Spare    float64 `json:"available_spare"`
		SpareThr float64 `json:"available_spare_threshold"`
		Used     float64 `json:"percentage_used"`
		Read     float64 `json:"data_units_read"`
		Written  float64 `json:"data_units_written"`
		Cycles   float64 `json:"power_cycles"`
		Hours    float64 `json:"power_on_hours"`
		Unsafe   float64 `json:"unsafe_shutdowns"`
		Media    float64 `json:"media_errors"`
		Warn     float64 `json:"warning_temp_time"`
		Crit     float64 `json:"critical_comp_time"`
	} `json:"nvme_smart_health_information_log"`
	ATA *struct {
		Table []struct {
			ID     int `json:"id"`
			Value  int `json:"value"`
			Thresh int `json:"thresh"`
			Raw    struct {
				Value uint64 `json:"value"`
			} `json:"raw"`
		} `json:"table"`
	} `json:"ata_smart_attributes"`
}

func parseSmartctl(b []byte) (hw.Smart, int, bool) {
	var d smartctlDoc
	if err := json.Unmarshal(b, &d); err != nil {
		return hw.NoSmart(), 0, false
	}
	rpm := 0
	if d.Rotation != nil {
		rpm = *d.Rotation
	}
	var s hw.Smart
	switch {
	case d.NVMe != nil:
		n := d.NVMe
		s = hw.NoSmart()
		s.Available = true
		s.TempC, s.Spare, s.SpareThreshold = hw.Num(n.Temp), hw.Num(n.Spare), hw.Num(n.SpareThr)
		s.LifeLeft = hw.Num(math.Max(0, 100-n.Used))
		s.Read, s.Written = hw.Num(n.Read*512000), hw.Num(n.Written*512000)
		s.PowerCycles, s.Hours, s.UnsafeShutdowns = hw.Num(n.Cycles), hw.Num(n.Hours), hw.Num(n.Unsafe)
		s.MediaErrors, s.HotMin = hw.Num(n.Media), hw.Num(n.Warn+n.Crit)
		nvmeWarning(&s, byte(n.Critical))
		if silent(s) {
			return hw.NoSmart(), rpm, false
		}
	case d.ATA != nil:
		var attrs []ataAttr
		for _, a := range d.ATA.Table {
			attrs = append(attrs, ataAttr{id: a.ID, value: a.Value, thresh: a.Thresh, raw: a.Raw.Value})
		}
		var ok bool
		if s, ok = ataToSmart(attrs, rpm == 0); !ok {
			return hw.NoSmart(), rpm, false
		}
		if d.Hours.Hours > 0 {
			s.Hours = hw.Num(d.Hours.Hours)
		}
		if d.Temp.Current > 0 {
			s.TempC = hw.Num(d.Temp.Current)
		}
	default:
		return hw.NoSmart(), rpm, false
	}
	if d.Status != nil && !d.Status.Passed {
		s.Failing = true
		if s.Warning == "" {
			s.Warning = "накопитель сообщает о скором отказе"
		}
	}
	s.Source = "smartctl"
	return s, rpm, true
}

// dbusVal — значение в выводе «busctl --json=short»: {"type":"t","data":…}.
type dbusVal struct {
	Type string          `json:"type"`
	Data json.RawMessage `json:"data"`
}

func (v dbusVal) num() hw.Num {
	var f float64
	if v.Data == nil || json.Unmarshal(v.Data, &f) != nil {
		return hw.None
	}
	return hw.Num(f)
}

func (v dbusVal) str() string {
	var s string
	_ = json.Unmarshal(v.Data, &s)
	return s
}

func (v dbusVal) bool() bool {
	var b bool
	_ = json.Unmarshal(v.Data, &b)
	return b
}

type udisksObjects map[string]map[string]map[string]dbusVal // путь → интерфейс → свойство

// parseManagedObjects разбирает ответ GetManagedObjects службы UDisks2.
func parseManagedObjects(b []byte) (udisksObjects, bool) {
	var d struct {
		Data []udisksObjects `json:"data"`
	}
	if json.Unmarshal(b, &d) != nil || len(d.Data) == 0 {
		return nil, false
	}
	return d.Data[0], true
}

// parseUDisksNVMe разбирает ответ SmartGetAttributes для NVMe.
func parseUDisksNVMe(b []byte) (hw.Smart, bool) {
	var d struct {
		Data []map[string]dbusVal `json:"data"`
	}
	s := hw.NoSmart()
	if json.Unmarshal(b, &d) != nil || len(d.Data) == 0 || len(d.Data[0]) == 0 {
		return s, false
	}
	a := d.Data[0]
	get := func(k string) hw.Num {
		if v, ok := a[k]; ok {
			return v.num()
		}
		return hw.None
	}
	s.Available, s.Source = true, "UDisks2"
	s.Spare, s.SpareThreshold = get("avail_spare"), get("spare_thresh")
	if u := get("percent_used"); u.Known() {
		s.LifeLeft = hw.Num(math.Max(0, 100-float64(u)))
	}
	s.Read, s.Written = get("total_data_read"), get("total_data_written")
	s.PowerCycles, s.UnsafeShutdowns, s.MediaErrors = get("power_cycles"), get("unsafe_shutdowns"), get("media_errors")
	if w, c := get("warning_temp_time"), get("critical_temp_time"); w.Known() && c.Known() {
		s.HotMin = w + c
	}
	kelvin := func(k string) hw.Num {
		if v := get(k); v.Or(0) > 200 {
			return v - 273
		}
		return hw.None
	}
	s.WarnC, s.CritC = kelvin("wctemp"), kelvin("cctemp")
	if silent(s) {
		return hw.NoSmart(), false
	}
	return s, true
}

// parseUDisksATA разбирает ответ SmartGetAttributes для ATA: массив
// структур (id, имя, флаги, значение, худшее, порог, представление, …).
func parseUDisksATA(b []byte, ssd bool) (hw.Smart, bool) {
	var d struct {
		Data [][][]json.RawMessage `json:"data"`
	}
	if json.Unmarshal(b, &d) != nil || len(d.Data) == 0 {
		return hw.NoSmart(), false
	}
	var attrs []ataAttr
	for _, row := range d.Data[0] {
		if len(row) < 7 {
			continue
		}
		num := func(i int) float64 {
			var f float64
			_ = json.Unmarshal(row[i], &f)
			return f
		}
		// Поле 6 — не сырое значение, а пересчитанное в понятные единицы,
		// поле 7 — какие именно. Здесь пересчёт выполняется обратно.
		v, unit := math.Max(0, num(6)), 0
		if len(row) > 7 {
			unit = int(num(7))
		}
		a := ataAttr{id: int(num(0)), value: int(num(3)), thresh: int(num(5))}
		switch unit {
		case 0: // атрибут службе незнаком, вместо значения бывает нуль
			a.blind = v == 0
		case 2: // миллисекунды
			v /= 3.6e6
		case 4: // тысячные Кельвина
			v = math.Max(0, math.Round((v-273150)/1000))
		case 7: // мегабайты в предположении, что единица счёта — 32 МБ
			v = math.Round(v * 1e6 / (65536 * 512))
		}
		a.raw = uint64(v)
		attrs = append(attrs, a)
	}
	s, ok := ataToSmart(attrs, ssd)
	s.Source = "UDisks2"
	return s, ok
}
