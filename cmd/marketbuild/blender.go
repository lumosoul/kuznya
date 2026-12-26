package main

import (
	"archive/zip"
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"math"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"kuznya/internal/market"
)

// Разбор снимка Blender Open Data и приведение всех замеров к одной шкале.

type benchCtx struct{ version, scene string }

type cellKey struct {
	model   string // нормализованное имя в нижнем регистре
	ctx     benchCtx
	backend string
}

type sysKey struct{ cpu, gpus, os, osver, day string }

type blenderData struct {
	records int
	cpu     map[cellKey][]float64
	gpu     map[cellKey][]float64
	names   map[string]map[string]int // ключ → варианты написания
	systems map[sysKey]struct{}
}

type rawDevice struct {
	Name string `json:"name"`
	Type string `json:"type"`
}

// UnmarshalJSON принимает и объект, и строку: в первой версии схемы
// устройства записывались просто именами.
func (d *rawDevice) UnmarshalJSON(b []byte) error {
	if len(b) > 0 && b[0] == '"' {
		return json.Unmarshal(b, &d.Name)
	}
	type plain rawDevice
	return json.Unmarshal(b, (*plain)(d))
}

type rawStats struct {
	SamplesPerMinute float64 `json:"samples_per_minute"`
	RenderNoSync     float64 `json:"render_time_no_sync"`
	RenderTotal      float64 `json:"total_render_time"`
	Result           string  `json:"result"`
}

func (s rawStats) perf() float64 {
	if s.SamplesPerMinute > 0 {
		return s.SamplesPerMinute
	}
	if s.RenderNoSync > 0 {
		return 1 / s.RenderNoSync
	}
	if s.RenderTotal > 0 {
		return 1 / s.RenderTotal
	}
	return 0
}

type rawEntry struct {
	Version struct {
		Version string `json:"version"`
	} `json:"blender_version"`
	Device struct {
		Type    string      `json:"device_type"`
		Devices []rawDevice `json:"compute_devices"`
	} `json:"device_info"`
	System struct {
		Devices []rawDevice `json:"devices"`
		Sockets int         `json:"num_cpu_sockets"`
		OS      string      `json:"system"`
		OSVer   string      `json:"dist_version"`
	} `json:"system_info"`
	Stats rawStats `json:"stats"`
	Scene struct {
		Label string `json:"label"`
	} `json:"scene"`
	Scenes []struct {
		Name  string   `json:"name"`
		Stats rawStats `json:"stats"`
	} `json:"scenes"`
}

var gpuBackends = map[string]bool{"OPTIX": true, "CUDA": true, "HIP": true, "METAL": true, "ONEAPI": true, "OPENCL": true}

func readBlender(path string) (*blenderData, string, error) {
	zr, err := zip.OpenReader(path)
	if err != nil {
		return nil, "", err
	}
	defer zr.Close()
	d := &blenderData{cpu: map[cellKey][]float64{}, gpu: map[cellKey][]float64{}, names: map[string]map[string]int{}, systems: map[sysKey]struct{}{}}
	for _, f := range zr.File {
		if !strings.HasSuffix(f.Name, ".jsonl") {
			continue
		}
		rc, err := f.Open()
		if err != nil {
			return nil, "", err
		}
		defer rc.Close()
		br := bufio.NewReaderSize(rc, 1<<20)
		for {
			line, err := br.ReadBytes('\n')
			if len(line) > 1 {
				if e := d.add(line); e != nil {
					return nil, "", fmt.Errorf("запись %d: %w", d.records, e)
				}
			}
			if errors.Is(err, io.EOF) {
				break
			}
			if err != nil {
				return nil, "", err
			}
		}
		date := regexp.MustCompile(`\d{4}-\d\d-\d\d`).FindString(f.Name)
		return d, date, nil
	}
	return nil, "", errors.New("в архиве нет файла .jsonl")
}

func (d *blenderData) note(name string, n int) string {
	k := strings.ToLower(name)
	if d.names[k] == nil {
		d.names[k] = map[string]int{}
	}
	d.names[k][name] += n
	return k
}

