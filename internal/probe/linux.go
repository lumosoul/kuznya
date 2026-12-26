package probe

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"kuznya/internal/hw"
)

// linuxProbe читает /sys, /proc и базу udev. Корень файловой системы и запуск
// команд подменяются в тестах, поэтому на любой ОС можно проверить разбор
// снимков с чужих компьютеров.
type linuxProbe struct {
	root   string
	run    Runner
	statfs func(path string) (total, free int64, ok bool)
	arch   string

	mu    sync.Mutex
	paths *linuxSensors
	prev  linuxCounters
}

type linuxSensors struct {
	cpuTemp, gpuTemp, diskTemp string
	fan                        []string
	freq                       []string
	gpuFreq, gpuBusy, gpuRC6   string
	gpuFreqScale               float64
	throttle, throttleMs       []string
	battery                    string
	disks                      map[string]bool
	nvidia                     bool
}

type linuxCounters struct {
	at                 time.Time
	busy, total        uint64
	rc6                float64
	sectorsR, sectorsW float64
}

func newLinuxProbe(root string, run Runner) *linuxProbe {
	return &linuxProbe{root: root, run: run, arch: runtime.GOARCH, statfs: func(string) (int64, int64, bool) { return 0, 0, false }}
}

func (p *linuxProbe) path(s string) string { return filepath.Join(p.root, s) }

func (p *linuxProbe) read(s string) string {
	b, err := os.ReadFile(p.path(s))
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}

func (p *linuxProbe) num(s string) hw.Num { return anyNum(p.read(s)) }

func glob(pattern string) []string {
	m, _ := filepath.Glob(pattern) // ошибка бывает только в самом образце
	sort.Strings(m)
	return m
}

func (p *linuxProbe) glob(pattern string) []string {
	m := glob(p.path(pattern))
	for i := range m {
		r, err := filepath.Rel(p.root, m[i])
		if err == nil {
			m[i] = "/" + r
		}
	}
	return m
}

func (p *linuxProbe) exists(s string) bool {
	_, err := os.Stat(p.path(s))
	return err == nil
}

func scale(n hw.Num, k float64) hw.Num {
	if !n.Known() {
		return hw.None
	}
	return hw.Num(float64(n) * k)
}

func (p *linuxProbe) Inventory(ctx context.Context) (hw.Inventory, error) {
	inv := hw.Inventory{GPUs: []hw.GPU{}, Disks: []hw.Disk{}, Batteries: []hw.Battery{}, Gaps: []hw.Gap{}}
	inv.Machine = p.machine()
	inv.CPU = p.cpu()
	inv.GPUs = p.gpus(ctx)
	inv.RAM = p.ram(&inv)
	limitBus(inv.CPU.Name, &inv.RAM)
	inv.Disks = distinct(p.disks(ctx, &inv))
	inv.Batteries = p.batteries()
	if inv.CPU.Name == "" {
		return inv, fmt.Errorf("не удалось прочитать %s", p.path("/proc/cpuinfo"))
	}
	return inv, nil
}

func (p *linuxProbe) machine() hw.Machine {
	d := func(f string) string { return cleanDMI(p.read("/sys/class/dmi/id/" + f)) }
	m := hw.Machine{
		Vendor: d("sys_vendor"), Model: d("product_name"), Board: d("board_name"), BIOS: d("bios_version"), BIOSDate: d("bios_date"),
		Platform: "linux", Arch: p.arch, Kernel: p.read("/proc/sys/kernel/osrelease"),
	}
	if v := d("product_version"); m.Vendor == "LENOVO" && v != "" {
		m.Model = v // Lenovo пишет торговое имя в поле версии
	}
	chassis, _ := strconv.Atoi(p.read("/sys/class/dmi/id/chassis_type"))
	m.Form = machineForm(chassis)
	if m.Model == "" {
		m.Model = strings.TrimRight(p.read("/proc/device-tree/model"), "\x00")
	}
	if m.Model == "" {
		m.Model = m.Board
	}
	m.Virtual = isVirtual(m.Vendor, m.Model) || p.exists("/sys/hypervisor/type") || strings.Contains(strings.ToLower(m.Kernel), "microsoft")
	if m.Virtual {
		m.Form = hw.Virtual
	}
	if m.Form == "" {
		m.Form = hw.Desktop
		if len(p.glob("/sys/class/power_supply/BAT*")) > 0 {
			m.Form = hw.Laptop
		}
	}
	for _, l := range strings.Split(p.read("/etc/os-release"), "\n") {
		if v, ok := strings.CutPrefix(l, "PRETTY_NAME="); ok {
			m.OS = strings.Trim(v, `"'`)
		}
	}
	if m.OS == "" {
		m.OS = "Linux"
	}
	for _, l := range strings.Split(p.read("/proc/stat"), "\n") {
		if v, ok := strings.CutPrefix(l, "btime "); ok {
			if s, err := strconv.ParseInt(strings.TrimSpace(v), 10, 64); err == nil {
				m.BootTime = time.Unix(s, 0)
			}
		}
	}
	return m
}

// armCores — имена ядер ARM по полям implementer/part из /proc/cpuinfo.
var armCores = map[string]string{
	"0x41/0xd03": "Cortex-A53", "0x41/0xd04": "Cortex-A35", "0x41/0xd05": "Cortex-A55", "0x41/0xd07": "Cortex-A57", "0x41/0xd08": "Cortex-A72",
	"0x41/0xd09": "Cortex-A73", "0x41/0xd0a": "Cortex-A75", "0x41/0xd0b": "Cortex-A76", "0x41/0xd0c": "Neoverse-N1", "0x41/0xd0d": "Cortex-A77",
	"0x41/0xd40": "Neoverse-V1", "0x41/0xd41": "Cortex-A78", "0x41/0xd44": "Cortex-X1", "0x41/0xd46": "Cortex-A510", "0x41/0xd47": "Cortex-A710",
	"0x41/0xd48": "Cortex-X2", "0x41/0xd49": "Neoverse-N2", "0x41/0xd4b": "Cortex-A78C", "0x41/0xd4f": "Neoverse-V2", "0x51/0x001": "Oryon",
	"0x61/0x022": "Apple M1", "0x61/0x023": "Apple M1", "0x61/0x024": "Apple M1 Pro", "0x61/0x025": "Apple M1 Pro", "0x61/0x028": "Apple M1 Max", "0x61/0x029": "Apple M1 Max",
	"0x61/0x032": "Apple M2", "0x61/0x033": "Apple M2",
}

