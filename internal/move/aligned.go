package move

import (
	"io"
	"unsafe"
)

// readAlign is the alignment of alignedReader's buffer. Windows needs the
// buffer address, the read length and the file position to be multiples
// of the drive's sector size (512 or 4096 bytes) for reads that bypass the
// cache; 64 KiB covers every drive.
const readAlign = 64 << 10

// alignedReader reads r only in whole bufSize blocks into a buffer whose
// address is a multiple of readAlign, and hands the data out in whatever
// pieces the caller asks for. Only the end of a file gives a short read,
// and alignedReader never reads on after one: the file position is no
// longer aligned there, and Windows may refuse the read instead of
// reporting the end. If a drive ever returned a short read before the end,
// the copy would only look shorter than the original, and verification
// would report it.
type alignedReader struct {
	r    io.Reader
	buf  []byte
	i, n int
	err  error
}

func newAlignedReader(r io.Reader) *alignedReader {
	raw := make([]byte, bufSize+readAlign)
	off := 0
	if rem := int(uintptr(unsafe.Pointer(&raw[0])) % readAlign); rem != 0 {
		off = readAlign - rem
	}
	return &alignedReader{r: r, buf: raw[off : off+bufSize : off+bufSize]}
}

func (a *alignedReader) Read(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	if a.i == a.n {
		if a.err != nil {
			return 0, a.err
		}
		n, err := a.r.Read(a.buf)
		if err == nil && n < len(a.buf) {
			err = io.EOF
		}
		a.i, a.n, a.err = 0, n, err
		if n == 0 {
			return 0, err
		}
	}
	n := copy(p, a.buf[a.i:a.n])
	a.i += n
	return n, nil
}
