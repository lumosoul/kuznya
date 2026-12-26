package probe

import (
	"encoding/binary"
	"strings"

	"kuznya/internal/hw"
)

// Разбор таблиц SMBIOS. Их отдаёт Windows (GetSystemFirmwareTable, без прав
// администратора) и Linux (/sys/firmware/dmi/tables/DMI, только root).

type smbios struct {
	vendor, product, version  string
	boardVendor, board        string
	biosVendor, bios, biosDay string
	chassis                   int
	cpuMaxMHz                 int
	modules                   []hw.Module
	busBits                   int // сумма ширин занятых каналов, если их удалось различить
	slots                     int
	soldered                  bool
}

type smStruct struct {
	typ     byte
	data    []byte // форматированная часть вместе с заголовком
	strings []string
}

func (s smStruct) str(off int) string {
	if off >= len(s.data) {
		return ""
	}
	i := int(s.data[off])
	if i == 0 || i > len(s.strings) {
		return ""
	}
	return cleanDMI(s.strings[i-1])
}

func (s smStruct) u8(off int) int {
	if off >= len(s.data) {
		return 0
	}
	return int(s.data[off])
}

func (s smStruct) u16(off int) int {
	if off+2 > len(s.data) {
		return 0
	}
	return int(binary.LittleEndian.Uint16(s.data[off:]))
}

func (s smStruct) u32(off int) uint32 {
	if off+4 > len(s.data) {
		return 0
	}
	return binary.LittleEndian.Uint32(s.data[off:])
}

// cleanDMI убирает заглушки, которыми производители плат заполняют
// незаданные поля.
func cleanDMI(s string) string {
	s = strings.TrimSpace(strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0xFFFD {
			return -1
		}
		return r
	}, s))
	switch strings.ToLower(strings.TrimRight(s, ".")) {
	case "", "to be filled by o.e.m", "to be filled by oem", "default string", "not specified", "system manufacturer",
		"system product name", "system version", "unknown", "none", "n/a", "undefined", "not applicable", "o.e.m", "oem",
		"0123456789", "type1productconfigid", "invalid", "empty", "xxxxxxxx", "[empty]", "00000000", "no dimm", "not available":
		return ""
	}
	return s
}

func smStructs(tbl []byte) []smStruct {
	var out []smStruct
	for len(tbl) >= 4 {
		n := int(tbl[1])
		if n < 4 || n > len(tbl) {
			break
		}
		s := smStruct{typ: tbl[0], data: tbl[:n]}
		rest := tbl[n:]
		// Строки идут подряд и заканчиваются пустой строкой.
		i := 0
		for i < len(rest) && rest[i] != 0 {
			j := i
			for j < len(rest) && rest[j] != 0 {
				j++
			}
			s.strings = append(s.strings, string(rest[i:j]))
			i = j + 1
		}
		if len(s.strings) == 0 {
			i++ // две нулевые точки подряд, если строк нет
		}
		i++
		out = append(out, s)
		if s.typ == 127 || i >= len(rest) {
			break
		}
		tbl = rest[i:]
	}
	return out
}

var smMemTypes = map[int]string{
	0x12: "DDR", 0x13: "DDR2", 0x14: "DDR2", 0x18: "DDR3", 0x1A: "DDR4", 0x1B: "LPDDR", 0x1C: "LPDDR2", 0x1D: "LPDDR3",
	0x1E: "LPDDR4", 0x20: "HBM", 0x21: "HBM2", 0x22: "DDR5", 0x23: "LPDDR5", 0x24: "HBM3",
}

var smFormFactors = map[int]string{
	0x03: "SIMM", 0x09: "DIMM", 0x0B: "Row Of Chips", 0x0D: "SODIMM", 0x0F: "FB-DIMM", 0x10: "Die", 0x11: "CAMM",
}

func parseSMBIOS(tbl []byte) smbios {
	var r smbios
	channels := map[string]int{}
	for _, s := range smStructs(tbl) {
		switch s.typ {
		case 0:
			r.biosVendor, r.bios, r.biosDay = s.str(4), s.str(5), s.str(8)
		case 1:
			r.vendor, r.product, r.version = s.str(4), s.str(5), s.str(6)
		case 2:
			if r.board == "" {
				r.boardVendor, r.board = s.str(4), s.str(5)
			}
		case 3:
			if r.chassis == 0 {
				r.chassis = s.u8(5) & 0x7f
			}
		case 4:
			r.cpuMaxMHz = max(r.cpuMaxMHz, s.u16(0x14))
		case 17:
			r.slots++
			size := int64(s.u16(0x0C))
			switch {
			case size == 0 || size == 0xFFFF:
				continue
			case size == 0x7FFF:
				size = int64(s.u32(0x1C)&0x7fffffff) << 20
			case size&0x8000 != 0:
				size = (size & 0x7fff) << 10
			default:
				size <<= 20
			}
			m := hw.Module{Size: size, Slot: s.str(0x10), Bank: s.str(0x11), Type: smMemTypes[s.u8(0x12)], Form: smFormFactors[s.u8(0x0E)],
				Maker: memMaker(s.str(0x17)), Part: memPart(s.str(0x1A)), RatedMTs: hw.None, ActualMTs: hw.None}
			speed, conf := s.u16(0x15), s.u16(0x20)
			// С версии 3.3 скорости больше 65535 МТ/с пишутся отдельно.
			if speed == 0xFFFF {
				speed = int(s.u32(0x54) & 0x7fffffff)
			}
			if conf == 0xFFFF {
				conf = int(s.u32(0x58) & 0x7fffffff)
			}
			if speed > 0 {
				m.RatedMTs = hw.Num(speed)
			}
			if conf > 0 {
				m.ActualMTs = hw.Num(conf)
			}
			if m.Form == "Row Of Chips" || m.Form == "Die" {
				r.soldered = true
			}
			width := s.u16(0x0A)
			if width == 0xFFFF {
				width = 0
			}
			ch := memChannel(m.Slot, m.Bank)
			if ch != "" && width > 0 {
				channels[ch] = max(channels[ch], width)
			}
			r.modules = append(r.modules, m)
		}
	}
	for _, w := range channels {
		r.busBits += w
	}
	return r
}

// machineForm переводит тип корпуса SMBIOS в исполнение компьютера.
func machineForm(chassis int) hw.Form {
	switch chassis {
	case 8, 9, 10, 14, 31, 32:
		return hw.Laptop
	case 11, 30:
		return hw.Tablet
	case 13:
		return hw.AllInOne
	case 35, 36:
		return hw.Mini
	case 17, 23, 25, 28, 29:
		return hw.Server
	case 3, 4, 5, 6, 7, 15, 16, 24:
		return hw.Desktop
	}
	return ""
}

var virtualMarks = []string{"qemu", "kvm", "vmware", "virtualbox", "innotek", "xen", "virtual machine", "bochs", "parallels", "hvm domu", "amazon ec2", "google compute", "openstack", "bhyve", "hyper-v"}

func isVirtual(fields ...string) bool {
	s := strings.ToLower(strings.Join(fields, " "))
	for _, m := range virtualMarks {
		if strings.Contains(s, m) {
			return true
		}
	}
	return false
}
