package fsutil

import (
	"context"
	"os/exec"
	"strings"

	"golang.org/x/sys/unix"
)

// VolumeParts lists the volumes of the APFS container that holds path, as
// `diskutil apfs list` reports them (read-only, no administrator rights
// needed). It returns nil, nil on other systems.
func VolumeParts(ctx context.Context, path string) ([]VolumePart, error) {
	var st unix.Statfs_t
	if err := unix.Statfs(path, &st); err != nil {
		return nil, err
	}
	dev := strings.TrimPrefix(unix.ByteSliceToString(st.Mntfromname[:]), "/dev/")
	out, err := exec.CommandContext(ctx, "/usr/sbin/diskutil", "apfs", "list", "-plist").Output()
	if err != nil {
		return nil, err
	}
	return containerParts(out, dev)
}
