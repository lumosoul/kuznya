package autostart

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

func path() string {
	home, _ := os.UserHomeDir()
	return filepath.Join(home, "Library", "LaunchAgents", agentLabel+".plist")
}

func domain() string { return "gui/" + strconv.Itoa(os.Getuid()) }

func install(program string) error { return writeFile(path(), launchAgent(program)) }

func uninstall() error {
	_ = exec.Command("launchctl", "bootout", domain()+"/"+agentLabel).Run()
	return removeFile(path())
}

func installed() bool { return exists(path()) }

// spawn поручает запуск системе: она же перезапустит сборщик после входа.
func spawn(string) error {
	_ = exec.Command("launchctl", "bootout", domain()+"/"+agentLabel).Run()
	// bootout не ждёт, пока прежний сборщик завершится, и до этого времени
	// bootstrap отвечает «5: Input/output error».
	var out []byte
	var err error
	for range 8 {
		if out, err = exec.Command("launchctl", "bootstrap", domain(), path()).CombinedOutput(); err == nil {
			return nil
		}
		time.Sleep(400 * time.Millisecond)
	}
	var code *exec.ExitError
	if text := strings.TrimSpace(string(out)); errors.As(err, &code) && text != "" {
		return fmt.Errorf("launchctl: %s", text)
	}
	return err
}