func (p *linuxProbe) cpu() hw.CPU {
	c := hw.CPU{BaseMHz: hw.None, BoostMHz: hw.None, TjMax: hw.None, TempC: hw.None, ThrottleCount: hw.None, ThrottleSec: hw.None}
	impl, part := "", ""
	threads := 0
	for _, l := range strings.Split(p.read("/proc/cpuinfo"), "\n") {
		k, v, ok := strings.Cut(l, ":")
		if !ok {
			continue
		}
		k, v = strings.TrimSpace(k), strings.TrimSpace(v)
		switch k {
		case "processor":
			threads++
		case "model name":
			c.Name = v
		case "vendor_id":
			c.Vendor = v
		case "CPU implementer":
			impl = v
		case "CPU part":
			part = v
		}
	}
	if c.Name == "" && part != "" {
		c.Name = firstNonEmpty(armCores[impl+"/"+part], "ARM "+part)
		if m := strings.TrimRight(p.read("/proc/device-tree/model"), "\x00"); m != "" && !strings.HasPrefix(c.Name, "Apple") {
			c.Name += " (" + m + ")"
		}
	}
	type core struct{ pkg, id string }
	cores, pkgs := map[core]bool{}, map[string]bool{}
	for _, d := range p.glob("/sys/devices/system/cpu/cpu[0-9]*/topology") {
		pkg, id := p.read(d+"/physical_package_id"), p.read(d+"/core_id")
		if id == "" {
			continue
		}
		cores[core{pkg, id}] = true
		pkgs[pkg] = true
	}
	c.Threads, c.Cores, c.Sockets = max(threads, 1), max(len(cores), 1), max(len(pkgs), 1)
	if len(cores) == 0 {
		c.Cores = c.Threads
	}
	// Гибридные процессоры Intel: ядро перечисляет потоки каждого типа ядер.
	if s := p.read("/sys/devices/cpu_core/cpus"); s != "" && p.exists("/sys/devices/cpu_atom/cpus") {
		count := func(list string) int {
			seen := map[core]bool{}
			for _, n := range cpuList(list) {
				d := fmt.Sprintf("/sys/devices/system/cpu/cpu%d/topology/", n)
				seen[core{p.read(d + "physical_package_id"), p.read(d + "core_id")}] = true
			}
			return len(seen)
		}
		c.Kinds = hw.Hybrid(count(s), count(p.read("/sys/devices/cpu_atom/cpus")))
	}
	eff := map[int]bool{}
	if c.Kinds != nil {
		for _, n := range cpuList(p.read("/sys/devices/cpu_atom/cpus")) {
			eff[n] = true
		}
	}
	index := map[core]int{}
	for _, d := range p.glob("/sys/devices/system/cpu/cpu[0-9]*") {
		n, err := strconv.Atoi(strings.TrimPrefix(filepath.Base(d), "cpu"))
		if err != nil || p.read(d+"/online") == "0" {
			continue
		}
		k := core{p.read(d + "/topology/physical_package_id"), p.read(d + "/topology/core_id")}
		if k.id == "" {
			k.id = "cpu" + strconv.Itoa(n)
		}
		if _, ok := index[k]; !ok {
			index[k] = len(index)
		}
		t := hw.Thread{ID: n, Core: index[k], Eff: eff[n], BoostMHz: scale(p.num(d+"/cpufreq/cpuinfo_max_freq"), 1.0/1000)}
		t.BaseMHz = scale(p.num(d+"/cpufreq/base_frequency"), 1.0/1000)
		if !t.BaseMHz.Known() {
			t.BaseMHz = p.num(d + "/acpi_cppc/nominal_freq")
		}
		if t.BaseMHz.Or(0) <= 0 {
			t.BaseMHz = hw.None
		}
		if t.BoostMHz.Known() && (!c.BoostMHz.Known() || t.BoostMHz > c.BoostMHz) {
			c.BoostMHz, c.ClockSrc = t.BoostMHz, "ядро Linux (cpufreq)"
		}
		if t.BaseMHz.Known() && (!c.BaseMHz.Known() || t.BaseMHz > c.BaseMHz) {
			c.BaseMHz = t.BaseMHz
		}
		c.Map = append(c.Map, t)
	}
	sort.Slice(c.Map, func(i, j int) bool { return c.Map[i].ID < c.Map[j].ID })
	caches := map[string]bool{}
	for _, d := range p.glob("/sys/devices/system/cpu/cpu[0-9]*/cache/index[0-9]*") {
		lvl := p.read(d + "/level")
		if lvl != "2" && lvl != "3" {
			continue
		}
		k := lvl + "/" + p.read(d+"/shared_cpu_list")
		if caches[k] {
			continue
		}
		caches[k] = true
		sz := parseKSize(p.read(d + "/size"))
		if lvl == "2" {
			c.CacheL2 += sz
		} else {
			c.CacheL3 += sz
		}
	}
	s := p.sensors()
	if s.cpuTemp != "" {
		c.TempC = scale(p.num(s.cpuTemp), 0.001)
		if v := scale(p.num(strings.TrimSuffix(s.cpuTemp, "_input")+"_crit"), 0.001); v.Or(0) > 50 && v < 130 {
			c.TjMax = v
		}
	}
	sum := func(files []string) hw.Num {
		t := hw.None
		for _, f := range files {
			if v := p.num(f); v.Known() {
				t = hw.Num(t.Or(0) + float64(v))
			}
		}
		return t
	}
	c.ThrottleCount = sum(s.throttle)
	c.ThrottleSec = scale(sum(s.throttleMs), 0.001)
	c.Limit = p.cpuLimit(c.Map)
	return c
}

// cpuLimit ищет настройки, которые ограничивают частоту. max_perf_pct сюда не
// входит: им на ходу управляет thermald, защищая процессор от перегрева.
func (p *linuxProbe) cpuLimit(ts []hw.Thread) string {
	const dir = "/sys/devices/system/cpu/"
	if p.read(dir+"intel_pstate/no_turbo") == "1" || p.read(dir+"cpufreq/boost") == "0" {
		if p.running("thermald") {
			// Эта служба сама выключает турбо-режим, когда компьютеру жарко.
			return "турбо-режим сейчас выключен настройкой или защитой от перегрева"
		}
		return "в настройках системы выключен турбо-режим"
	}
	switch prof := p.read("/sys/firmware/acpi/platform_profile"); prof {
	case "low-power", "quiet", "cool":
		return "включён экономичный режим «" + prof + "»"
	}
	low := len(ts) > 0
	for _, t := range ts {
		d := dir + "cpu" + strconv.Itoa(t.ID) + "/cpufreq/"
		cur, top := p.num(d+"scaling_max_freq"), p.num(d+"cpuinfo_max_freq")
		if !cur.Known() || !top.Known() || float64(cur) > float64(top)*0.98 {
			low = false
			break
		}
	}
	if low {
		return "частота процессора ограничена настройкой scaling_max_freq"
	}
	if len(ts) > 0 && p.read(dir+"cpu"+strconv.Itoa(ts[0].ID)+"/cpufreq/energy_performance_preference") == "power" {
		return "включён режим энергосбережения"
	}
	return ""
}

