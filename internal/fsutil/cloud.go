package fsutil

// Windows file attributes that say where a file's data is. They are listed
// here (not taken from x/sys/windows) so the rule below is tested on every
// system.
const (
	winAttrDirectory          = 0x00000010
	winAttrOffline            = 0x00001000
	winAttrRecallOnOpen       = 0x00040000
	winAttrRecallOnDataAccess = 0x00400000
)

// windowsLocalBytes is the space a Windows entry takes on this computer,
// given its attributes and length. Folders count as 0. Cloud files whose
// data is not downloaded (OneDrive and other "online-only" files, which
// Windows fetches when they are opened) and offline files take no space
// here, so they count as 0 too; Go reports these as irregular files with
// their full length. Every other file counts at its length, because
// Windows does not report cluster use without opening the file.
func windowsLocalBytes(attrs uint32, size int64) int64 {
	if attrs&winAttrDirectory != 0 {
		return 0
	}
	if attrs&(winAttrRecallOnDataAccess|winAttrRecallOnOpen|winAttrOffline) != 0 {
		return 0
	}
	return size
}
