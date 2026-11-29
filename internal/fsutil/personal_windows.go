//go:build windows

package fsutil

import "golang.org/x/sys/windows"

// systemPersonal returns where Windows keeps the person's own folders; they
// may be moved to OneDrive or another drive.
func systemPersonal(string) []string {
	ids := []*windows.KNOWNFOLDERID{
		windows.FOLDERID_Desktop, windows.FOLDERID_Documents, windows.FOLDERID_Downloads,
		windows.FOLDERID_Pictures, windows.FOLDERID_Music, windows.FOLDERID_Videos,
	}
	var out []string
	for _, id := range ids {
		if p, err := windows.KnownFolderPath(id, windows.KF_FLAG_DONT_VERIFY); err == nil && p != "" {
			out = append(out, p)
		}
	}
	return out
}
