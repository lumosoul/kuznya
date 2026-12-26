package main

import (
	"os"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"

	"kuznya/internal/ru"
)

var (
	kernel32              = windows.NewLazySystemDLL("kernel32.dll")
	procGetConsoleList    = kernel32.NewProc("GetConsoleProcessList")
	procFreeConsole       = kernel32.NewProc("FreeConsole")
	procGetConsoleWindow  = kernel32.NewProc("GetConsoleWindow")
	procSetConsoleOutputC = kernel32.NewProc("SetConsoleOutputCP")
)

// prepareConsole включает цвет и русские буквы в старых консолях.
func prepareConsole() {
	for _, f := range []*os.File{os.Stdout, os.Stderr} {
		var mode uint32
		h := windows.Handle(f.Fd())
		if windows.GetConsoleMode(h, &mode) == nil {
			_ = windows.SetConsoleMode(h, mode|windows.ENABLE_VIRTUAL_TERMINAL_PROCESSING)
		}
	}
	const utf8 = 65001
	procSetConsoleOutputC.Call(utf8)
}

// hideConsole убирает пустую консоль, которую Windows создаёт для программы,
// запущенной двойным щелчком. Консоль, из которой программу запустил сам
// пользователь, остаётся.
func hideConsole() {
	var ids [2]uint32
	if n, _, _ := procGetConsoleList.Call(uintptr(unsafe.Pointer(&ids[0])), 2); n == 1 {
		procFreeConsole.Call()
	}
}

func relaunch() bool { return false }

// showError показывает ошибку окном, если консоли у программы нет. Фоновый
// сборщик никого не отвлекает.
func showError(err error) {
	if w, _, _ := procGetConsoleWindow.Call(); w != 0 || (len(os.Args) > 1 && os.Args[1] == "collect") {
		return
	}
	text, e1 := syscall.UTF16PtrFromString(ru.Upper(err.Error()))
	title, e2 := syscall.UTF16PtrFromString("Кузня")
	if e1 == nil && e2 == nil {
		_, _ = windows.MessageBox(0, text, title, windows.MB_OK|windows.MB_ICONERROR)
	}
}

// lowPriority уступает процессор всем остальным программам.
func lowPriority() {
	_ = windows.SetPriorityClass(windows.CurrentProcess(), windows.BELOW_NORMAL_PRIORITY_CLASS)
}
