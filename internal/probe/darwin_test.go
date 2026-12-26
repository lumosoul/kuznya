package probe

import (
	"context"
	"encoding/json"
	"math"
	"slices"
	"strings"
	"testing"
	"time"

	"kuznya/internal/hw"
)

const macSysctl = `hw.model: Mac14,9
hw.ncpu: 10
hw.physicalcpu: 10
hw.logicalcpu: 10
hw.packages: 1
hw.memsize: 17179869184
hw.nperflevels: 2
hw.perflevel0.physicalcpu: 6
hw.perflevel0.name: Performance
hw.perflevel1.physicalcpu: 4
hw.perflevel1.name: Efficiency
hw.perflevel0.l2cachesize: 33554432
machdep.cpu.brand_string: Apple M2 Pro
kern.boottime: { sec = 1777000000, usec = 531 } Fri Apr 24 05:06:40 2026
kern.osproductversion: 26.1
kern.osrelease: 25.1.0
kern.hv_vmm_present: 0`

const macProfiler = `{"SPHardwareDataType":[{"_name":"hardware_overview","boot_rom_version":"13822.41.1","chip_type":"Apple M2 Pro","machine_model":"Mac14,9","machine_name":"MacBook Pro","serial_number":"SECRET1"}],
"SPMemoryDataType":[{"dimm_manufacturer":"Micron","dimm_type":"LPDDR5","SPMemoryDataType":"16 GB"}],
"SPDisplaysDataType":[{"_name":"Apple M2 Pro","spdisplays_mtlgpufamilysupport":"spdisplays_metal4","spdisplays_vendor":"sppci_vendor_Apple","sppci_bus":"spdisplays_builtin","sppci_cores":"16","sppci_device_type":"spdisplays_gpu","sppci_model":"Apple M2 Pro"}],
"SPNVMeDataType":[{"_name":"Apple SSD Controller","_items":[{"_name":"APPLE SSD AP0512Z","bsd_name":"disk0","device_model":"APPLE SSD AP0512Z","device_serial":"SECRET2","removable_media":"no","size":"500.28 GB","size_in_bytes":500277792768,"smart_status":"Verified"}]},
 {"_name":"Generic SSD Controller","_items":[{"_name":"WD_BLACK SN850X 4000GB","bsd_name":"disk4","device_model":"WD_BLACK SN850X 4000GB","device_serial":"SECRET4","removable_media":"no","detachable_drive":"no","size_in_bytes":4000787030016,"smart_status":"Verified","spnvme_linkspeed":"16.0 GT/s","spnvme_linkwidth":"x4"}]}],
"SPSerialATADataType":[],
"SPStorageDataType":[{"_name":"Data","bsd_name":"disk3s5","file_system":"APFS","free_space_in_bytes":200000000000,"mount_point":"/System/Volumes/Data","physical_drive":{"device_name":"APPLE SSD AP0512Z","is_internal_disk":"yes"},"size_in_bytes":494384795648},
 {"_name":"Macintosh HD","bsd_name":"disk3s1s1","file_system":"APFS","free_space_in_bytes":200000000000,"mount_point":"/","physical_drive":{"device_name":"APPLE SSD AP0512Z","is_internal_disk":"yes"},"size_in_bytes":494384795648},
 {"_name":"Архив","bsd_name":"disk5s1","file_system":"APFS","free_space_in_bytes":3000000000000,"mount_point":"/Volumes/Архив","physical_drive":{"device_name":"WD_BLACK SN850X 4000GB","is_internal_disk":"no"},"size_in_bytes":4000000000000},
 {"_name":"Флешка","mount_point":"/Volumes/X","physical_drive":{"device_name":"USB DISK","is_internal_disk":"no"},"size_in_bytes":1},
 {"_name":"Установщик","bsd_name":"disk8s1","file_system":"HFS+","mount_point":"/Volumes/Y","physical_drive":{"is_internal_disk":"no"},"size_in_bytes":1}],
"SPPowerDataType":[{"_name":"spbattery_information","sppower_battery_health_info":{"sppower_battery_cycle_count":187,"sppower_battery_health":"Good","sppower_battery_health_maximum_capacity":"86\u00a0%"}}]}`

