//go:build !darwin && !linux

package trash

// renameNoReplace renames from to to, failing with an error that matches
// fs.ErrExist if to already exists. This system has no atomic "do not
// replace" rename, so it checks first (the freedesktop trash also reserves
// each name with an O_EXCL .trashinfo file before renaming).
func renameNoReplace(from, to string) error { return renameChecked(from, to) }
