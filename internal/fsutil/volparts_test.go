package fsutil

import (
	"context"
	"os"
	"runtime"
	"testing"
)

const samplePlist = `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
	<key>Containers</key>
	<array>
		<dict>
			<key>ContainerReference</key><string>disk5</string>
			<key>Volumes</key>
			<array>
				<dict><key>CapacityInUse</key><integer>500</integer><key>DeviceIdentifier</key><string>disk5s1</string><key>Name</key><string>USB</string><key>Roles</key><array/></dict>
			</array>
		</dict>
		<dict>
			<key>CapacityCeiling</key><integer>245107195904</integer>
			<key>Fusion</key><false/>
			<key>Volumes</key>
			<array>
				<dict><key>CapacityInUse</key><integer>13758951424</integer><key>DeviceIdentifier</key><string>disk3s1</string><key>Encryption</key><true/><key>Name</key><string>Macintosh HD</string><key>Roles</key><array><string>System</string></array></dict>
				<dict><key>CapacityInUse</key><integer>115680751616</integer><key>DeviceIdentifier</key><string>disk3s5</string><key>Name</key><string>Macintosh HD - Data</string><key>Roles</key><array><string>Data</string></array></dict>
				<dict><key>CapacityInUse</key><integer>1073766400</integer><key>DeviceIdentifier</key><string>disk3s6</string><key>Name</key><string>VM</string><key>Roles</key><array><string>VM</string></array></dict>
			</array>
		</dict>
	</array>
</dict>
</plist>`

func TestContainerParts(t *testing.T) {
	parts, err := containerParts([]byte(samplePlist), "disk3s5")
	if err != nil {
		t.Fatal(err)
	}
	want := []VolumePart{
		{Name: "Macintosh HD", Role: "System", Used: 13758951424},
		{Name: "Macintosh HD - Data", Role: "Data", Used: 115680751616, Holds: true},
		{Name: "VM", Role: "VM", Used: 1073766400},
	}
	if len(parts) != len(want) {
		t.Fatalf("parts = %+v", parts)
	}
	for i := range want {
		if parts[i] != want[i] {
			t.Errorf("part %d = %+v, want %+v", i, parts[i], want[i])
		}
	}
	if _, err := containerParts([]byte(samplePlist), "disk9s1"); err == nil {
		t.Error("an unknown volume gave no error")
	}
	if _, err := containerParts([]byte("not a plist"), "disk3s5"); err == nil {
		t.Error("garbage gave no error")
	}
}

func TestVolumePartsLive(t *testing.T) {
	parts, err := VolumeParts(context.Background(), os.TempDir())
	if runtime.GOOS != "darwin" {
		if parts != nil || err != nil {
			t.Fatalf("VolumeParts = %v, %v; want nothing off macOS", parts, err)
		}
		return
	}
	if err != nil {
		t.Skipf("diskutil not usable here: %v", err)
	}
	holds := 0
	for _, p := range parts {
		if p.Holds {
			holds++
		}
	}
	if holds != 1 {
		t.Fatalf("%d parts hold the temporary folder: %+v", holds, parts)
	}
}
