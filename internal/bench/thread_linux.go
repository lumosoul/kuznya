package bench

import "golang.org/x/sys/unix"

// pinThread закрепляет текущий поток ОС за логическим процессором.
func pinThread(cpu int) bool {
	var set unix.CPUSet
	set.Set(cpu)
	return unix.SchedSetaffinity(0, &set) == nil
}

// allowedCPUs возвращает процессоры, на которых процессу разрешено работать:
// в контейнере или под taskset это не все.
func allowedCPUs() []int {
	var set unix.CPUSet
	if unix.SchedGetaffinity(0, &set) != nil {
		return nil
	}
	var out []int
	for i := range len(set) * 64 {
		if set.IsSet(i) {
			out = append(out, i)
		}
	}
	return out
}

// lowerPriority уступает дорогу интерфейсу: нагрузка занимает всё свободное
// время, но не вытесняет другие программы.
func lowerPriority() { _ = unix.Setpriority(unix.PRIO_PROCESS, unix.Gettid(), 5) }
