package market

import (
	"math"
	"regexp"
	"strings"
)

// driveCodes переводит коды, которыми накопители представляются системе, в
// торговые семейства. Часть семейств паспортных данных в каталоге не имеет:
// они перечислены, чтобы P3 Plus не был принят за P3.
var driveCodes = []struct {
	re            *regexp.Regexp
	brand, family string
}{
	{regexp.MustCompile(`\bCT\d+P5PSSD`), "Crucial", "P5 Plus"},
	{regexp.MustCompile(`\bCT\d+P3PSSD`), "Crucial", "P3 Plus"},
	{regexp.MustCompile(`\bCT\d+(P1|P2|P3|P5|P310|P510|T500|T700|T705|T710|MX500|BX500)SSD`), "Crucial", "$1"},
	{regexp.MustCompile(`\bSNV2S`), "Kingston", "NV2"},
	{regexp.MustCompile(`\bSNV3S`), "Kingston", "NV3"},
	{regexp.MustCompile(`\bSNVS\d`), "Kingston", "NV1"},
	{regexp.MustCompile(`\bSKC(2000|2500|3000|600)`), "Kingston", "KC$1"},
	{regexp.MustCompile(`\bSA2000`), "Kingston", "A2000"},
	{regexp.MustCompile(`\bSA400`), "Kingston", "A400"},
	{regexp.MustCompile(`\bSUV500`), "Kingston", "UV500"},
	{regexp.MustCompile(`\bSFYR2S`), "Kingston", "FURY Renegade G5"},
	{regexp.MustCompile(`\bSFYR[SD]`), "Kingston", "FURY Renegade"},
	{regexp.MustCompile(`\bSHPP41`), "SK hynix", "Platinum P41"},
	{regexp.MustCompile(`\bSSDPFKKW\d+X7`), "Solidigm", "P44 Pro"},
	{regexp.MustCompile(`\bSSDPFKNU\d+[GT]Z`), "Solidigm", "P41 Plus"},
	{regexp.MustCompile(`\bZA\d+CM1000`), "Seagate", "BarraCuda 120"},
	{regexp.MustCompile(`\bSDSSDH3\b`), "SanDisk", "Ultra 3D"},
	{regexp.MustCompile(`\bWDS\d+[GT]2B0C`), "WD", "Blue SN550"},
	{regexp.MustCompile(`\bWDS\d+[GT]3B0C`), "WD", "Blue SN570"},
	{regexp.MustCompile(`\bWDS\d+[GT]3B0E`), "WD", "Blue SN580"},
	{regexp.MustCompile(`\bWDS\d+[GT]4B0E`), "WD", "Blue SN5000"},
	{regexp.MustCompile(`\bWDS\d+[GT]3X0C`), "WD", "Black SN750"},
	{regexp.MustCompile(`\bWDS\d+[GT]3X0E`), "WD", "Black SN770"},
	{regexp.MustCompile(`\bWDS\d+[GT]1X0E`), "WD", "Black SN850"},
	{regexp.MustCompile(`\bWDS\d+[GT]2X0E`), "WD", "Black SN850X"},
	{regexp.MustCompile(`\bWDS\d+[GT]4X0E`), "WD", "Black SN7100"},
	{regexp.MustCompile(`\bWDS\d+[GT]1X0M`), "WD", "Black SN8100"},
	{regexp.MustCompile(`\bWDS\d+[GT]\dG0C`), "WD", "Green SN350"},
	{regexp.MustCompile(`\bWDS\d+[GT]2B0[AB]`), "WD", "Blue 3D NAND SATA"},
}

var reToken = regexp.MustCompile(`[A-Z0-9]+`)

// variants — слова, которые после имени семейства означают другую модель.
var variants = map[string]bool{"PLUS": true, "PRO": true, "EVO": true, "QVO": true, "SE": true, "MAX": true, "LITE": true, "X": true, "G2": true, "G5": true, "ULTRA": true, "LPX": true}

// FindDrive ищет паспортные данные накопителя по имени, которое сообщает
// система, и объёму в байтах.
func (c *Catalog) FindDrive(raw string, size int64) (DriveSpec, bool) {
	up := strings.ToUpper(strings.ReplaceAll(raw, "_", " "))
	for _, s := range c.File.DriveSpecs {
		if s.Model != "" && strings.Contains(up, strings.ToUpper(s.Model)) {
			return s, true
		}
	}
	brand, family := "", ""
	for _, d := range driveCodes {
		if m := d.re.FindStringSubmatchIndex(up); m != nil {
			brand, family = d.brand, string(d.re.ExpandString(nil, d.family, up, m))
			break
		}
	}
	if family == "" {
		brand, family = c.driveFamily(reToken.FindAllString(up, -1))
	}
	if family == "" {
		return DriveSpec{}, false
	}
	best, diff := DriveSpec{}, 0.06 // метки «1000» и «1024» — один и тот же объём
	for _, s := range c.File.DriveSpecs {
		if s.Model != "" || s.Brand != brand || s.Family != family {
			continue
		}
		if d := math.Abs(s.Capacity*1e9-float64(size)) / (s.Capacity * 1e9); d < diff {
			best, diff = s, d
		}
	}
	return best, best.Family != ""
}

// driveFamily узнаёт семейство по словам в имени: «Samsung SSD 970 EVO Plus».
func (c *Catalog) driveFamily(tokens []string) (string, string) {
	has := map[string]bool{}
	for _, t := range tokens {
		has[t] = true
	}
	brand, family, length := "", "", 0
	for _, s := range c.File.DriveSpecs {
		b := reToken.FindAllString(strings.ToUpper(s.Brand), -1)
		if s.Model != "" || !has[b[0]] && !(s.Brand == "WD" && has["WDC"]) {
			continue
		}
		want := reToken.FindAllString(strings.ToUpper(s.Family), -1)
		if len(want) <= length {
			continue
		}
		for i := 0; i+len(want) <= len(tokens); i++ {
			ok := true
			for j, w := range want {
				ok = ok && tokens[i+j] == w
			}
			if next := i + len(want); ok && !(next < len(tokens) && variants[tokens[next]]) {
				brand, family, length = s.Brand, s.Family, len(want)
			}
		}
	}
	return brand, family
}

// Score возвращает производительность накопителя в единицах рынка: среднее
// геометрическое скоростей чтения и записи.
func (s DriveSpec) Score() float64 { return math.Sqrt(s.Read * s.Write) }
