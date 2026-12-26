// Package autostart включает фоновый сбор статистики при входе в систему.
// Всё делается в профиле пользователя и без прав администратора.
package autostart

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

// Args — с какими аргументами система запускает программу.
var Args = []string{"collect"}

// program возвращает путь к исполняемому файлу программы.
func program() (string, error) {
	p, err := os.Executable()
	if err != nil {
		return "", err
	}
	if r, err := filepath.EvalSymlinks(p); err == nil {
		p = r
	}
	return p, nil
}

// ErrTemporary — программа работает из копии, которую система скоро удалит. Так
// Windows запускает файл прямо из архива, а macOS — приложение, не перенесённое
// в «Программы». Сбор, включённый из такой копии, пропал бы после перезагрузки.
var ErrTemporary = errors.New(temporaryText())

func temporaryText() string {
	if runtime.GOOS == "darwin" {
		return "macOS запустила временную копию программы. Перенесите Kuznya в «Программы», выполните в Терминале команду xattr -dr com.apple.quarantine /Applications/Kuznya.app, откройте программу снова и включите сбор"
	}
	return "программа запущена из временной копии. Распакуйте архив или перенесите её в постоянную папку, откройте оттуда и включите сбор снова"
}

func temporary(program string) bool {
	tmp := os.TempDir()
	if r, err := filepath.EvalSymlinks(tmp); err == nil {
		tmp = r
	}
	rel, err := filepath.Rel(tmp, program)
	return err == nil && filepath.IsLocal(rel) || strings.Contains(program, "/AppTranslocation/")
}

// Enable включает запуск при входе в систему и сразу запускает сборщик.
func Enable() error {
	p, err := program()
	if err != nil {
		return err
	}
	if temporary(p) {
		return ErrTemporary
	}
	if err := install(p); err != nil {
		return err
	}
	return spawn(p)
}

// Disable выключает запуск при входе. Уже запущенный сборщик заметит это сам
// и завершится.
func Disable() error { return uninstall() }

// Enabled сообщает, включён ли запуск при входе.
func Enabled() bool { return installed() }
