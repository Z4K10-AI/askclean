//go:build darwin || linux || freebsd

package move

import (
	"errors"

	"golang.org/x/sys/unix"
)

// xattrBuf runs get once with no buffer to learn the size of the data, and
// again with a buffer one byte bigger to fetch it. If the data grew in
// between (the extra byte got used, or the system says the buffer is too
// small), it starts over. The extra byte matters on FreeBSD, which cuts
// data short without saying so.
func xattrBuf(get func([]byte) (int, error)) ([]byte, error) {
	for range 8 {
		n, err := get(nil)
		if err != nil {
			return nil, err
		}
		if n > maxAttrSize {
			return nil, errAttrTooBig
		}
		if n <= 0 {
			return []byte{}, nil
		}
		b := make([]byte, n+1)
		m, err := get(b)
		if errors.Is(err, unix.ERANGE) || (err == nil && m >= len(b)) {
			continue
		}
		if err != nil {
			return nil, err
		}
		return b[:m], nil
	}
	return nil, unix.ERANGE
}
