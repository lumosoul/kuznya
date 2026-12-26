package probe

import (
	"encoding/hex"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"kuznya/internal/hw"
)

// Общая логика памяти: каналы, ширина шины, сводка по модулям.

var reChannel = regexp.MustCompile(`(?i)(?:channel|chan|ch)[\s_-]*([a-h0-9])`)
var reDimmLetter = regexp.MustCompile(`(?i)dimm[\s_-]*([a-h])[\s_-]*\d?`)
var reController = regexp.MustCompile(`(?i)(?:controller|mc)[\s_-]*(\d)`)

// memChannel достаёт из подписи слота канал памяти: «Controller0-ChannelA»,
// «DIMM_A2», «P0 CHANNEL B». Пустая строка — канал не указан.
func memChannel(slot, bank string) string {
	for _, s := range []string{slot, bank} {
		c := ""
		if m := reController.FindStringSubmatch(s); m != nil {
			c = "c" + m[1]
		}
		if m := reChannel.FindStringSubmatch(s); m != nil {
			return c + "/" + strings.ToUpper(m[1])
		}
		if m := reDimmLetter.FindStringSubmatch(s); m != nil {
			return c + "/" + strings.ToUpper(m[1])
		}
	}
	return ""
}

// summarizeRAM заполняет общие поля памяти по списку модулей.
func summarizeRAM(r *hw.RAM) {
	r.RatedMTs, r.ActualMTs = hw.None, hw.None
	var sum int64
	channels := map[string]bool{}
	for i := range r.Modules {
		m := &r.Modules[i]
		fixSpeed(r.Type, m)
		sum += m.Size
		if r.Type == "" {
			r.Type = m.Type
		}
		f := strings.ToLower(m.Form)
		if strings.Contains(f, "row of chips") || f == "die" {
			r.Soldered = true
		}
		// Память работает на скорости самого медленного модуля.
		if m.RatedMTs.Known() && (!r.RatedMTs.Known() || m.RatedMTs < r.RatedMTs) {
			r.RatedMTs = m.RatedMTs
		}
		if m.ActualMTs.Known() && (!r.ActualMTs.Known() || m.ActualMTs < r.ActualMTs) {
			r.ActualMTs = m.ActualMTs
		}
		if c := memChannel(m.Slot, m.Bank); c != "" {
			channels[c] = true
		}
	}
	if sum > r.Total {
		r.Total = sum
	} else if sum == 0 {
		// Система называет меньше, чем стоит: часть памяти забрали прошивка и
		// видеоядро. До целого числа гигабайт не хватает именно её.
		r.Total = (r.Total + 1<<30 - 1) >> 30 << 30
	}
	if !r.ActualMTs.Known() {
		r.ActualMTs = r.RatedMTs
	}
	// Прошивки пишут «LPDDR4» и для LPDDR4X: отличает скорость.
	if r.Type == "LPDDR4" && r.RatedMTs.Or(0) > 3200 {
		r.Type = "LPDDR4X"
	}
	if r.Type == "LPDDR5" && r.RatedMTs.Or(0) > 6400 {
		r.Type = "LPDDR5X"
	}
	if r.BusBits > 0 {
		return
	}
	// Ширина шины. У распаянной LPDDR прошивки сообщают ширину каждой
	// микросхемы по-разному, поэтому для неё принимаем обычные 128 бит, а
	// замер пропускной способности потом это проверит.
	switch {
	case len(r.Modules) == 0:
		r.BusBits = 0
	case r.Soldered || strings.HasPrefix(r.Type, "LP"):
		r.BusBits = 128
	case len(channels) > 0:
		r.BusBits = 64 * len(channels)
	case len(r.Modules) >= 2:
		r.BusBits = 128
	default:
		r.BusBits = 64
	}
}

// fixSpeed исправляет скорость, записанную в мегагерцах вместо
// мегатранзакций: до SMBIOS 3.1 поле называлось частотой, и часть плат до сих
// пор пишет туда вдвое меньшее число.
func fixSpeed(kind string, m *hw.Module) {
	kind = firstNonEmpty(m.Type, kind)
	// Медленнее этого память своего поколения не бывает.
	least := map[string]hw.Num{"DDR4": 1600, "DDR5": 3200, "LPDDR5": 3200, "LPDDR5X": 3200}[kind]
	for _, v := range []*hw.Num{&m.RatedMTs, &m.ActualMTs} {
		if v.Known() && *v < least {
			*v *= 2
		}
	}
	// Планки DDR4 без профиля XMP и правда работают на 2133–2666 МТ/с, даже
	// если рассчитаны на вдвое большее.
	if !m.RatedMTs.Known() || !m.ActualMTs.Known() || kind == "DDR4" && m.ActualMTs >= 2133 {
		return
	}
	if x := m.RatedMTs / m.ActualMTs; x > 1.96 && x < 2.04 {
		m.ActualMTs = m.RatedMTs
	}
}

