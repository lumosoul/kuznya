// Package demo описывает вымышленные компьютеры. На них проверяется то, чего
// нет на компьютере разработчика: видеокарты, планки памяти, жёсткие диски,
// старые и очень мощные машины. В саму программу пакет не входит.
package demo

import (
	"context"
	"fmt"
	"math"
	"sort"
	"time"

	"kuznya/internal/hw"
	"kuznya/internal/journal"
	"kuznya/internal/trial"
)

// Machine — вымышленный компьютер. Он же источник показаний для программы.
type Machine struct {
	Inv    hw.Inventory
	Trials []trial.Result
	Load   float64 // средняя загрузка, %
	Hot    float64 // температура процессора под этой загрузкой
	on     []hw.Session
}

// Names перечисляет компьютеры.
func Names() []string {
	var out []string
	for n := range machines {
		out = append(out, n)
	}
	sort.Strings(out)
	return out
}

// New собирает компьютер по имени.
func New(name string) (*Machine, error) {
	f, ok := machines[name]
	if !ok {
		return nil, fmt.Errorf("нет компьютера %q, есть %v", name, Names())
	}
	m := f()
	now := time.Now()
	day := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
	for d := 45; d >= 0; d-- {
		start := day.AddDate(0, 0, -d)
		if wd := start.Weekday(); d > 0 && wd == time.Saturday && d%2 == 0 {
			continue
		}
		from, to := start.Add(time.Duration(8+d%3)*time.Hour), start.Add(time.Duration(17+d%5)*time.Hour)
		if to.After(now) {
			to = now
		}
		if from.Before(to) {
			m.on = append(m.on, hw.Session{Start: from, End: to, Crash: d == 11})
		}
	}
	m.Inv.Machine.BootTime = now.Add(-3 * time.Hour)
	if m.Inv.Gaps == nil {
		m.Inv.Gaps = []hw.Gap{}
	}
	for i := range m.Trials {
		t := &m.Trials[i]
		t.ID, t.Time, t.Status = fmt.Sprintf("проба-%d", i), now.Add(-time.Duration(len(m.Trials)-i)*26*time.Hour), trial.Done
	}
	return m, nil
}

// Fill записывает в журнал прошлое компьютера: испытания, часы работы за месяц
// и износ за это время.
func (m *Machine) Fill(st *journal.Store) error {
	for _, t := range m.Trials {
		if err := st.AddTrial(t); err != nil {
			return err
		}
	}
	for d := 40; d > 0; d -= 2 {
		inv := m.Inv
		inv.Disks = append([]hw.Disk{}, inv.Disks...)
		inv.Batteries = append([]hw.Battery{}, inv.Batteries...)
		for i := range inv.Disks {
			inv.Disks[i].Smart.Written -= hw.Num(float64(d) * 2.4e10)
		}
		for i := range inv.Batteries {
			inv.Batteries[i].FullWh += hw.Num(float64(d) * 0.02)
		}
		if err := st.Snapshot(inv, time.Now().AddDate(0, 0, -d)); err != nil {
			return err
		}
	}
	for _, s := range m.on {
		if time.Since(s.Start) > 31*24*time.Hour {
			continue
		}
		for t := s.Start; t.Before(s.End); t = t.Add(15 * time.Second) {
			x := m.at(t)
			if err := st.Observe(x); err != nil {
				return err
			}
		}
	}
	return st.Flush()
}

func (m *Machine) Inventory(context.Context) (hw.Inventory, error) { return m.Inv, nil }
func (m *Machine) Sessions(context.Context) ([]hw.Session, error)  { return m.on, nil }

func (m *Machine) Sample(context.Context) hw.Sample { return m.at(time.Now()) }