func (d *blenderData) add(line []byte) error {
	var rec struct {
		Created string          `json:"created_at"`
		Data    json.RawMessage `json:"data"`
	}
	if err := json.Unmarshal(line, &rec); err != nil {
		return err
	}
	d.records++
	var entries []rawEntry
	if len(rec.Data) > 0 && rec.Data[0] == '[' {
		if err := json.Unmarshal(rec.Data, &entries); err != nil {
			return err
		}
	} else {
		var e rawEntry
		if err := json.Unmarshal(rec.Data, &e); err != nil {
			return err
		}
		entries = []rawEntry{e}
	}
	for i, e := range entries {
		sysCPU, sysGPUs := e.systemDevices()
		if i == 0 && sysCPU != "" {
			day := rec.Created
			if len(day) > 10 {
				day = day[:10]
			}
			d.systems[sysKey{sysCPU, strings.Join(sysGPUs, "|"), e.System.OS, e.System.OSVer, day}] = struct{}{}
		}
		isCPU := e.Device.Type == "CPU"
		if !isCPU && !gpuBackends[e.Device.Type] {
			continue
		}
		name := ""
		if isCPU {
			for _, c := range e.Device.Devices {
				n := market.CPUName(c.Name)
				if name != "" && n != name {
					name = ""
					break
				}
				name = n
			}
			if name != "" && e.System.Sockets > 1 {
				name = fmt.Sprintf("%dx %s", e.System.Sockets, name)
			}
		} else if len(e.Device.Devices) == 1 {
			// Связки из нескольких карт не описывают одну модель.
			name = market.GPUName(e.Device.Devices[0].Name)
			if market.GenericGPU(name) {
				name = market.CoupledGPUKey(name, sysCPU)
			}
		}
		if name == "" {
			continue
		}
		put := func(scene string, s rawStats) {
			p := s.perf()
			if !(p > 0) || (s.Result != "" && s.Result != "OK") {
				return
			}
			k := cellKey{d.note(name, 1), benchCtx{e.Version.Version, scene}, e.Device.Type}
			if isCPU {
				d.cpu[k] = append(d.cpu[k], p)
			} else {
				d.gpu[k] = append(d.gpu[k], p)
			}
		}
		if len(e.Scenes) > 0 {
			for _, s := range e.Scenes {
				put(s.Name, s.Stats)
			}
		} else {
			put(e.Scene.Label, e.Stats)
		}
	}
	return nil
}

func (e rawEntry) systemDevices() (cpu string, gpus []string) {
	seen := map[string]bool{}
	for _, dev := range e.System.Devices {
		if dev.Type == "CPU" {
			if cpu == "" {
				cpu = market.CPUName(dev.Name)
			}
		} else if gpuBackends[dev.Type] {
			n := market.GPUName(dev.Name)
			if n != "" && !seen[n] {
				seen[n] = true
				gpus = append(gpus, n)
			}
		}
	}
	sort.Strings(gpus)
	return cpu, gpus
}

type fitted struct {
	score float64
	runs  int
}

func versionNum(v string) float64 {
	m := regexp.MustCompile(`^(\d+)\.(\d+)`).FindStringSubmatch(v)
	if m == nil {
		return 0
	}
	a, _ := strconv.Atoi(m[1])
	b, _ := strconv.Atoi(m[2])
	return float64(a) + float64(b)/100
}

