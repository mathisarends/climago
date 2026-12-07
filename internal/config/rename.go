package config

import (
	"os"
	"time"
)

// renameWithRetry exists because Windows refuses to replace a file while
// another process has it open, which a reading CLI does for a few
// milliseconds at a time.
func renameWithRetry(from, to string) error {
	var err error
	for range 20 {
		if err = os.Rename(from, to); err == nil {
			return nil
		}
		time.Sleep(25 * time.Millisecond)
	}
	return err
}

// ReadFileWithRetry is the reader's side of renameWithRetry.
func ReadFileWithRetry(path string) ([]byte, error) {
	var (
		data []byte
		err  error
	)
	for range 20 {
		data, err = os.ReadFile(path)
		if err == nil || os.IsNotExist(err) {
			return data, err
		}
		time.Sleep(25 * time.Millisecond)
	}
	return data, err
}
