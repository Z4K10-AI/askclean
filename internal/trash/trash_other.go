//go:build !unix && !windows

package trash

func available() bool { return false }

func moveToTrash(target) (string, error) { return "", ErrUnavailable }

func howToEmpty() string {
	return "This system has no Trash askclean can use, so nothing was moved there."
}
