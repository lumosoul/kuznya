package bench

import (
	"sync"
	"time"
	"unsafe"
)

var (
	procCounter   = kernel32.NewProc("QueryPerformanceCounter")
	procFrequency = kernel32.NewProc("QueryPerformanceFrequency")
)

var counterHz = sync.OnceValue(func() int64 {
	var hz int64
	procFrequency.Call(uintptr(unsafe.Pointer(&hz)))
	return max(hz, 1)
})

// clock возвращает точное время. Обычные часы Go в Windows идут шагами до
// 15 мс, и замер в доли миллисекунды по ним показал бы чепуху.
func clock() time.Duration {
	var n int64
	procCounter.Call(uintptr(unsafe.Pointer(&n)))
	hz := counterHz()
	return time.Duration(n/hz)*time.Second + time.Duration(n%hz*int64(time.Second)/hz)
}