// at возвращает показания датчиков в момент t.
func (m *Machine) at(t time.Time) hw.Sample {
	s := hw.EmptySample(t)
	wave := math.Sin(float64(t.UnixMilli()) / 4000)
	s.CPULoad, s.RAMUsed = hw.Num(m.Load*(1+wave*.4)), 46
	if m.Hot > 0 {
		s.CPUTempC = hw.Num(m.Hot + wave*3)
	}
	s.CPUMHz = m.Inv.CPU.BaseMHz
	if g := m.Inv.GPUs; len(g) > 0 {
		s.GPULoad, s.GPUMHz, s.GPUTempC = hw.Num(12+wave*6), g[0].MHz, g[0].TempC
	}
	if d := m.Inv.Disks; len(d) > 0 {
		s.DiskTempC = d[0].Smart.TempC
	}
	return s
}

func smart(life, hours, written float64) hw.Smart {
	s := hw.NoSmart()
	s.Available, s.Source, s.LifeLeft, s.Hours, s.Written, s.TempC = true, "SMART", hw.Num(life), hw.Num(hours), hw.Num(written), 41
	s.Spare, s.SpareThreshold, s.MediaErrors, s.PowerCycles, s.UnsafeShutdowns = 100, 10, 0, hw.Num(hours/7), 3
	return s
}

func hdd(hours float64) hw.Smart {
	s := hw.NoSmart()
	s.Available, s.Source, s.Hours, s.PowerCycles, s.TempC, s.Reallocated, s.Pending, s.Uncorrectable = true, "SMART", hw.Num(hours), hw.Num(hours/9), 38, 0, 0, 0
	return s
}

func cpu(name, vendor string, cores, threads int, base, boost, tj float64) hw.CPU {
	return hw.CPU{Name: name, Vendor: vendor, Sockets: 1, Cores: cores, Threads: threads, BaseMHz: hw.Num(base), BoostMHz: hw.Num(boost), ClockSrc: "система", TjMax: hw.Num(tj), TempC: hw.None, ThrottleCount: hw.None, ThrottleSec: hw.None}
}

func gpu(id, name, vendor string, maxMHz, limit float64, vram int64) hw.GPU {
	return hw.GPU{ID: id, Name: name, Vendor: vendor, VRAM: vram, MaxMHz: hw.Num(maxMHz), MHz: hw.Num(maxMHz * .4), TempC: 47, LimitC: hw.Num(limit), Load: hw.None}
}

func ram(total int64, kind string, mts float64, bus, sticks int, form, maker, part string) hw.RAM {
	r := hw.RAM{Total: total, Type: kind, RatedMTs: hw.Num(mts), ActualMTs: hw.Num(mts), BusBits: bus, BusSure: true, ECCErrors: hw.None, ECCUncorr: hw.None}
	for i := range sticks {
		r.Modules = append(r.Modules, hw.Module{Slot: fmt.Sprintf("DIMM %d", i+1), Size: total / int64(sticks), Type: kind, Form: form, RatedMTs: hw.Num(mts), ActualMTs: hw.Num(mts), Maker: maker, Part: part})
	}
	return r
}

func battery(name, maker string, design, full, cycles float64) hw.Battery {
	return hw.Battery{ID: "bat", Name: name, Maker: maker, Chemistry: "Li-ion", DesignWh: hw.Num(design), FullWh: hw.Num(full), NowWh: hw.Num(full * .7), Cycles: hw.Num(cycles), RatedCyc: 1000, Percent: 70, State: "discharging", PowerW: 11.4, VoltageV: 11.4, TempC: hw.None, LimitPct: hw.None}
}

func tCPU(peak, hold, base, temp, score float64, errs int) trial.Result {
	return trial.Result{Kind: trial.CPU, Seconds: 62, Noise: 1, StartTemp: 44, MaxCPUTempC: hw.Num(temp + 2), MaxGPUTempC: hw.None, MaxDiskTempC: hw.None, MaxFanRPM: 1800, Throttles: 0,
		CPU: &trial.CPUResult{PeakMHz: hw.Num(peak), StartMHz: hw.Num(peak * .95), SustainedMHz: hw.Num(hold), BaseMHz: hw.Num(base), FastMHz: hw.None, EffMHz: hw.None, HoldTempC: hw.Num(temp), Render: score / 12.65, Crypto: score / 6, Score: score, Errors: errs, Share: 1}, Track: track(peak, hold, temp)}
}

