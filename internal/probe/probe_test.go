package probe

import (
	"context"
	"runtime"
	"strings"
	"testing"
	"time"
)

// Команда, которой не хватило времени, не выдаёт начало ответа за весь ответ.
func TestRunCommandCutShort(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("нужна оболочка sh")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 300*time.Millisecond)
	defer cancel()
	b, err := runCommand(ctx, "sh", "-c", "echo начало; exec sleep 5")
	if err == nil || len(b) > 0 {
		t.Errorf("%q, %v", b, err)
	}
	if b, err = runCommand(t.Context(), "sh", "-c", "echo всё; exit 4"); err != nil || strings.TrimSpace(string(b)) != "всё" {
		t.Errorf("код возврата smartctl принят за сбой: %q, %v", b, err)
	}
}
