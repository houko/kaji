//go:build !js

package kiln

import (
	"io"
	"os"

	"github.com/yldm-ai/kaji/packages/protocol"
)

var ErrModelTooLarge = protocol.ErrKilnModelTooLarge

func ReadModel(path string) ([]byte, error) {
	const limit = protocol.MaxKilnModelBytes
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, ErrInput
	}
	size := info.Size()
	if size > limit {
		return nil, ErrModelTooLarge
	}
	// Pre-allocate exact size+1 so static files take a single allocation and read.
	buf := make([]byte, size+1)
	n, err := io.ReadFull(file, buf)
	if err == io.EOF || err == io.ErrUnexpectedEOF {
		return buf[:n], nil
	}
	if err != nil {
		return nil, err
	}
	// File grew concurrently past initial stat size; drain up to limit+1.
	rest, err := io.ReadAll(io.LimitReader(file, limit-int64(n)+1))
	if err != nil {
		return nil, err
	}
	buf = append(buf[:n], rest...)
	if len(buf) > limit {
		return nil, ErrModelTooLarge
	}
	return buf, nil
}

// ReadModelChunk reads up to limit bytes of a GLB model starting at offset, rejecting files exceeding protocol.MaxKilnModelBytes.
func ReadModelChunk(path string, offset int64, limit int) (data []byte, totalSize int64, eof bool, err error) {
	if offset < 0 {
		return nil, 0, false, ErrInput
	}
	if limit <= 0 || limit > protocol.DefaultKilnModelChunkBytes {
		limit = protocol.DefaultKilnModelChunkBytes
	}
	file, err := os.Open(path)
	if err != nil {
		return nil, 0, false, err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return nil, 0, false, err
	}
	if !info.Mode().IsRegular() {
		return nil, 0, false, ErrInput
	}
	totalSize = info.Size()
	if totalSize > protocol.MaxKilnModelBytes {
		return nil, totalSize, false, ErrModelTooLarge
	}
	if offset >= totalSize {
		return nil, totalSize, true, nil
	}
	remain := totalSize - offset
	toRead := int64(limit)
	if remain < toRead {
		toRead = remain
	}
	buf := make([]byte, toRead)
	n, err := file.ReadAt(buf, offset)
	if err != nil && err != io.EOF && err != io.ErrUnexpectedEOF {
		return nil, totalSize, false, err
	}
	buf = buf[:n]
	next := offset + int64(n)
	if next > protocol.MaxKilnModelBytes {
		return nil, totalSize, false, ErrModelTooLarge
	}
	return buf, totalSize, next >= totalSize, nil
}
