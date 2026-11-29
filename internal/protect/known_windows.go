//go:build windows

package protect

import "golang.org/x/sys/windows"

// knownFolders returns where Windows keeps the standard folders of the
// person running askclean (they may be in OneDrive or on another drive).
func knownFolders() []string {
	ids := []*windows.KNOWNFOLDERID{
		windows.FOLDERID_Desktop, windows.FOLDERID_Documents, windows.FOLDERID_Downloads,
		windows.FOLDERID_Pictures, windows.FOLDERID_Music, windows.FOLDERID_Videos,
		windows.FOLDERID_Favorites, windows.FOLDERID_Contacts, windows.FOLDERID_Links,
		windows.FOLDERID_SavedGames, windows.FOLDERID_CameraRoll, windows.FOLDERID_Screenshots,
		windows.FOLDERID_SkyDrive,
	}
	var out []string
	for _, id := range ids {
		if p, err := windows.KnownFolderPath(id, windows.KF_FLAG_DONT_VERIFY); err == nil && p != "" {
			out = append(out, p)
		}
	}
	return out
}
