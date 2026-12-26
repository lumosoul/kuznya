package cpuid

import (
	"runtime"
	"testing"
)

func TestSelfReport(t *testing.T) {
	base, boost := Clocks()
	t.Logf("%q, %d/%d МГц", Brand(), base, boost)
	if runtime.GOARCH == "amd64" && Brand() == "" {
		t.Error("процессор x86 обязан сообщать своё имя")
	}
	if boost > 0 && boost < base {
		t.Errorf("предельная частота %d ниже базовой %d", boost, base)
	}
}
