package fsutil

import "fmt"

// SameVolume reports whether a and b are stored on the same volume (drive),
// so that moving something from a to b would free no space. a is not
// followed if it is a symbolic link (the link itself lives where it is);
// b is followed (a destination folder may be reached through a link, such as
// /Volumes/MyDrive).
//
// Two paths count as the same volume when the operating system says they are
// on the same device, or when their volumes report exactly the same size and
// free space: that is how macOS reports APFS volumes sharing one container
// (for example / and /System/Volumes/Data), and moving between those frees
// nothing either.
func SameVolume(a, b string) (bool, error) {
	same, err := sameVolume(a, b)
	if err != nil {
		return false, err
	}
	if same {
		return true, nil
	}
	sa, errA := FreeSpace(a)
	sb, errB := FreeSpace(b)
	if errA == nil && errB == nil && sa.Total > 0 && sa == sb {
		return true, nil
	}
	return false, nil
}

func errNoVolume(p string) error {
	return fmt.Errorf("cannot tell which drive %s is on", p)
}
