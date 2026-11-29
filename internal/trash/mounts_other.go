//go:build !linux && !darwin && !freebsd && !windows

package trash

// systemMountPoints has no mount table to read here. Folders are then
// checked by walking them (checkMountsByWalk).
func systemMountPoints() ([]string, error) { return nil, errNoMountTable }
