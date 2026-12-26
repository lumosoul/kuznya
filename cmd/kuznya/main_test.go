package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"kuznya/internal/core"
	"kuznya/internal/trial"
)

func call(t *testing.T, args ...string) (string, error) {
	t.Helper()
	t.Setenv("KUZNYA_DATA", t.TempDir())
	var out bytes.Buffer
	err := run(context.Background(), args, &out, io.Discard)
	return out.String(), err
}

func TestCommands(t *testing.T) {
	if out, err := call(t, "help"); err != nil || !strings.Contains(out, "trial <что>") {
		t.Errorf("справка: %v %q", err, out)
	}
	if out, err := call(t, "version"); err != nil || !strings.HasPrefix(out, "Кузня ") {
		t.Errorf("версия: %v %q", err, out)
	}
	for _, bad := range [][]string{{"ковать"}, {"scan", "--нет"}, {"scan", "лишнее"}, {"trial"}, {"trial", "тостер"}, {"trial", "gpu"}} {
		if _, err := call(t, bad...); err == nil {
			t.Errorf("%v: ошибки нет", bad)
		}
	}
}

// Осмотр настоящего компьютера, на котором идёт проверка. Состав у каждого
// свой, но процессор, память и компьютер целиком есть у всех.
func TestScanThisComputer(t *testing.T) {
	out, err := call(t, "scan", "--json")
	if err != nil {
		t.Fatal(err)
	}
	var st core.State
	if err := json.Unmarshal([]byte(out), &st); err != nil {
		t.Fatal(err)
	}
	kinds := map[string]bool{}
	for _, i := range st.Forge.Items {
		kinds[string(i.Kind)] = true
		t.Logf("%s: %s, место %v%s, состояние %v %s", i.Slot, i.Name, i.Rating != nil, i.RatingGap, i.Condition.Known, i.ConditionGap)
	}
	if !kinds["cpu"] || !kinds["ram"] || st.Forge.System.Name == "" || st.Machine.OS == "" {
		t.Errorf("найдено %v, компьютер %q, система %q", kinds, st.Forge.System.Name, st.Machine.OS)
	}
	text, err := call(t, "scan")
	if err != nil || !strings.Contains(text, "┌─ Компьютер ") || !strings.Contains(text, "┌─ Процессор ") {
		t.Errorf("карточки: %v\n%s", err, text)
	}
	if strings.Contains(text, "\x1b[") {
		t.Error("управляющие коды попали в файл")
	}
}

func TestTrialFromCommandLine(t *testing.T) {
	if testing.Short() {
		t.Skip("нагружает компьютер на несколько секунд")
	}
	out, err := call(t, "trial", "ram", "--seconds", "5", "--json")
	var rs []trial.Result
	if err != nil || json.Unmarshal([]byte(out), &rs) != nil || len(rs) != 1 {
		t.Fatalf("%v %q", err, out)
	}
	if r := rs[0]; r.Status != trial.Done || r.RAM == nil || r.RAM.Errors != 0 || r.RAM.Passes == 0 {
		t.Errorf("%+v %+v", r, r.RAM)
	}
}

// Скрипты узнают о непройденном испытании по коду выхода.
func TestInterruptedTrialFails(t *testing.T) {
	t.Setenv("KUZNYA_DATA", t.TempDir())
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	var out bytes.Buffer
	err := run(ctx, []string{"trial", "ram", "--seconds", "5", "--json"}, &out, io.Discard)
	var rs []trial.Result
	if !errors.Is(err, errTrial) || json.Unmarshal(out.Bytes(), &rs) != nil || len(rs) != 1 || rs[0].Status != trial.Stopped {
		t.Errorf("%v %s", err, out.String())
	}
}

// Второй запуск находит работающую копию, а чужой или мёртвый адрес — нет.
func TestRunningInstance(t *testing.T) {
	code := http.StatusSeeOther
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.Header().Set("Location", "/"); w.WriteHeader(code) }))
	file := filepath.Join(t.TempDir(), "running.json")
	if _, ok := running(file); ok {
		t.Error("файла нет, а копия нашлась")
	}
	b, _ := json.Marshal(instance{s.URL})
	_ = os.WriteFile(file, b, 0o600)
	if url, ok := running(file); !ok || url != s.URL {
		t.Errorf("работающая копия не найдена: %q", url)
	}
	code = http.StatusForbidden // порт занял кто-то другой
	if _, ok := running(file); ok {
		t.Error("чужая программа принята за копию")
	}
	s.Close()
	if _, ok := running(file); ok {
		t.Error("закрытая копия считается работающей")
	}
}
