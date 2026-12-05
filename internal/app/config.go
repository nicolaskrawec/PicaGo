package app

import (
	"encoding/json"
	"os"
	"path/filepath"
)

const appConfigDirectory = "PicaGo"

type config struct {
	Language                 string `json:"language"`
	DesktopBackground        bool   `json:"desktopBackground"`
	Background               string `json:"background"`
	ShowShadow               bool   `json:"showShadow"`
	SlideshowIntervalSeconds int    `json:"slideshowIntervalSeconds"`
	AnimateOnStart           bool   `json:"animateOnStart"`
	ShowDebug                bool   `json:"showDebug"`
	GraphicsLibrary          string `json:"graphicsLibrary"`
	// MaxTextureSize bounds the longest uploaded texture side. Zero uses the
	// default (16384); set 8192 for older GPUs that crash on large images.
	MaxTextureSize int `json:"maxTextureSize,omitempty"`
}

func defaultConfig() config {
	return config{
		Language:                 "auto",
		DesktopBackground:        true,
		Background:               "desktop",
		ShowShadow:               true,
		SlideshowIntervalSeconds: 1,
		AnimateOnStart:           true,
		ShowDebug:                false,
		GraphicsLibrary:          "auto",
	}
}

func loadConfig() config {
	defaults := defaultConfig()
	path, err := userConfigPath()
	if err == nil {
		if cfg, found := readConfig(path, defaults); found {
			return cfg
		}
	}

	// Keep existing installations working: use the old configuration beside
	// the executable once, then migrate it to the per-user configuration.
	if legacyPath, legacyErr := legacyConfigPath(); legacyErr == nil {
		if cfg, found := readConfig(legacyPath, defaults); found {
			_ = saveConfig(cfg)
			return cfg
		}
	}

	_ = saveConfig(defaults)
	return defaults
}

func readConfig(path string, defaults config) (config, bool) {
	data, err := os.ReadFile(path)
	if err != nil {
		return defaults, false
	}
	cfg := defaults
	if json.Unmarshal(data, &cfg) != nil {
		return defaults, false
	}
	return cfg, true
}

func saveConfig(cfg config) error {
	path, err := userConfigPath()
	if err != nil {
		return err
	}
	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	return writeFileAtomic(path, append(data, '\n'))
}

func userConfigPath() (string, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, appConfigDirectory, "config.json"), nil
}

func legacyConfigPath() (string, error) {
	executable, err := os.Executable()
	if err != nil {
		return "", err
	}
	return filepath.Join(filepath.Dir(executable), "PicaGo.json"), nil
}
