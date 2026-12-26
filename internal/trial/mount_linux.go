package trial

import (
	"os"
	"strings"
)

func mountPoint(dir string) string {
	b, err := os.ReadFile("/proc/self/mountinfo")
	if err != nil {
		return ""
	}
	return nearestMount(dir, string(b))
}

// nearestMount выбирает из /proc/self/mountinfo самую глубокую точку
// подключения над каталогом. Номер устройства для этого не годится: у
// подтомов btrfs он у каждого свой.
func nearestMount(dir, mountinfo string) string {
	best := ""
	for _, l := range strings.Split(mountinfo, "\n") {
		f := strings.Fields(l)
		if len(f) < 5 {
			continue
		}
		p := strings.NewReplacer(`\040`, " ", `\011`, "\t", `\012`, "\n", `\134`, `\`).Replace(f[4])
		if len(p) >= len(best) && (p == "/" || dir == p || strings.HasPrefix(dir, p+"/")) {
			best = p
		}
	}
	return best
}
