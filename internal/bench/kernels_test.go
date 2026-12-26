package bench

import (
	"testing"
	"time"
	"unsafe"
)

func TestChain(t *testing.T) {
	for _, n := range []uint64{1, 2, 1000} {
		if got := chainAsm(n); got != 64*n {
			t.Errorf("%d: %d", n, got)
		}
	}
	best := 0.0
	for range 50 {
		f, ok := clockMHz(500 * time.Microsecond)
		if !ok {
			t.Fatal("ошибка сложения")
		}
		best = max(best, f)
	}
	t.Logf("частота ядра %.0f МГц", best)
	if hasAsm && (best < 100 || best > 8000) {
		t.Errorf("частота неправдоподобна: %.0f", best)
	}
}

// Векторный блок обязан побитово совпадать с эталоном: на этом держится
// поиск ошибок вычислений.
func TestFMA(t *testing.T) {
	for _, n := range []uint64{1, 7, 4096} {
		want, got := fmaInit(), fmaInit()
		fmaGeneric(&want, fmaStep, n)
		if hasFMA {
			fmaAsm(&got, fmaStep, n)
		} else {
			fmaGeneric(&got, fmaStep, n)
		}
		if got != want {
			t.Fatalf("n=%d: расхождение с эталоном", n)
		}
		for _, v := range got {
			if v > 4 || v < -4 {
				t.Fatalf("величина ушла за пределы: %v", v)
			}
		}
	}
}

func TestMemoryKernels(t *testing.T) {
	b := alignedWords(4096)
	p := unsafe.Pointer(&b[0])
	x := uint64(88172645463325252)
	for i := range b {
		x ^= x << 13
		x ^= x >> 7
		x ^= x << 17
		b[i] = x
	}
	n := uintptr(len(b) * 8)
	if got, want := readAsm(p, n), readGeneric(p, n); got != want {
		t.Errorf("чтение: %x, эталон %x", got, want)
	}
	if got, want := readAsm(p, 256), readGeneric(p, 256); got != want {
		t.Errorf("короткое чтение: %x, эталон %x", got, want)
	}
	last := b[len(b)-16:]
	keep := append([]uint64(nil), last...)
	fillAsm(p, n-128, 0xA5A5A5A55A5A5A5A)
	for i, v := range b[:len(b)-16] {
		if v != 0xA5A5A5A55A5A5A5A {
			t.Fatalf("слово %d не записано: %x", i, v)
		}
	}
	for i := range last {
		if last[i] != keep[i] {
			t.Fatal("запись вышла за границу")
		}
	}
}

// Короткие замеры держатся на точных часах: шаг должен быть мельче
// микросекунды, а ход совпадать с обычным временем.
func TestClock(t *testing.T) {
	step := time.Hour
	for range 1000 {
		a := clock()
		b := clock()
		for b == a {
			b = clock()
		}
		step = min(step, b-a)
	}
	if step <= 0 || step > time.Microsecond {
		t.Errorf("шаг часов %v", step)
	}
	wall, from := time.Now(), clock()
	time.Sleep(200 * time.Millisecond)
	if a, b := clock()-from, time.Since(wall); (a - b).Abs() > 40*time.Millisecond {
		t.Errorf("точные часы насчитали %v, обычные %v", a, b)
	}
}
