package window

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestArgs(t *testing.T) {
	a := strings.Join(args("http://127.0.0.1:1/", "/данные/окно"), " ")
	for _, want := range []string{"--app=http://127.0.0.1:1/", "--user-data-dir=/данные/окно", "--disable-extensions"} {
		if !strings.Contains(a, want) {
			t.Errorf("нет параметра %s", want)
		}
	}
	// Защиту браузера программа не ослабляет.
	for _, bad := range []string{"no-sandbox", "disable-web-security", "remote-debugging"} {
		if strings.Contains(a, bad) {
			t.Errorf("опасный параметр %s", bad)
		}
	}
}

func TestBrowser(t *testing.T) {
	mine := filepath.Join(t.TempDir(), "браузер")
	t.Setenv("KUZNYA_BROWSER", mine)
	if p, ok := Browser(); !ok || p != mine {
		t.Errorf("выбранный браузер не взят: %q", p)
	}
	for _, c := range candidates() {
		if c == "" {
			t.Error("пустой кандидат")
		}
	}
}
