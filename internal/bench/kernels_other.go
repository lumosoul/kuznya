//go:build !amd64 && !arm64

package bench

import "unsafe"

const hasAsm = false

func chainAsm(n uint64) uint64                      { return 64 * n }
func fmaAsm(s *[56]float64, a float64, n uint64)    { fmaGeneric(s, a, n) }
func readAsm(p unsafe.Pointer, n uintptr) uint64    { return readGeneric(p, n) }
func fillAsm(p unsafe.Pointer, n uintptr, v uint64) { fillGeneric(p, n, v) }
