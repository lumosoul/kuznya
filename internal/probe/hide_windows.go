package probe

import (
	"os/exec"
	"syscall"
)

// hideWindow не даёт вспомогательным утилитам мигать чёрным окном.
func hideWindow(c *exec.Cmd) {
	c.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000}
}
