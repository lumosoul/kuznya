//go:build !amd64

// Package cpuid читает сведения, которые процессор x86 сообщает о себе сам.
package cpuid

// Clocks вне x86 ничего не знает.
func Clocks() (base, boost int) { return 0, 0 }

// Brand вне x86 ничего не знает.
func Brand() string { return "" }
