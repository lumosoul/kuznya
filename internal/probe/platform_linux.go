package probe

import "syscall"

// New возвращает доступ к железу этого компьютера.
func New() Prober {
	p := newLinuxProbe("/", runCommand)
	p.statfs = func(path string) (int64, int64, bool) {
		var st syscall.Statfs_t
		if err := syscall.Statfs(path, &st); err != nil {
			return 0, 0, false
		}
		return int64(st.Blocks) * int64(st.Bsize), int64(st.Bavail) * int64(st.Bsize), true
	}
	return p
}