// У этих процессоров один 64-битный канал при любой памяти: Intel N95, N100,
// N200, N305 и их преемники, AMD Ryzen и Athlon серии 7020.
var reNarrow = regexp.MustCompile(`(?i)intel.*\bN(?:50|95|97|100|150|200|250|300|305|350|355)\b|\b(?:ryzen [35]|athlon (?:gold|silver)) 7[1235]20[a-z]*\b`)

// limitBus уточняет ширину шины по процессору.
func limitBus(cpu string, r *hw.RAM) {
	if r.BusBits > 0 && reNarrow.MatchString(cpu) {
		r.BusBits, r.BusSure = 64, true
	}
}

// memMakers — производители памяти по коду JEDEC: часть прошивок пишет код
// вместо названия.
var memMakers = map[string]string{"80CE": "Samsung", "80AD": "SK Hynix", "802C": "Micron", "859B": "Crucial", "0198": "Kingston", "029E": "Corsair",
	"04CD": "G.Skill", "04CB": "A-DATA", "830B": "Nanya", "02FE": "Elpida", "0443": "Ramaxel", "0194": "SMART Modular", "014F": "Transcend", "04EF": "Team Group"}

var reMemCode = regexp.MustCompile(`^(?i:0x)?([0-9A-Fa-f]{4})(?:0000[0-9A-Fa-f]{4})?$`)

// memMaker приводит к названию коды вида «0x80CE» и «80CE000080CE».
func memMaker(s string) string {
	s = cleanDMI(s)
	if m := reMemCode.FindStringSubmatch(s); m != nil {
		if n := memMakers[strings.ToUpper(m[1])]; n != "" {
			return n
		}
	}
	return s
}

// memPart раскодирует артикул, записанный шестнадцатеричными кодами букв, и
// убирает повторы: «0x4B34…», «HMA81GR7AFR8N-VK HMA81GR7AFR8N-VK».
func memPart(s string) string {
	s = cleanDMI(s)
	if h, ok := strings.CutPrefix(s, "0x"); ok && len(h) >= 8 {
		if b, err := hex.DecodeString(h); err == nil {
			s = strings.TrimSpace(strings.TrimRight(string(b), "\x00 "))
		}
	}
	if f := strings.Fields(s); len(f) > 1 && len(slices.Compact(slices.Clone(f))) == 1 {
		s = f[0]
	}
	if strings.Trim(s, "-") == "" || strings.ContainsFunc(s, func(r rune) bool { return r < ' ' || r > '~' }) {
		return ""
	}
	return s
}

// udevMemory читает модули памяти из базы udev (/run/udev/data/+dmi:id).
// systemd кладёт туда таблицу DMI, и это единственный способ узнать о
// модулях без прав root.
func udevMemory(db string) ([]hw.Module, int) {
	props := map[int]map[string]string{}
	for _, line := range strings.Split(db, "\n") {
		s, ok := strings.CutPrefix(line, "E:MEMORY_DEVICE_")
		if !ok {
			continue
		}
		k, v, ok := strings.Cut(s, "=")
		if !ok {
			continue
		}
		num, name, ok := strings.Cut(k, "_")
		i, err := strconv.Atoi(num)
		if !ok || err != nil {
			continue
		}
		if props[i] == nil {
			props[i] = map[string]string{}
		}
		props[i][name] = v
	}
	var out []hw.Module
	for i := 0; i < len(props); i++ {
		p := props[i]
		if p == nil || p["PRESENT"] == "0" {
			continue
		}
		size, _ := strconv.ParseInt(p["SIZE"], 10, 64)
		if size == 0 {
			continue
		}
		m := hw.Module{Size: size, Slot: cleanDMI(p["LOCATOR"]), Bank: cleanDMI(p["BANK_LOCATOR"]), Type: cleanDMI(p["TYPE"]),
			Form: cleanDMI(p["FORM_FACTOR"]), Maker: memMaker(p["MANUFACTURER"]), Part: memPart(p["PART_NUMBER"]),
			RatedMTs: posNum(p["SPEED_MTS"]), ActualMTs: posNum(p["CONFIGURED_SPEED_MTS"])}
		out = append(out, m)
	}
	return out, len(props)
}

// posNum разбирает положительное число; ноль и мусор означают «неизвестно».
func posNum(s string) hw.Num {
	v, err := strconv.ParseFloat(strings.TrimSpace(s), 64)
	if err != nil || v <= 0 {
		return hw.None
	}
	return hw.Num(v)
}

// anyNum разбирает неотрицательное число.
func anyNum(s string) hw.Num {
	v, err := strconv.ParseFloat(strings.TrimSpace(s), 64)
	if err != nil || v < 0 {
		return hw.None
	}
	return hw.Num(v)
}
