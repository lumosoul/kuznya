// Package journal хранит историю компьютера: испытания, почасовую статистику
// использования и ежедневные снимки износа. Всё лежит на этом компьютере в
// обычных текстовых файлах и никуда не отправляется.
package journal

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"sync"
	"time"

	"kuznya/internal/hw"
	"kuznya/internal/trial"
)

// Store — хранилище истории.
type Store struct {
	dir string

	mu     sync.Mutex
	trials []trial.Result
	hours  []Hour
	wear   []Wear
	bucket *bucket
}

// Dir возвращает каталог данных программы на этой ОС.
func Dir() (string, error) {
	if d := os.Getenv("KUZNYA_DATA"); d != "" {
		return d, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	switch runtime.GOOS {
	case "windows":
		if d := os.Getenv("LOCALAPPDATA"); d != "" {
			return filepath.Join(d, "Kuznya"), nil
		}
		return filepath.Join(home, "AppData", "Local", "Kuznya"), nil
	case "darwin":
		return filepath.Join(home, "Library", "Application Support", "Kuznya"), nil
	}
	if d := os.Getenv("XDG_DATA_HOME"); filepath.IsAbs(d) {
		return filepath.Join(d, "kuznya"), nil
	}
	return filepath.Join(home, ".local", "share", "kuznya"), nil
}

// Open читает историю из каталога.
func Open(dir string) (*Store, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, fmt.Errorf("каталог данных: %w", err)
	}
	s := &Store{dir: dir}
	return s, s.Reload()
}

// Reload перечитывает файлы: их дополняет и фоновый сборщик.
func (s *Store) Reload() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	var err error
	if s.trials, err = readLines[trial.Result](s.path("trials")); err != nil {
		return err
	}
	if s.hours, err = readLines[Hour](s.path("hours")); err != nil {
		return err
	}
	s.hours = mergeHours(s.hours)
	s.wear, err = readLines[Wear](s.path("wear"))
	return err
}

// Path возвращает каталог данных.
func (s *Store) Path() string { return s.dir }

func (s *Store) path(name string) string { return filepath.Join(s.dir, name+".jsonl") }

// readLines читает файл, где в каждой строке по записи. Оборванная последняя
// строка (отключилось питание) пропускается, остальная история сохраняется.
func readLines[T any](path string) ([]T, error) {
	f, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var out []T
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 1<<16), 1<<24)
	for sc.Scan() {
		var v T
		if json.Unmarshal(sc.Bytes(), &v) == nil {
			out = append(out, v)
		}
	}
	return out, sc.Err()
}

func (s *Store) appendLine(name string, v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	f, err := os.OpenFile(s.path(name), os.O_RDWR|os.O_APPEND|os.O_CREATE, 0o600)
	if err != nil {
		return err
	}
	// Если прошлая запись оборвалась, новая не должна к ней прилипнуть.
	if st, err := f.Stat(); err == nil && st.Size() > 0 {
		last := make([]byte, 1)
		if _, err := f.ReadAt(last, st.Size()-1); err == nil && last[0] != '\n' {
			b = append([]byte{'\n'}, b...)
		}
	}
	_, err = f.Write(append(b, '\n'))
	if e := f.Close(); err == nil {
		err = e
	}
	return err
}

// AddTrial записывает испытание.
func (s *Store) AddTrial(r trial.Result) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.trials = append(s.trials, r)
	return s.appendLine("trials", r)
}

// Trials возвращает все испытания от старых к новым.
func (s *Store) Trials() []trial.Result {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]trial.Result(nil), s.trials...)
}

// Hour — статистика одного часа работы.
type Hour struct {
	Start   time.Time `json:"h"` // начало часа
	Seconds float64   `json:"s"` // сколько секунд из него есть данные
	Active  float64   `json:"a"` // из них с заметной нагрузкой
	Load    Stat      `json:"load"`
	Temp    Stat      `json:"temp"`
	GPULoad Stat      `json:"gpu"`
	GPUTemp Stat      `json:"gpuTemp"`
	RAM     Stat      `json:"ram"`
	Disk    Stat      `json:"diskTemp"`
	Read    float64   `json:"rd"` // байт
	Written float64   `json:"wr"`
	Battery float64   `json:"bat"` // секунд от батареи
}

