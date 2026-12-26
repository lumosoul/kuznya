package probe

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"kuznya/internal/hw"
)

// tree раскладывает файлы снимка чужого компьютера во временный каталог.
// Значение, начинающееся с «->», — символическая ссылка.
func tree(t *testing.T, files map[string]string) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("снимки Linux держатся на символических ссылках")
	}
	root := t.TempDir()
	for p, v := range files {
		f := filepath.Join(root, p)
		if err := os.MkdirAll(filepath.Dir(f), 0o755); err != nil {
			t.Fatal(err)
		}
		if l, ok := strings.CutPrefix(v, "->"); ok {
			if err := os.MkdirAll(filepath.Join(filepath.Dir(f), l), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(l, f); err != nil {
				t.Fatal(err)
			}
			continue
		}
		if err := os.WriteFile(f, []byte(v+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

// commands отвечает на запуск утилит заготовленным выводом.
func commands(m map[string]string) Runner {
	return func(_ context.Context, name string, args ...string) ([]byte, error) {
		line := name + " " + strings.Join(args, " ")
		for k, v := range m {
			if strings.Contains(line, k) {
				return []byte(v), nil
			}
		}
		return nil, errors.New("нет такой команды: " + line)
	}
}

func near(t *testing.T, what string, got hw.Num, want float64) {
	t.Helper()
	if !got.Known() || math.Abs(float64(got)-want) > math.Max(1e-6, math.Abs(want)*1e-3) {
		t.Errorf("%s: получено %v, ожидалось %v", what, got, want)
	}
}

func merge(ms ...map[string]string) map[string]string {
	out := map[string]string{}
	for _, m := range ms {
		for k, v := range m {
			out[k] = v
		}
	}
	return out
}

const udisksObjectsJSON = `{"type":"a{oa{sa{sv}}}","data":[{
"/org/freedesktop/UDisks2/block_devices/nvme0n1":{"org.freedesktop.UDisks2.Block":{"Drive":{"type":"o","data":"/org/freedesktop/UDisks2/drives/PCIe_8_SSD_512GB_X"}}},
"/org/freedesktop/UDisks2/drives/PCIe_8_SSD_512GB_X":{
 "org.freedesktop.UDisks2.Drive":{"Model":{"type":"s","data":"PCIe-8 SSD 512GB"},"RotationRate":{"type":"i","data":0}},
 "org.freedesktop.UDisks2.NVMe.Controller":{"State":{"type":"s","data":"live"},"SmartCriticalWarning":{"type":"as","data":[]},"SmartPowerOnHours":{"type":"t","data":10522},"SmartTemperature":{"type":"q","data":332}}}
}]}`

const udisksNVMeJSON = `{"type":"a{sv}","data":[{"avail_spare":{"type":"y","data":100},"spare_thresh":{"type":"y","data":10},"percent_used":{"type":"y","data":10},"total_data_read":{"type":"t","data":28521532928000},"total_data_written":{"type":"t","data":34612198400000},"ctrl_busy_time":{"type":"t","data":17265},"power_cycles":{"type":"t","data":1886},"unsafe_shutdowns":{"type":"t","data":42},"media_errors":{"type":"t","data":0},"num_err_log_entries":{"type":"t","data":0},"temp_sensors":{"type":"aq","data":[332,315,334,0,0,0,0,0]},"wctemp":{"type":"q","data":348},"cctemp":{"type":"q","data":363},"warning_temp_time":{"type":"u","data":0},"critical_temp_time":{"type":"u","data":0}}]}`

// Снимок настоящего ноутбука: гибридный процессор Intel, распаянная память,
// один NVMe, батарея. Серийные номера убраны.
func laptopFiles() map[string]string {
	f := map[string]string{
		"sys/class/dmi/id/sys_vendor": "HUAWEI", "sys/class/dmi/id/product_name": "RLEF-XX", "sys/class/dmi/id/product_version": "M1010",
		"sys/class/dmi/id/chassis_type": "10", "sys/class/dmi/id/board_name": "RLEF-XX-PCB", "sys/class/dmi/id/bios_version": "1.28",
		"proc/sys/kernel/osrelease": "7.3.4", "etc/os-release": "NAME=\"Ubuntu\"\nPRETTY_NAME=\"Ubuntu 26.04.1 LTS\"",
		"proc/stat":                 "cpu  100 0 50 850 0 0 0 0 0 0\nbtime 1798274177",
		"proc/meminfo":              "MemTotal:       16079460 kB\nMemFree:         1000000 kB\nMemAvailable:    8000000 kB",
		"proc/cpuinfo":              "processor\t: 0\nvendor_id\t: GenuineIntel\nmodel name\t: 12th Gen Intel(R) Core(TM) i7-12700H\n\nprocessor\t: 1\nmodel name\t: 12th Gen Intel(R) Core(TM) i7-12700H\n\nprocessor\t: 2\nmodel name\t: 12th Gen Intel(R) Core(TM) i7-12700H",
		"proc/self/mountinfo":       "33 2 259:8 / / rw,relatime shared:1 - ext4 /dev/nvme0n1p8 rw\n58 33 259:1 / /boot/efi rw - vfat /dev/nvme0n1p1 rw\n70 33 7:1 / /snap/core/1 ro - squashfs /dev/loop1 ro\n71 33 0:25 / /proc rw - proc proc rw",
		"proc/diskstats":            " 259 0 nvme0n1 100 0 2048 0 50 0 4096 0 0 0 0\n 259 1 nvme0n1p1 1 0 8 0 0 0 0 0 0 0 0",
		"sys/devices/cpu_core/cpus": "0-1", "sys/devices/cpu_atom/cpus": "2",
		"sys/class/hwmon/hwmon4/name": "coretemp", "sys/class/hwmon/hwmon4/temp1_input": "81000", "sys/class/hwmon/hwmon4/temp1_label": "Package id 0", "sys/class/hwmon/hwmon4/temp1_crit": "100000",
		"sys/class/hwmon/hwmon4/temp2_input": "95000", "sys/class/hwmon/hwmon4/temp2_label": "Core 0",
		"sys/class/hwmon/hwmon5/name": "acpi_fan", "sys/class/hwmon/hwmon5/fan1_input": "3877",
		"sys/block/nvme0n1/size": "1000215216", "sys/block/nvme0n1/device/model": "PCIe-8 SSD 512GB                        ", "sys/block/nvme0n1/device/serial": "SECRET123",
		"sys/block/nvme0n1/nvme0n1p8/partition": "8", "sys/block/nvme0n1/nvme0n1p1/partition": "1", "sys/block/loop1/size": "100",
		"sys/block/nvme0n1/device/device/current_link_speed": "8.0 GT/s PCIe", "sys/block/nvme0n1/device/device/current_link_width": "4",
		"sys/block/nvme0n1/device/device/max_link_speed": "8.0 GT/s PCIe", "sys/block/nvme0n1/device/device/max_link_width": "4",
		"sys/class/power_supply/BAT1/type": "Battery", "sys/class/power_supply/BAT1/model_name": "HB5781P1EEW-31T", "sys/class/power_supply/BAT1/energy_full_design": "59424000",
		"sys/class/power_supply/BAT1/energy_full": "44201000", "sys/class/power_supply/BAT1/energy_now": "24589000", "sys/class/power_supply/BAT1/cycle_count": "158",
		"sys/class/power_supply/BAT1/capacity": "56", "sys/class/power_supply/BAT1/status": "Not charging", "sys/class/power_supply/BAT1/charge_control_end_threshold": "70",
		"sys/class/power_supply/BAT1/serial_number":   "SECRET456",
		"sys/class/power_supply/hidpp_battery_0/type": "Battery", "sys/class/power_supply/hidpp_battery_0/scope": "Device", "sys/class/power_supply/hidpp_battery_0/capacity": "50", "sys/class/power_supply/hidpp_battery_0/energy_full": "5000000",
		"sys/bus/pci/devices/0000:00:02.0/class": "0x030000", "sys/bus/pci/devices/0000:00:02.0/vendor": "0x8086", "sys/bus/pci/devices/0000:00:02.0/device": "0x46a6",
		"sys/bus/pci/devices/0000:00:1f.0/class": "0x060100",
		"sys/class/drm/card1/device/address":     "0000:00:02.0", "sys/class/drm/card1/gt_RP0_freq_mhz": "1400", "sys/class/drm/card1/gt_act_freq_mhz": "300",
		"sys/class/drm/card1/power/rc6_residency_ms": "1000",
		"usr/share/misc/pci.ids":                     "# база\n8086  Intel Corporation\n\t46a6  Alder Lake-P GT2 [Iris Xe Graphics]\n\t\t1234 5678  Плата\n10de  NVIDIA Corporation\n\t2206  GA102 [GeForce RTX 3080]",
	}
	for i, c := range []struct{ core, base, top string }{{"0", "2300000", "4700000"}, {"0", "2300000", "4700000"}, {"8", "1700000", "3500000"}} {
		d := "sys/devices/system/cpu/cpu" + string(rune('0'+i))
		f[d+"/topology/core_id"], f[d+"/topology/physical_package_id"] = c.core, "0"
		f[d+"/cpufreq/base_frequency"], f[d+"/cpufreq/cpuinfo_max_freq"], f[d+"/cpufreq/scaling_cur_freq"] = c.base, c.top, "2000000"
		f[d+"/thermal_throttle/package_throttle_count"], f[d+"/thermal_throttle/package_throttle_total_time_ms"] = "111337", "483700"
		f[d+"/cache/index3/level"], f[d+"/cache/index3/size"], f[d+"/cache/index3/shared_cpu_list"] = "3", "24576K", "0-2"
	}
	var mem strings.Builder
	for i, ch := range []string{"0-ChannelA", "0-ChannelB", "1-ChannelA", "1-ChannelB"} {
		n := string(rune('0' + i))
		for _, kv := range []string{"SIZE=4294967296", "FORM_FACTOR=Row Of Chips", "LOCATOR=Controller" + ch, "TYPE=LPDDR4", "SPEED_MTS=4267", "CONFIGURED_SPEED_MTS=3733", "MANUFACTURER=Not Specified", "SERIAL_NUMBER=SECRET789"} {
			mem.WriteString("E:MEMORY_DEVICE_" + n + "_" + kv + "\n")
		}
	}
	f["run/udev/data/+dmi:id"] = mem.String()
	return f
}

func TestLinuxLaptop(t *testing.T) {
	p := newLinuxProbe(tree(t, laptopFiles()), commands(map[string]string{"GetManagedObjects": udisksObjectsJSON, "SmartGetAttributes": udisksNVMeJSON}))
	inv, err := p.Inventory(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if inv.Machine.Form != hw.Laptop || inv.Machine.OS != "Ubuntu 26.04.1 LTS" || inv.Machine.Model != "RLEF-XX" || inv.Machine.Virtual {
		t.Errorf("компьютер: %+v", inv.Machine)
	}
	c := inv.CPU
	if c.Cores != 2 || c.Threads != 3 || len(c.Kinds) != 2 || c.Kinds[0].Count != 1 || c.Kinds[1].Count != 1 || c.Sockets != 1 || c.CacheL3 != 24<<20 {
		t.Errorf("строение процессора: %+v", c)
	}
	near(t, "базовая частота", c.BaseMHz, 2300)
	near(t, "предельная частота", c.BoostMHz, 4700)
	if len(c.Map) != 3 || c.Map[0].Core != c.Map[1].Core || c.Map[2].Core == c.Map[0].Core || !c.Map[2].Eff || c.Map[0].Eff || c.Map[2].BaseMHz != 1700 {
		t.Errorf("карта потоков: %+v", c.Map)
	}
	near(t, "температура корпуса", c.TempC, 81) // не ядра, а корпуса
	near(t, "предел температуры", c.TjMax, 100)
	near(t, "сбросы частоты", c.ThrottleCount, 111337) // счётчик общий, а не сумма по ядрам
	near(t, "время сбросов", c.ThrottleSec, 483.7)
	if len(inv.GPUs) != 1 || !inv.GPUs[0].Integrated || !strings.Contains(inv.GPUs[0].Name, "Iris Xe") {
		t.Fatalf("видеоядро: %+v", inv.GPUs)
	}
	near(t, "частота видеоядра", inv.GPUs[0].MaxMHz, 1400)
	r := inv.RAM
	if r.Type != "LPDDR4X" || !r.Soldered || r.BusBits != 128 || r.BusSure || r.Total != 16<<30 || r.SlotsTotal != 4 {
		t.Errorf("память: %+v", r)
	}
	near(t, "скорость памяти", r.ActualMTs, 3733)
	if len(inv.Disks) != 1 {
		t.Fatalf("накопители: %+v", inv.Disks)
	}
	d := inv.Disks[0]
	if d.Model != "PCIe-8 SSD 512GB" || d.Kind != hw.NVMe || !d.System || len(d.Mounts) != 2 || d.Link != (hw.Link{Gen: 3, Width: 4, MaxGen: 3, MaxWidth: 4}) {
		t.Errorf("накопитель: %+v", d)
	}
	near(t, "ресурс", d.Smart.LifeLeft, 90)
	near(t, "записано", d.Smart.Written, 34612198400000)
	near(t, "наработка", d.Smart.Hours, 10522)
	near(t, "порог температуры", d.Smart.WarnC, 75)
	if d.Smart.Failing || d.Smart.Warning != "" {
		t.Errorf("исправный накопитель объявлен неисправным: %+v", d.Smart)
	}
	if len(inv.Batteries) != 1 { // батарея мыши — не часть компьютера
		t.Fatalf("батареи: %+v", inv.Batteries)
	}
	b := inv.Batteries[0]
	near(t, "ёмкость по паспорту", b.DesignWh, 59.424)
	near(t, "ёмкость сейчас", b.FullWh, 44.201)
	near(t, "ограничение заряда", b.LimitPct, 70)
	if b.State != "idle" {
		t.Errorf("состояние батареи %q", b.State)
	}
	out, _ := json.Marshal(inv)
	if strings.Contains(string(out), "SECRET") {
		t.Error("серийный номер попал в результат")
	}
}

// Настройка, а не износ: такую частоту нельзя ставить процессору в вину.
func TestLinuxCPULimit(t *testing.T) {
	for file, val := range map[string]string{"sys/devices/system/cpu/intel_pstate/no_turbo": "1", "sys/devices/system/cpu/cpufreq/boost": "0", "sys/firmware/acpi/platform_profile": "low-power", "": ""} {
		f := laptopFiles()
		if file != "" {
			f[file] = val
		}
		f["sys/devices/system/cpu/intel_pstate/max_perf_pct"] = "90" // защита от перегрева
		inv, err := newLinuxProbe(tree(t, f), commands(nil)).Inventory(context.Background())
		if err != nil || (inv.CPU.Limit != "") != (file != "") {
			t.Errorf("%q=%s: %q, %v", file, val, inv.CPU.Limit, err)
		}
	}
	f := laptopFiles()
	for _, c := range []string{"0", "1", "2"} {
		f["sys/devices/system/cpu/cpu"+c+"/cpufreq/scaling_max_freq"] = "1200000"
	}
	if inv, _ := newLinuxProbe(tree(t, f), commands(nil)).Inventory(context.Background()); inv.CPU.Limit == "" {
		t.Error("ограничение scaling_max_freq не замечено")
	}
}

func TestLinuxSample(t *testing.T) {
	files := laptopFiles()
	root := tree(t, files)
	p := newLinuxProbe(root, commands(nil))
	if s := p.Sample(context.Background()); s.CPULoad.Known() || s.DiskRead.Known() {
		t.Error("по одному замеру загрузку знать нельзя")
	}
	set := func(f, v string) {
		if err := os.WriteFile(filepath.Join(root, f), []byte(v), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	set("proc/stat", "cpu  175 0 50 875 0 0 0 0 0 0")
	set("proc/diskstats", " 259 0 nvme0n1 100 0 4096 0 50 0 4096 0 0 0 0\n 259 1 nvme0n1p1 1 0 800000 0 0 0 0 0 0 0 0")
	p.mu.Lock()
	p.prev.at = time.Now().Add(-time.Second)
	p.mu.Unlock()
	set("sys/class/drm/card1/power/rc6_residency_ms", "1250")
	s := p.Sample(context.Background())
	near(t, "загрузка процессора", s.CPULoad, 75)
	near(t, "температура", s.CPUTempC, 81)
	near(t, "вентилятор", s.FanRPM, 3877)
	near(t, "частота", s.CPUMHz, 2000)
	if v := s.GPULoad.Or(-1); v < 70 || v > 78 {
		t.Errorf("загрузка видеоядра %v, ожидалось около 75", v)
	}
	if v := s.DiskRead.Or(-1); v < 0.98*(1<<20) || v > 1.02*(1<<20) {
		t.Errorf("чтение %v, ожидался 1 МиБ/с без учёта раздела", v)
	}
	if !s.RAMUsed.Known() || s.DiskWrite.Or(-1) != 0 {
		t.Errorf("замер: %+v", s)
	}
}

// Настольный компьютер: AMD, видеокарта NVIDIA, SATA-диск и LVM.
func TestLinuxDesktop(t *testing.T) {
	f := map[string]string{
		"sys/class/dmi/id/sys_vendor": "To Be Filled By O.E.M.", "sys/class/dmi/id/product_name": "To Be Filled By O.E.M.", "sys/class/dmi/id/board_name": "B550M Steel Legend",
		"sys/class/dmi/id/chassis_type": "3", "proc/sys/kernel/osrelease": "6.8.0",
		"proc/cpuinfo": "processor\t: 0\nvendor_id\t: AuthenticAMD\nmodel name\t: AMD Ryzen 5 5600X 6-Core Processor",
		"proc/meminfo": "MemTotal: 32000000 kB\nMemAvailable: 20000000 kB",
		"sys/devices/system/cpu/cpu0/topology/core_id": "0", "sys/devices/system/cpu/cpu0/topology/physical_package_id": "0",
		"sys/devices/system/cpu/cpu0/cpufreq/cpuinfo_max_freq": "4650292", "sys/devices/system/cpu/cpu0/acpi_cppc/nominal_freq": "3701",
		"sys/class/hwmon/hwmon1/name": "k10temp", "sys/class/hwmon/hwmon1/temp1_input": "55000", "sys/class/hwmon/hwmon1/temp1_label": "Tctl",
		"sys/class/hwmon/hwmon1/temp3_input": "48000", "sys/class/hwmon/hwmon1/temp3_label": "Tccd1",
		"sys/bus/pci/devices/0000:07:00.0/class": "0x030000", "sys/bus/pci/devices/0000:07:00.0/vendor": "0x10de", "sys/bus/pci/devices/0000:07:00.0/device": "0x2206",
		"sys/bus/pci/devices/0000:07:00.0/current_link_speed": "2.5 GT/s PCIe", "sys/bus/pci/devices/0000:07:00.0/current_link_width": "8",
		"sys/bus/pci/devices/0000:07:00.0/max_link_speed": "16.0 GT/s PCIe", "sys/bus/pci/devices/0000:07:00.0/max_link_width": "16",
		"proc/driver/nvidia/version": "NVRM version: 570.1", "usr/share/hwdata/pci.ids": "10de  NVIDIA Corporation\n\t2206  GA102 [GeForce RTX 3080]",
		"sys/block/sda/size": "7814037168", "sys/block/sda/device/model": "ST4000DM004-2CV1", "sys/block/sda/queue/rotational": "1", "sys/block/sda/sda1/partition": "1",
		"sys/block/sdb/size": "0", "sys/block/sdb/removable": "1", "sys/block/dm-0/size": "7814037100", "sys/block/dm-0/slaves/sda1/partition": "1",
		"sys/block/zram0/size": "100", "sys/block/sr0/size": "2097151", "dev/dm-0": "",
		"sys/class/block/dm-0/slaves/sda1/partition": "1",
		"proc/self/mountinfo":                        "33 2 253:0 / / rw - ext4 /dev/mapper/vg-root rw", "dev/mapper/vg-root": "->../dm-0x",
	}
	delete(f, "dev/mapper/vg-root")
	root := tree(t, f)
	_ = os.MkdirAll(filepath.Join(root, "dev/mapper"), 0o755)
	if err := os.Symlink("../dm-0", filepath.Join(root, "dev/mapper/vg-root")); err != nil {
		t.Fatal(err)
	}
	const smartctl = `{"device":{"protocol":"ATA"},"model_name":"ST4000DM004-2CV104","rotation_rate":5425,"smart_status":{"passed":true},"ata_smart_attributes":{"table":[
	 {"id":5,"value":100,"thresh":10,"raw":{"value":8}},{"id":9,"value":80,"thresh":0,"raw":{"value":17654321098765}},{"id":197,"value":100,"thresh":0,"raw":{"value":2}},
	 {"id":194,"value":35,"thresh":0,"raw":{"value":64424509475}},{"id":199,"value":200,"thresh":0,"raw":{"value":1}}]},"power_on_time":{"hours":18211},"temperature":{"current":35}}`
	p := newLinuxProbe(root, commands(map[string]string{
		"nvidia-smi":   "00000000:07:00.0, NVIDIA GeForce RTX 3080, 570.1, 10240, 2100, 210, 41, 3\n",
		"smartctl -j":  smartctl,
		"--list-boots": `[]`,
		"last -x":      "reboot   system boot  6.8.0 Mon Jan  5 09:00:00 2026 - Mon Jan  5 18:00:00 2026  (09:00)\nshutdown system down  6.8.0 Sun Jan  4 20:00:00 2026 - Mon Jan  5 09:00:00 2026  (13:00)\nreboot   system boot  6.8.0 Sun Jan  4 10:00:00 2026 - Sun Jan  4 20:00:00 2026  (10:00)\nreboot   system boot  6.8.0 Sat Jan  3 10:00:00 2026 - crash\n",
	}))
	inv, err := p.Inventory(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if inv.Machine.Form != hw.Desktop || inv.Machine.Model != "B550M Steel Legend" || inv.Machine.Vendor != "" {
		t.Errorf("компьютер: %+v", inv.Machine)
	}
	near(t, "базовая частота", inv.CPU.BaseMHz, 3701)
	near(t, "температура", inv.CPU.TempC, 55)
	g := inv.GPUs[0]
	if g.Name != "NVIDIA GeForce RTX 3080" || g.Integrated || g.VRAM != 10<<30 || g.Link != (hw.Link{Gen: 1, Width: 8, MaxGen: 4, MaxWidth: 16}) {
		t.Errorf("видеокарта: %+v", g)
	}
	near(t, "предельная частота видеокарты", g.MaxMHz, 2100)
	if len(inv.Disks) != 1 {
		t.Fatalf("картридер, zram, привод и LVM — не накопители: %+v", inv.Disks)
	}
	d := inv.Disks[0]
	if d.Kind != hw.HDD || d.RPM != 5425 || !d.System {
		t.Errorf("жёсткий диск под LVM: %+v", d)
	}
	near(t, "переназначенные", d.Smart.Reallocated, 8)
	near(t, "нестабильные", d.Smart.Pending, 2)
	near(t, "наработка", d.Smart.Hours, 18211)
	near(t, "температура", d.Smart.TempC, 35)
	if len(inv.Batteries) != 0 || len(inv.RAM.Modules) != 0 {
		t.Errorf("лишнее: %+v %+v", inv.Batteries, inv.RAM)
	}
	gap := false
	for _, x := range inv.Gaps {
		gap = gap || strings.Contains(x.What, "памяти")
	}
	if !gap {
		t.Error("о неизвестной памяти надо сказать владельцу")
	}
	ss, err := p.Sessions(context.Background())
	if err != nil || len(ss) != 3 {
		t.Fatalf("сеансы: %+v, %v", ss, err)
	}
	if !ss[0].Crash || ss[1].Crash || ss[1].Duration() != 10*time.Hour {
		t.Errorf("сеансы: %+v", ss)
	}
}

// Одноплатный компьютер ARM: нет DMI, имя берётся из дерева устройств.
func TestLinuxARM(t *testing.T) {
	p := newLinuxProbe(tree(t, map[string]string{
		"proc/cpuinfo":           "processor\t: 0\nCPU implementer\t: 0x41\nCPU part\t: 0xd0b\n\nprocessor\t: 1\nCPU implementer\t: 0x41\nCPU part\t: 0xd0b",
		"proc/device-tree/model": "Raspberry Pi 5 Model B Rev 1.0\x00", "proc/meminfo": "MemTotal: 8000000 kB",
		"sys/class/thermal/thermal_zone0/type": "cpu-thermal", "sys/class/thermal/thermal_zone0/temp": "61000",
		"sys/block/mmcblk0/size": "62333952", "sys/block/mmcblk0/device/name": "SD32G", "sys/block/mmcblk0boot0/size": "8192",
	}), commands(nil))
	p.arch = "arm64"
	inv, err := p.Inventory(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if inv.CPU.Name != "Cortex-A76 (Raspberry Pi 5 Model B Rev 1.0)" || inv.CPU.Threads != 2 || inv.Machine.Model != "Raspberry Pi 5 Model B Rev 1.0" {
		t.Errorf("%+v %+v", inv.CPU, inv.Machine)
	}
	near(t, "температура", inv.CPU.TempC, 61)
	if inv.RAM.Total != 8<<30 { // ядро видит 7,6 ГБ
		t.Errorf("память: %d", inv.RAM.Total)
	}
	if len(inv.Disks) != 1 || inv.Disks[0].Kind != hw.Flash {
		t.Errorf("карта памяти: %+v", inv.Disks)
	}
}

// Дешёвый ноутбук: система на eMMC, в картридере фотоаппаратная карта.
func TestLinuxEMMC(t *testing.T) {
	files := map[string]string{
		"proc/cpuinfo":           "processor\t: 0\nmodel name\t: Intel(R) Celeron(R) N4020 CPU @ 1.10GHz",
		"sys/block/mmcblk0/size": "122142720", "sys/block/mmcblk0/device/name": "DA4064", "sys/block/mmcblk0/device/type": "MMC",
		"sys/block/mmcblk0/device/life_time": "0x03 0x01", "sys/block/mmcblk0/device/pre_eol_info": "0x01",
		"sys/block/mmcblk1/size": "62333952", "sys/block/mmcblk1/device/name": "SD32G", "sys/block/mmcblk1/device/type": "SD",
	}
	inv, err := newLinuxProbe(tree(t, files), commands(nil)).Inventory(t.Context())
	if err != nil || len(inv.Disks) != 1 {
		t.Fatalf("%+v, %v", inv.Disks, err)
	}
	if s := inv.Disks[0].Smart; !s.Available || s.LifeLeft != 80 || s.Failing || s.Warning != "" {
		t.Errorf("%+v", s)
	}
	for _, g := range inv.Gaps {
		if strings.Contains(g.What, "накопител") {
			t.Errorf("лишний совет: %+v", g)
		}
	}
	files["sys/block/mmcblk0/device/life_time"], files["sys/block/mmcblk0/device/pre_eol_info"] = "0x0b 0x0b", "0x03"
	inv, _ = newLinuxProbe(tree(t, files), commands(nil)).Inventory(t.Context())
	if s := inv.Disks[0].Smart; s.LifeLeft != 0 || !s.Failing {
		t.Errorf("отслужившая память: %+v", s)
	}
	files["sys/block/mmcblk0/device/life_time"] = "0x00 0x00"
	inv, _ = newLinuxProbe(tree(t, files), commands(nil)).Inventory(t.Context())
	if s := inv.Disks[0].Smart; s.Available {
		t.Errorf("прошивка износ не сообщает, а программа показала %+v", s)
	}
}

// Соединение видеокарты с платой: у Arc и Radeon оно видно на верхнем порту
// моста внутри карты, у остальных на самом видеоядре.
func TestLinuxCardLink(t *testing.T) {
	dev := func(path, vendor, speed, width string) map[string]string {
		d := "sys/devices/" + path + "/"
		return map[string]string{d + "vendor": "0x" + vendor, d + "current_link_speed": speed + " GT/s PCIe", d + "max_link_speed": speed + " GT/s PCIe", d + "current_link_width": width, d + "max_link_width": width}
	}
	const root = "pci0000:00/0000:00:01.0"
	for name, x := range map[string]struct {
		files map[string]string
		card  string
		want  hw.Link
	}{
		"Arc": {merge(dev(root, "8086", "32.0", "16"), dev(root+"/0000:01:00.0", "8086", "16.0", "16"), dev(root+"/0000:01:00.0/0000:02:01.0", "8086", "2.5", "1"),
			dev(root+"/0000:01:00.0/0000:02:01.0/0000:03:00.0", "8086", "2.5", "1")), root + "/0000:01:00.0/0000:02:01.0/0000:03:00.0", hw.Link{Gen: 4, Width: 16, MaxGen: 4, MaxWidth: 16}},
		"Radeon": {merge(dev(root, "1022", "16.0", "16"), dev(root+"/0000:01:00.0", "1002", "8.0", "8"), dev(root+"/0000:01:00.0/0000:02:00.0", "1002", "16.0", "16"),
			dev(root+"/0000:01:00.0/0000:02:00.0/0000:03:00.0", "1002", "16.0", "16")), root + "/0000:01:00.0/0000:02:00.0/0000:03:00.0", hw.Link{Gen: 3, Width: 8, MaxGen: 3, MaxWidth: 8}},
		"GeForce": {merge(dev(root, "8086", "32.0", "16"), dev(root+"/0000:01:00.0", "10de", "16.0", "8")), root + "/0000:01:00.0", hw.Link{Gen: 4, Width: 8, MaxGen: 4, MaxWidth: 8}},
		"Arc прямо на порту процессора": {merge(dev(root, "8086", "32.0", "4"), dev(root+"/0000:01:00.0", "8086", "16.0", "16")), root + "/0000:01:00.0", hw.Link{Gen: 4, Width: 16, MaxGen: 4, MaxWidth: 16}},
		"встроенное":                    {dev("pci0000:00/0000:00:02.0", "8086", "2.5", "255"), "pci0000:00/0000:00:02.0", hw.Link{}},
	} {
		addr := x.card[len(x.card)-12:]
		x.files["sys/bus/pci/devices/"+addr] = "->../../../devices/" + x.card
		p := newLinuxProbe(tree(t, x.files), commands(nil))
		dir := "/sys/bus/pci/devices/" + addr
		if got := p.cardLink(dir, p.read(dir+"/vendor")); got != x.want {
			t.Errorf("%s: %+v, ожидалось %+v", name, got, x.want)
		}
	}
}

// Спящую видеокарту NVIDIA опрос датчиков не будит.
func TestLinuxNvidiaSleeps(t *testing.T) {
	const card = "sys/bus/pci/devices/0000:01:00.0/"
	for state, want := range map[string]int{"suspended": 0, "active": 1} {
		asked := 0
		run := func(_ context.Context, name string, args ...string) ([]byte, error) {
			if name == "nvidia-smi" {
				asked++
			}
			return []byte("00000000:01:00.0, NVIDIA GeForce RTX 4060 Laptop GPU, 595.10, 8188, 3105, 210, 41, 0\n"), nil
		}
		p := newLinuxProbe(tree(t, map[string]string{"proc/driver/nvidia/version": "595.10", card + "vendor": "0x10de", card + "class": "0x030000", card + "power/runtime_status": state}), run)
		if s := p.Sample(t.Context()); asked != want || s.GPUTempC.Known() != (want == 1) {
			t.Errorf("%s: запросов %d, температура %v", state, asked, s.GPUTempC)
		}
	}
}

// Диск в USB-корпусе: пока скорость вращения неизвестна, тип не угадывается.
func TestLinuxUSBDisk(t *testing.T) {
	const usb = "sys/devices/pci0000:00/0000:00:14.0/usb2/2-1/2-1:1.0/host0/target0:0:0/0:0:0:0/block/sda/"
	files := map[string]string{"proc/cpuinfo": "processor\t: 0\nmodel name\t: Intel(R) Core(TM) i5-8400 CPU @ 2.80GHz",
		usb + "size": "3907029168", usb + "device/model": "Elements 25A3", usb + "queue/rotational": "1", usb + "removable": "0",
		"sys/block/sda": "->../devices/pci0000:00/0000:00:14.0/usb2/2-1/2-1:1.0/host0/target0:0:0/0:0:0:0/block/sda"}
	for rate, want := range map[string]hw.DiskKind{"-1": hw.Drive, "5400": hw.HDD} {
		inv, err := newLinuxProbe(tree(t, files), commands(map[string]string{"GetManagedObjects": `{"data":[{"/org/freedesktop/UDisks2/block_devices/sda":{"org.freedesktop.UDisks2.Block":{"Drive":{"type":"o","data":"/org/freedesktop/UDisks2/drives/wd"}}},"/org/freedesktop/UDisks2/drives/wd":{"org.freedesktop.UDisks2.Drive":{"RotationRate":{"type":"i","data":` + rate + `}}}}]}`})).Inventory(t.Context())
		if err != nil || len(inv.Disks) != 1 {
			t.Fatalf("%+v, %v", inv.Disks, err)
		}
		if d := inv.Disks[0]; d.Kind != want || d.Bus != "USB" {
			t.Errorf("скорость вращения %s: %v %v, ожидалось %v", rate, d.Kind, d.Bus, want)
		}
	}
	files[usb+"queue/rotational"] = "0"
	inv, _ := newLinuxProbe(tree(t, files), commands(nil)).Inventory(t.Context())
	if inv.Disks[0].Kind != hw.SATASSD {
		t.Errorf("SSD в корпусе: %v", inv.Disks[0].Kind)
	}
}

// Корень, смонтированный самим ядром: имени /dev/root среди дисков нет.
func TestLinuxKernelRoot(t *testing.T) {
	files := map[string]string{"proc/cpuinfo": "processor\t: 0\nmodel name\t: AMD EPYC 9V74", "sys/block/sda/size": "314572800", "sys/block/sda/device/model": "Virtual Disk", "sys/block/sda/queue/rotational": "1", "sys/block/sda/removable": "0",
		"sys/block/sda/sda1/partition": "1", "sys/block/sda/sda13/partition": "13", "sys/class/block/sda13": "->../../block/sda/sda13", "sys/dev/block/8:1": "->../../block/sda/sda1", "sys/dev/block/8:13": "->../../block/sda/sda13",
		"proc/self/mountinfo": "28 1 8:1 / / rw,relatime shared:1 - ext4 /dev/root rw,discard\n52 28 8:13 / /boot rw,relatime shared:84 - ext4 /dev/sda13 rw,discard"}
	inv, err := newLinuxProbe(tree(t, files), commands(nil)).Inventory(t.Context())
	if err != nil || len(inv.Disks) != 1 {
		t.Fatalf("%+v, %v", inv.Disks, err)
	}
	if d := inv.Disks[0]; len(d.Mounts) != 2 || d.Mounts[0].Path != "/" || !d.System {
		t.Errorf("корень не найден: %+v", d)
	}
}

// Два одинаковых накопителя без серийных номеров остаются разными.
func TestTwinDisks(t *testing.T) {
	files := map[string]string{"proc/cpuinfo": "processor\t: 0\nmodel name\t: AMD EPYC 9V74"}
	for _, d := range []string{"sda", "sdb"} {
		files["sys/block/"+d+"/size"], files["sys/block/"+d+"/device/model"], files["sys/block/"+d+"/removable"] = "314572800", "Virtual Disk", "0"
	}
	inv, err := newLinuxProbe(tree(t, files), commands(nil)).Inventory(t.Context())
	if err != nil || len(inv.Disks) != 2 || inv.Disks[0].ID == inv.Disks[1].ID {
		t.Fatalf("%+v, %v", inv.Disks, err)
	}
}

// SSD, у которого остаток ресурса лежит в неизвестном службе сыром значении.
func TestLinuxPartialSmart(t *testing.T) {
	files := map[string]string{"proc/cpuinfo": "processor\t: 0\nmodel name\t: Intel(R) Core(TM) i5-8400 CPU @ 2.80GHz", "sys/block/sda/size": "976773168", "sys/block/sda/device/model": "WDC WDS500G2B0A", "sys/block/sda/queue/rotational": "0", "sys/block/sda/removable": "0"}
	const objects = `{"type":"a{oa{sa{sv}}}","data":[{"/org/freedesktop/UDisks2/block_devices/sda":{"org.freedesktop.UDisks2.Block":{"Drive":{"type":"o","data":"/org/freedesktop/UDisks2/drives/wd"}}},"/org/freedesktop/UDisks2/drives/wd":{"org.freedesktop.UDisks2.Drive.Ata":{"SmartSupported":{"type":"b","data":true},"SmartPowerOnSeconds":{"type":"t","data":36000000}}}}]}`
	const attrs = `{"data":[[[5,"reallocated-sector-count",51,100,100,0,0,3,{}],[173,"attribute-173",50,100,100,0,0,0,{}],[230,"head-amplitude",50,100,100,0,0,0,{}]]]}`
	run := func(full bool) hw.Inventory {
		p := newLinuxProbe(tree(t, files), func(_ context.Context, name string, args ...string) ([]byte, error) {
			switch {
			case name == "busctl" && slices.Contains(args, "GetManagedObjects"):
				return []byte(objects), nil
			case name == "busctl" && slices.Contains(args, "SmartGetAttributes"):
				return []byte(attrs), nil
			case name == "smartctl" && full:
				return []byte(`{"model_name":"WDC WDS500G2B0A","rotation_rate":0,"smart_status":{"passed":true},"power_on_time":{"hours":10000},"ata_smart_attributes":{"table":[{"id":173,"value":100,"raw":{"value":57}},{"id":230,"value":100,"raw":{"value":184549376}}]}}`), nil
			}
			return nil, errors.New("нет прав")
		})
		inv, err := p.Inventory(t.Context())
		if err != nil || len(inv.Disks) != 1 {
			t.Fatalf("%+v, %v", inv.Disks, err)
		}
		return inv
	}
	advised := func(inv hw.Inventory) bool {
		return slices.ContainsFunc(inv.Gaps, func(g hw.Gap) bool { return g.What == "Остаток ресурса SSD" })
	}
	inv := run(false)
	if s := inv.Disks[0].Smart; !s.Available || s.LifeLeft.Known() || s.Hours != 10000 || !advised(inv) {
		t.Errorf("без прав: %+v, %+v", s, inv.Gaps)
	}
	inv = run(true)
	if s := inv.Disks[0].Smart; s.LifeLeft != 89 || s.Source != "smartctl" || advised(inv) {
		t.Errorf("с правами: %+v, %+v", s, inv.Gaps)
	}
}

// Встроенная графика AMD: имя из базы libdrm, частоты из таблицы состояний.
func TestLinuxAMDGraphics(t *testing.T) {
	p := newLinuxProbe(tree(t, map[string]string{
		"proc/cpuinfo":                           "processor\t: 0\nmodel name\t: AMD Ryzen 7 7840U w/ Radeon 780M Graphics",
		"sys/bus/pci/devices/0000:c1:00.0/class": "0x038000", "sys/bus/pci/devices/0000:c1:00.0/vendor": "0x1002", "sys/bus/pci/devices/0000:c1:00.0/device": "0x15bf",
		"sys/bus/pci/devices/0000:c1:00.0/revision": "0xc1", "sys/bus/pci/devices/0000:c1:00.0/mem_info_vram_total": "536870912",
		"usr/share/libdrm/amdgpu.ids":        "# List\n1.0.0\n15BF,\tC1,\tAMD Radeon 780M Graphics\n15BF,\tC2,\tAMD Radeon 780M Graphics",
		"sys/class/drm/card0/device/address": "0000:c1:00.0", "sys/class/drm/card0/device/pp_dpm_sclk": "0: 800Mhz *\n1: 1100Mhz\n2: 2700Mhz",
		"sys/class/drm/card0/device/gpu_busy_percent": "42", "sys/class/drm/card0/device/hwmon/hwmon3/freq1_input": "1500000000", "sys/class/drm/card0/device/hwmon/hwmon3/temp1_input": "51000",
	}), commands(nil))
	inv, err := p.Inventory(context.Background())
	if err != nil || len(inv.GPUs) != 1 {
		t.Fatalf("%+v %v", inv.GPUs, err)
	}
	g := inv.GPUs[0]
	if g.Name != "AMD Radeon 780M Graphics" || !g.Integrated || g.VRAM != 512<<20 {
		t.Errorf("%+v", g)
	}
	near(t, "предельная частота", g.MaxMHz, 2700)
	near(t, "температура", g.TempC, 51)
	s := p.Sample(context.Background())
	near(t, "загрузка", s.GPULoad, 42)
	near(t, "частота", s.GPUMHz, 1500)
}

// Время во сне не считается работой.
func TestLinuxSleep(t *testing.T) {
	p := newLinuxProbe(t.TempDir(), commands(map[string]string{
		"--list-boots": `[{"index":0,"boot_id":"x","first_entry":1777000000000000,"last_entry":1777036000000000}]`,
		"suspend":      `{"MESSAGE":"PM: suspend entry (s2idle)","__REALTIME_TIMESTAMP":"1777007200000000"}` + "\n" + `{"MESSAGE":"PM: suspend exit","__REALTIME_TIMESTAMP":"1777032400000000"}` + "\n",
	}))
	ss, err := p.Sessions(context.Background())
	if err != nil || len(ss) != 2 || ss[0].Duration() != 2*time.Hour || ss[1].Duration() != time.Hour || !ss[1].Wake || ss[0].Wake {
		t.Errorf("%+v %v", ss, err)
	}
}

func TestEmptyMachine(t *testing.T) {
	p := newLinuxProbe(t.TempDir(), commands(nil))
	if _, err := p.Inventory(context.Background()); err == nil {
		t.Error("без /proc/cpuinfo нужна ошибка, а не пустой результат")
	}
	p.Sample(context.Background()) // не должно паниковать
}

func TestOnBattery(t *testing.T) {
	const ps = "sys/class/power_supply/"
	for name, c := range map[string]struct {
		files map[string]string
		want  bool
	}{
		"от батареи": {map[string]string{ps + "AC0/type": "Mains", ps + "AC0/online": "0", ps + "BAT0/status": "Discharging"}, true},
		"зарядка слабая, батарея помогает": {map[string]string{ps + "AC0/type": "Mains", ps + "AC0/online": "1", ps + "BAT0/status": "Discharging"}, false},
		"зарядка по USB-C":                 {map[string]string{ps + "ucsi/type": "USB", ps + "ucsi/online": "1", ps + "BAT0/status": "Discharging"}, false},
		"питание не описано":               {map[string]string{ps + "BAT0/status": "Discharging"}, true},
		"заряжается":                       {map[string]string{ps + "BAT0/status": "Charging"}, false},
		"беспроводная мышь на зарядке":     {map[string]string{ps + "m/type": "USB", ps + "m/scope": "Device", ps + "m/online": "1", ps + "BAT0/status": "Discharging"}, true},
	} {
		c.files[ps+"BAT0/type"], c.files[ps+"BAT0/capacity"], c.files[ps+"BAT0/energy_full"] = "Battery", "50", "44000000"
		c.files["proc/stat"] = "cpu 1 1 1 1 1 1 1 1"
		p := newLinuxProbe(tree(t, c.files), commands(nil))
		if got := p.Sample(context.Background()).OnBattery; got != c.want {
			t.Errorf("%s: %v", name, got)
		}
	}
}
