//go:build !windows

package bench

import (
	"syscall"
	"time"
)

// cpuTime возвращает процессорное время, потраченное этой программой.
func cpuTime() time.Duration {
	var u syscall.Rusage
	if syscall.Getrusage(syscall.RUSAGE_SELF, &u) != nil {
		return 0
	}
	return time.Duration(u.Utime.Nano() + u.Stime.Nano())
}
