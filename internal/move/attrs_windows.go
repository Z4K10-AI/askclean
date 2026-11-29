//go:build windows

package move

import (
	"errors"
	"io"
	"io/fs"
	"os"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	// attrsWord and attrWord name data streams in messages.
	attrsWord = "alternate data streams"
	attrWord  = "data stream"
	// attrsNeedWord names them where NeedsArchive explains itself.
	attrsNeedWord = "alternate data streams (extra data some apps attach to files)"
	// attrProbeName is the stream NeedsArchive's probe writes.
	attrProbeName = "askclean-probe"
)

var (
	modkernel32          = windows.NewLazySystemDLL("kernel32.dll")
	procFindFirstStreamW = modkernel32.NewProc("FindFirstStreamW")
	procFindNextStreamW  = modkernel32.NewProc("FindNextStreamW")
)

// findStreamData is WIN32_FIND_STREAM_DATA.
type findStreamData struct {
	size int64
	name [windows.MAX_PATH + 36]uint16
}

// listAttrNames returns the names of path's named data streams (not the
// main, unnamed one). Only files and folders are asked: FindFirstStreamW
// would follow a link.
func listAttrNames(path string, k kind) ([]string, error) {
	if k != kindFile && k != kindDir {
		return nil, nil
	}
	if procFindFirstStreamW.Find() != nil || procFindNextStreamW.Find() != nil {
		return nil, errNoAttrs
	}
	p, err := windows.UTF16PtrFromString(longPath(path))
	if err != nil {
		return nil, err
	}
	var d findStreamData
	h, _, e := procFindFirstStreamW.Call(uintptr(unsafe.Pointer(p)), 0 /* FindStreamInfoStandard */, uintptr(unsafe.Pointer(&d)), 0)
	if windows.Handle(h) == windows.InvalidHandle {
		if errors.Is(e, windows.ERROR_HANDLE_EOF) {
			return nil, nil // no streams at all (a folder without any)
		}
		return nil, e
	}
	defer windows.FindClose(windows.Handle(h))
	var names []string
	for {
		if n := streamName(windows.UTF16ToString(d.name[:])); n != "" {
			names = append(names, n)
		}
		d = findStreamData{}
		r, _, e := procFindNextStreamW.Call(h, uintptr(unsafe.Pointer(&d)))
		if r == 0 {
			if errors.Is(e, windows.ERROR_HANDLE_EOF) {
				return names, nil
			}
			return nil, e
		}
	}
}

// streamName turns ":name:$DATA" into "name"; the main stream "::$DATA"
// and anything that is not a data stream give "".
func streamName(s string) string {
	name, typ, ok := strings.Cut(strings.TrimPrefix(s, ":"), ":")
	if !ok || !strings.EqualFold(typ, "$DATA") {
		return ""
	}
	return name
}

// getAttr reads the named data stream name of path.
func getAttr(path, name string) ([]byte, error) {
	f, err := os.Open(path + ":" + name)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, maxAttrSize+1))
	if err != nil {
		return nil, err
	}
	if len(b) > maxAttrSize {
		return nil, errAttrTooBig
	}
	return b, nil
}

// setAttr writes the named data stream name of path and flushes it.
func setAttr(path, name string, value []byte) error {
	f, err := os.OpenFile(path+":"+name, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	if _, err := f.Write(value); err != nil {
		f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}

// attrListed reports whether askclean copies the stream called name.
func attrListed(string) bool { return true }

// attrClassOf sorts a stream into data or marker: "Zone.Identifier" (the
// Mark of the Web) and "SmartScreen" only say where a file came from.
func attrClassOf(name string) attrClass {
	if strings.EqualFold(name, "Zone.Identifier") || strings.EqualFold(name, "SmartScreen") {
		return attrMarker
	}
	return attrData
}

// attrUnsupported reports whether err means the drive has no named
// streams (FAT and exFAT drives, for example).
func attrUnsupported(err error) bool {
	return errors.Is(err, errNoAttrs) ||
		errors.Is(err, windows.ERROR_INVALID_PARAMETER) ||
		errors.Is(err, windows.ERROR_INVALID_FUNCTION) ||
		errors.Is(err, windows.ERROR_NOT_SUPPORTED) ||
		errors.Is(err, windows.ERROR_INVALID_NAME)
}

// attrMissing reports whether err means the stream does not exist.
func attrMissing(err error) bool { return errors.Is(err, fs.ErrNotExist) }
