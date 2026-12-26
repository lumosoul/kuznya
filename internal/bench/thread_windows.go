package bench

import (
	"math/bits"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	kernel32            = windows.NewLazySystemDLL("kernel32.dll")
	procGetThread       = kernel32.NewProc("GetCurrentThread")
	procSetAffinity     = kernel32.NewProc("SetThreadGroupAffinity")
	procSetPriority     = kernel32.NewProc("SetThreadPriority")
	procGroupCount      = kernel32.NewProc("GetActiveProcessorGroupCount")
	procProcessAffinity = kernel32.NewProc("GetProcessAffinityMask")
)

// pinThread закрепляет текущий поток ОС за логическим процессором. Больше 64
// процессоров Windows делит на группы, и номер складывается из группы и места
// в ней.
func pinThread(cpu int) bool {
	if cpu < 0 {
		return false
	}
	to := struct {
		mask  uintptr
		group uint16
		_     [3]uint16
	}{1 << (cpu % 64), uint16(cpu / 64), [3]uint16{}}
	th, _, _ := procGetThread.Call()
	r, _, _ := procSetAffinity.Call(th, uintptr(unsafe.Pointer(&to)), 0)
	return r != 0
}

// allowedCPUs возвращает процессоры, на которых процессу разрешено работать.
// Когда групп несколько, такого списка у Windows нет, и доступны все.
func allowedCPUs() []int {
	if n, _, _ := procGroupCount.Call(); n > 1 {
		return nil
	}
	var proc, sys uint64
	r, _, _ := procProcessAffinity.Call(uintptr(syscall.Handle(windows.CurrentProcess())), uintptr(unsafe.Pointer(&proc)), uintptr(unsafe.Pointer(&sys)))
	if r == 0 {
		return nil
	}
	var out []int
	for ; proc != 0; proc &= proc - 1 {
		out = append(out, bits.TrailingZeros64(proc))
	}
	return out
}

func lowerPriority() {
	th, _, _ := procGetThread.Call()
	const belowNormal = ^uintptr(0) // THREAD_PRIORITY_BELOW_NORMAL = −1
	procSetPriority.Call(th, belowNormal)
}
