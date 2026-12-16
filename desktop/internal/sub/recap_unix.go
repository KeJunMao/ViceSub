//go:build !windows

package sub

import "os"

func openRecapFile() (*os.File, error) {
	file, err := os.CreateTemp("", "vicesub-*.tmp")
	if err != nil {
		return nil, err
	}
	if err := os.Remove(file.Name()); err != nil {
		file.Close()
		return nil, err
	}
	return file, nil
}
