//go:build linux || android

package protect

import "os"

// mountTable lists the folders where drives and volumes are mounted.
var mountTable = func() ([]string, error) {
	data, err := os.ReadFile("/proc/self/mountinfo")
	if err == nil {
		return parseMountInfo(data), nil
	}
	if data, err2 := os.ReadFile("/proc/mounts"); err2 == nil {
		return parseProcMounts(data), nil
	}
	return nil, err
}
