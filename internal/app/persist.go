package app

import (
	"os"
	"path/filepath"
)

// writeFileAtomic replaces path with data without ever leaving a truncated
// file behind: the data is written and flushed to a temporary file in the
// same directory, which then replaces the destination in one rename. A crash
// or a killed process keeps either the previous or the new content.
func writeFileAtomic(path string, data []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	temp, err := os.CreateTemp(dir, filepath.Base(path)+".*.tmp")
	if err != nil {
		return err
	}
	tempPath := temp.Name()
	defer os.Remove(tempPath) // No-op once the rename succeeded.
	if _, err := temp.Write(data); err != nil {
		_ = temp.Close()
		return err
	}
	if err := temp.Sync(); err != nil {
		_ = temp.Close()
		return err
	}
	if err := temp.Close(); err != nil {
		return err
	}
	if err := os.Chmod(tempPath, 0600); err != nil {
		return err
	}
	return os.Rename(tempPath, path)
}

// quarantineCorruptFile moves an unreadable settings file aside instead of
// letting the next save silently replace it, so its content can be recovered.
func quarantineCorruptFile(path string) {
	_ = os.Rename(path, path+".corrupt")
}
