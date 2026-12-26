package bench

import (
	"time"

	"golang.org/x/sys/windows"
)

// cpuTime возвращает процессорное время, потраченное этой программой.
func cpuTime() time.Duration {
	var created, exited, kernel, user windows.Filetime
	if windows.GetProcessTimes(windows.CurrentProcess(), &created, &exited, &kernel, &user) != nil {
		return 0
	}
	// Это длительность в единицах по 100 нс, а не дата.
	d := func(f windows.Filetime) int64 { return (int64(f.HighDateTime)<<32 | int64(f.LowDateTime)) * 100 }
	return time.Duration(d(kernel) + d(user))
}
