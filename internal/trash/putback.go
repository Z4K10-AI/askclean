package trash

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
)

// PutBack moves the item at where (its place in the Trash, as MoveToTrash
// returned it) back to original, where it was before. It never replaces
// anything: if something is at original now, or the folder original was in
// is gone, nothing is changed and the error says why. The Trash's own record
// of the item (a .trashinfo file on Linux, the $I file on Windows) is removed
// too.
func PutBack(where, original string) error {
	if !filepath.IsAbs(where) || !filepath.IsAbs(original) {
		return errors.New("trash: PutBack needs full paths")
	}
	if _, err := os.Lstat(where); err != nil {
		return fmt.Errorf("it is no longer in the Trash: %w", err)
	}
	if _, err := os.Lstat(original); err == nil {
		return fmt.Errorf("something else is at %s now, and askclean never replaces anything", original)
	} else if !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	parent, err := filepath.EvalSymlinks(filepath.Dir(original))
	if err != nil {
		return fmt.Errorf("the folder it was in, %s, is not there any more", filepath.Dir(original))
	}
	if fi, err := os.Stat(parent); err != nil || !fi.IsDir() {
		return fmt.Errorf("the folder it was in, %s, is not a folder any more", filepath.Dir(original))
	}
	if err := renameNoReplace(where, filepath.Join(parent, filepath.Base(original))); err != nil {
		return err
	}
	putBackRecord(where)
	return nil
}
