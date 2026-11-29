package rules

import (
	"bufio"
	"encoding/xml"
	"io"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/Z4K10-AI/askclean/internal/fsutil"
)

// Label functions give each item of an Each rule a friendly name.

// suffixLabel returns a Label that adds a word after the base name, e.g.
// "com.spotify.client" -> "com.spotify.client cache".
func suffixLabel(suffix string) func(string) string {
	return func(p string) string { return filepath.Base(p) + " " + suffix }
}

// parentLabel names the item after its parent folder, e.g.
// ~/.var/app/org.gimp.GIMP/cache -> "org.gimp.GIMP cache".
func parentLabel(suffix string) func(string) string {
	return func(p string) string { return filepath.Base(filepath.Dir(p)) + " " + suffix }
}

// deviceSupportLabel: ".../iOS DeviceSupport/17.1 (21B80)" -> "iOS 17.1 (21B80)".
func deviceSupportLabel(p string) string {
	platform := strings.TrimSuffix(filepath.Base(filepath.Dir(p)), " DeviceSupport")
	return platform + " " + filepath.Base(p)
}

// hfLabel: ".../hub/models--meta-llama--Llama-3.1-8B" -> "meta-llama/Llama-3.1-8B (model)".
func hfLabel(p string) string {
	base := filepath.Base(p)
	kind, rest, ok := strings.Cut(base, "--")
	if !ok || rest == "" {
		return base
	}
	name := strings.ReplaceAll(rest, "--", "/")
	switch kind {
	case "models":
		return name + " (model)"
	case "datasets":
		return name + " (dataset)"
	case "spaces":
		return name + " (space)"
	}
	return base
}

// publisherModelLabel: ".../models/lmstudio-community/Qwen3-8B-GGUF" ->
// "lmstudio-community/Qwen3-8B-GGUF".
func publisherModelLabel(p string) string {
	return filepath.Base(filepath.Dir(p)) + "/" + filepath.Base(p)
}

// wslLabel names a WSL disk after its distribution package.
func wslLabel(p string) string {
	dir := filepath.Dir(p)
	if strings.EqualFold(filepath.Base(dir), "LocalState") {
		pkg := filepath.Base(filepath.Dir(dir))
		if i := strings.IndexByte(pkg, '_'); i > 0 {
			pkg = pkg[:i]
		}
		return pkg + " (WSL disk)"
	}
	return filepath.Base(dir) + " (WSL disk)"
}

// iosBackupLabel reads the device name and date from a Finder/iTunes
// backup's Info.plist: "Sam's iPhone (backup from 2024-03-02)".
func iosBackupLabel(p string) string {
	f, err := os.Open(filepath.Join(p, "Info.plist"))
	if err != nil {
		return "Device backup " + filepath.Base(p)
	}
	defer f.Close()
	name, date := readBackupInfo(f)
	switch {
	case name != "" && date != "":
		return name + " (backup from " + date + ")"
	case name != "":
		return name + " (backup)"
	}
	return "Device backup " + filepath.Base(p)
}

// readBackupInfo pulls "Device Name" and the day of "Last Backup Date" out
// of an XML property list. It reads at most 1 MB and gives up quietly on
// anything unexpected (binary plists, damaged files).
func readBackupInfo(r io.Reader) (name, date string) {
	dec := xml.NewDecoder(io.LimitReader(r, 1<<20))
	depth := 0 // nesting depth of <dict>
	var lastKey string
	for {
		tok, err := dec.Token()
		if err != nil {
			return name, date
		}
		se, ok := tok.(xml.StartElement)
		if !ok {
			if ee, ok := tok.(xml.EndElement); ok && ee.Name.Local == "dict" {
				depth--
			}
			continue
		}
		switch se.Name.Local {
		case "dict":
			depth++
			continue
		case "key":
			var k string
			if dec.DecodeElement(&k, &se) != nil {
				return name, date
			}
			if depth == 1 {
				lastKey = k
			}
			continue
		}
		if depth != 1 {
			continue
		}
		key := lastKey
		lastKey = ""
		var v string
		switch {
		case key == "Device Name" && se.Name.Local == "string":
			if dec.DecodeElement(&v, &se) == nil {
				name = strings.TrimSpace(v)
			}
		case key == "Last Backup Date" && se.Name.Local == "date":
			if dec.DecodeElement(&v, &se) == nil {
				v = strings.TrimSpace(v)
				if len(v) >= 10 {
					v = v[:10]
				}
				date = v
			}
		}
		if name != "" && date != "" {
			return name, date
		}
	}
}

// ideVersion splits an IDE folder name into the product and its version:
// "IntelliJIdea2025.2" -> ("IntelliJIdea", [2025 2]), "AndroidStudio4.2" ->
// ("AndroidStudio", [4 2]). A name without a version gives a nil version.
func ideVersion(name string) (string, []int) {
	i := len(name)
	for i > 0 && (name[i-1] >= '0' && name[i-1] <= '9' || name[i-1] == '.') {
		i--
	}
	for i < len(name) && name[i] == '.' {
		i++
	}
	if i == len(name) {
		return name, nil
	}
	var ver []int
	for _, part := range strings.Split(name[i:], ".") {
		if part == "" {
			continue
		}
		n, err := strconv.Atoi(part)
		if err != nil {
			return name, nil
		}
		ver = append(ver, n)
	}
	return name[:i], ver
}

// avdIni returns the .ini file Android Studio keeps next to an emulator's
// .avd folder ("Pixel_7.avd" -> "Pixel_7.ini"), but only when that file
// says it belongs to this folder, so a file pointing at an emulator stored
// elsewhere is never taken along.
func avdIni(avd string) []string {
	ini := strings.TrimSuffix(avd, filepath.Ext(avd)) + ".ini"
	li, err := os.Lstat(ini)
	if err != nil || !li.Mode().IsRegular() {
		return nil
	}
	f, err := os.Open(ini)
	if err != nil {
		return nil
	}
	defer f.Close()
	var abs, rel string
	sc := bufio.NewScanner(io.LimitReader(f, 64<<10))
	for sc.Scan() {
		k, v, ok := strings.Cut(strings.TrimSpace(sc.Text()), "=")
		if !ok {
			continue
		}
		switch strings.TrimSpace(k) {
		case "path":
			abs = strings.TrimSpace(v)
		case "path.rel":
			rel = strings.TrimSpace(v)
		}
	}
	switch {
	case abs != "":
		if filepath.IsAbs(abs) && fsutil.SamePath(abs, avd) {
			return []string{ini}
		}
	case rel != "":
		if sameName(path.Base(filepath.ToSlash(rel)), filepath.Base(avd)) {
			return []string{ini}
		}
	}
	return nil
}
