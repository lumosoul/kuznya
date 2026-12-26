//go:build !windows

package bench

import "time"

var started = time.Now()

// clock возвращает точное время с начала работы программы.
func clock() time.Duration { return time.Since(started) }
