package main

import (
	"archive/tar"
	"compress/gzip"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"kuznya/internal/market"
)

// Разбор источников по комплектующим: BuildCores OpenDB (память, накопители,
// частоты процессоров), linuxhw/DMI (аккумуляторы), таблицы паспортных
// скоростей накопителей.

type ramKit struct {
	Speed float64 `json:"speed"`
	Type  string  `json:"ram_type"`
	Reg   string  `json:"registered"`
	Mods  struct {
		Quantity float64 `json:"quantity"`
	} `json:"modules"`
}

type driveItem struct {
	Capacity  float64 `json:"capacity"`
	Type      string  `json:"storage_type"`
	Interface string  `json:"interface"`
	Form      string  `json:"form_factor"`
	Meta      struct {
		Name  string   `json:"name"`
		Maker string   `json:"manufacturer"`
		Parts []string `json:"part_numbers"`
	} `json:"metadata"`
}

type cpuItem struct {
	Clocks struct {
		Performance struct {
			Base  float64 `json:"base"`
			Boost float64 `json:"boost"`
		} `json:"performance"`
	} `json:"clocks"`
	Spec struct {
		TDP float64 `json:"tdp"`
	} `json:"specifications"`
	Meta struct {
		Name string `json:"name"`
	} `json:"metadata"`
}

type openDB struct {
	ram    []ramKit
	drives []driveItem
	cpus   []cpuItem
}

func readOpenDB(path string) (*openDB, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	zr, err := gzip.NewReader(f)
	if err != nil {
		return nil, err
	}
	db := &openDB{}
	tr := tar.NewReader(zr)
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return db, nil
		}
		if err != nil {
			return nil, err
		}
		p := strings.Split(h.Name, "/")
		if len(p) != 4 || p[1] != "open-db" || !strings.HasSuffix(h.Name, ".json") || h.Size > 1<<20 {
			continue
		}
		dec := json.NewDecoder(tr)
		switch p[2] {
		case "RAM":
			var x ramKit
			if err := dec.Decode(&x); err == nil && x.Speed > 0 {
				db.ram = append(db.ram, x)
			}
		case "Storage":
			var x driveItem
			if err := dec.Decode(&x); err == nil && x.Type != "" {
				db.drives = append(db.drives, x)
			}
		case "CPU":
			var x cpuItem
			if err := dec.Decode(&x); err == nil && x.Clocks.Performance.Boost > 0 {
				db.cpus = append(db.cpus, x)
			}
		}
	}
}

// Память, распаянная на плате, в розничных каталогах не встречается.
// Пропускная способность по паспорту платформы, ГБ/с.
var solderedMemory = []struct {
	name string
	gbps float64
}{
	{"LPDDR3-1866, 128 бит", 29.9}, {"LPDDR3-2133, 128 бит", 34.1},
	{"LPDDR4-3200, 128 бит", 51.2}, {"LPDDR4X-3733, 128 бит", 59.7}, {"LPDDR4X-4267, 128 бит", 68.3},
	{"LPDDR5-4800, 128 бит", 76.8}, {"LPDDR5-5200, 128 бит", 83.2}, {"LPDDR5-5500, 128 бит", 88}, {"LPDDR5-6400, 128 бит", 102.4},
	{"LPDDR5X-7467, 128 бит", 119.5}, {"LPDDR5X-7500, 128 бит", 120}, {"LPDDR5X-8533, 128 бит", 136.5}, {"LPDDR5X-9600, 128 бит", 153.6},
	{"LPDDR5-6400, 192 бита", 153.6}, {"LPDDR5-6400, 256 бит", 204.8}, {"LPDDR5X-8000, 256 бит", 256}, {"LPDDR5X-8533, 256 бит", 273},
	{"LPDDR5-6400, 384 бита", 307.2}, {"LPDDR5-6400, 512 бит", 409.6}, {"LPDDR5X-8533, 512 бит", 546}, {"LPDDR5-6400, 1024 бита", 819.2},
}