func tGPU(id string, peak, hold, temp, rate float64, bad int) trial.Result {
	return trial.Result{Kind: trial.GPU, Target: id, Seconds: 47, Noise: 2, StartTemp: 40, MaxCPUTempC: 60, MaxGPUTempC: hw.Num(temp + 1), MaxDiskTempC: hw.None, MaxFanRPM: hw.None, Throttles: hw.None,
		GPU: &trial.GPUResult{PeakMHz: hw.Num(peak), SustainedMHz: hw.Num(hold), StartRate: rate * 1.1, EndRate: rate, Frames: 5000, Artifacts: bad, Score: rate * .123, TempC: hw.Num(temp), CPUTempC: 60, Load: 99}}
}

func tRAM(read, write, lat float64, errs int64) trial.Result {
	return trial.Result{Kind: trial.RAM, Seconds: 37, Noise: 1, StartTemp: 40, MaxCPUTempC: 62, MaxGPUTempC: hw.None, MaxDiskTempC: hw.None, MaxFanRPM: hw.None, Throttles: hw.None,
		RAM: &trial.RAMResult{ReadGBs: hw.Num(read), WriteGBs: hw.Num(write), LatencyNs: hw.Num(lat), Checked: 24 << 30, Passes: 6, Errors: errs}}
}

func tDisk(id string, read, write, rand, us float64, bad int) trial.Result {
	return trial.Result{Kind: trial.Disk, Target: id, Seconds: 18, Noise: 1, StartTemp: 40, MaxCPUTempC: 50, MaxGPUTempC: hw.None, MaxDiskTempC: 49, MaxFanRPM: hw.None, Throttles: hw.None,
		Disk: &trial.DiskResult{SeqRead: hw.Num(read), SeqWrite: hw.Num(write), Rand4K: hw.Num(rand), LatencyUs: hw.Num(us), Written: 2 << 30, Mismatches: bad, Direct: true, FreeShare: .55}}
}

func track(peak, hold, temp float64) []trial.Point {
	var out []trial.Point
	for i := range 60 {
		k := 1 - math.Exp(-float64(i)/9)
		out = append(out, trial.Point{T: float64(i), Phase: "soak", CPUMHz: hw.Num(peak*.95 + (hold-peak*.95)*k), CPUTempC: hw.Num(45 + (temp-45)*k), GPUMHz: hw.None, GPUTempC: hw.None, GPULoad: hw.None, DiskTempC: hw.None, FanRPM: hw.Num(700 + 1100*k), Rate: hw.None})
	}
	return out
}

const gib = int64(1) << 30

