//go:build !windows

package window

import (
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"testing"
	"time"
)

// browserStub — «браузер», который, как на macOS, не выходит сам.
func browserStub(t *testing.T) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "браузер")
	if err := os.WriteFile(p, []byte("#!/bin/sh\ntrap 'exit 0' TERM\nwhile :; do sleep 0.05; done\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestClose(t *testing.T) {
	t.Setenv("KUZNYA_BROWSER", browserStub(t))
	w, err := Open("http://127.0.0.1:1/", t.TempDir())
	if err != nil || !w.Own {
		t.Fatalf("%+v, %v", w, err)
	}
	select {
	case <-w.Done():
		t.Fatal("браузер вышел раньше времени")
	case <-time.After(200 * time.Millisecond):
	}
	w.Close()
	select {
	case <-w.Done():
	default:
		t.Error("браузер остался работать")
	}
}

// Окно открыл уже работавший браузер с тем же профилем.
func TestCloseOwner(t *testing.T) {
	stub, profile := browserStub(t), t.TempDir()
	for _, mine := range []bool{true, false} {
		arg := "--user-data-dir=" + profile
		if !mine {
			arg = "--чужой-процесс"
		}
		cmd := exec.Command("/bin/sh", stub, arg)
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		exited := make(chan struct{})
		go func() { _ = cmd.Wait(); close(exited) }()
		time.Sleep(150 * time.Millisecond) // оболочка должна поставить ловушку
		lock := filepath.Join(profile, "SingletonLock")
		_ = os.Remove(lock)
		if err := os.Symlink("мой-компьютер-"+strconv.Itoa(cmd.Process.Pid), lock); err != nil {
			t.Fatal(err)
		}
		done := make(chan struct{})
		close(done)
		(&Window{Own: true, profile: profile, done: done}).Close()
		select {
		case <-exited:
			if !mine {
				t.Error("завершён чужой процесс")
			}
		case <-time.After(700 * time.Millisecond):
			if mine {
				t.Error("браузер остался работать")
			}
			_ = cmd.Process.Kill()
			<-exited
		}
	}
}
