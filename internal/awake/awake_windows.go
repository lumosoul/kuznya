package awake

import (
	"sync"
	"time"

	"golang.org/x/sys/windows"
)

var procExecutionState = windows.NewLazySystemDLL("kernel32.dll").NewProc("SetThreadExecutionState")

// Hold удерживает компьютер от сна, пока не вызовут возвращённую функцию.
// Разовый вызов сбрасывает отсчёт простоя, поэтому повторяется: постоянный
// запрет Windows привязала бы к потоку, а потоки Go свои горутины меняют.
func Hold() func() {
	stop := make(chan struct{})
	go func() {
		tick := time.NewTicker(20 * time.Second)
		defer tick.Stop()
		for {
			procExecutionState.Call(1 | 2) // ES_SYSTEM_REQUIRED | ES_DISPLAY_REQUIRED
			select {
			case <-stop:
				return
			case <-tick.C:
			}
		}
	}()
	return sync.OnceFunc(func() { close(stop) })
}
