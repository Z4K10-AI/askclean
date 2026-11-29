package scan

import (
	"path/filepath"
	"strings"
)

// mediaKind says what sort of personal media a file extension stands for.
type mediaKind int

const (
	notMedia mediaKind = iota
	mediaVideo
	mediaPhoto
	mediaAudio
)

// mediaExt lists the extensions of photos, videos and music. A folder that
// is mostly made of these is very likely the person's own media, which cannot
// be downloaded again.
var mediaExt = map[string]mediaKind{
	// video
	".mp4": mediaVideo, ".mov": mediaVideo, ".mkv": mediaVideo, ".avi": mediaVideo,
	".m4v": mediaVideo, ".webm": mediaVideo, ".wmv": mediaVideo, ".flv": mediaVideo,
	".mpg": mediaVideo, ".mpeg": mediaVideo, ".mts": mediaVideo, ".m2ts": mediaVideo,
	".3gp": mediaVideo, ".vob": mediaVideo, ".insv": mediaVideo, ".lrv": mediaVideo,
	".braw": mediaVideo, ".r3d": mediaVideo, ".mxf": mediaVideo,
	// photo
	".heic": mediaPhoto, ".heif": mediaPhoto, ".jpg": mediaPhoto, ".jpeg": mediaPhoto,
	".png": mediaPhoto, ".gif": mediaPhoto, ".tif": mediaPhoto, ".tiff": mediaPhoto,
	".webp": mediaPhoto, ".raw": mediaPhoto, ".cr2": mediaPhoto, ".cr3": mediaPhoto,
	".nef": mediaPhoto, ".arw": mediaPhoto, ".dng": mediaPhoto, ".orf": mediaPhoto,
	".rw2": mediaPhoto, ".raf": mediaPhoto, ".srw": mediaPhoto, ".pef": mediaPhoto,
	".psd": mediaPhoto, ".avif": mediaPhoto, ".jxl": mediaPhoto,
	// audio
	".mp3": mediaAudio, ".wav": mediaAudio, ".flac": mediaAudio, ".m4a": mediaAudio,
	".aac": mediaAudio, ".aif": mediaAudio, ".aiff": mediaAudio, ".ogg": mediaAudio,
	".opus": mediaAudio, ".wma": mediaAudio, ".alac": mediaAudio,
}

// diskImageExt lists single files that hold a whole disk: virtual machine
// disks and installer images.
var diskImageExt = map[string]bool{
	".dmg": true, ".iso": true, ".vmdk": true, ".qcow2": true, ".qcow": true,
	".vdi": true, ".img": true, ".vhd": true, ".vhdx": true, ".sparseimage": true,
	".hdd": true, ".hds": true,
}

// bundleKind describes a folder that apps treat as a single document. Such a
// folder is never split up: emptying or moving only part of it would break it.
type bundleKind int

const (
	notBundle bundleKind = iota
	bundlePlain
	bundleVM
	bundleApp
	bundleVCS // a repository's version history (.git ...) or a bare repository (project.git)
)

var bundleExt = map[string]bundleKind{
	".app": bundleApp,
	// virtual machines and disk images stored as folders
	".vmwarevm": bundleVM, ".pvm": bundleVM, ".utm": bundleVM, ".sparsebundle": bundleVM,
	".vbox-bundle": bundleVM,
	// photo, video and music libraries, and creative projects
	".photoslibrary": bundlePlain, ".photolibrary": bundlePlain, ".aplibrary": bundlePlain,
	".migratedphotolibrary": bundlePlain, ".imovielibrary": bundlePlain,
	".fcpbundle": bundlePlain, ".tvlibrary": bundlePlain, ".musiclibrary": bundlePlain,
	".lrdata": bundlePlain, ".logicx": bundlePlain, ".band": bundlePlain,
	".dvdmedia": bundlePlain, ".rtfd": bundlePlain,
	// software packages
	".bundle": bundlePlain, ".framework": bundlePlain, ".plugin": bundlePlain,
	".kext": bundlePlain, ".xcarchive": bundlePlain, ".docset": bundlePlain,
	".playground": bundlePlain, ".xcodeproj": bundlePlain, ".xcworkspace": bundlePlain,
	// version-control data: splitting it corrupts the repository
	".git": bundleVCS, ".hg": bundleVCS, ".svn": bundleVCS, ".bzr": bundleVCS,
}

func extOf(name string) string { return strings.ToLower(filepath.Ext(name)) }

func mediaKindOf(name string) mediaKind { return mediaExt[extOf(name)] }

func isDiskImage(name string) bool { return diskImageExt[extOf(name)] }

func bundleKindOf(name string) bundleKind { return bundleExt[extOf(name)] }

// standardFolders are folders directly under (or just below) the home folder
// that hold many unrelated things. They are never offered as one item;
// Unknown looks at what is inside them instead. Names are relative to the
// home folder, with "/" as separator, compared case-insensitively.
var standardFolders = []string{
	"Desktop", "Documents", "Downloads", "Pictures", "Movies", "Music", "Videos",
	"Public", "Applications", "Templates",
	"Library", "Library/Application Support", "Library/Containers",
	"Library/Group Containers", "Library/Mobile Documents", "Library/CloudStorage",
	"Library/Caches", "Library/Preferences",
	"AppData", "AppData/Local", "AppData/Roaming", "AppData/LocalLow", "AppData/Local/Temp",
	"Saved Games", "Favorites", "Contacts", "Links",
	"OneDrive", "Dropbox", "Google Drive", "iCloud Drive", "Creative Cloud Files",
	".local", ".local/share", ".local/state", ".config", ".cache", ".var", ".var/app", "snap",
}

// isOneDriveName matches Windows' "OneDrive - Company" folders.
func isOneDriveName(name string) bool {
	return strings.HasPrefix(strings.ToLower(name), "onedrive")
}
