//go:build amd64 || arm64

package bench

import "unsafe"

//go:noescape
func chainAsm(n uint64) uint64

//go:noescape
func fmaAsm(s *[56]float64, a float64, n uint64)

//go:noescape
func readAsm(p unsafe.Pointer, n uintptr) uint64

//go:noescape
func fillAsm(p unsafe.Pointer, n uintptr, v uint64)

const hasAsm = true
