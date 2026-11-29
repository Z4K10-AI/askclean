//go:build windows

package trash

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

var (
	shell32              = windows.NewLazySystemDLL("shell32.dll")
	procSHFileOperationW = shell32.NewProc("SHFileOperationW")
	kernel32             = windows.NewLazySystemDLL("kernel32.dll")
	procGetConsoleWindow = kernel32.NewProc("GetConsoleWindow")
)

func available() bool { return procSHFileOperationW.Find() == nil }

func howToEmpty() string {
	return "right-click the Recycle Bin on the desktop and choose Empty Recycle Bin"
}

// moveToTrash sends one item to the Recycle Bin with SHFileOperationW.
//
// Windows cannot recycle an item that is bigger than the Recycle Bin, or one
// on a drive set to "Don't move files to the Recycle Bin". It would then
// delete the item permanently instead, after asking in a window of its own
// (FOF_WANTNUKEWARNING). So askclean first reads the drive's Recycle Bin
// settings and, for such an item, changes nothing and returns an error: the
// person then decides in askclean, where deleting permanently needs the word
// "permanently". Settings it cannot read might still let Windows ask, and
// if the answer is yes SHFileOperationW still reports success. So askclean
// never trusts the return value alone either: it reports the item as moved
// only when it finds the item's new record in this drive's Recycle Bin
// folder.
func moveToTrash(t target) (string, error) {
	p := t.path
	if strings.ContainsAny(p, "*?") {
		return "", &RefusedError{Path: p, Reason: "the path contains * or ?, which Windows would treat as a wildcard"}
	}
	if strings.HasPrefix(p, `\\?\`) || strings.HasPrefix(p, `\\.\`) {
		return "", &RefusedError{Path: p, Reason: `paths starting with \\?\ or \\.\ cannot be sent to the Recycle Bin`}
	}
	if t.info.Mode()&(fs.ModeSymlink|fs.ModeIrregular) != 0 {
		// Symbolic links, junctions and other reparse points. Recycling them
		// through the shell is not reliably link-only on every Windows
		// version, so askclean does not risk the target.
		return "", fmt.Errorf("%s is a link or another special entry (reparse point); askclean does not send it to the Recycle Bin, so the folder it points to stays safe. Delete the link itself only if you are sure", p)
	}
	if err := checkRecycleDrive(p); err != nil {
		return "", err
	}
	if err := procSHFileOperationW.Find(); err != nil {
		return "", fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	if why := recycleProblem(p, t.info, readBinSettings(p)); why != "" {
		return "", errors.New(why)
	}
	bin, err := recycleBinFolder(p)
	if err != nil {
		return "", fmt.Errorf("askclean cannot find the Recycle Bin folder of the drive %s is on (%v), so it could not check that the item really goes there; nothing was changed", p, err)
	}
	before, err := recycleRecords(bin)
	if err != nil {
		return "", fmt.Errorf("askclean cannot read the Recycle Bin folder %s (%v), so it could not check that the item really goes there; nothing was changed", bin, err)
	}

	from, err := windows.UTF16FromString(p)
	if err != nil {
		return "", &RefusedError{Path: p, Reason: "the path contains a NUL character"}
	}
	from = doubleNULTerminated(from)

	// The shell expects a single-threaded COM apartment on the calling
	// thread. Pin this goroutine to its thread for the call.
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if err := windows.CoInitializeEx(0, windows.COINIT_APARTMENTTHREADED|windows.COINIT_DISABLE_OLE1DDE); err == nil || errors.Is(err, windows.Errno(windows.S_FALSE)) {
		defer windows.CoUninitialize()
	}

	// If Windows has to ask something (see above), its window belongs to
	// the console, so it shows in front of it instead of behind it.
	hwnd := consoleWindow()
	var ret uintptr
	var aborted bool
	if unsafe.Sizeof(uintptr(0)) == 8 {
		op := shFileOpStruct64{hwnd: hwnd, wFunc: foDelete, pFrom: &from[0], fFlags: recycleFlags}
		ret, _, _ = procSHFileOperationW.Call(uintptr(unsafe.Pointer(&op)))
		aborted = op.fAnyOperationsAborted != 0
		runtime.KeepAlive(&op)
	} else {
		op := newPacked32(foDelete, uint32(uintptr(unsafe.Pointer(&from[0]))), recycleFlags)
		op.setHwnd(uint32(hwnd))
		ret, _, _ = procSHFileOperationW.Call(uintptr(unsafe.Pointer(&op[0])))
		aborted = op.aborted()
		runtime.KeepAlive(&op)
	}
	runtime.KeepAlive(from)

	if ret != 0 {
		return "", fmt.Errorf("could not move %s to the Recycle Bin: %s", p, shErrorText(ret))
	}
	if aborted {
		return "", fmt.Errorf("moving %s to the Recycle Bin was cancelled; nothing was deleted permanently", p)
	}
	if _, err := os.Lstat(p); err == nil {
		return "", fmt.Errorf("Windows reported success but %s is still there", p)
	}
	if where, ok := findRecycled(bin, before, p); ok {
		return where, nil
	}
	return "", fmt.Errorf("Windows removed %s, but it is not in the Recycle Bin. If Windows asked whether to delete it permanently (it does that when an item is too big for the Recycle Bin, or the drive is set not to use it) and the answer was yes, it is gone for good. Otherwise look for it in the Recycle Bin", p)
}

// consoleWindow returns the console window of askclean, or 0.
func consoleWindow() uintptr {
	if procGetConsoleWindow.Find() != nil {
		return 0
	}
	h, _, _ := procGetConsoleWindow.Call()
	return h
}

// recycleBinFolder returns the folder holding the current user's Recycle
// Bin on the volume of p: <volume root>\$Recycle.Bin\<the user's SID>.
func recycleBinFolder(p string) (string, error) {
	root, err := volumePath(p)
	if err != nil {
		return "", err
	}
	u, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return "", err
	}
	sid := u.User.Sid.String()
	if sid == "" {
		return "", errors.New("cannot tell who the current user is")
	}
	return filepath.Join(root, "$Recycle.Bin", sid), nil
}

// Where Windows keeps the Recycle Bin settings: per drive (what the Recycle
// Bin's Properties window shows), and the "Do not move deleted files to the
// Recycle Bin" policy.
const (
	bitBucketVolumeKey = `Software\Microsoft\Windows\CurrentVersion\Explorer\BitBucket\Volume\`
	explorerPolicyKey  = `Software\Microsoft\Windows\CurrentVersion\Policies\Explorer`
)

// readBinSettings reads the Recycle Bin settings for the drive of p from the
// registry. What it cannot read stays unknown.
func readBinSettings(p string) binSettings {
	var s binSettings
	root, err := volumePath(p)
	if err != nil {
		return s
	}
	s.drive = root
	for _, base := range []registry.Key{registry.CURRENT_USER, registry.LOCAL_MACHINE} {
		if v, ok := regDWORD(base, explorerPolicyKey, "NoRecycleFiles"); ok && v != 0 {
			s.off = true
		}
	}
	if guid, ok := volumeGUID(root); ok {
		key := bitBucketVolumeKey + guid
		if v, ok := regDWORD(registry.CURRENT_USER, key, "NukeOnDelete"); ok && v != 0 {
			s.off = true
		}
		// MaxCapacity is in megabytes (MiB), as the Properties window shows.
		if v, ok := regDWORD(registry.CURRENT_USER, key, "MaxCapacity"); ok && v > 0 && v < 1<<40 {
			s.maxBytes = int64(v) << 20
		}
	}
	return s
}

// volumeGUID returns the {GUID} name of the volume whose top folder is root
// (with a final backslash, as volumePath returns it).
func volumeGUID(root string) (string, bool) {
	r16, err := windows.UTF16PtrFromString(root)
	if err != nil {
		return "", false
	}
	buf := make([]uint16, 64)
	if err := windows.GetVolumeNameForVolumeMountPoint(r16, &buf[0], uint32(len(buf))); err != nil {
		return "", false
	}
	return volumeGUIDName(windows.UTF16ToString(buf))
}

// regDWORD reads the number value name of the registry key base\path.
func regDWORD(base registry.Key, path, name string) (uint64, bool) {
	k, err := registry.OpenKey(base, path, registry.QUERY_VALUE)
	if err != nil {
		return 0, false
	}
	defer k.Close()
	v, _, err := k.GetIntegerValue(name)
	if err != nil {
		return 0, false
	}
	return v, true
}

// volumePath returns the top folder of the volume that holds p, such as
// C:\ or the folder a volume is mounted on.
func volumePath(p string) (string, error) {
	p16, err := windows.UTF16FromString(p)
	if err != nil {
		return "", err
	}
	buf := make([]uint16, len(p16)+64)
	if err := windows.GetVolumePathName(&p16[0], &buf[0], uint32(len(buf))); err != nil {
		return "", err
	}
	v := windows.UTF16ToString(buf)
	if v == "" {
		return "", errors.New("Windows returned no volume")
	}
	return v, nil
}

// checkRecycleDrive refuses drives that have no Recycle Bin (network shares,
// USB sticks, CDs, RAM disks). On those, Windows deletes permanently.
func checkRecycleDrive(p string) error {
	vol := filepath.VolumeName(p)
	if vol == "" {
		return &RefusedError{Path: p, Reason: "the path has no drive letter"}
	}
	root, err := windows.UTF16PtrFromString(vol + `\`)
	if err != nil {
		return &RefusedError{Path: p, Reason: "the path is not valid"}
	}
	switch windows.GetDriveType(root) {
	case windows.DRIVE_FIXED:
		return nil
	case windows.DRIVE_REMOTE:
		return fmt.Errorf("%s is on a network drive, which has no Recycle Bin (anything deleted there is gone for good)", p)
	case windows.DRIVE_REMOVABLE:
		return fmt.Errorf("%s is on a removable drive, which has no Recycle Bin (anything deleted there is gone for good)", p)
	default:
		return fmt.Errorf("%s is on a drive without a Recycle Bin", p)
	}
}
