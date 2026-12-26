// Команда marketbuild собирает каталог рынка из открытых источников.
//
//	go run ./cmd/marketbuild -blender opendata-latest.zip -opendb opendb.tar.gz \
//	    -dmi linuxhw-DMI.md -drives 'data/drives_*.csv' -o internal/market/data/market.json.gz
//
// Где взять исходные файлы, описано в docs/ДАННЫЕ.md.
package main

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"flag"
	"log"
	"math"
	"os"
	"sort"
	"strings"

	"kuznya/internal/market"
	"kuznya/internal/rating"
)

func main() {
	log.SetFlags(0)
	blender := flag.String("blender", "", "снимок Blender Open Data (.zip)")
	reference := flag.String("reference", "4.5.0", "версия Blender, в шкале которой выражены очки")
	opendb := flag.String("opendb", "", "снимок BuildCores OpenDB (.tar.gz)")
	opendbRev := flag.String("opendb-rev", "46e3f967c3761c75dae63117cfcee59676ff5a45", "коммит снимка OpenDB")
	dmi := flag.String("dmi", "", "README.md репозитория linuxhw/DMI")
	drives := flag.String("drives", "data/drives_*.csv", "таблицы паспортных скоростей накопителей")
	out := flag.String("o", "internal/market/data/market.json.gz", "куда записать каталог")
	flag.Parse()

	bd, date, err := readBlender(*blender)
	check(err)
	log.Printf("Blender Open Data от %s: записей %d, систем %d", date, bd.records, len(bd.systems))
	cpuFit, err := fit("процессоры", bd.cpu, *reference)
	check(err)
	gpuFit, err := fit("видеоядра", bd.gpu, *reference)
	check(err)
	db, err := readOpenDB(*opendb)
	check(err)
	bats, batCount, err := readBatteries(*dmi)
	check(err)
	specs, err := readDrives(*drives)
	check(err)

	f := market.File{
		Built: date, Reference: *reference,
		CPU: bd.cpuModels(cpuFit), GPU: bd.gpuModels(gpuFit),
		RAM: ramBuckets(db), Storage: storageBuckets(db, specs), Battery: bats,
		CPUSpecs: cpuSpecs(db), DriveSpecs: specs,
	}
	f.Sources = []market.Source{
		{ID: "blender", Name: "Blender Open Data", URL: "https://opendata.blender.org/", License: "CC0 1.0", Date: date, Records: bd.records, Use: "Производительность процессоров и видеоядер, состав реальных компьютеров"},
		{ID: "opendb", Name: "BuildCores OpenDB", URL: "https://github.com/buildcores/buildcores-open-db/tree/" + *opendbRev, License: "ODC-By 1.0", Date: "2026-10-05", Records: len(db.ram) + len(db.drives) + len(db.cpus), Use: "Модели памяти и накопителей на рынке, заводские частоты процессоров"},
		{ID: "linuxhw", Name: "Linux Hardware Project, DMI", URL: "https://github.com/linuxhw/DMI", License: "CC BY 4.0", Date: "2025-01-06", Records: batCount, Use: "Паспортные ёмкости аккумуляторов ноутбуков"},
		{ID: "datasheets", Name: "Паспорта производителей накопителей", URL: "", License: "Фактические данные", Date: date, Records: len(specs), Use: "Заводские скорости и ресурс накопителей; ссылка на источник есть у каждой записи"},
	}
	f.System, f.SystemCount = systemQuantiles(bd, f)

	raw, err := json.Marshal(f)
	check(err)
	var buf bytes.Buffer
	zw, _ := gzip.NewWriterLevel(&buf, gzip.BestCompression)
	_, err = zw.Write(raw)
	check(err)
	check(zw.Close())
	check(os.WriteFile(*out, buf.Bytes(), 0o644))
	log.Printf("каталог: %s, %d КБ (без сжатия %d КБ)", *out, buf.Len()/1024, len(raw)/1024)
	report(f)
}