var machines = map[string]func() *Machine{
	// Игровой настольный компьютер: видеокарта забилась пылью, диск сыплется.
	"desktop": func() *Machine {
		d := hdd(38210)
		d.Reallocated, d.CRCErrors, d.LoadCycles = 24, 2, 41630
		return &Machine{Load: 9, Hot: 48, Inv: hw.Inventory{
			Machine: hw.Machine{Vendor: "MSI", Model: "MS-7E26", Form: hw.Desktop, Board: "MAG B650 TOMAHAWK WIFI", BIOS: "1.D0", OS: "Windows 11 Pro", Platform: "windows", Arch: "amd64"},
			CPU:     cpu("AMD Ryzen 7 7800X3D 8-Core Processor", "AuthenticAMD", 8, 16, 4200, 5000, 89),
			GPUs:    []hw.GPU{gpu("g0", "NVIDIA GeForce RTX 4070", "NVIDIA", 3105, 90, 12*gib)},
			RAM:     ram(32*gib, "DDR5", 6000, 128, 2, "DIMM", "G.Skill", "F5-6000J3038F16G"),
			Disks: []hw.Disk{
				{ID: "d0", Device: "0", Model: "Samsung SSD 990 PRO 2TB", Kind: hw.NVMe, Bus: "NVMe", Size: 2000398934016, System: true, Link: hw.Link{Gen: 4, Width: 4, MaxGen: 4, MaxWidth: 4}, Smart: smart(97, 5210, 3.1e13), Mounts: []hw.Mount{{Path: `C:\`, FS: "NTFS", Total: 2e12, Free: 11e11}}},
				{ID: "d1", Device: "1", Model: "WDC WD40EFPX-68C6CN0", Kind: hw.HDD, Bus: "SATA", Size: 4000787030016, RPM: 5400, Smart: d, Mounts: []hw.Mount{{Path: `D:\`, FS: "NTFS", Total: 4e12, Free: 9e11}}},
			}},
			Trials: []trial.Result{tCPU(4985, 4790, 4200, 81, 340, 0), tGPU("g0", 2820, 1290, 86, 4100, 0), tRAM(61, 78, 71, 0), tDisk("d0", 7120, 6480, 1190, 41, 0), tDisk("d1", 168, 161, 1.1, 9100, 0)}}
	},
	// Ноутбук Apple: память в одном корпусе с процессором, датчики немногословны.
	"macbook": func() *Machine {
		r := ram(18*gib, "LPDDR5", 6400, 192, 0, "", "", "")
		r.Soldered = true
		c := cpu("Apple M3 Pro", "Apple", 11, 11, math.NaN(), 4056, math.NaN())
		c.Kinds = hw.Hybrid(5, 6)
		g := gpu("g0", "Apple M3 Pro", "Apple", 1380, math.NaN(), 0)
		g.Integrated, g.Cores, g.TempC, g.MHz = true, 14, hw.None, hw.None
		return &Machine{Load: 6, Inv: hw.Inventory{
			Machine: hw.Machine{Vendor: "Apple", Model: "MacBook Pro (14 дюймов, ноябрь 2023)", Form: hw.Laptop, OS: "macOS 26.2", Platform: "darwin", Arch: "arm64"},
			CPU:     c, GPUs: []hw.GPU{g}, RAM: r,
			Disks:     []hw.Disk{{ID: "d0", Device: "disk0", Model: "APPLE SSD AP0512Z", Kind: hw.NVMe, Bus: "Apple Fabric", Size: 494384795648, System: true, Smart: smart(99, 1420, 1.9e13), Mounts: []hw.Mount{{Path: "/", FS: "apfs", Total: 494e9, Free: 211e9}}}},
			Batteries: []hw.Battery{battery("bq40z651", "Apple", 72.4, 66.1, 141)},
			Gaps:      []hw.Gap{{What: "Температура процессора", Why: "macOS сообщает её только администратору"}}},
			Trials: []trial.Result{tCPU(4051, 3610, math.NaN(), math.NaN(), 296, 0)}}
	},
	// Старый ноутбук: умирающий диск, выдохшийся аккумулятор, перегрев.
	"veteran": func() *Machine {
		d := hdd(41877)
		d.Reallocated, d.Pending, d.Uncorrectable, d.Failing, d.Warning = 812, 16, 4, true, "слишком много переназначенных секторов"
		c := cpu("Intel(R) Core(TM) i5-4200U CPU @ 1.60GHz", "GenuineIntel", 2, 4, 1600, 2600, 100)
		c.ThrottleCount, c.ThrottleSec = 91823, 3911
		g := gpu("g0", "Intel HD Graphics 4400", "Intel", 1000, math.NaN(), 0)
		g.Integrated, g.TempC = true, hw.None
		return &Machine{Load: 38, Hot: 84, Inv: hw.Inventory{
			Machine: hw.Machine{Vendor: "Lenovo", Model: "IdeaPad G510", Form: hw.Laptop, OS: "Windows 10 Home", Platform: "windows", Arch: "amd64"},
			CPU:     c, GPUs: []hw.GPU{g}, RAM: ram(4*gib, "DDR3", 1600, 64, 1, "SODIMM", "Samsung", "M471B5173QH0-YK0"),
			Disks:     []hw.Disk{{ID: "d0", Device: "0", Model: "ST500LM000-1EJ162", Kind: hw.HDD, Bus: "SATA", Size: 500107862016, RPM: 5400, System: true, Smart: d, Mounts: []hw.Mount{{Path: `C:\`, FS: "NTFS", Total: 5e11, Free: 3e10}}}},
			Batteries: []hw.Battery{battery("L12M4E01", "LGC", 41, 13.1, 884)}},
			Trials: []trial.Result{tCPU(2180, 1080, 1600, 99, 28, 0), tGPU("g0", 990, 830, 0, 110, 0), tRAM(9.1, 8.4, 96, 2)}}
	},
	// Рабочая станция с лучшим, что есть на рынке.
	"titan": func() *Machine {
		return &Machine{Load: 3, Hot: 41, Inv: hw.Inventory{
			Machine: hw.Machine{Vendor: "ASUS", Model: "Pro WS TRX50-SAGE WIFI", Form: hw.Desktop, OS: "Ubuntu 26.04 LTS", Platform: "linux", Kernel: "7.3.0", Arch: "amd64"},
			CPU:     cpu("AMD Ryzen Threadripper PRO 9995WX 96-Cores", "AuthenticAMD", 96, 192, 2500, 5400, 95),
			GPUs:    []hw.GPU{gpu("g0", "NVIDIA GeForce RTX 5090", "NVIDIA", 3090, 90, 32*gib)},
			RAM:     ram(512*gib, "DDR5", 6400, 512, 8, "RDIMM", "Micron", "MTC40F2046S1RC64BD1"),
			Disks:   []hw.Disk{{ID: "d0", Device: "nvme0n1", Model: "Samsung SSD 9100 PRO 4TB", Kind: hw.NVMe, Bus: "NVMe", Size: 4000787030016, System: true, Link: hw.Link{Gen: 5, Width: 4, MaxGen: 5, MaxWidth: 4}, Smart: smart(100, 310, 8e12), Mounts: []hw.Mount{{Path: "/", FS: "ext4", Total: 4e12, Free: 31e11}}}}},
			Trials: []trial.Result{tCPU(5390, 3480, 2500, 84, 2300, 0), tGPU("g0", 2950, 2610, 71, 21000, 0), tRAM(310, 290, 92, 0), tDisk("d0", 14100, 12900, 1900, 36, 0)}}
	},
	// Виртуальная машина: о железе почти ничего не известно.
	"vm": func() *Machine {
		r := hw.RAM{Total: 8 * gib, RatedMTs: hw.None, ActualMTs: hw.None, ECCErrors: hw.None, ECCUncorr: hw.None}
		return &Machine{Load: 2, Inv: hw.Inventory{
			Machine: hw.Machine{Vendor: "QEMU", Model: "Standard PC (Q35 + ICH9, 2009)", Form: hw.Virtual, OS: "Debian 13", Platform: "linux", Arch: "amd64", Virtual: true},
			CPU:     cpu("QEMU Virtual CPU version 2.5+", "AuthenticAMD", 2, 2, math.NaN(), math.NaN(), math.NaN()),
			RAM:     r,
			Disks:   []hw.Disk{{ID: "d0", Device: "vda", Model: "Виртуальный диск", Kind: hw.SATASSD, Bus: "virtio", Size: 40 << 30, System: true, Smart: hw.NoSmart(), Mounts: []hw.Mount{{Path: "/", FS: "ext4", Total: 40 << 30, Free: 21 << 30}}}},
			Gaps:    []hw.Gap{{What: "Самодиагностика накопителя", Why: "Виртуальный диск её не поддерживает"}}}}
	},
}
