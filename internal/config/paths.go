package config

import (
	"bufio"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

const appName = "mediafetch"

func ConfigDir() (string, error) {
	return xdgDirectory("XDG_CONFIG_HOME", ".config")
}

func StateDir() (string, error) {
	return xdgDirectory("XDG_STATE_HOME", filepath.Join(".local", "state"))
}

func DataDir() (string, error) {
	return xdgDirectory("XDG_DATA_HOME", filepath.Join(".local", "share"))
}

func ConfigPath() (string, error) {
	dir, err := ConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, appName, "config.toml"), nil
}

func HistoryPath() (string, error) {
	dir, err := StateDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, appName, "history.json"), nil
}

func xdgDirectory(variable, fallback string) (string, error) {
	if value := strings.TrimSpace(os.Getenv(variable)); value != "" && filepath.IsAbs(value) {
		return filepath.Clean(value), nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("resolve home directory: %w", err)
	}
	return filepath.Join(home, fallback), nil
}

// DefaultDownloadDir reads the XDG user-directory setting without evaluating it
// as shell code. Only literal paths and the $HOME variable are accepted.
func DefaultDownloadDir() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("resolve home directory: %w", err)
	}
	configDir, err := ConfigDir()
	if err != nil {
		return "", err
	}
	path, err := readDownloadDir(filepath.Join(configDir, "user-dirs.dirs"), home)
	if err != nil {
		return "", err
	}
	if path != "" {
		return path, nil
	}
	return filepath.Join(home, "Downloads"), nil
}

func readDownloadDir(file, home string) (string, error) {
	f, err := os.Open(file)
	if errors.Is(err, os.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("read XDG user directories: %w", err)
	}
	defer f.Close()

	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if !strings.HasPrefix(line, "XDG_DOWNLOAD_DIR=") {
			continue
		}
		value := strings.TrimSpace(strings.TrimPrefix(line, "XDG_DOWNLOAD_DIR="))
		if len(value) >= 2 && value[0] == '"' && value[len(value)-1] == '"' {
			unquoted, err := strconv.Unquote(value)
			if err != nil {
				return "", fmt.Errorf("parse XDG_DOWNLOAD_DIR: %w", err)
			}
			value = unquoted
		} else if strings.HasPrefix(value, "'") {
			if len(value) < 2 || value[len(value)-1] != '\'' {
				return "", errors.New("parse XDG_DOWNLOAD_DIR: unmatched quote")
			}
			value = value[1 : len(value)-1]
		}

		value = strings.ReplaceAll(value, "${HOME}", home)
		value = strings.ReplaceAll(value, "$HOME", home)
		if strings.ContainsAny(value, "$`") {
			return "", errors.New("parse XDG_DOWNLOAD_DIR: unsupported variable or shell expression")
		}
		if value == "" {
			return "", errors.New("parse XDG_DOWNLOAD_DIR: directory cannot be empty")
		}
		if !filepath.IsAbs(value) {
			value = filepath.Join(home, value)
		}
		return filepath.Clean(value), nil
	}
	if err := scanner.Err(); err != nil {
		return "", fmt.Errorf("read XDG user directories: %w", err)
	}
	return "", nil
}
