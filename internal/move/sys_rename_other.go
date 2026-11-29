//go:build !darwin && !linux && !windows

package move

// renameNoReplace renames from to to, failing if to already exists. This
// OS has no atomic way to refuse an existing target, so it checks first.
func renameNoReplace(from, to string) error { return renameCheck(from, to) }
