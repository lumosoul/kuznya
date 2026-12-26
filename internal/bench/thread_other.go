//go:build !linux && !windows

package bench

// macOS не даёт программам выбирать ядро: потоки распределяет система.
func pinThread(int) bool { return false }
func allowedCPUs() []int { return nil }
func lowerPriority()     {}
