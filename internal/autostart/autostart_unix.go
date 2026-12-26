//go:build !windows && !darwin

package autostart

import (
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
)

func path() string {
	dir := os.Getenv("XDG_CONFIG_HOME")
	if !filepath.IsAbs(dir) {
		home, _ := os.UserHomeDir()
		dir = filepath.Join(home, ".config")
	}
	return filepath.Join(dir, "autostart", "kuznya-collect.desktop")
}

func install(program string) error { return writeFile(path(), desktopEntry(program)) }
func uninstall() error             { return removeFile(path()) }
func installed() bool              { return exists(path()) }

// spawn запускает сборщик отдельно от программы: он должен пережить её
// закрытие.
func spawn(program string) error {
	cmd := exec.Command(program, Args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		return err
	}
	return cmd.Process.Release()
}
