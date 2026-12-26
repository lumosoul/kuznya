//go:build !windows

package window

import (
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
)

// terminate просит браузер выйти: по этому сигналу он сохраняет профиль.
func terminate(p *os.Process) { _ = p.Signal(syscall.SIGTERM) }

// owner находит браузер, который занял профиль: его номер записан в ссылке
// SingletonLock вида «имя-компьютера-12345». После сбоя ссылка может указывать
// на чужой процесс, поэтому проверяется и командная строка.
func owner(profile string) *os.Process {
	link, err := os.Readlink(filepath.Join(profile, "SingletonLock"))
	if err != nil {
		return nil
	}
	pid, err := strconv.Atoi(link[strings.LastIndexByte(link, '-')+1:])
	if err != nil || pid <= 1 {
		return nil
	}
	cmd, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/cmdline")
	if err != nil { // в macOS каталога /proc нет
		cmd, err = exec.Command("ps", "-ww", "-o", "command=", "-p", strconv.Itoa(pid)).Output()
	}
	if err != nil || !strings.Contains(string(cmd), "--user-data-dir="+profile) {
		return nil
	}
	p, err := os.FindProcess(pid)
	if err != nil {
		return nil
	}
	return p
}