// fit приводит замеры разных лет к одной шкале. Модель в логарифмах:
//
//	log₂(замер) = уровень модели + поправка контекста (версия Blender, сцена)
//
// Уровни и поправки находятся попеременным усреднением с весами Хьюбера:
// отдельные выбросы (перегретый ноутбук, забытый фоновый рендер) почти не
// влияют на результат. Итог выражен в «образцах в минуту» эталонной версии —
// тех же очках, что показывает сайт Blender Open Data.
func fit(label string, raw map[cellKey][]float64, reference string) (map[string]fitted, error) {
	type mc struct {
		model string
		ctx   benchCtx
	}
	type med struct {
		v float64
		n int
	}
	best := map[mc]med{}
	for k, vals := range raw {
		m := med{median(vals), len(vals)}
		id := mc{k.model, k.ctx}
		b, ok := best[id]
		// Модель оценивается по лучшему доступному ей движку: OptiX на картах
		// с трассировкой, HIP на Radeon и так далее. Одиночный замер против
		// массового ведёт с поправкой на случайность.
		w := func(x med) float64 {
			if x.n < 3 {
				return x.v * 0.7
			}
			return x.v
		}
		if !ok || w(m) > w(b) {
			best[id] = m
		}
	}
	mi, ci := map[string]int{}, map[benchCtx]int{}
	type obs struct {
		m, c int
		y, w float64
	}
	keys := make([]mc, 0, len(best))
	for k := range best {
		keys = append(keys, k)
	}
	// Порядок обхода карты случаен, а результат должен быть воспроизводимым.
	sort.Slice(keys, func(i, j int) bool {
		a, b := keys[i], keys[j]
		if a.model != b.model {
			return a.model < b.model
		}
		if a.ctx.version != b.ctx.version {
			return a.ctx.version < b.ctx.version
		}
		return a.ctx.scene < b.ctx.scene
	})
	var data []obs
	runs := map[string]int{}
	for _, k := range keys {
		v := best[k]
		if _, ok := mi[k.model]; !ok {
			mi[k.model] = len(mi)
		}
		if _, ok := ci[k.ctx]; !ok {
			ci[k.ctx] = len(ci)
		}
		era := 1.0
		if versionNum(k.ctx.version) < 3 {
			era = 0.25 // старый движок рендера: учитываем, но слабее
		}
		data = append(data, obs{mi[k.model], ci[k.ctx], math.Log2(v.v), math.Sqrt(math.Min(float64(v.n), 30)) * era})
		runs[k.model] += v.n
	}
	A, B := make([]float64, len(mi)), make([]float64, len(ci))
	w := make([]float64, len(data))
	for i, o := range data {
		w[i] = o.w
	}
	for it := range 600 {
		num, den := make([]float64, len(B)), make([]float64, len(B))
		for i, o := range data {
			num[o.c] += w[i] * (o.y - A[o.m])
			den[o.c] += w[i]
		}
		for j := range B {
			B[j] = num[j] / den[j]
		}
		num, den = make([]float64, len(A)), make([]float64, len(A))
		for i, o := range data {
			num[o.m] += w[i] * (o.y - B[o.c])
			den[o.m] += w[i]
		}
		delta := 0.0
		for j := range A {
			a := num[j] / den[j]
			delta = math.Max(delta, math.Abs(a-A[j]))
			A[j] = a
		}
		for i, o := range data {
			r := math.Abs(o.y - A[o.m] - B[o.c])
			w[i] = o.w / math.Max(r/0.12, 1)
		}
		if delta < 1e-7 && it > 50 {
			break
		}
	}
	base := 0.0
	scenes := []string{"monster", "junkshop", "classroom"}
	for _, s := range scenes {
		j, ok := ci[benchCtx{reference, s}]
		if !ok {
			return nil, fmt.Errorf("нет замеров сцены %s в версии %s", s, reference)
		}
		base += math.Exp2(B[j])
	}
	out := make(map[string]fitted, len(mi))
	for m, i := range mi {
		out[m] = fitted{base * math.Exp2(A[i]), runs[m]}
	}
	// Контроль: сравнение с прямыми медианами эталонной версии.
	var errs []float64
	for m := range mi {
		sum, okAll := 0.0, true
		for _, s := range scenes {
			c, ok := best[mc{m, benchCtx{reference, s}}]
			if !ok || c.n < 5 {
				okAll = false
				break
			}
			sum += c.v
		}
		if okAll {
			errs = append(errs, math.Abs(math.Log(out[m].score/sum)))
		}
	}
	log.Printf("%s: моделей %d, контекстов %d; расхождение с медианами %s у %d моделей: половина ≤ %.1f %%, 90 %% ≤ %.1f %%",
		label, len(mi), len(ci), reference, len(errs), 100*(math.Exp(median(errs))-1), 100*(math.Exp(quantile(errs, 0.9))-1))
	return out, nil
}

