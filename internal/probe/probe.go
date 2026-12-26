// Package probe определяет железо компьютера, снимает телеметрию и достаёт
// историю включений. Всё работает без прав администратора; то, что без них
// недоступно, попадает в список пробелов с объяснением.
//
// Код, которому нужны системные вызовы конкретной ОС, лежит в файлах с
// суффиксами _linux, _windows и _darwin. Разбор форматов вынесен в общие
// файлы и проверяется тестами на любой ОС.
package probe

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"kuznya/internal/hw"
)

// Prober — доступ к железу текущей системы.
type Prober interface {
	// Inventory определяет состав компьютера и состояние компонентов.
	Inventory(ctx context.Context) (hw.Inventory, error)
	// Sample снимает быстрые показатели: загрузку, частоты, температуры.
	Sample(ctx context.Context) hw.Sample
	// Sessions возвращает историю включений из журналов системы.
	Sessions(ctx context.Context) ([]hw.Session, error)
}

// Runner запускает внешнюю команду и возвращает её стандартный вывод.
type Runner func(ctx context.Context, name string, args ...string) ([]byte, error)

// toolDirs — где искать утилиты, если их нет в PATH. Программе, открытой
// значком, macOS не передаёт каталоги Homebrew и MacPorts, а у обычного
// пользователя Debian в PATH нет sbin.
var toolDirs = []string{"/usr/sbin", "/sbin", "/usr/local/sbin", "/usr/local/bin", "/opt/homebrew/bin", "/opt/homebrew/sbin", "/opt/local/sbin", "/opt/local/bin"}

func lookTool(name string) (string, error) {
	path, err := exec.LookPath(name)
	if err != nil && runtime.GOOS != "windows" {
		for _, d := range toolDirs {
			if p, err := exec.LookPath(filepath.Join(d, name)); err == nil {
				return p, nil
			}
		}
	}
	return path, err
}

// runCommand — настоящий запуск. Если вызывающий не назначил срок сам, на
// ответ даётся 20 секунд.
func runCommand(ctx context.Context, name string, args ...string) ([]byte, error) {
	path, err := lookTool(name)
	if err != nil {
		return nil, err
	}
	if _, ok := ctx.Deadline(); !ok {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, 20*time.Second)
		defer cancel()
	}
	cmd := exec.CommandContext(ctx, path, args...)
	hideWindow(cmd)
	// На языке пользователя last и другие утилиты пишут даты по-своему.
	cmd.Env = append(os.Environ(), "LC_ALL=C")
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	err = cmd.Run()
	if ctx.Err() != nil { // оборванный вывод хуже, чем никакой: по нему легко сделать неверный вывод
		return nil, fmt.Errorf("%s не ответила вовремя", name)
	}
	if err != nil && out.Len() == 0 {
		if s := strings.TrimSpace(errb.String()); s != "" {
			return nil, errors.New(s)
		}
		return nil, err
	}
	// Некоторые утилиты (smartctl) сообщают кодом возврата о состоянии
	// накопителя, а вывод при этом полный.
	return out.Bytes(), nil
}

// stableID строит идентификатор устройства, по которому нельзя узнать
// серийный номер: он нужен, чтобы сравнивать замеры разных дней.
func stableID(kind string, parts ...string) string {
	h := sha256.Sum256([]byte("kuznya/" + kind + "/" + strings.Join(parts, "\x00")))
	return kind + "-" + hex.EncodeToString(h[:5])
}

// distinct разводит одинаковые накопители, которые не назвали серийных
// номеров: иначе замер одного достался бы и другому.
func distinct(disks []hw.Disk) []hw.Disk {
	seen := map[string]int{}
	for i := range disks {
		id := disks[i].ID
		if seen[id]++; seen[id] > 1 {
			disks[i].ID = stableID("disk", id, strconv.Itoa(seen[id]))
		}
	}
	return disks
}

func firstNonEmpty(s ...string) string {
	for _, v := range s {
		if v = strings.TrimSpace(v); v != "" {
			return v
		}
	}
	return ""
}