// running ищет работающую программу по имени.
func (p *linuxProbe) running(name string) bool {
	for _, f := range p.glob("/proc/[0-9]*/comm") {
		if p.read(f) == name {
			return true
		}
	}
	return false
}

// cpuList раскрывает запись «0-11,16».
func cpuList(s string) []int {
	var out []int
	for _, r := range strings.Split(strings.TrimSpace(s), ",") {
		a, b, ok := strings.Cut(r, "-")
		lo, err := strconv.Atoi(a)
		if err != nil {
			continue
		}
		hi := lo
		if ok {
			if hi, err = strconv.Atoi(b); err != nil {
				continue
			}
		}
		for i := lo; i <= hi && i-lo < 4096; i++ {
			out = append(out, i)
		}
	}
	return out
}

func parseKSize(s string) int64 {
	mul := int64(1)
	switch {
	case strings.HasSuffix(s, "K"):
		mul = 1 << 10
	case strings.HasSuffix(s, "M"):
		mul = 1 << 20
	case strings.HasSuffix(s, "G"):
		mul = 1 << 30
	}
	v, _ := strconv.ParseInt(strings.TrimRight(s, "KMG"), 10, 64)
	return v * mul
}

// sensors один раз находит файлы датчиков; дальше они только читаются.
func (p *linuxProbe) sensors() *linuxSensors {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.paths != nil {
		return p.paths
	}
	s := &linuxSensors{disks: map[string]bool{}, gpuFreqScale: 1}
	rank := 0
	for _, h := range p.glob("/sys/class/hwmon/hwmon*") {
		name := p.read(h + "/name")
		switch name {
		case "coretemp", "k10temp", "zenpower", "cpu_thermal", "soc_thermal", "macsmc_hwmon":
			for _, t := range p.glob(h + "/temp*_input") {
				l := p.read(strings.TrimSuffix(t, "_input") + "_label")
				r := 1
				switch {
				case strings.HasPrefix(l, "Package"), l == "Tdie":
					r = 4
				case l == "Tctl":
					r = 3
				case strings.HasSuffix(t, "temp1_input"):
					r = 2
				}
				if r > rank {
					rank, s.cpuTemp = r, t
				}
			}
		case "nvme", "drivetemp":
			if s.diskTemp == "" {
				s.diskTemp = h + "/temp1_input"
			}
		case "amdgpu", "nouveau", "xe", "i915":
			if s.gpuTemp == "" && p.exists(h+"/temp1_input") {
				s.gpuTemp = h + "/temp1_input"
			}
		}
		s.fan = append(s.fan, p.glob(h+"/fan*_input")...)
	}
	if s.cpuTemp == "" {
		for _, z := range p.glob("/sys/class/thermal/thermal_zone*") {
			switch t := p.read(z + "/type"); {
			case t == "x86_pkg_temp", t == "cpu-thermal", t == "cpu_thermal", t == "soc-thermal", t == "cpu-0-0-thermal", strings.HasPrefix(t, "cpuss"):
				s.cpuTemp = z + "/temp"
			}
			if s.cpuTemp != "" {
				break
			}
		}
	}
	s.freq = p.glob("/sys/devices/system/cpu/cpu[0-9]*/cpufreq/scaling_cur_freq")
	seen := map[string]bool{}
	for _, d := range p.glob("/sys/devices/system/cpu/cpu[0-9]*/thermal_throttle") {
		pkg := p.read(filepath.Dir(d) + "/topology/physical_package_id")
		if seen[pkg] {
			continue
		}
		seen[pkg] = true
		s.throttle = append(s.throttle, d+"/package_throttle_count")
		s.throttleMs = append(s.throttleMs, d+"/package_throttle_total_time_ms")
	}
	for _, c := range p.cards() {
		switch {
		case p.exists(c + "/gt_act_freq_mhz"):
			s.gpuFreq = c + "/gt_act_freq_mhz"
			for _, f := range []string{c + "/gt/gt0/rc6_residency_ms", c + "/power/rc6_residency_ms"} {
				if p.exists(f) {
					s.gpuRC6 = f
					break
				}
			}
		case p.exists(c + "/device/tile0/gt0/freq0/act_freq"):
			s.gpuFreq = c + "/device/tile0/gt0/freq0/act_freq"
			if f := c + "/device/tile0/gt0/gtidle/idle_residency_ms"; p.exists(f) {
				s.gpuRC6 = f
			}
		case p.exists(c + "/device/gpu_busy_percent"):
			s.gpuBusy = c + "/device/gpu_busy_percent"
			for _, f := range p.glob(c + "/device/hwmon/hwmon*/freq1_input") {
				s.gpuFreq, s.gpuFreqScale = f, 1e-6
			}
		default:
			continue
		}
		break
	}
	for _, b := range p.glob("/sys/class/power_supply/*") {
		if p.read(b+"/type") == "Battery" && p.read(b+"/scope") != "Device" {
			s.battery = b
			break
		}
	}
	for _, d := range p.blockDevices() {
		s.disks[d] = true
	}
	s.nvidia = p.exists("/proc/driver/nvidia/version")
	p.paths = s
	return s
}

func (p *linuxProbe) cards() []string {
	var out []string
	for _, c := range p.glob("/sys/class/drm/card[0-9]*") {
		if !strings.Contains(filepath.Base(c), "-") {
			out = append(out, c)
		}
	}
	return out
}

var rePCIAddr = regexp.MustCompile(`^[0-9a-f]{4,}:[0-9a-f]{2}:[0-9a-f]{2}\.[0-9a-f]$`)