// systemQuantiles оценивает распределение производительности целых
// компьютеров по реальным системам из Blender Open Data. В базе нет памяти и
// накопителей, поэтому для каждой системы они приняты на том же уровне своего
// рынка, что и её процессор с графикой: так база не завышает и не занижает
// никого, а отклонение вашей памяти или диска от этого уровня сдвигает оценку.
func systemQuantiles(bd *blenderData, f market.File) ([]float64, int) {
	c := market.New(f)
	type sys struct{ cpu, gpu float64 }
	var all []sys
	noGPU, unknown := 0, 0
	gm := c.Market(market.GPU)
	weakGPU := gm.Quantile(0.05)
	for k := range bd.systems {
		cm, ok := c.FindCPU(k.cpu, 1)
		if !ok {
			unknown++
			continue
		}
		g := 0.0
		for _, n := range strings.Split(k.gpus, "|") {
			if m, ok := c.FindGPU(n, k.cpu, 0); ok {
				g = math.Max(g, m.Score)
			}
		}
		if g == 0 {
			// Cycles не видит старую встроенную графику. Такая система есть
			// на рынке, просто её видеоядро из самых слабых.
			noGPU++
			g = weakGPU
		}
		all = append(all, sys{cm.Score, g})
	}
	level := func(s sys) float64 {
		return math.Log(s.cpu/c.Market(market.CPU).Median()) + math.Log(s.gpu/gm.Median())
	}
	sort.Slice(all, func(i, j int) bool { return level(all[i]) < level(all[j]) })
	idx := make([]float64, 0, len(all))
	for i, s := range all {
		u := (float64(i) + 0.5) / float64(len(all))
		v, ok := c.SystemIndex(map[market.Kind]float64{
			market.CPU: s.cpu, market.GPU: s.gpu,
			market.RAM: c.Market(market.RAM).Quantile(u), market.Storage: c.Market(market.Storage).Quantile(u),
		})
		if ok {
			idx = append(idx, v)
		}
	}
	m := rating.NewMarket(idx)
	q := make([]float64, 1001)
	for i := range q {
		q[i] = round3(m.Quantile(float64(i) / 1000))
	}
	log.Printf("компьютеры: %d систем, без распознанной графики %d, неизвестный процессор у %d", len(all), noGPU, unknown)
	return q, len(all)
}

func report(f market.File) {
	c := market.New(f)
	for _, k := range []market.Kind{market.CPU, market.GPU, market.RAM, market.Storage, market.Battery, market.System} {
		m := c.Market(k)
		if m.Len() == 0 {
			log.Printf("%-8s пусто", k)
			continue
		}
		log.Printf("%-8s моделей %5d  низ %.4g  медиана %.4g  верх %.4g", k, m.Len(), m.Bottom(), m.Median(), m.Top())
	}
	show := func(k market.Kind, names ...string) {
		for _, n := range names {
			var mdl market.Model
			var ok bool
			if k == market.CPU {
				mdl, ok = c.FindCPU(n, 1)
			} else {
				mdl, ok = c.FindGPU(n, "", 10)
			}
			if !ok {
				log.Printf("  %-34s нет в каталоге", n)
				continue
			}
			r, _ := c.Market(k).Rate(mdl.Score)
			log.Printf("  %-34s %8.1f  обходит %5.1f %%  %-11s класс %s  ×%.2f", mdl.Name, mdl.Score, 100*r.Percentile, r.RarityName, r.Class, r.TimesMedian)
		}
	}
	show(market.CPU, "Intel Core i7-12700H", "Intel Core i5-8250U", "Intel Core i7-2600K", "Intel Celeron N4020", "AMD Ryzen 5 5600X", "AMD Ryzen 7 5800H", "AMD Ryzen 9 7950X", "AMD Ryzen 9 9950X3D", "Apple M1", "Apple M4 Max", "Apple M5 Ultra", "AMD Ryzen Threadripper PRO 9995WX")
	show(market.GPU, "Iris Xe Graphics", "GeForce GT 1030", "GeForce GTX 1650", "GeForce GTX 1060 6GB", "GeForce RTX 3060", "GeForce RTX 4060 Laptop", "GeForce RTX 4070", "GeForce RTX 4090", "GeForce RTX 5090", "Radeon RX 6800 XT", "Radeon 780M", "Apple M4")
}

func check(err error) {
	if err != nil {
		log.Fatal("ошибка: ", err)
	}
}
