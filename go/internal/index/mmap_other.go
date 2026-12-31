//go:build !unix

package index

import (
	"io"
	"os"
)

func mmapFile(file *os.File, size int64) ([]byte, error) {
	data, err := io.ReadAll(file)
	if err != nil {
		return nil, err
	}
	return data, nil
}

func munmapFile(data []byte) error {
	return nil
}

func markMapped(v *View) {}
