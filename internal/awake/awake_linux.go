package awake

import (
	"os/exec"
	"syscall"
)

// Hold удерживает компьютер от сна, пока не вызовут возвращённую функцию.
func Hold() func() {
	cmd := exec.Command("systemd-inhibit", "--what=idle:sleep", "--who=Кузня", "--why=Идёт испытание", "cat")
	// Без терминала: иначе на сервере утилита спросила бы пароль.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	return tether(cmd)
}