func (p *linuxProbe) gpus(ctx context.Context) []hw.GPU {
	type dev struct{ dir, addr, card string }
	var devs []dev
	for _, d := range p.glob("/sys/bus/pci/devices/*") {
		if strings.HasPrefix(p.read(d+"/class"), "0x03") {
			devs = append(devs, dev{dir: d, addr: filepath.Base(d)})
		}
	}
	byAddr := map[string]string{}
	for _, c := range p.cards() {
		if t, err := os.Readlink(p.path(c + "/device")); err == nil {
			byAddr[filepath.Base(t)] = c
		} else if a := p.read(c + "/device/address"); a != "" {
			byAddr[a] = c
		}
	}
	nv := p.nvidiaSMI(ctx)
	out := []hw.GPU{}
	for i := range devs {
		d := devs[i]
		d.card = byAddr[d.addr]
		ven, did := strings.TrimPrefix(p.read(d.dir+"/vendor"), "0x"), strings.TrimPrefix(p.read(d.dir+"/device"), "0x")
		g := hw.GPU{ID: stableID("gpu", d.addr, ven, did), MaxMHz: hw.None, MHz: hw.None, TempC: hw.None, LimitC: hw.None, Load: hw.None}
		g.Link = p.cardLink(d.dir, p.read(d.dir+"/vendor"))
		if t, err := os.Readlink(p.path(d.dir + "/driver")); err == nil {
			g.Driver = filepath.Base(t)
		}
		switch ven {
		case "8086":
			g.Vendor = "Intel"
			g.Integrated = strings.HasSuffix(d.addr, "00:02.0")
		case "1002":
			g.Vendor = "AMD"
			g.Name = p.amdName(did, strings.TrimPrefix(p.read(d.dir+"/revision"), "0x"))
			if v := p.num(d.dir + "/mem_info_vram_total"); v.Known() {
				g.VRAM = int64(v)
			}
		case "10de":
			g.Vendor = "NVIDIA"
			for _, l := range strings.Split(p.read("/proc/driver/nvidia/gpus/"+d.addr+"/information"), "\n") {
				if v, ok := strings.CutPrefix(l, "Model:"); ok {
					g.Name = strings.TrimSpace(v)
				}
			}
		case "15ad", "80ee", "1234", "1af4", "1414", "1b36", "1013":
			g.Vendor = "виртуальный адаптер"
		}
		if g.Name == "" {
			g.Name = p.pciName(ctx, ven, did, d.addr)
		}
		if ven == "1002" {
			g.Integrated = reAMDIntegrated.MatchString(g.Name)
		}
		if n, ok := nv[strings.ToLower(d.addr)]; ok {
			n.ID, n.Link, n.Vendor, n.Driver = g.ID, g.Link, g.Vendor, firstNonEmpty(n.Driver, g.Driver)
			g = n
		}
		if c := d.card; c != "" {
			switch {
			case p.exists(c + "/gt_RP0_freq_mhz"):
				g.MaxMHz, g.MHz = p.num(c+"/gt_RP0_freq_mhz"), p.num(c+"/gt_act_freq_mhz")
			case p.exists(c + "/device/tile0/gt0/freq0/rp0_freq"):
				g.MaxMHz, g.MHz = p.num(c+"/device/tile0/gt0/freq0/rp0_freq"), p.num(c+"/device/tile0/gt0/freq0/act_freq")
			case p.exists(c + "/device/pp_dpm_sclk"):
				g.MaxMHz = maxDPM(p.read(c + "/device/pp_dpm_sclk"))
			}
			for _, h := range p.glob(c + "/device/hwmon/hwmon*") {
				if v := scale(p.num(h+"/temp1_input"), 0.001); v.Known() {
					g.TempC = v
				}
				if v := scale(p.num(h+"/temp1_crit"), 0.001); v.Or(0) > 40 {
					g.LimitC = v
				}
			}
			if v := p.num(c + "/device/gpu_busy_percent"); v.Known() {
				g.Load = v
			}
		}
		out = append(out, g)
	}
	// Дискретные видеокарты первыми.
	sort.SliceStable(out, func(i, j int) bool { return !out[i].Integrated && out[j].Integrated })
	return out
}

var reAMDIntegrated = regexp.MustCompile(`(?i)radeon(?:\(tm\))?\s+(?:graphics|vega\s*(?:\d|series|mobile)|rx\s+vega\s+(?:[389]|1[01])\b|\d{3}m\b|80[456]0s|r[2-7] graphics)|raphael|cezanne|renoir|lucienne|rembrandt|phoenix|barcelo|mendocino|strix|hawk point|picasso|raven|granite ridge`)

func maxDPM(s string) hw.Num {
	best := hw.None
	for _, m := range regexp.MustCompile(`(?i)(\d+)\s*mhz`).FindAllStringSubmatch(s, -1) {
		if v := posNum(m[1]); v.Known() && (!best.Known() || v > best) {
			best = v
		}
	}
	return best
}

func (p *linuxProbe) link(dir string) hw.Link {
	gen := func(s string) int {
		f, _, _ := strings.Cut(s, " ")
		v, _ := strconv.ParseFloat(f, 64)
		switch {
		case v >= 128:
			return 7
		case v >= 64:
			return 6
		case v >= 32:
			return 5
		case v >= 16:
			return 4
		case v >= 8:
			return 3
		case v >= 5:
			return 2
		case v >= 2.5:
			return 1
		}
		return 0
	}
	w := func(s string) int { v, _ := strconv.Atoi(p.read(dir + s)); return v }
	l := hw.Link{Gen: gen(p.read(dir + "/current_link_speed")), Width: w("/current_link_width"), MaxGen: gen(p.read(dir + "/max_link_speed")), MaxWidth: w("/max_link_width")}
	if l.Width > 64 || l.MaxWidth > 64 { // 255 — «не применимо» у встроенных устройств
		return hw.Link{}
	}
	return l
}

// cardLink читает соединение видеокарты с платой. У Radeon и Arc видеоядро
// стоит за мостом внутри самой карты, и его собственное соединение ничего не
// говорит о разъёме: нужен верхний порт этого моста.
func (p *linuxProbe) cardLink(dir, vendor string) hw.Link {
	t, err := os.Readlink(p.path(dir))
	if err != nil {
		return p.link(dir)
	}
	at := filepath.Join(filepath.Dir(dir), t)
	for range 2 {
		up := filepath.Dir(at)
		// Порт самого процессора к карте не относится, даже если изготовитель
		// у них один.
		if strings.HasPrefix(filepath.Base(filepath.Dir(up)), "pci") || p.read(up+"/vendor") != vendor {
			break
		}
		at = up
	}
	return p.link(at)
}

func (p *linuxProbe) amdName(did, rev string) string {
	for _, l := range strings.Split(p.read("/usr/share/libdrm/amdgpu.ids"), "\n") {
		f := strings.SplitN(l, ",", 3)
		if len(f) == 3 && strings.EqualFold(strings.TrimSpace(f[0]), did) && strings.EqualFold(strings.TrimSpace(f[1]), rev) {
			return strings.TrimSpace(f[2])
		}
	}
	return ""
}

func (p *linuxProbe) pciName(ctx context.Context, ven, did, addr string) string {
	for _, f := range []string{"/usr/share/hwdata/pci.ids", "/usr/share/misc/pci.ids", "/usr/share/pci.ids"} {
		if n := pciLookup(p.read(f), ven, did); n != "" {
			return n
		}
	}
	if b, err := p.run(ctx, "lspci", "-s", addr, "-vmm"); err == nil {
		v, d := "", ""
		for _, l := range strings.Split(string(b), "\n") {
			if s, ok := strings.CutPrefix(l, "Vendor:"); ok {
				v = strings.TrimSpace(s)
			}
			if s, ok := strings.CutPrefix(l, "Device:"); ok {
				d = strings.TrimSpace(s)
			}
		}
		if d != "" {
			return strings.TrimSpace(v + " " + d)
		}
	}
	return "PCI " + ven + ":" + did
}

