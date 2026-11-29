//go:build linux

package trash

import "os"

// systemMountPoints reads the mount points from /proc/self/mountinfo. It
// lists every mount the process can see, bind mounts included.
func systemMountPoints() ([]string, error) {
	f, err := os.Open("/proc/self/mountinfo")
	if err != nil {
		return nil, errNoMountTable
	}
	defer f.Close()
	mps, err := parseMountinfo(f)
	if err != nil {
		return nil, errNoMountTable
	}
	return mps, nil
}
