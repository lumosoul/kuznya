package awake

import (
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"
)

// Удержание снимается, когда его отпускают и когда закрывается ввод.
func TestTether(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("в Windows помощника нет")
	}
	cmd := exec.Command("cat")
	free := tether(cmd)
	if cmd.Process == nil {
		t.Fatal("помощник не запущен")
	}
	done := make(chan struct{})
	go func() { free(); close(done) }()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("помощник не завершился")
	}
	tether(exec.Command("/нет/такой/программы"))() // отсутствие помощника не мешает
	from := time.Now()
	tether(exec.Command("sleep", "60"))() // на ввод не смотрит и сама не выйдет
	if d := time.Since(from); d > 4*time.Second {
		t.Errorf("зависший помощник задержал испытание на %v", d)
	}
}

func TestHold(t *testing.T) {
	list := func() string {
		b, _ := exec.Command("systemd-inhibit", "--list", "--no-legend", "--no-pager").Output()
		return string(b)
	}
	// Рядом могут идти чужие испытания, поэтому считается только свой помощник:
	// процесс, который запустил этот тест.
	held := func() bool {
		for _, l := range strings.Split(list(), "\n") {
			f := strings.Fields(l) // кто, номер и имя пользователя, номер процесса…
			if len(f) < 4 || f[0] != "Кузня" {
				continue
			}
			if b, err := os.ReadFile("/proc/" + f[3] + "/status"); err == nil && strings.Contains(string(b), "\nPPid:\t"+strconv.Itoa(os.Getpid())+"\n") {
				return true
			}
		}
		return false
	}
	free := Hold()
	defer free()
	if runtime.GOOS != "linux" {
		return
	}
	if _, err := exec.LookPath("systemd-inhibit"); err != nil || list() == "" {
		t.Skip("здесь нет logind")
	}
	for range 50 {
		if held() {
			free()
			if held() {
				t.Error("удержание не снято")
			}
			return
		}
		time.Sleep(40 * time.Millisecond)
	}
	t.Skip("logind не разрешил удержание")
}