// pciLookup ищет имя устройства в базе pci.ids.
func pciLookup(db, ven, did string) string {
	in, vname := false, ""
	for len(db) > 0 {
		var l string
		l, db, _ = strings.Cut(db, "\n")
		switch {
		case l == "" || l[0] == '#':
		case l[0] != '\t':
			if in {
				return ""
			}
			if len(l) > 6 && strings.EqualFold(l[:4], ven) {
				in, vname = true, strings.TrimSpace(l[4:])
			}
		case in && len(l) > 6 && l[1] != '\t' && strings.EqualFold(l[1:5], did):
			return vname + " " + strings.TrimSpace(l[5:])
		}
	}
	return ""
}

// nvidiaSMI опрашивает фирменный драйвер NVIDIA, если он установлен.
func (p *linuxProbe) nvidiaSMI(ctx context.Context) map[string]hw.GPU {
	if !p.exists("/proc/driver/nvidia/version") {
		return nil
	}
	return queryNvidiaSMI(ctx, p.run)
}

// nvidiaAwake сообщает, работает ли карта. Спящую опрашивать нельзя: запрос
// её разбудит, и ноутбук потеряет часы работы от батареи.
func (p *linuxProbe) nvidiaAwake() bool {
	for _, d := range p.glob("/sys/bus/pci/devices/*") {
		if p.read(d+"/vendor") == "0x10de" && strings.HasPrefix(p.read(d+"/class"), "0x03") && p.read(d+"/power/runtime_status") != "suspended" {
			return true
		}
	}
	return false
}

const nvidiaFields = "pci.bus_id,name,driver_version,memory.total,clocks.max.graphics,clocks.current.graphics,temperature.gpu,utilization.gpu"

func queryNvidiaSMI(ctx context.Context, run Runner) map[string]hw.GPU {
	b, err := run(ctx, "nvidia-smi", "--query-gpu="+nvidiaFields, "--format=csv,noheader,nounits")
	if err != nil {
		return nil
	}
	return parseNvidiaSMI(string(b))
}

func parseNvidiaSMI(s string) map[string]hw.GPU {
	out := map[string]hw.GPU{}
	for _, l := range strings.Split(s, "\n") {
		f := strings.Split(l, ",")
		if len(f) < 8 {
			continue
		}
		for i := range f {
			f[i] = strings.TrimSpace(f[i])
		}
		// 00000000:01:00.0 → 0000:01:00.0
		addr := strings.ToLower(f[0])
		if len(addr) > 12 {
			addr = addr[len(addr)-12:]
		}
		mem, _ := strconv.ParseFloat(f[3], 64)
		out[addr] = hw.GPU{Name: f[1], Vendor: "NVIDIA", Driver: "nvidia " + f[2], VRAM: int64(mem) << 20,
			MaxMHz: posNum(f[4]), MHz: posNum(f[5]), TempC: posNum(f[6]), Load: anyNum(f[7]), LimitC: hw.None}
	}
	return out
}

func (p *linuxProbe) ram(inv *hw.Inventory) hw.RAM {
	r := hw.RAM{RatedMTs: hw.None, ActualMTs: hw.None, ECCErrors: hw.None, ECCUncorr: hw.None, Modules: []hw.Module{}}
	total, _ := memInfo(p.read("/proc/meminfo"))
	r.Total = total
	if m, slots := udevMemory(p.read("/run/udev/data/+dmi:id")); len(m) > 0 {
		r.Modules, r.SlotsTotal = m, slots
	} else if b, err := os.ReadFile(p.path("/sys/firmware/dmi/tables/DMI")); err == nil {
		t := parseSMBIOS(b)
		r.Modules, r.SlotsTotal = t.modules, t.slots
	}
	if len(r.Modules) == 0 {
		inv.Gaps = append(inv.Gaps, hw.Gap{What: "Тип и скорость памяти", Why: "Система не отдаёт таблицу модулей без прав root", Fix: "Посмотреть их можно в терминале: sudo kuznya scan"})
	}
	summarizeRAM(&r)
	for _, d := range p.glob("/sys/devices/system/edac/mc/mc[0-9]*") {
		if v := p.num(d + "/ce_count"); v.Known() {
			r.ECCErrors = hw.Num(r.ECCErrors.Or(0) + float64(v))
		}
		if v := p.num(d + "/ue_count"); v.Known() {
			r.ECCUncorr = hw.Num(r.ECCUncorr.Or(0) + float64(v))
		}
	}
	return r
}

// memInfo возвращает общий и доступный объём памяти в байтах.
func memInfo(s string) (total, avail int64) {
	for _, l := range strings.Split(s, "\n") {
		k, v, ok := strings.Cut(l, ":")
		if !ok {
			continue
		}
		f := strings.Fields(v)
		if len(f) == 0 {
			continue
		}
		n, _ := strconv.ParseInt(f[0], 10, 64)
		switch k {
		case "MemTotal":
			total = n << 10
		case "MemAvailable":
			avail = n << 10
		}
	}
	return
}

var reSkipBlock = regexp.MustCompile(`^(?:loop|ram|zram|dm-|md|sr|fd|nbd|drbd|rbd|zd)\d*`)

func (p *linuxProbe) blockDevices() []string {
	var out []string
	for _, b := range p.glob("/sys/block/*") {
		n := filepath.Base(b)
		if reSkipBlock.MatchString(n) || strings.Contains(n, "boot") || strings.Contains(n, "rpmb") {
			continue
		}
		if p.num("/sys/block/"+n+"/size").Or(0) == 0 {
			continue
		}
		out = append(out, n)
	}
	return out
}

