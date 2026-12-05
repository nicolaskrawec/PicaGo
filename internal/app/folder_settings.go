package app

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

const folderSettingsFileName = "folder-settings.json"

func loadFolderSortModes() map[string]imageSortMode {
	path, err := folderSettingsPath()
	if err != nil {
		return make(map[string]imageSortMode)
	}
	return readFolderSortModes(path)
}

func readFolderSortModes(path string) map[string]imageSortMode {
	modes := make(map[string]imageSortMode)
	data, err := os.ReadFile(path)
	if err != nil {
		return modes
	}
	var stored map[string]string
	if json.Unmarshal(data, &stored) != nil {
		quarantineCorruptFile(path)
		return modes
	}
	for key, value := range stored {
		mode := imageSortModeFromConfig(value)
		if isFolderSettingsKey(key) && mode != imageSortByNameAscending {
			modes[key] = mode
		}
	}
	return modes
}

// saveFolderSortMode stores one folder's choice, merged into the file's
// current content so that another PicaGo window's choices are preserved.
func saveFolderSortMode(key string, mode imageSortMode) error {
	path, err := folderSettingsPath()
	if err != nil {
		return err
	}
	return writeFolderSortMode(path, key, mode)
}

func writeFolderSortMode(path, key string, mode imageSortMode) error {
	modes := readFolderSortModes(path)
	if mode == imageSortByNameAscending {
		delete(modes, key)
	} else {
		modes[key] = mode
	}
	stored := make(map[string]string, len(modes))
	for storedKey, storedMode := range modes {
		if isFolderSettingsKey(storedKey) && storedMode != imageSortByNameAscending {
			stored[storedKey] = storedMode.configValue()
		}
	}
	data, err := json.Marshal(stored)
	if err != nil {
		return err
	}
	return writeFileAtomic(path, append(data, '\n'))
}

func folderSettingsKey(dir string) string {
	normalized, err := filepath.Abs(dir)
	if err != nil {
		normalized = filepath.Clean(dir)
	}
	if runtime.GOOS == "windows" {
		normalized = strings.ToLower(normalized)
	}
	normalized = filepath.ToSlash(normalized)
	sum := sha256.Sum256([]byte(normalized))
	return "sha256:" + hex.EncodeToString(sum[:])
}

func isFolderSettingsKey(key string) bool {
	const prefix = "sha256:"
	if !strings.HasPrefix(key, prefix) || len(key) != len(prefix)+sha256.Size*2 {
		return false
	}
	_, err := hex.DecodeString(key[len(prefix):])
	return err == nil
}

func folderSettingsPath() (string, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, appConfigDirectory, folderSettingsFileName), nil
}
