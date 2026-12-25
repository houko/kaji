package terminal

import "strings"

// scrollbackRing is a bounded circular byte buffer capped at maxScrollbackBytes.
// It grows lazily up to maxScrollbackBytes and then overwrites the oldest bytes
// in O(len(p)) time with zero allocations or shifts.
type scrollbackRing struct {
	buf    []byte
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
		if len(r.buf) < maxScrollbackBytes {
			r.buf = make([]byte, maxScrollbackBytes)
		} else {
			r.buf = r.buf[:maxScrollbackBytes]
		}
		copy(r.buf, p)
		r.head = 0
		r.length = maxScrollbackBytes
		return
	}

	// Linear growth phase before the buffer ever wraps.
	if r.head == 0 && r.length+len(p) <= maxScrollbackBytes {
		needed := r.length + len(p)
		if cap(r.buf) < needed {
			newCap := max(cap(r.buf)*2, 4096)
			for newCap < needed {
				newCap *= 2
			}
			if newCap > maxScrollbackBytes {
				newCap = maxScrollbackBytes
			}
			nb := make([]byte, r.length, newCap)
			copy(nb, r.buf[:r.length])
			r.buf = nb
		}
		r.buf = append(r.buf[:r.length], p...)
		r.length = len(r.buf)
		return
	}

	// Transition to full-size circular storage once total exceeds maxScrollbackBytes.
	if len(r.buf) < maxScrollbackBytes {
		if cap(r.buf) >= maxScrollbackBytes {
			r.buf = r.buf[:maxScrollbackBytes]
		} else {
			nb := make([]byte, maxScrollbackBytes)
			copy(nb, r.buf[:r.length])
			r.buf = nb
		}
		r.head = 0
	}

	tail := r.head + r.length
	if tail >= maxScrollbackBytes {
		tail -= maxScrollbackBytes
	}
	first := min(len(p), maxScrollbackBytes-tail)
	copy(r.buf[tail:], p[:first])
	if first < len(p) {
		copy(r.buf[0:], p[first:])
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
	if r.head == 0 {
		return string(r.buf[:r.length])
	}
	var b strings.Builder
	b.Grow(r.length)
	first := min(r.length, len(r.buf)-r.head)
	b.Write(r.buf[r.head : r.head+first])
	if first < r.length {
		b.Write(r.buf[:r.length-first])
	}
	return b.String()
}

func (r *scrollbackRing) copyTo(dst []byte) {
	first := min(r.length, len(r.buf)-r.head)
	copy(dst, r.buf[r.head:r.head+first])
	if first < r.length {
		copy(dst[first:], r.buf[:r.length-first])
	}
}