func (p *linuxProbe) disks(ctx context.Context, inv *hw.Inventory) []hw.Disk {
	var ud udisksObjects
	if b, err := p.run(ctx, "busctl", "--json=short", "--timeout=8", "call", "org.freedesktop.UDisks2", "/org/freedesktop/UDisks2", "org.freedesktop.DBus.ObjectManager", "GetManagedObjects"); err == nil {
		ud, _ = parseManagedObjects(b)
	}
	mounts := p.mounts()
	out := []hw.Disk{}
	blind, partial := false, false
	for _, n := range p.blockDevices() {
		dir := "/sys/block/" + n
		d := hw.Disk{Device: "/dev/" + n, Size: int64(p.num(dir+"/size").Or(0)) * 512, Smart: hw.NoSmart(), Mounts: []hw.Mount{}}
		d.Model = strings.TrimSpace(firstNonEmpty(p.read(dir+"/device/model"), p.read(dir+"/device/name"), n))
		serial := firstNonEmpty(p.read(dir+"/device/serial"), p.read(dir+"/device/cid"), p.read(dir+"/device/wwid"), p.read(dir+"/wwid"))
		d.ID = stableID("disk", d.Model, serial, strconv.FormatInt(d.Size, 10))
		real, _ := filepath.EvalSymlinks(p.path(dir))
		switch {
		case strings.HasPrefix(n, "nvme"):
			d.Kind, d.Bus = hw.NVMe, "NVMe"
			d.Link = p.link(dir + "/device/device")
		case strings.HasPrefix(n, "mmcblk"):
			d.Kind, d.Bus = hw.Flash, "eMMC/SD"
			d.Smart = p.emmcHealth(dir + "/device")
		case strings.Contains(real, "/usb"):
			d.Kind, d.Bus = hw.Flash, "USB"
			if p.read(dir+"/removable") == "0" {
				d.Kind = hw.SATASSD
				// Единица стоит и у тех, о ком ядру ничего не известно.
				if p.read(dir+"/queue/rotational") == "1" {
					d.Kind = hw.Drive
				}
			}
		case strings.HasPrefix(n, "vd") || strings.HasPrefix(n, "xvd"):
			d.Kind, d.Bus = hw.SATASSD, "виртуальный"
		default:
			d.Kind, d.Bus = hw.SATASSD, "SATA"
			if p.read(dir+"/queue/rotational") == "1" {
				d.Kind = hw.HDD
			}
			// …/ata1/host0/target0:0:0/0:0:0:0/block/sda: скорость канала записана
			// у порта ata1.
			if m := reATAPort.FindString(real); m != "" {
				for _, f := range glob(m + "link*/ata_link/link*/sata_spd") {
					b, _ := os.ReadFile(f)
					d.Link.SATA = max(d.Link.SATA, posNum(strings.Fields(string(b) + " 0")[0]).Or(0))
				}
			}
		}
		// Пустой слот картридера и съёмный носитель — не комплектующие.
		if p.read(dir+"/removable") == "1" && d.Kind == hw.Flash {
			continue
		}
		for _, m := range mounts[n] {
			if m.Path == "/" {
				d.System = true
			}
			d.Mounts = append(d.Mounts, m)
		}
		// Карта памяти, с которой система не загружена, — тоже съёмный носитель.
		if p.read(dir+"/device/type") == "SD" && !d.System {
			continue
		}
		if d.Kind != hw.Flash {
			p.smart(ctx, &d, ud, n)
		}
		if d.Kind == hw.Drive && d.RPM > 0 {
			d.Kind = hw.HDD
		}
		if d.Kind == hw.NVMe {
			p.nvmeTemps(&d, n)
		}
		switch {
		case d.Kind == hw.Flash || d.Bus == "USB" || d.Bus == "виртуальный":
		case !d.Smart.Available:
			blind = true
		case d.Kind == hw.SATASSD && !d.Smart.LifeLeft.Known() && d.Smart.Source == "UDisks2":
			partial = true
		}
		out = append(out, d)
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].System && !out[j].System })
	if blind {
		inv.Gaps = append(inv.Gaps, hw.Gap{What: "Самодиагностика накопителя (SMART)", Why: "Служба UDisks2 не ответила, а smartctl требует прав root", Fix: "Установите udisks2 или посмотрите в терминале: sudo kuznya scan"})
	}
	if partial {
		inv.Gaps = append(inv.Gaps, hw.Gap{What: "Остаток ресурса SSD", Why: "Служба UDisks2 передаёт не все показатели накопителя, а smartctl требует прав root", Fix: "Установите smartmontools и посмотрите в терминале: sudo kuznya scan"})
	}
	return out
}

var reATAPort = regexp.MustCompile(`^.*/ata\d+/`)

// emmcHealth читает износ встроенной памяти eMMC. Прошивка округляет его до
// десятков процентов: 1 — израсходовано до 10 %, 11 — ресурс кончился.
func (p *linuxProbe) emmcHealth(dir string) hw.Smart {
	s, used := hw.NoSmart(), int64(0)
	for _, f := range strings.Fields(p.read(dir + "/life_time")) {
		if v, err := strconv.ParseInt(f, 0, 64); err == nil {
			used = max(used, v)
		}
	}
	if used < 1 || used > 11 {
		return s
	}
	s.Available, s.Source, s.LifeLeft = true, "регистры eMMC", hw.Num(110-10*used)
	switch v, _ := strconv.ParseInt(p.read(dir+"/pre_eol_info"), 0, 64); v {
	case 2:
		s.Warning = "израсходовано 80 % запасных блоков"
	case 3:
		s.Warning, s.Failing = "запасные блоки почти закончились", true
	}
	return s
}

func (p *linuxProbe) nvmeTemps(d *hw.Disk, block string) {
	ctrl := regexp.MustCompile(`n\d+$`).ReplaceAllString(block, "")
	for _, pat := range []string{"/sys/block/" + block + "/device/hwmon*", "/sys/class/nvme/" + ctrl + "/hwmon*", "/sys/block/" + block + "/device/device/hwmon/hwmon*"} {
		for _, h := range p.glob(pat) {
			if v := scale(p.num(h+"/temp1_input"), 0.001); v.Known() {
				d.Smart.TempC = v
			}
			if v := scale(p.num(h+"/temp1_max"), 0.001); v.Or(0) > 30 && !d.Smart.WarnC.Known() {
				d.Smart.WarnC = v
			}
			if v := scale(p.num(h+"/temp1_crit"), 0.001); v.Or(0) > 30 && !d.Smart.CritC.Known() {
				d.Smart.CritC = v
			}
		}
	}
}

