// Package bench нагружает железо и измеряет его: процессор, память и
// накопитель. Каждый блок вычислений проверяется по заранее известному
// ответу, поэтому нагрузка заодно находит ошибки.
package bench

import (
	"math"
	"time"
	"unsafe"

	"golang.org/x/sys/cpu"
)

// hasFMA — есть ли аппаратное умножение со сложением. На arm64 оно
// обязательно, на x86 появилось в 2013 году.
var hasFMA = hasAsm && (cpu.ARM64.HasASIMD || cpu.X86.HasFMA && cpu.X86.HasAVX2)

// chainOps — сколько тактов занимает один шаг chainAsm.
const chainOps = 64

// clockMHz измеряет частоту ядра, на котором выполняется поток. Считает не
// счётчик ОС, а само ядро: время делится на число зависимых сложений. Второе
// значение ложно, если ядро ошиблось в сложении.
func clockMHz(d time.Duration) (float64, bool) {
	n := uint64(max(d.Nanoseconds(), 1000)) * 3 / chainOps // около 3 ГГц
	t := clock()
	got := chainAsm(n)
	e := (clock() - t).Nanoseconds()
	if e <= 0 {
		return 0, true
	}
	return float64(n*chainOps) / float64(e) * 1000, got == n*chainOps
}

const fmaStep = 0.0009765625 // 2⁻¹⁰: вращение медленное, величины не растут

func fmaInit() (s [56]float64) {
	for i := range s {
		s[i] = 1 + float64(i)/64
	}
	return
}

func fmaGeneric(s *[56]float64, a float64, n uint64) {
	for ; n > 0; n-- {
		for g := 0; g < 56; g += 8 {
			for i := g; i < g+4; i++ {
				s[i] = math.FMA(s[i+4], a, s[i])
			}
			for i := g; i < g+4; i++ {
				s[i+4] = math.FMA(-s[i], a, s[i+4])
			}
		}
	}
}

func fold(s *[56]float64) uint64 {
	h := uint64(14695981039346656037)
	for _, v := range s {
		h = (h ^ math.Float64bits(v)) * 1099511628211
	}
	return h
}

func readGeneric(p unsafe.Pointer, n uintptr) uint64 {
	sum := uint64(0)
	for _, v := range unsafe.Slice((*uint64)(p), n/8) {
		sum += v
	}
	return sum
}

func fillGeneric(p unsafe.Pointer, n uintptr, v uint64) {
	s := unsafe.Slice((*uint64)(p), n/8)
	for i := range s {
		s[i] = v
	}
}
