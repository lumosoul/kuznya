//go:build !windows

package main

import (
	"os"
	"os/exec"
	"strconv"
	"strings"
	"syscall"

	"golang.org/x/sys/unix"

	"kuznya/internal/ru"
)

func prepareConsole() {}
func hideConsole()    {}

// terminal сообщает, подключён ли к программе терминал. Проверить, что это
// символьное устройство, мало: таким же выглядит /dev/null.
func terminal(f *os.File) bool {
	_, err := unix.IoctlGetTermios(int(f.Fd()), getTermios)
	return err == nil
}

// showError показывает ошибку окном, если программу запустили значком: иначе
// она молча не открылась бы.
func showError(err error) {
	if len(os.Args) > 1 || os.Getenv("KUZNYA_NO_WINDOW") != "" || terminal(os.Stderr) {
		return
	}
	for _, c := range dialogs(ru.Upper(err.Error())) {
		if p, e := exec.LookPath(c[0]); e == nil {
			_ = exec.Command(p, c[1:]...).Run()
			return
		}
	}
}

const relaunched = "KUZNYA_RELAUNCHED"

// relaunch отвязывает программу от Finder и возвращает true, если дальше
// работает новый процесс. macOS не запускает приложение второй раз, пока оно
// работает: щелчок по значку ничего бы не делал, хотя окно уже закрыто или
// потерялось за другими. Поэтому приложение только запускает саму программу.
func relaunch() bool {
	exe, err := os.Executable()
	if err != nil || len(os.Args) > 1 || os.Getppid() != 1 || os.Getenv(relaunched) != "" || !strings.Contains(exe, ".app/Contents/MacOS/") {
		return false
	}
	cmd := exec.Command(exe)
	cmd.Env = append(os.Environ(), relaunched+"=1")
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	return cmd.Start() == nil
}

// lowPriority уступает процессор всем остальным программам. В Linux приоритет
// у каждого потока свой, а новые потоки берут его у создавшего, поэтому
// меняются все уже запущенные.
func lowPriority() {
	_ = syscall.Setpriority(syscall.PRIO_PROCESS, 0, 10)
	tasks, _ := os.ReadDir("/proc/self/task")
	for _, t := range tasks {
		if id, err := strconv.Atoi(t.Name()); err == nil {
			_ = syscall.Setpriority(syscall.PRIO_PROCESS, id, 10)
		}
	}
}
