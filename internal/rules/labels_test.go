package rules

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLabels(t *testing.T) {
	j := filepath.FromSlash
	tests := []struct {
		name string
		f    func(string) string
		in   string
		want string
	}{
		{"device support", deviceSupportLabel, j("/h/Library/Developer/Xcode/iOS DeviceSupport/17.1 (21B80)"), "iOS 17.1 (21B80)"},
		{"watch support", deviceSupportLabel, j("/h/Library/Developer/Xcode/watchOS DeviceSupport/Watch6,1 10.1 (21S71)"), "watchOS Watch6,1 10.1 (21S71)"},
		{"hf model", hfLabel, j("/h/.cache/huggingface/hub/models--meta-llama--Llama-3.1-8B"), "meta-llama/Llama-3.1-8B (model)"},
		{"hf dataset", hfLabel, j("/h/hub/datasets--squad"), "squad (dataset)"},
		{"hf space", hfLabel, j("/h/hub/spaces--org--demo"), "org/demo (space)"},
		{"hf unknown", hfLabel, j("/h/hub/other--x"), "other--x"},
		{"hf no separator", hfLabel, j("/h/hub/version.txt"), "version.txt"},
		{"lm studio", publisherModelLabel, j("/h/.lmstudio/models/lmstudio-community/Qwen3-8B-GGUF"), "lmstudio-community/Qwen3-8B-GGUF"},
		{"wsl store", wslLabel, j("/l/Packages/CanonicalGroupLimited.Ubuntu22.04LTS_79rhkp1fndgsc/LocalState/ext4.vhdx"), "CanonicalGroupLimited.Ubuntu22.04LTS (WSL disk)"},
		{"wsl new", wslLabel, j("/l/wsl/{1234}/ext4.vhdx"), "{1234} (WSL disk)"},
		{"suffix", suffixLabel("cache"), j("/h/Library/Caches/com.spotify.client"), "com.spotify.client cache"},
		{"parent", parentLabel("cache"), j("/h/.var/app/org.gimp.GIMP/cache"), "org.gimp.GIMP cache"},
	}
	for _, tc := range tests {
		if got := tc.f(tc.in); got != tc.want {
			t.Errorf("%s: got %q, want %q", tc.name, got, tc.want)
		}
	}
}

func TestReadBackupInfo(t *testing.T) {
	nested := `<?xml version="1.0" encoding="UTF-8"?>
<plist version="1.0"><dict>
	<key>Applications</key>
	<dict><key>Device Name</key><string>not this one</string></dict>
	<key>Device Name</key><string>  Ana's iPad </string>
	<key>Installed Applications</key><array><string>com.x</string></array>
	<key>Last Backup Date</key><date>2023-12-31T23:59:59Z</date>
</dict></plist>`
	tests := []struct {
		name, in, wantName, wantDate string
	}{
		{"normal", plist, "Sam's iPhone", "2024-03-02"},
		{"nested keys ignored", nested, "Ana's iPad", "2023-12-31"},
		{"binary plist", "bplist00\x00\x01garbage", "", ""},
		{"truncated", plist[:strings.Index(plist, "<key>Last")], "Sam's iPhone", ""},
		{"empty", "", "", ""},
	}
	for _, tc := range tests {
		name, date := readBackupInfo(strings.NewReader(tc.in))
		if name != tc.wantName || date != tc.wantDate {
			t.Errorf("%s: got %q %q, want %q %q", tc.name, name, date, tc.wantName, tc.wantDate)
		}
	}
}

func TestIOSBackupLabel(t *testing.T) {
	d := t.TempDir()
	withInfo := filepath.Join(d, "00008030-001A")
	write(t, filepath.Join(withInfo, "Info.plist"), 0)
	if err := os.WriteFile(filepath.Join(withInfo, "Info.plist"), []byte(plist), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := iosBackupLabel(withInfo); got != "Sam's iPhone (backup from 2024-03-02)" {
		t.Errorf("label = %q", got)
	}
	bare := mkdir(t, filepath.Join(d, "abcdef"))
	if got := iosBackupLabel(bare); got != "Device backup abcdef" {
		t.Errorf("label without Info.plist = %q", got)
	}
}
