// Package project defines lightweight project metadata and selection helpers.
package project

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

const (
	MarkerFileName     = ".purpory"
	maxMarkerFileBytes = 8 * 1024
)

var (
	ErrNotRegistered  = errors.New("project is not registered")
	ErrAmbiguous      = errors.New("multiple projects exist; select one with --project, PURPORY_PROJECT_ID, a .purpory file, or `purpory project use`")
	currentWorkingDir = os.Getwd
)

type Project struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
}

func RequestedID(explicitID string) (string, error) {
	if id := strings.TrimSpace(explicitID); id != "" {
		return id, nil
	}
	if id := strings.TrimSpace(os.Getenv("PURPORY_PROJECT_ID")); id != "" {
		return id, nil
	}
	cwd, err := currentWorkingDir()
	if err != nil {
		return "", fmt.Errorf("resolve working directory: %w", err)
	}
	return MarkerProjectID(cwd)
}

// MarkerProjectID walks upward from startDir toward the filesystem root to find
// the nearest regular `.purpory` file and returns its first non-empty, non-#
// line. Directories named `.purpory` (such as ~/.purpory) are skipped and `.git`
// is never inspected.
func MarkerProjectID(startDir string) (string, error) {
	dir := strings.TrimSpace(startDir)
	if dir == "" {
		return "", nil
	}
	absDir, err := filepath.Abs(dir)
	if err != nil {
		return "", fmt.Errorf("resolve marker directory: %w", err)
	}
	for {
		candidate := filepath.Join(absDir, MarkerFileName)
		info, statErr := os.Stat(candidate)
		if statErr == nil {
			if info.Mode().IsRegular() {
				return readMarkerFile(candidate)
			}
		} else if !errors.Is(statErr, os.ErrNotExist) {
			return "", fmt.Errorf("read %s: %w", candidate, statErr)
		}
		parent := filepath.Dir(absDir)
		if parent == absDir {
			return "", nil
		}
		absDir = parent
	}
}

func readMarkerFile(path string) (string, error) {
	file, err := os.Open(path)
	if err != nil {
		return "", fmt.Errorf("read %s: %w", path, err)
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, maxMarkerFileBytes+1))
	if err != nil {
		return "", fmt.Errorf("read %s: %w", path, err)
	}
	if len(data) > maxMarkerFileBytes {
		return "", fmt.Errorf("read %s: marker file exceeds %d bytes", path, maxMarkerFileBytes)
	}
	for _, rawLine := range strings.Split(string(data), "\n") {
		line := strings.TrimSpace(rawLine)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		return line, nil
	}
	return "", fmt.Errorf("read %s: marker file does not contain a project ID", path)
}

func ValidateID(id string) (string, error) {
	id = strings.TrimSpace(id)
	if id == "" || len(id) > 120 || strings.ContainsAny(id, " \t\r\n") {
		return "", errors.New("project ID must be 1-120 non-whitespace characters")
	}
	return id, nil
}