// smart получает самодиагностику: сначала через UDisks2 (без root), затем
// через smartctl.
func (p *linuxProbe) smart(ctx context.Context, d *hw.Disk, ud udisksObjects, block string) {
	drive := ""
	if o, ok := ud["/org/freedesktop/UDisks2/block_devices/"+block]; ok {
		drive = o["org.freedesktop.UDisks2.Block"]["Drive"].str()
	}
	if o, ok := ud[drive]; ok && drive != "/" {
		if dp := o["org.freedesktop.UDisks2.Drive"]; dp != nil {
			if r := dp["RotationRate"].num(); r.Or(0) > 0 {
				d.RPM = int(r)
				if d.Kind == hw.Drive {
					d.Kind = hw.HDD
				}
			}
		}
		call := func(iface string) ([]byte, error) {
			return p.run(ctx, "busctl", "--json=short", "--timeout=8", "call", "org.freedesktop.UDisks2", drive, iface, "SmartGetAttributes", "a{sv}", "0")
		}
		if c, ok := o["org.freedesktop.UDisks2.NVMe.Controller"]; ok {
			if b, err := call("org.freedesktop.UDisks2.NVMe.Controller"); err == nil {
				if s, ok := parseUDisksNVMe(b); ok {
					s.Hours = c["SmartPowerOnHours"].num()
					if t := c["SmartTemperature"].num(); t.Or(0) > 200 {
						s.TempC = t - 273
					}
					var warn []string
					_ = json.Unmarshal(c["SmartCriticalWarning"].Data, &warn)
					bits := map[string]byte{"spare": 1, "temperature": 2, "degraded": 4, "readonly": 8, "volatile_mem": 16}
					var w byte
					for _, x := range warn {
						w |= bits[x]
					}
					nvmeWarning(&s, w)
					d.Smart = s
				}
			}
		}
		if a, ok := o["org.freedesktop.UDisks2.Drive.Ata"]; ok && !d.Smart.Available && a["SmartSupported"].bool() {
			if b, err := call("org.freedesktop.UDisks2.Drive.Ata"); err == nil {
				if s, ok := parseUDisksATA(b, d.Kind != hw.HDD); ok {
					if h := a["SmartPowerOnSeconds"].num(); h.Or(0) > 0 {
						s.Hours = hw.Num(math.Round(float64(h) / 3600))
					}
					if t := a["SmartTemperature"].num(); t.Or(0) > 200 {
						s.TempC = t - 273.15
					}
					if a["SmartFailing"].bool() {
						s.Failing = true
						s.Warning = firstNonEmpty(s.Warning, "накопитель сообщает о скором отказе")
					}
					d.Smart = s
				}
			}
		}
	}
	// Сырые значения SMART служба передаёт не все, а часть SSD хранит остаток
	// ресурса именно в них.
	if d.Smart.Available && (d.Kind != hw.SATASSD || d.Smart.LifeLeft.Known()) {
		return
	}
	if b, err := p.run(ctx, "smartctl", "-j", "-a", d.Device); err == nil {
		if s, rpm, ok := parseSmartctl(b); ok {
			d.Smart = s
			if rpm > 0 {
				d.RPM = rpm
			}
		}
	}
}

// mounts сопоставляет физическим дискам их смонтированные разделы, проходя
// сквозь LVM, шифрование и RAID.
// mounts раскладывает точки подключения по дискам. Одно и то же место бывает
// подключено не раз: подтома btrfs для / и /home, контейнеры, bind. Такие
// точки остаются в списке с пометкой Same: по ним видно, где лежит каталог, но
// их объём второй раз не считается.
func (p *linuxProbe) mounts() map[string][]hw.Mount {
	out := map[string][]hw.Mount{}
	first := map[string]int{} // диск и раздел → номер главной точки
	for _, l := range strings.Split(p.read("/proc/self/mountinfo"), "\n") {
		left, right, ok := strings.Cut(l, " - ")
		if !ok {
			continue
		}
		lf, rf := strings.Fields(left), strings.Fields(right)
		if len(lf) < 5 || len(rf) < 2 || !strings.HasPrefix(rf[1], "/dev/") {
			continue
		}
		path, src := unescapeMount(lf[4]), unescapeMount(rf[1])
		if rf[0] == "squashfs" || strings.HasPrefix(path, "/snap/") || strings.HasPrefix(path, "/var/lib/docker") || strings.HasPrefix(path, "/var/snap") {
			continue
		}
		if t, err := filepath.EvalSymlinks(p.path(src)); err == nil {
			if r, err := filepath.Rel(p.root, t); err == nil {
				src = "/" + r
			}
		}
		// Корень, который смонтировало само ядро, назван /dev/root. Настоящее
		// имя раздела находится по его номеру.
		if !p.exists("/sys/class/block/" + filepath.Base(src)) {
			if t, err := os.Readlink(p.path("/sys/dev/block/" + lf[2])); err == nil {
				src = "/dev/" + filepath.Base(t)
			}
		}
		for _, disk := range p.parents(filepath.Base(src), 0) {
			m := hw.Mount{Path: path, FS: rf[0]}
			if t, f, ok := p.statfs(path); ok {
				m.Total, m.Free = t, f
			}
			k := disk + "|" + src
			if i, seen := first[k]; !seen {
				first[k] = len(out[disk])
			} else if path == "/" { // главная точка раздела — корень
				out[disk][i].Same, first[k] = true, len(out[disk])
			} else {
				m.Same = true
			}
			out[disk] = append(out[disk], m)
		}
	}
	return out
}

func (p *linuxProbe) parents(dev string, depth int) []string {
	if depth > 6 || dev == "" {
		return nil
	}
	if s := p.glob("/sys/class/block/" + dev + "/slaves/*"); len(s) > 0 {
		var out []string
		for _, x := range s {
			out = append(out, p.parents(filepath.Base(x), depth+1)...)
		}
		return out
	}
	if p.exists("/sys/block/" + dev) {
		return []string{dev}
	}
	// Раздел лежит внутри каталога своего диска.
	for _, b := range p.glob("/sys/block/*/" + dev) {
		return []string{filepath.Base(filepath.Dir(b))}
	}
	return nil
}

