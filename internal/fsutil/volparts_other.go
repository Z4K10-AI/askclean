//go:build !darwin

package fsutil

import "context"

// VolumeParts lists the volumes of the APFS container that holds path. Only
// macOS has them: elsewhere it returns nil, nil.
func VolumeParts(ctx context.Context, path string) ([]VolumePart, error) { return nil, nil }
