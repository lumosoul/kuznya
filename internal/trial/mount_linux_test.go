package trial

import "testing"

func TestNearestMount(t *testing.T) {
	// Разметка Fedora: корень и /home — подтома одной btrfs.
	const info = `62 1 0:33 /root / rw,relatime shared:1 - btrfs /dev/nvme0n1p3 rw,subvolid=257,subvol=/root
37 62 0:33 /home /home rw,relatime shared:86 - btrfs /dev/nvme0n1p3 rw,subvolid=256,subvol=/home
90 62 259:2 / /boot rw,relatime shared:88 - ext4 /dev/nvme0n1p2 rw
95 62 8:17 / /mnt/Мои\040файлы rw,relatime shared:90 - ext4 /dev/sdb1 rw
40 62 0:38 / /tmp rw,nosuid,nodev shared:19 - tmpfs tmpfs rw
`
	for dir, want := range map[string]string{"/home/ivan/.cache/kuznya": "/home", "/homework": "/", "/var/cache": "/", "/mnt/Мои файлы/x": "/mnt/Мои файлы", "/tmp": "/tmp", "/tmp/a": "/tmp"} {
		if got := nearestMount(dir, info); got != want {
			t.Errorf("%s: %q, а нужно %q", dir, got, want)
		}
	}
}