// Stat — среднее и наибольшее значение показателя.
type Stat struct {
	Avg hw.Num  `json:"avg"`
	Max hw.Num  `json:"max"`
	N   float64 `json:"n"`
}

func (t *Stat) add(v hw.Num, w float64) {
	if !v.Known() || w <= 0 {
		return
	}
	if t.N == 0 {
		t.Avg, t.Max = 0, v
	}
	t.Avg = hw.Num((float64(t.Avg)*t.N + float64(v)*w) / (t.N + w))
	t.N += w
	t.Max = max(t.Max, v)
}

func (t *Stat) join(o Stat) {
	if o.N == 0 {
		return
	}
	if t.N == 0 {
		*t = o
		return
	}
	m := max(t.Max, o.Max)
	t.add(o.Avg, o.N)
	t.Max = m
}

func emptyStat() Stat { return Stat{Avg: hw.None, Max: hw.None} }

func newHour(start time.Time) Hour {
	return Hour{Start: start, Load: emptyStat(), Temp: emptyStat(), GPULoad: emptyStat(), GPUTemp: emptyStat(), RAM: emptyStat(), Disk: emptyStat()}
}

// mergeHours складывает записи об одном часе: программа могла закрыться и
// открыться снова.
func mergeHours(in []Hour) []Hour {
	at := map[int64]int{}
	var out []Hour
	for _, h := range in {
		i, ok := at[h.Start.Unix()]
		if !ok {
			at[h.Start.Unix()] = len(out)
			out = append(out, h)
			continue
		}
		o := &out[i]
		o.Seconds += h.Seconds
		o.Active += h.Active
		o.Read += h.Read
		o.Written += h.Written
		o.Battery += h.Battery
		o.Load.join(h.Load)
		o.Temp.join(h.Temp)
		o.GPULoad.join(h.GPULoad)
		o.GPUTemp.join(h.GPUTemp)
		o.RAM.join(h.RAM)
		o.Disk.join(h.Disk)
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Start.Before(out[j].Start) })
	return out
}

type bucket struct {
	hour        Hour
	last, saved time.Time
}

// saveEvery — как часто незаконченный час записывается в файл.
const saveEvery = 15 * time.Minute

// keepHours — сколько хранится почасовая статистика.
const keepHours = 2 * 366 * 24 * time.Hour

// activeLoad — загрузка процессора, с которой час считается рабочим, %.
const activeLoad = 15

// Observe добавляет замер в статистику текущего часа.
func (s *Store) Observe(x hw.Sample) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	start := x.Time.Truncate(time.Hour)
	var err error
	if s.bucket == nil {
		s.bucket = &bucket{hour: newHour(start), last: x.Time, saved: x.Time}
		return nil
	}
	b := s.bucket
	// Час дописывается в файл не только в конце: иначе внезапное выключение
	// стирало бы его целиком.
	if !b.hour.Start.Equal(start) || x.Time.Sub(b.saved) > saveEvery {
		err = s.flushLocked()
		b.hour, b.saved = newHour(start), x.Time
	}
	d := x.Time.Sub(b.last).Seconds()
	b.last = x.Time
	// Большой разрыв означает, что компьютер спал или программа стояла.
	if d <= 0 || d > 120 {
		return err
	}
	h := &b.hour
	h.Seconds += d
	if x.CPULoad.Or(0) >= activeLoad || x.GPULoad.Or(0) >= activeLoad {
		h.Active += d
	}
	if x.OnBattery {
		h.Battery += d
	}
	h.Load.add(x.CPULoad, d)
	h.Temp.add(x.CPUTempC, d)
	h.GPULoad.add(x.GPULoad, d)
	h.GPUTemp.add(x.GPUTempC, d)
	h.RAM.add(x.RAMUsed, d)
	h.Disk.add(x.DiskTempC, d)
	h.Read += x.DiskRead.Or(0) * d
	h.Written += x.DiskWrite.Or(0) * d
	return err
}

