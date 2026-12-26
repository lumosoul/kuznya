package market

import (
	"strings"
	"testing"
)

func TestFindDrive(t *testing.T) {
	c := Default()
	const gb = 1_000_000_000
	for _, x := range []struct {
		raw    string
		size   int64
		family string
		read   float64
	}{
		{"Samsung SSD 990 PRO 1TB", 1000204886016, "990 PRO", 7450},
		{"Samsung SSD 970 EVO Plus 500GB", 500107862016, "970 EVO Plus", 3500},
		{"Samsung SSD 970 EVO 500GB", 500107862016, "970 EVO", 3400},
		{"Samsung SSD 980 1TB", 1000204886016, "980", 3500},
		{"Samsung SSD 980 PRO 1TB", 1000204886016, "980 PRO", 7000},
		{"Samsung SSD 990 EVO Plus 2TB", 2000398934016, "990 EVO Plus", 7250},
		{"CT1000MX500SSD1", 1000204886016, "MX500", 560},
		{"CT1000P5PSSD8", 1000204886016, "P5 Plus", 6600},
		{"CT2000T705SSD3", 2000398934016, "T705", 14500},
		{"KINGSTON SNV2S1000G", 1000204886016, "NV2", 3500},
		{"KINGSTON SA400S37480G", 480103981056, "A400", 500},
		{"KINGSTON SKC3000S1024G", 1024209543168, "KC3000", 7000},
		{"WD_BLACK SN850X 1000GB", 1000204886016, "Black SN850X", 7300},
		{"WDS100T3X0E-00B3N0", 1000204886016, "Black SN770", 5150},
		{"WDC WDS500G2B0A-00SM50", 500107862016, "Blue 3D NAND SATA", 560},
		{"WD Blue SN570 1TB", 1000204886016, "Blue SN570", 3500},
		{"SHPP41-1000GM", 1000204886016, "Platinum P41", 7000},
		{"Seagate FireCuda 530 ZP1000GM30013", 1000204886016, "FireCuda 530", 7300},
		{"ST4000DM004-2CV104", 4000787030016, "BarraCuda", 190},
		{"WDC WUH721818ALE6L4", 18000207937536, "Ultrastar DC HC550", 269},
		{"TOSHIBA HDWG480", 8001563222016, "N300", 260},
		// Незнакомые и похожие модели не должны получать чужой паспорт.
		{"PCIe-8 SSD 512GB", 512110190592, "", 0},
		{"CT1000P3PSSD8", 1000204886016, "", 0},
		{"CT1000P3SSD8", 1000204886016, "", 0},
		{"Samsung SSD 980 LITE 1TB", 1000204886016, "", 0},
		{"SAMSUNG MZVL2512HCJQ-00B00", 512110190592, "", 0},
		{"APPLE SSD AP0512Z", 500277792768, "", 0},
		{"Samsung SSD 990 PRO 1TB", 64 * gb, "", 0},
		{"", 0, "", 0},
	} {
		s, ok := c.FindDrive(x.raw, x.size)
		if ok != (x.family != "") || s.Family != x.family || s.Read != x.read {
			t.Errorf("%q: %v %s %s чтение %v, ожидалось %s %v", x.raw, ok, s.Brand, s.Family, s.Read, x.family, x.read)
		}
	}
}

func TestCatalogLooksSane(t *testing.T) {
	c := Default()
	for k, n := range map[Kind]int{CPU: 1500, GPU: 400, RAM: 3000, Storage: 2000, Battery: 200, System: 1000} {
		if m := c.Market(k); m == nil || m.Len() < n {
			t.Errorf("%s: моделей мало", k)
		}
	}
	if len(c.File.Sources) == 0 || c.File.Reference == "" {
		t.Error("у каталога нет сведений об источниках")
	}
	for _, s := range c.File.Sources {
		// У паспортов накопителей ссылка своя у каждой записи.
		if s.License == "" || s.Records == 0 || s.URL == "" && s.ID != "datasheets" {
			t.Errorf("источник описан не полностью: %+v", s)
		}
	}
	for _, d := range c.File.DriveSpecs {
		if !strings.HasPrefix(d.Source, "http") {
			t.Errorf("у паспорта нет ссылки: %+v", d)
		}
	}
	// Известный порядок моделей не должен нарушаться при пересборке.
	order := []string{"Intel(R) Core(TM) i5-8250U CPU @ 1.60GHz", "AMD Ryzen 5 5600X 6-Core Processor", "12th Gen Intel(R) Core(TM) i7-12700H", "AMD Ryzen 9 7950X 16-Core Processor", "AMD Ryzen Threadripper PRO 9995WX"}
	prev := 0.0
	for _, n := range order {
		m, ok := c.FindCPU(n, 1)
		if !ok || m.Score <= prev {
			t.Errorf("%s: %+v, найдено %v", n, m, ok)
		}
		prev = m.Score
	}
	for _, g := range []struct {
		raw, cpu string
		cores    int
		min, max float64
	}{
		{"Intel Corporation Alder Lake-P GT2 [Iris Xe Graphics]", "12th Gen Intel(R) Core(TM) i7-12700H", 0, 60, 160},
		{"NVIDIA GeForce RTX 3080", "", 0, 3000, 6000},
		{"Apple M2 Pro", "Apple M2 Pro", 19, 600, 2500},
		{"ANGLE (NVIDIA, NVIDIA GeForce RTX 4090 (0x00002684) Direct3D11 vs_5_0 ps_5_0, D3D11)", "", 0, 9000, 13000},
	} {
		if m, ok := c.FindGPU(g.raw, g.cpu, g.cores); !ok || m.Score < g.min || m.Score > g.max {
			t.Errorf("%s: %+v, найдено %v", g.raw, m, ok)
		}
	}
	if _, ok := c.FindGPU("SVGA3D; build: RELEASE", "", 0); ok {
		t.Error("виртуальный адаптер найден в каталоге")
	}
	idx, ok := c.SystemIndex(map[Kind]float64{CPU: 189.9, GPU: 98.6, RAM: 59.7, Storage: 2000})
	if !ok || idx <= 0 {
		t.Errorf("индекс компьютера: %v", idx)
	}
	if _, ok := c.SystemIndex(map[Kind]float64{GPU: 98.6}); ok {
		t.Error("без процессора компьютер оценить нельзя")
	}
}
