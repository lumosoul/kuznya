package trial

import "golang.org/x/sys/unix"

// Домашние папки на Mac лежат на отдельном томе, хотя путь этого не выдаёт:
// для /Users ядро отвечает /System/Volumes/Data.
func mountPoint(dir string) string {
	var st unix.Statfs_t
	if unix.Statfs(dir, &st) != nil {
		return ""
	}
	return unix.ByteSliceToString(st.Mntonname[:])
}