func median(v []float64) float64 { return quantile(v, 0.5) }

func quantile(v []float64, q float64) float64 {
	if len(v) == 0 {
		return math.NaN()
	}
	s := append([]float64(nil), v...)
	sort.Float64s(s)
	pos := q * float64(len(s)-1)
	i := int(pos)
	if i >= len(s)-1 {
		return s[len(s)-1]
	}
	f := pos - float64(i)
	return s[i]*(1-f) + s[i+1]*f
}

func (d *blenderData) display(k string) string {
	best, n := k, -1
	for name, c := range d.names[k] {
		if c > n || (c == n && name < best) {
			best, n = name, c
		}
	}
	return best
}

var (
	reDigit  = regexp.MustCompile(`\d`)
	reBadCPU = regexp.MustCompile(`(?i)virtual|qemu|kvm|sample|unknown|hypervisor|common|pthread|xeon (?:skylake|icelake|cascadelake|sapphire|broadwell|haswell)|epyc-|^intel 0000|\bes\b|skylake|icelake|cascadelake`)
	reBadGPU = regexp.MustCompile(`(?i)core i\d|xeon|ryzen|pthread|pci\\|unknown|prototype|^device |graphics device|custom gpu|tesla pg|-\d+[qcab]\b|\bmig\b|^grid |mxgpu|\bdc-\d|^[0-9a-f]{4}:[0-9a-f]{2}|^navi|navi ?\d|geforce gpu|embedded gpu|geforce rtx t10|\bri$|polaris|ellesmere|radeon 7$|^radeon hd$|radeon (?:5|500)$|/| / `)
	reAlias  = regexp.MustCompile(`(?i)\(gpu\)$| @ |^\d+x `)
)

func (d *blenderData) cpuModels(fit map[string]fitted) []market.Model {
	var out []market.Model
	for k, f := range fit {
		if f.runs < 3 || !reDigit.MatchString(k) || reBadCPU.MatchString(k) {
			continue
		}
		out = append(out, market.Model{Name: d.display(k), Score: round3(f.score), Runs: f.runs, Alias: reAlias.MatchString(k)})
	}
	sortModels(out)
	return out
}

func (d *blenderData) gpuModels(fit map[string]fitted) []market.Model {
	var out []market.Model
	for k, f := range fit {
		coupled := strings.Contains(k, " @ ")
		if f.runs < 3 || (!coupled && (!reDigit.MatchString(k) && !reWordGPU.MatchString(k) || reBadGPU.MatchString(k))) {
			continue
		}
		if coupled && strings.HasSuffix(k, " @ ") {
			continue
		}
		out = append(out, market.Model{Name: d.display(k), Score: round3(f.score), Runs: f.runs, Alias: reAlias.MatchString(k)})
	}
	sortModels(out)
	return out
}

// Имена без цифр, которые всё же однозначно определяют модель.
var reWordGPU = regexp.MustCompile(`(?i)^(?:iris xe graphics|iris xe max graphics|iris plus graphics|titan .+|geforce gtx titan.*|radeon vii|radeon pro vii|radeon pro duo|radeon r9 (?:fury|nano).*|radeon vega frontier edition|radeon pro ssg|radeon rx vega|steam machine)$`)

func sortModels(m []market.Model) {
	sort.Slice(m, func(i, j int) bool {
		if m[i].Score != m[j].Score {
			return m[i].Score > m[j].Score
		}
		return m[i].Name < m[j].Name
	})
}

func round3(v float64) float64 {
	if v == 0 {
		return 0
	}
	p := math.Pow(10, 4-math.Ceil(math.Log10(math.Abs(v))))
	return math.Round(v*p) / p
}