// ramBuckets — пропускная способность комплектов в штатном режиме: одна
// планка работает в одном канале, комплект — в двух, серверные регистровые
// наборы — по каналу на планку (не больше восьми).
func ramBuckets(db *openDB) []market.Bucket {
	h := map[float64]int{}
	for _, k := range db.ram {
		if k.Speed < 200 || k.Speed > 12000 {
			continue
		}
		ch := 1.0
		if k.Mods.Quantity >= 2 {
			ch = 2
		}
		if strings.EqualFold(k.Reg, "registered") && k.Mods.Quantity > 2 {
			ch = math.Min(k.Mods.Quantity, 8)
		}
		h[math.Round(k.Speed*8*ch/100)/10]++
	}
	for _, s := range solderedMemory {
		h[s.gbps]++
	}
	return toBuckets(h)
}

func toBuckets(h map[float64]int) []market.Bucket {
	var out []market.Bucket
	for v, c := range h {
		out = append(out, market.Bucket{Value: v, Count: c})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Value < out[j].Value })
	return out
}

func cpuSpecs(db *openDB) []market.CPUSpec {
	seen := map[string]market.CPUSpec{}
	for _, c := range db.cpus {
		n := market.CPUName(regexp.MustCompile(`(?i)\s+(?:oem|tray|box|boxed|retail|lga|am\d|socket|desktop).*$`).ReplaceAllString(c.Meta.Name, ""))
		p := c.Clocks.Performance
		if n == "" || p.Boost < 0.5 || p.Boost > 7 || p.Base > p.Boost {
			continue
		}
		s := market.CPUSpec{Name: n, Base: p.Base, Boost: p.Boost, TDP: c.Spec.TDP}
		if old, ok := seen[strings.ToLower(n)]; ok && old.Boost >= s.Boost {
			continue
		}
		seen[strings.ToLower(n)] = s
	}
	out := make([]market.CPUSpec, 0, len(seen))
	for _, s := range seen {
		out = append(out, s)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// readBatteries достаёт паспортные ёмкости из таблицы «Battery» отчёта
// linuxhw/DMI. Значения вне 15–100 Вт·ч — ошибки прошивок: больше 100 Вт·ч
// нельзя провозить в самолёте, меньше 15 не хватит ни одному ноутбуку.
func readBatteries(path string) ([]market.Bucket, int, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, 0, err
	}
	_, tail, ok := strings.Cut(string(b), "### Battery")
	if !ok {
		return nil, 0, errors.New("в отчёте нет раздела Battery")
	}
	h, n := map[float64]int{}, 0
	for _, line := range strings.Split(tail, "\n") {
		c := strings.Split(strings.Trim(strings.TrimSpace(line), "|"), "|")
		if len(c) < 5 {
			continue
		}
		wh, err := strconv.ParseFloat(strings.TrimSpace(c[2]), 64)
		if err != nil || wh <= 15 || wh > 100 {
			continue
		}
		h[wh]++
		n++
	}
	return toBuckets(h), n, nil
}

func readDrives(glob string) ([]market.DriveSpec, error) {
	files, err := filepath.Glob(glob)
	if err != nil {
		return nil, err
	}
	sort.Strings(files)
	var out []market.DriveSpec
	for _, name := range files {
		f, err := os.Open(name)
		if err != nil {
			return nil, err
		}
		r := csv.NewReader(f)
		r.FieldsPerRecord = -1
		rows, err := r.ReadAll()
		f.Close()
		if err != nil {
			return nil, fmt.Errorf("%s: %w", name, err)
		}
		if len(rows) == 0 {
			continue
		}
		col := map[string]int{}
		for i, h := range rows[0] {
			col[strings.TrimSpace(h)] = i
		}
		get := func(row []string, k string) string {
			if i, ok := col[k]; ok && i < len(row) {
				return strings.TrimSpace(row[i])
			}
			return ""
		}
		num := func(row []string, k string) float64 {
			v, _ := strconv.ParseFloat(get(row, k), 64)
			return v
		}
		for i, row := range rows[1:] {
			d := market.DriveSpec{
				Class: get(row, "class"), Brand: get(row, "brand"), Family: get(row, "family"), Model: get(row, "model_number"),
				Capacity: num(row, "capacity_gb"), Read: num(row, "seq_read_mb"), Write: num(row, "seq_write_mb"),
				TBW: num(row, "tbw_tb"), RPM: int(num(row, "rpm")), Loads: num(row, "load_cycles"), Source: get(row, "source_url"),
			}
			if s := num(row, "sustained_mb"); s > 0 {
				d.Read, d.Write = s, s
			}
			if d.Class == "" || d.Capacity <= 0 || d.Read <= 0 || d.Write <= 0 || !strings.HasPrefix(d.Source, "http") {
				return nil, fmt.Errorf("%s: строка %d неполна: %q", name, i+2, row)
			}
			out = append(out, d)
		}
	}
	return out, nil
}

// driveClass сводит интерфейс накопителя к классу таблицы паспортных
// скоростей.
func driveClass(d driveItem) string {
	i := strings.ToLower(d.Interface)
	switch {
	case d.Type == "HDD" || d.Type == "SSHD":
		if strings.HasPrefix(d.Form, "2.5") {
			return "hdd25"
		}
		return "hdd35"
	case strings.Contains(i, "pcie 5"):
		return "nvme5"
	case strings.Contains(i, "pcie 4"):
		return "nvme4"
	case strings.Contains(i, "pcie"), strings.Contains(i, "u.2"):
		return "nvme3"
	case d.Type == "SSD":
		return "sata_ssd"
	}
	return ""
}

// storageBuckets строит распределение накопителей рынка. Состав рынка (сколько
// моделей каждого класса) берётся из каталога OpenDB, скорости — из
// паспортов. Модели, которых нет в таблице паспортов, получают скорости
// своего класса равномерно по распределению известных моделей.
func storageBuckets(db *openDB, specs []market.DriveSpec) []market.Bucket {
	byClass := map[string][]float64{}
	perf := func(s market.DriveSpec) float64 { return math.Sqrt(s.Read * s.Write) }
	for _, s := range specs {
		byClass[s.Class] = append(byClass[s.Class], perf(s))
	}
	h := map[float64]int{}
	rest := map[string]int{}
	matched := 0
	for _, d := range db.drives {
		cls := driveClass(d)
		if cls == "" {
			continue
		}
		if s, ok := matchSpec(d, cls, specs); ok {
			h[math.Round(perf(s))]++
			matched++
			continue
		}
		rest[cls]++
	}
	for cls, n := range rest {
		known := byClass[cls]
		if len(known) == 0 {
			log.Printf("накопители: для класса %s нет паспортных скоростей, %d моделей пропущено", cls, n)
			continue
		}
		for i := range n {
			h[math.Round(quantile(known, (float64(i)+0.5)/float64(n)))]++
		}
	}
	log.Printf("накопители: %d моделей, у %d скорости взяты прямо из паспорта, остальные — по классу %v", len(db.drives), matched, rest)
	return toBuckets(h)
}

var reWordish = regexp.MustCompile(`[^a-z0-9]+`)

func squash(s string) string { return reWordish.ReplaceAllString(strings.ToLower(s), " ") }

func matchSpec(d driveItem, cls string, specs []market.DriveSpec) (market.DriveSpec, bool) {
	name := " " + squash(d.Meta.Maker+" "+d.Meta.Name) + " "
	best, score := market.DriveSpec{}, 0.0
	for _, s := range specs {
		if s.Class != cls {
			continue
		}
		if s.Model != "" {
			for _, p := range d.Meta.Parts {
				if strings.EqualFold(p, s.Model) || strings.HasPrefix(strings.ToUpper(p), strings.ToUpper(s.Model)) {
					return s, true
				}
			}
			continue
		}
		fam := " " + strings.TrimSpace(squash(s.Family)) + " "
		if !strings.Contains(name, fam) || !strings.Contains(name, strings.Fields(squash(s.Brand) + " x")[0]) {
			continue
		}
		// Длинное имя семейства точнее короткого: «990 PRO» против «990».
		q := float64(len(fam)) - math.Abs(math.Log2(d.Capacity/s.Capacity))
		if q > score {
			best, score = s, q
		}
	}
	return best, score > 0
}