// Flush записывает незаконченный час. Вызывается при выходе.
func (s *Store) Flush() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	err := s.flushLocked()
	s.bucket = nil
	return err
}

// Compact переписывает почасовую статистику без повторов и слишком старых
// записей. Вызывать может только тот, кто держит роль сборщика.
func (s *Store) Compact(now time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	raw, err := readLines[Hour](s.path("hours"))
	if err != nil {
		return err
	}
	var keep []Hour
	for _, h := range mergeHours(raw) {
		if now.Sub(h.Start) < keepHours {
			keep = append(keep, h)
		}
	}
	s.hours = keep
	if len(keep) == len(raw) {
		return nil
	}
	var b bytes.Buffer
	for _, h := range keep {
		line, err := json.Marshal(h)
		if err != nil {
			return err
		}
		b.Write(append(line, '\n'))
	}
	// Замена файла целиком: при сбое останется либо старый, либо новый.
	tmp := s.path("hours") + ".new"
	if err := os.WriteFile(tmp, b.Bytes(), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, s.path("hours"))
}

func (s *Store) flushLocked() error {
	b := s.bucket
	if b == nil || b.hour.Seconds < 1 {
		return nil
	}
	s.hours = mergeHours(append(s.hours, b.hour))
	return s.appendLine("hours", b.hour)
}

// Hours возвращает почасовую статистику вместе с текущим часом.
func (s *Store) Hours() []Hour {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := append([]Hour(nil), s.hours...)
	if s.bucket != nil && s.bucket.hour.Seconds > 0 {
		out = mergeHours(append(out, s.bucket.hour))
	}
	return out
}

// Wear — снимок износа одного устройства.
type Wear struct {
	Time    time.Time `json:"t"`
	Device  string    `json:"d"`
	Life    hw.Num    `json:"life"`    // остаток ресурса накопителя, %
	Written hw.Num    `json:"written"` // байт
	Hours   hw.Num    `json:"hours"`
	FullWh  hw.Num    `json:"fullWh"` // ёмкость батареи
	Cycles  hw.Num    `json:"cycles"`
}

// Snapshot записывает износ устройств, но не чаще раза в день на каждое.
func (s *Store) Snapshot(inv hw.Inventory, now time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	last := map[string]time.Time{}
	for _, w := range s.wear {
		if w.Time.After(last[w.Device]) {
			last[w.Device] = w.Time
		}
	}
	var add []Wear
	for _, d := range inv.Disks {
		if d.Smart.Written.Known() || d.Smart.LifeLeft.Known() || d.Smart.Hours.Known() {
			add = append(add, Wear{Device: d.ID, Life: d.Smart.LifeLeft, Written: d.Smart.Written, Hours: d.Smart.Hours, FullWh: hw.None, Cycles: hw.None})
		}
	}
	for _, b := range inv.Batteries {
		add = append(add, Wear{Device: b.ID, Life: hw.None, Written: hw.None, Hours: hw.None, FullWh: b.FullWh, Cycles: b.Cycles})
	}
	for _, w := range add {
		if t, ok := last[w.Device]; ok && now.Sub(t) < 20*time.Hour {
			continue
		}
		w.Time = now
		s.wear = append(s.wear, w)
		if err := s.appendLine("wear", w); err != nil {
			return err
		}
	}
	return nil
}

// WearOf возвращает снимки износа устройства по порядку.
func (s *Store) WearOf(device string) []Wear {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []Wear
	for _, w := range s.wear {
		if w.Device == device {
			out = append(out, w)
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Time.Before(out[j].Time) })
	return out
}
