package binfs

import (
	"errors"
	"io"
	"os"
)

// CreateTempFrom copies src into a new temporary file made like os.CreateTemp
// and returns its path. The caller owns the file; on error it is removed.
func CreateTempFrom(dir, pattern string, src io.Reader) (string, error) {
	file, err := os.CreateTemp(dir, pattern)
	if err != nil {
		return "", err
	}
	_, copyErr := io.Copy(file, src)
	if err := errors.Join(copyErr, file.Close()); err != nil {
		_ = os.Remove(file.Name())
		return "", err
	}
	return file.Name(), nil
}