const macBattery = `+-o AppleSmartBattery  <class AppleSmartBattery, id 0x100000340, registered, matched, active, busy 0 (1 ms), retain 6>
    {
      "PostChargeWaitSeconds" = 120
      "AppleRawCurrentCapacity" = 3029
      "AppleRawMaxCapacity" = 5047
      "CurrentCapacity" = 61
      "MaxCapacity" = 100
      "DesignCapacity" = 6075
      "DeviceName" = "bq40z651"
      "Serial" = "SECRET3"
      "BatteryData" = {"StateOfCharge"=61,"CellVoltage"=(3889,3891,3890),"DesignCapacity"=6075,"CycleCount"=187}
      "Voltage" = 11670
      "CycleCount" = 187
      "DesignCycleCount9C" = 1000
      "IsCharging" = No
      "ExternalConnected" = No
      "FullyCharged" = No
      "Amperage" = 18446744073709550616
      "Temperature" = 3041
    }
`

func TestMacAppleSilicon(t *testing.T) {
	p := newDarwinProbe(commands(map[string]string{"sysctl hw machdep": macSysctl, "system_profiler": macProfiler, "AppleSmartBattery": macBattery}))
	inv, err := p.Inventory(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if inv.Machine.Form != hw.Laptop || inv.Machine.OS != "macOS 26.1" || inv.Machine.BootTime.Unix() != 1777000000 || !strings.HasPrefix(inv.Machine.Model, "MacBook Pro") {
		t.Errorf("%+v", inv.Machine)
	}
	if c := inv.CPU; c.Name != "Apple M2 Pro" || len(c.Kinds) != 2 || c.Kinds[0].Count != 6 || c.Kinds[1].Count != 4 || c.Cores != 10 {
		t.Errorf("%+v", c)
	}
	near(t, "частота", inv.CPU.BoostMHz, 3504)
	if g := inv.GPUs[0]; g.Cores != 16 || !g.Integrated || g.Vendor != "Apple" {
		t.Errorf("%+v", g)
	}
	if r := inv.RAM; r.Total != 16<<30 || r.BusBits != 256 || !r.BusSure || r.ActualMTs != 6400 || !r.Soldered {
		t.Errorf("%+v", r)
	}
	// Внешний диск в корпусе Thunderbolt и образы к компьютеру не относятся.
	if len(inv.Disks) != 1 || !inv.Disks[0].System || inv.Disks[0].Kind != hw.NVMe || inv.Disks[0].Smart.Failing {
		t.Fatalf("%+v", inv.Disks)
	}
	// Оба тома лежат в одном контейнере APFS, и место у них общее.
	if m := inv.Disks[0].Mounts; len(m) != 2 || m[0].Same || !m[1].Same || m[1].Path != "/" {
		t.Errorf("%+v", m)
	}
	b := inv.Batteries[0]
	near(t, "ёмкость по паспорту", b.DesignWh, 6075*3*3.82/1000)
	near(t, "доля ёмкости", b.FullWh/b.DesignWh, 0.86) // столько же покажут настройки macOS
	near(t, "остаток", b.NowWh/b.FullWh, 0.61)
	near(t, "расход", b.PowerW, 11.670)
	near(t, "температура", b.TempC, 30.95)
	if b.State != "discharging" || b.Cycles != 187 || b.RatedCyc != 1000 {
		t.Errorf("%+v", b)
	}
	out, _ := json.Marshal(inv)
	if strings.Contains(string(out), "SECRET") {
		t.Error("серийный номер попал в результат")
	}
}

// Выводы ioreg с настоящих компьютеров, сокращённые до нужных строк.
func TestMacBatteries(t *testing.T) {
	const mac27 = `+-o AppleSmartBattery  <class AppleSmartBattery, id 0x100000bc5, registered, matched, active, busy 0 (6 ms), retain 11>
  | {
  |   "ExternalConnected" = No
  |   "AdapterDetails" = {"Description"="pd charger, 140W","UsbHvcMenu"=({"Index"=0,"MaxCurrent"=2960},{"Index"=1,"MaxCurrent"=2970})}
  |   "Voltage" = 12881
  |   "MaxCapacity" = 100
  |   "CurrentCapacity" = 64
  |   "CycleCount" = 277
  |   "BatteryData" = {"CurrentCapacity"=100,"LifetimeData"={"DesignCapacity"=1,"Raw"=<00ff,1a>},"AppleRawMaxCapacity"=7305,"AppleRawCurrentCapacity"=7305,"DesignCapacity"=8579,"NominalChargeCapacity"=7549,"FullChargeCapacity"=7305,"MaxCapacity"=100}
  |   "Serial" = "REDACTED"
  |   "DeviceName" = "bq40z651"
  |   "FullyCharged" = No
  |   "Amperage" = 18446744073709549616
  |   "IsCharging" = No
  |   "DesignCycleCount9C" = 1000
  | }
  |
  +-o AppleSmartBatteryPack  <class AppleSmartBatteryPack, id 0x100000be1, registered, matched, active, busy 0 (4 ms), retain 9>
  | | {
  | |   "BankCount" = 3
  | |   "BatteryData" = {"DesignCapacity"=8579,"Temperature"=3359}
  | | }
  | +-o AppleSmartBatteryBank  <class AppleSmartBatteryBank, id 0x100000be2, registered, matched, active, busy 0 (1 ms), retain 8>
  | | +-o AppleSmartBatteryCell  <class AppleSmartBatteryCell, id 0x100000be3, registered, matched, active, busy 0 (0 ms), retain 6>
  | +-o AppleSmartBatteryBank  <class AppleSmartBatteryBank, id 0x100000be6, registered, matched, active, busy 0 (3 ms), retain 8>
  | +-o AppleSmartBatteryBank  <class AppleSmartBatteryBank, id 0x100000bec, registered, matched, active, busy 0 (0 ms), retain 8>
`
	b, ok := darwinBattery(mac27, nil)
	if !ok || b.State != "discharging" || b.Cycles != 277 || strings.Contains(b.Name, "bq40") {
		t.Fatalf("%v %+v", ok, b)
	}
	near(t, "ёмкость по паспорту", b.DesignWh, 8579*3*3.82/1000)
	near(t, "доля ёмкости", b.FullWh/b.DesignWh, 7549.0/8579)
	near(t, "заряд", b.Percent, 64) // в BatteryData лежит устаревшее число
	near(t, "температура", b.TempC, 33.59)
	near(t, "расход", b.PowerW, 25.762)

	// MacBook 12 дюймов на Intel: две банки, всё в миллиампер-часах.
	b, ok = darwinBattery(`+-o AppleSmartBattery  <class AppleSmartBattery, id 0x100000240, registered, matched, active, busy 0 (0 ms), retain 6>
    {
      "MaxCapacity" = 5348
      "CurrentCapacity" = 90
      "CellVoltage" = (3799,3794,0,0)
      "DesignCapacity" = 5550
      "Voltage" = 7593
      "Temperature" = 3088
      "CycleCount" = 65
    }
`, nil)
	near(t, "две банки", b.DesignWh, 5550*2*3.82/1000)
	near(t, "ёмкость Intel", b.FullWh/b.DesignWh, 5348.0/5550)
	near(t, "почти разряжен", b.Percent, 100*90.0/5348)
	if !ok {
		t.Error("батарея Intel не найдена")
	}
	// У настольных Mac узел есть, а батареи нет.
	if b, ok := darwinBattery("+-o AppleSmartBattery  <class AppleSmartBattery, id 0x1>\n {\n \"BatteryInstalled\" = No\n \"MaxCapacity\" = 0\n }\n", nil); ok {
		t.Errorf("%+v", b)
	}
}

func TestMacNewChips(t *testing.T) {
	sys := func(chip string, levels ...string) string {
		s := "machdep.cpu.brand_string: " + chip + "\nhw.model: Mac18,1\n"
		if n := len(levels); n > 0 {
			s += "hw.nperflevels: " + string(rune('0'+n)) + "\n"
		}
		for i, l := range levels {
			name, n, _ := strings.Cut(l, " ")
			s += "hw.perflevel" + string(rune('0'+i)) + ".name: " + name + "\nhw.perflevel" + string(rune('0'+i)) + ".physicalcpu: " + n + "\n"
		}
		return s
	}
	const mem = `{"SPHardwareDataType":[{"machine_name":"MacBook Pro"}],"SPMemoryDataType":[{"dimm_manufacturer":"Micron","dimm_type":"LPDDR5","SPMemoryDataType":"48 GB"}]}`
	for chip, x := range map[string]struct {
		levels []string
		kinds  string
		bus    int
		gpuBus bool
	}{
		"Apple M6":     {[]string{"Super 2", "Performance 4", "Efficiency 6"}, "сверхбыстрые, производительные, экономичные", 0, false},
		"Apple M5 Pro": {[]string{"Super 6", "Performance 12"}, "сверхбыстрые, производительные", 256, false},
		"Apple M4 Max": {[]string{"Performance 12", "Efficiency 4"}, "производительные, экономичные", 0, false},
		"Apple M1 Max": {[]string{"Performance 8", "Efficiency 2"}, "производительные, экономичные", 512, true},
		"Apple M1 Pro": {[]string{"Performance 6", "Efficiency 2"}, "производительные, экономичные", 256, true},
	} {
		inv, err := newDarwinProbe(commands(map[string]string{"sysctl hw machdep": sys(chip, x.levels...), "system_profiler": mem})).Inventory(context.Background())
		var kinds []string
		for _, k := range inv.CPU.Kinds {
			kinds = append(kinds, k.Name)
		}
		if err != nil || strings.Join(kinds, ", ") != x.kinds || inv.RAM.BusBits != x.bus || inv.RAM.GPUBus != x.gpuBus {
			t.Errorf("%s: %v, шина %d, %v, %v", chip, kinds, inv.RAM.BusBits, inv.RAM.GPUBus, err)
		}
	}
}

func TestMacIntel(t *testing.T) {
	const prof = `{"SPHardwareDataType":[{"machine_name":"iMac"}],"SPMemoryDataType":[{"_items":[
	 {"_name":"BANK 0/ChannelA-DIMM0","dimm_manufacturer":"0x80AD","dimm_part_number":"0x4B3445364533303445452D45474346202020","dimm_size":"8 GB","dimm_speed":"2667 MHz","dimm_status":"ok","dimm_type":"DDR4 R-DIMM"},
	 {"_name":"BANK 1/ChannelA-DIMM1","dimm_size":"empty","dimm_speed":"empty","dimm_type":"empty"},
	 {"_name":"BANK 2/ChannelB-DIMM0","dimm_manufacturer":"0x80AD","dimm_part_number":"HMA81GS6","dimm_size":"8 GB","dimm_speed":"2667 MHz","dimm_status":"ok","dimm_type":"DDR4"}],"global_ecc_state":"ecc_disabled"}],
	 "SPDisplaysDataType":[{"_name":"kHW_AMDRadeonPro5500XTItem","spdisplays_vendor":"sppci_vendor_amd","sppci_model":"AMD Radeon Pro 5500 XT","spdisplays_vram":"8 GB","spdisplays_pcie_width":"x16","sppci_bus":"spdisplays_pcie_device"}],
	 "SPSerialATADataType":[{"_name":"Apple","_items":[{"_name":"ST1000DM003","bsd_name":"disk1","device_model":"ST1000DM003","removable_media":"no","size_in_bytes":1000204886016,"smart_status":"Failing","spsata_medium_type":"Rotational","spsata_rotational_rate":"7200"}],"spsata_negotiatedlinkspeed":"3 Gigabit"},
	  {"_name":"Intel 6 Series Chipset","_items":[{"_name":"OPTIARC DVD RW AD-5690H","device_model":"OPTIARC DVD RW AD-5690H"}]}]}`
	p := newDarwinProbe(commands(map[string]string{"sysctl hw machdep": "hw.model: iMac20,1\nhw.physicalcpu: 8\nhw.logicalcpu: 16\nhw.memsize: 17179869184\nhw.cpufrequency_max: 3800000000\nmachdep.cpu.brand_string: Intel(R) Core(TM) i7-10700K CPU @ 3.80GHz\nmachdep.cpu.vendor: GenuineIntel", "system_profiler": prof}))
	inv, err := p.Inventory(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if inv.Machine.Form != hw.AllInOne || inv.CPU.Threads != 16 || inv.CPU.Vendor != "GenuineIntel" {
		t.Errorf("%+v %+v", inv.Machine, inv.CPU)
	}
	near(t, "базовая частота", inv.CPU.BaseMHz, 3800)
	if r := inv.RAM; len(r.Modules) != 2 || r.SlotsTotal != 3 || r.BusBits != 128 || r.ActualMTs != 2667 || r.Type != "DDR4" || r.Modules[0].Maker != "SK Hynix" || r.Modules[0].Part != "K4E6E304EE-EGCF" {
		t.Errorf("%+v", r)
	}
	if g := inv.GPUs[0]; g.Name != "AMD Radeon Pro 5500 XT" || g.VRAM != 8<<30 || g.Link.Width != 16 || g.Integrated {
		t.Errorf("%+v", g)
	}
	if d := inv.Disks; len(d) != 1 || d[0].Kind != hw.HDD || d[0].RPM != 7200 || !d[0].Smart.Failing || d[0].Link.SATA != 3 {
		t.Errorf("%+v", d)
	}
}

// Виртуальная машина: контроллера у диска нет, вид памяти неизвестен.
func TestMacVirtual(t *testing.T) {
	const prof = `{"SPHardwareDataType":[{"machine_name":"Apple Virtual Machine 1"}],"SPMemoryDataType":[{"dimm_manufacturer":"unknown","dimm_type":"unknown","SPMemoryDataType":"7 GB"}],"SPNVMeDataType":[],"SPSerialATADataType":[],
	 "SPStorageDataType":[{"_name":"Data","bsd_name":"disk2s5","file_system":"APFS","free_space_in_bytes":102879830016,"mount_point":"/System/Volumes/Data","physical_drive":{"is_internal_disk":"yes","media_name":"AppleAPFSMedia","medium_type":"ssd"},"size_in_bytes":343073095680},
	  {"_name":"Cryptex","bsd_name":"disk4s1","file_system":"Case-sensitive APFS","free_space_in_bytes":22228992,"mount_point":"/System/Library/AssetsV2/x","physical_drive":{"device_name":"Disk Image","is_internal_disk":"no","protocol":"Disk Image"},"size_in_bytes":545259520},
	  {"_name":"Macintosh HD","bsd_name":"disk2s1s1","file_system":"APFS","free_space_in_bytes":102879830016,"mount_point":"/","physical_drive":{"is_internal_disk":"yes","media_name":"AppleAPFSMedia","medium_type":"ssd"},"size_in_bytes":343073095680}]}`
	inv, err := newDarwinProbe(commands(map[string]string{"sysctl hw machdep": "hw.model: VirtualMac2,1\nhw.memsize: 7516192768\nmachdep.cpu.brand_string: Apple M1 (Virtual)", "system_profiler": prof})).Inventory(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if d := inv.Disks; len(d) != 1 || !d[0].System || len(d[0].Mounts) != 2 || d[0].Kind != hw.SATASSD {
		t.Errorf("%+v", d)
	}
	if inv.RAM.Type != "" || inv.RAM.Modules[0].Type != "" {
		t.Errorf("вид памяти: %+v", inv.RAM)
	}
}

func TestMacSample(t *testing.T) {
	vm := "Mach Virtual Memory Statistics: (page size of 16384 bytes)\nPages free:                               10000.\nPages active:                            262144.\nPages inactive:                          200000.\nPages speculative:                          500.\nPages wired down:                        131072.\n\"Translation faults\":                 90000000.\nPages occupied by compressor:            131072.\n"
	p := newDarwinProbe(commands(map[string]string{
		"top -l":         "CPU usage: 50.0% user, 20.0% sys, 30.0% idle\nПроцессы\nCPU usage: 10.5% user, 5.25% sys, 84.25% idle \n",
		"sysctl -n":      "17179869184\n",
		"vm_stat":        vm,
		"IOBlockStorage": `"Statistics" = {"Operations (Write)"=5,"Bytes (Read)"=1000,"Bytes (Write)"=2000}`,
		"IOAccelerator": `"PerformanceStatistics" = {"In use system memory"=1,"Device Utilization %"=2,"Renderer Utilization %"=1}
"PerformanceStatistics" = {"In use system memory"=1,"Device Utilization %"=37,"Renderer Utilization %"=30}`,
		"pmset -g batt":  "Now drawing from 'Battery Power'\n -InternalBattery-0 (id=123)\t61%; discharging; 4:11 remaining present: true",
		"pmset -g therm": "\tCPU_Scheduler_Limit \t= 100\n\tCPU_Available_CPUs \t= 8\n\tCPU_Speed_Limit \t= 64\n",
		"pmset -g log":   macLog,
		"kern.boottime":  "kern.boottime: { sec = 1777622400, usec = 1 } Fri May  1 08:00:00 2026",
	}))
	s := p.Sample(context.Background())
	near(t, "загрузка", s.CPULoad, 15.75)
	near(t, "память", s.RAMUsed, 50)
	near(t, "видеоядро", s.GPULoad, 37)
	near(t, "заряд", s.Battery, 61)
	near(t, "перегрев", s.Throttles, 1)
	if !s.OnBattery {
		t.Error("питание от батареи не замечено")
	}
	if ss, err := p.Sessions(context.Background()); err != nil || len(ss) != 4 {
		t.Errorf("%+v, %v", ss, err)
	}
}

// Настольный Mac с бесперебойником: его заряд — не заряд аккумулятора.
func TestMacUPS(t *testing.T) {
	p := newDarwinProbe(commands(map[string]string{"pmset -g batt": "Now drawing from 'AC Power'\n -Back-UPS ES 700G FW:871.O4 .D USB FW:O4 (id=-1234)\t88%; charging; 0:21 remaining present: true"}))
	if s := p.Sample(t.Context()); s.Battery.Known() || s.OnBattery {
		t.Errorf("заряд %v, от батареи %v", s.Battery, s.OnBattery)
	}
}

// Оборванный ответ не должен выдать ложную картину: без записей о сне весь сон
// сошёл бы за работу, а MacBook без описания — за настольный компьютер.
func TestMacBrokenAnswers(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	p := newDarwinProbe(func(_ context.Context, name string, args ...string) ([]byte, error) {
		if name == "pmset" {
			cancel() // время вышло, пока читался журнал
			return nil, context.DeadlineExceeded
		}
		return []byte("kern.boottime: { sec = 1777622400, usec = 1 }\nreboot time                                Fri May  1 08:00\n"), nil
	})
	if ss, err := p.Sessions(ctx); err == nil {
		t.Errorf("журнал не дочитан, а сеансы есть: %+v", ss)
	}
	mute := newDarwinProbe(commands(map[string]string{"sysctl hw machdep": "hw.model: Mac15,7\nmachdep.cpu.brand_string: Apple M3 Pro\n"}))
	if inv, err := mute.Inventory(t.Context()); err == nil {
		t.Errorf("system_profiler молчит, а опись есть: %+v", inv.Machine)
	}
}

// Журнал питания собран из строк настоящих журналов.
const macLog = `PM ASL data store: /var/log/powermanagement
2026-04-30 09:00:00 +0000 ThermalEvent        	Thermal State is 0

Time stamp                Domain              	Message                                                                    	Duration  	Delay
==========                ======              	=======                                                                    	========  	=====
UUID: (null)
2026-04-30 09:00:01 +0000 Start               	powerd process is started
2026-04-30 09:00:03 +0000 Assertions          	Summary- [System: No Assertions] Using Batt
2026-04-30 23:00:10 +0000 Assertions          	PID 75(apsd) Released ApplePushServiceTask "com.apple.apsd" 00:00:30
2026-05-01 08:00:19 +0000 ShutdownCause       	SMC shutdown cause: 5: Software initiated shutdown
Sleep/Wakes since boot at 2026-04-30 09:00:01 +0000 :0   Dark Wake Count in this sleep cycle:0
2001-01-01 00:00:22 +0000 Start               	powerd process is started
2026-05-01 08:00:20 +0000 Assertions          	Summary- [System: No Assertions] Using AC(Charge: 89)
2026-05-01 12:00:00 +0000 Sleep               	Entering Sleep state due to 'Clamshell Sleep':TCPKeepAlive=active Using Batt (Charge:75%) 3600 secs
2026-05-01 12:00:05 +0000 Wake Requests       	[process=dasd request=SleepService deltaSecs=1075 wakeAt=2026-05-01 12:18:00]
2026-05-01 12:30:00 +0000 DarkWake            	DarkWake from Deep Idle [CDNP] : due to smc.sysState.Wake
2026-05-01 12:31:00 +0000 Sleep               	Entering Sleep state due to 'Maintenance Sleep':TCPKeepAlive=active Using Batt
2026-05-01 14:00:00 +0000 Wake                	DarkWake to FullWake from Deep Idle [CDNVA] due to HID Activity
2026-05-01 15:00:00 +0000 Sleep               	Entering Sleep state due to 'Idle Sleep':TCPKeepAlive=active Using Batt
2026-05-01 16:00:00 +0000 Wake                	Wake from Deep Idle [CDNVA] : due to EC.LidOpen
`

func TestMacHistory(t *testing.T) {
	at := func(s string) time.Time { v, _ := time.Parse("2006-01-02 15:04", s); return v }
	now, boot := at("2026-05-01 17:00"), at("2026-05-01 08:00")
	hours := func(ss []hw.Session) (h []float64, crashes int) {
		for _, s := range ss {
			h = append(h, math.Round(s.Duration().Hours()*100)/100)
			if s.Crash {
				crashes++
			}
		}
		return
	}
	// Обычная учётная запись: last молчит, но всё нужное есть в журнале.
	h, crashes := hours(buildSessions(macEvents(macLog, "", boot, now), now))
	if !slices.Equal(h, []float64{14, 3.99, 1, 1}) || crashes != 0 {
		t.Errorf("сеансы %v, обрывов %d", h, crashes)
	}
	// Администратор: last подтверждает, что выключение было штатным.
	const last = "reboot time                                Fri May  1 08:00\nshutdown time                              Thu Apr 30 23:01\nreboot time                                Thu Apr 30 09:00\n"
	if h, crashes = hours(buildSessions(macEvents(macLog, last, boot, now), now)); !slices.Equal(h, []float64{14.02, 3.99, 1, 1}) || crashes != 0 {
		t.Errorf("сеансы %v, обрывов %d", h, crashes)
	}
	// Записи о выключении нет: питание пропало.
	if _, crashes = hours(buildSessions(macEvents(macLog, "reboot time                                Fri May  1 08:00\nreboot time                                Thu Apr 30 09:00\n", boot, now), now)); crashes != 1 {
		t.Errorf("обрывов %d", crashes)
	}
	if _, crashes = hours(buildSessions(macEvents(strings.Replace(macLog, "cause: 5: Software initiated shutdown", "cause: -60: Battery fully drained", 1), "", boot, now), now)); crashes != 1 {
		t.Errorf("разряженная батарея не замечена: %d", crashes)
	}
	// Журнал питания пуст: остаётся последнее включение.
	if h, _ = hours(buildSessions(macEvents("", "", boot, now), now)); !slices.Equal(h, []float64{9}) {
		t.Errorf("сеансы %v", h)
	}
	if h, _ = hours(buildSessions(macEvents("", last, boot, now), now)); !slices.Equal(h, []float64{14.02, 9}) {
		t.Errorf("сеансы %v", h)
	}
}

func TestLastWithoutYear(t *testing.T) {
	now := time.Date(2026, 1, 5, 12, 0, 0, 0, time.UTC)
	ss := buildSessions(parseLast("reboot time                                Mon Jan  5 08:00\nshutdown time                              Wed Dec 31 23:00\nreboot time                                Wed Dec 31 09:00\n", now), now)
	if len(ss) != 2 || ss[0].Start.Year() != 2025 || ss[0].Duration() != 14*time.Hour || ss[1].Duration() != 4*time.Hour {
		t.Errorf("%+v", ss)
	}
}
