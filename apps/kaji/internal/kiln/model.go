package kiln

import (
	"errors"
	"io"
	"os"
)

var ErrModelTooLarge = errors.New("GLB > 128 MiB")

func ReadModel(path string) ([]byte, error) {
	const limit = 128 << 20
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return nil, err
	}
	if info.Size() > limit {
		return nil, ErrModelTooLarge
	}
	data, err := io.ReadAll(io.LimitReader(file, limit+1))
	if err != nil {
		return nil, err
	}
	if len(data) > limit {
		return nil, ErrModelTooLarge
	}
	return data, nil
}