func unescapeMount(s string) string {
	return strings.NewReplacer(`\040`, " ", `\011`, "\t", `\012`, "\n", `\134`, `\`).Replace(s)
}

// plugged сообщает, подключено ли внешнее питание. Статус батареи для этого
// не годится: под полной нагрузкой она разряжается, помогая слабой зарядке.
func (p *linuxProbe) plugged() bool {
	for _, d := range p.glob("/sys/class/power_supply/*") {
		if t := p.read(d + "/type"); (t == "Mains" || t == "USB" || t == "Wireless") && p.read(d+"/scope") != "Device" && p.read(d+"/online") == "1" {
			return true
		}
	}
	return false
}

func (p *linuxProbe) batteries() []hw.Battery {
	out := []hw.Battery{}
	plugged := p.plugged()
	for _, b := range p.glob("/sys/class/power_supply/*") {
		if p.read(b+"/type") != "Battery" || p.read(b+"/scope") == "Device" {
			continue
		}
		x := hw.Battery{Name: cleanDMI(p.read(b + "/model_name")), Maker: cleanDMI(p.read(b + "/manufacturer")), Chemistry: p.read(b + "/technology"),
			DesignWh: hw.None, FullWh: hw.None, NowWh: hw.None, Cycles: posNum(p.read(b + "/cycle_count")), RatedCyc: hw.None,
			Percent: p.num(b + "/capacity"), PowerW: hw.None, VoltageV: scale(p.num(b+"/voltage_now"), 1e-6), TempC: scale(p.num(b+"/temp"), 0.1), LimitPct: hw.None}
		x.ID, x.Plugged = stableID("bat", x.Maker, x.Name, p.read(b+"/serial_number")), plugged
		volt := p.num(b + "/voltage_min_design")
		if !volt.Known() || volt == 0 {
			volt = p.num(b + "/voltage_now")
		}
		wh := func(energy, charge string) hw.Num {
			if v := p.num(b + "/" + energy); v.Or(0) > 0 {
				return v / 1e6
			}
			if v := p.num(b + "/" + charge); v.Or(0) > 0 && volt.Known() {
				return hw.Num(float64(v) * float64(volt) / 1e12)
			}
			return hw.None
		}
		x.DesignWh, x.FullWh, x.NowWh = wh("energy_full_design", "charge_full_design"), wh("energy_full", "charge_full"), wh("energy_now", "charge_now")
		x.PowerW = wh("power_now", "current_now")
		if x.PowerW.Known() {
			x.PowerW = hw.Num(math.Abs(float64(x.PowerW)))
		}
		switch strings.ToLower(p.read(b + "/status")) {
		case "charging":
			x.State = "charging"
		case "discharging":
			x.State = "discharging"
		case "full":
			x.State = "full"
		default:
			x.State = "idle"
		}
		if v := p.num(b + "/charge_control_end_threshold"); v.Or(100) < 100 && v > 0 {
			x.LimitPct = v
		}
		if x.Name == "" {
			x.Name = filepath.Base(b)
		}
		if !x.DesignWh.Known() && !x.FullWh.Known() {
			continue
		}
		out = append(out, x)
	}
	return out
}

func (p *linuxProbe) Sample(ctx context.Context) hw.Sample {
	now := time.Now()
	s := hw.EmptySample(now)
	x := p.sensors()
	p.mu.Lock()
	defer p.mu.Unlock()
	cur := linuxCounters{at: now, rc6: math.NaN()}
	line, _, _ := strings.Cut(p.read("/proc/stat"), "\n")
	f := strings.Fields(line)
	for i := 1; i < len(f) && i <= 8; i++ {
		v, _ := strconv.ParseUint(f[i], 10, 64)
		cur.total += v
		if i != 4 && i != 5 { // idle и iowait
			cur.busy += v
		}
	}
	dt := now.Sub(p.prev.at).Seconds()
	first := p.prev.at.IsZero()
	if !first && cur.total > p.prev.total {
		s.CPULoad = hw.Num(100 * float64(cur.busy-p.prev.busy) / float64(cur.total-p.prev.total))
	}
	for _, q := range x.freq {
		if v := p.num(q); v.Known() && (!s.CPUMHz.Known() || v/1000 > s.CPUMHz) {
			s.CPUMHz = v / 1000
		}
	}
	if x.cpuTemp != "" {
		s.CPUTempC = scale(p.num(x.cpuTemp), 0.001)
	}
	if x.diskTemp != "" {
		s.DiskTempC = scale(p.num(x.diskTemp), 0.001)
	}
	if x.gpuFreq != "" {
		s.GPUMHz = scale(p.num(x.gpuFreq), x.gpuFreqScale)
	}
	if x.gpuTemp != "" {
		s.GPUTempC = scale(p.num(x.gpuTemp), 0.001)
	}
	if x.gpuBusy != "" {
		s.GPULoad = p.num(x.gpuBusy)
	} else if x.gpuRC6 != "" {
		// Время в режиме сна RC6 — это время простоя видеоядра.
		if v := p.num(x.gpuRC6); v.Known() {
			cur.rc6 = float64(v)
			if !first && !math.IsNaN(p.prev.rc6) && dt > 0.2 {
				s.GPULoad = hw.Num(min(max(100*(1-(cur.rc6-p.prev.rc6)/(dt*1000)), 0), 100))
			}
		}
	}
	if x.nvidia && p.nvidiaAwake() {
		for _, g := range queryNvidiaSMI(ctx, p.run) {
			s.GPULoad, s.GPUMHz, s.GPUTempC = g.Load, g.MHz, g.TempC
			break
		}
	}
	if t, a := memInfo(p.read("/proc/meminfo")); t > 0 {
		s.RAMUsed = hw.Num(100 * float64(t-a) / float64(t))
	}
	for _, l := range strings.Split(p.read("/proc/diskstats"), "\n") {
		f := strings.Fields(l)
		if len(f) < 10 || !x.disks[f[2]] {
			continue
		}
		r, _ := strconv.ParseFloat(f[5], 64)
		w, _ := strconv.ParseFloat(f[9], 64)
		cur.sectorsR += r
		cur.sectorsW += w
	}
	if !first && dt > 0 {
		s.DiskRead = hw.Num(max(cur.sectorsR-p.prev.sectorsR, 0) * 512 / dt)
		s.DiskWrite = hw.Num(max(cur.sectorsW-p.prev.sectorsW, 0) * 512 / dt)
	}
	for _, q := range x.fan {
		if v := p.num(q); v.Known() && (!s.FanRPM.Known() || v > s.FanRPM) {
			s.FanRPM = v
		}
	}
	for _, q := range x.throttle {
		if v := p.num(q); v.Known() {
			s.Throttles = hw.Num(s.Throttles.Or(0) + float64(v))
		}
	}
	if x.battery != "" {
		s.Battery = p.num(x.battery + "/capacity")
		if strings.EqualFold(p.read(x.battery+"/status"), "discharging") {
			s.OnBattery = !p.plugged()
			if v := p.num(x.battery + "/power_now"); v.Known() {
				s.PowerW = v / 1e6
			} else if i, u := p.num(x.battery+"/current_now"), p.num(x.battery+"/voltage_now"); i.Known() && u.Known() {
				s.PowerW = hw.Num(math.Abs(float64(i)) * float64(u) / 1e12)
			}
		}
	}
	p.prev = cur
	return s
}

func (p *linuxProbe) Sessions(ctx context.Context) ([]hw.Session, error) {
	now := time.Now()
	b, err := p.run(ctx, "journalctl", "--list-boots", "-o", "json", "--no-pager")
	if err == nil {
		if evs := parseBoots(b); len(evs) > 0 {
			if b, err := p.run(ctx, "journalctl", "--no-pager", "-o", "json", "--output-fields=MESSAGE", "--grep=PM: suspend (entry|exit)", "_TRANSPORT=kernel"); err == nil {
				evs = append(evs, parseSuspends(b)...)
			} else if ctx.Err() != nil { // без записей о сне весь сон сошёл бы за работу
				return nil, fmt.Errorf("система слишком долго читает журнал")
			}
			return buildSessions(evs, now), nil
		}
	}
	b, err = p.run(ctx, "last", "-x", "-F", "reboot", "shutdown")
	if err != nil {
		return nil, fmt.Errorf("журналы включений недоступны: %w", err)
	}
	return buildSessions(parseLast(string(b), now), now), nil
}
