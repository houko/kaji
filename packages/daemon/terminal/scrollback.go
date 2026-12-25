package terminal

import "unsafe"

const (
	scrollbackChunkShift = 16
	scrollbackChunkBytes = 1 << scrollbackChunkShift // 64 KiB
	scrollbackChunkMask  = scrollbackChunkBytes - 1
	scrollbackNumChunks  = maxScrollbackBytes / scrollbackChunkBytes
)

// scrollbackRing is a bounded circular byte buffer capped at maxScrollbackBytes.
// It allocates fixed 32 KiB chunks lazily on demand (avoiding doubling reallocations and
// copies during growth) and overwrites the oldest bytes in O(len(p)) time once full.
type scrollbackRing struct {
	chunks [scrollbackNumChunks][]byte
	head   int
	length int
}

func (r *scrollbackRing) Len() int {
	return r.length
}

func (r *scrollbackRing) Write(p []byte) {
	if len(p) == 0 {
		return
	}
	if len(p) >= maxScrollbackBytes {
		p = p[len(p)-maxScrollbackBytes:]
		for i := range scrollbackNumChunks {
			chunk := r.chunks[i]
			if chunk == nil {
				chunk = make([]byte, scrollbackChunkBytes)
				r.chunks[i] = chunk
			}
			off := i << scrollbackChunkShift
			copy(chunk, p[off:off+scrollbackChunkBytes])
		}
		r.head = 0
		r.length = maxScrollbackBytes
		return
	}

	pos := r.head + r.length
	if pos >= maxScrollbackBytes {
		pos -= maxScrollbackBytes
	}
	rem := p
	for len(rem) > 0 {
		ci := pos >> scrollbackChunkShift
		co := pos & scrollbackChunkMask
		chunk := r.chunks[ci]
		if chunk == nil {
			chunk = make([]byte, scrollbackChunkBytes)
			r.chunks[ci] = chunk
		}
		n := copy(chunk[co:], rem)
		rem = rem[n:]
		pos += n
		if pos >= maxScrollbackBytes {
			pos -= maxScrollbackBytes
		}
	}

	if r.length+len(p) <= maxScrollbackBytes {
		r.length += len(p)
	} else {
		overflow := r.length + len(p) - maxScrollbackBytes
		r.head += overflow
		if r.head >= maxScrollbackBytes {
			r.head -= maxScrollbackBytes
		}
		r.length = maxScrollbackBytes
	}
}

// Bytes returns a fresh copy of the buffered bytes in chronological order.
func (r *scrollbackRing) Bytes() []byte {
	if r.length == 0 {
		return nil
	}
	out := make([]byte, r.length)
	r.copyTo(out)
	return out
}

// String returns the buffered bytes in chronological order with a single allocation.
func (r *scrollbackRing) String() string {
	if r.length == 0 {
		return ""
	}
	out := make([]byte, r.length)
	r.copyTo(out)
	return unsafe.String(unsafe.SliceData(out), len(out))
}

func (r *scrollbackRing) copyTo(dst []byte) {
	pos := r.head
	left := r.length
	off := 0
	for left > 0 {
		ci := pos >> scrollbackChunkShift
		co := pos & scrollbackChunkMask
		take := min(left, scrollbackChunkBytes-co)
		copy(dst[off:off+take], r.chunks[ci][co:co+take])
		off += take
		left -= take
		pos += take
		if pos >= maxScrollbackBytes {
			pos -= maxScrollbackBytes
		}
	}
}
