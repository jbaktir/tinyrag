//go:build unix

package index

import (
	"os"
	"syscall"
)

func mmapFile(file *os.File, size int64) ([]byte, error) {
	if size == 0 {
		return []byte{}, nil
	}
	data, err := syscall.Mmap(int(file.Fd()), 0, int(size), syscall.PROT_READ, syscall.MAP_PRIVATE)
	if err != nil {
		return nil, err
	}
	return data, nil
}

func munmapFile(data []byte) error {
	return syscall.Munmap(data)
}

func markMapped(v *View) {
	v.mapped = true
}
