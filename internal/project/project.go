// Package project defines lightweight project metadata and selection helpers.
package project

import (
	"bufio"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
)

const MarkerFileName = ".purpory"

var (
	ErrNotRegistered = errors.New("project is not registered")
	ErrAmbiguous     = errors.New("multiple projects exist; select one with --project, PURPORY_PROJECT_ID, a .purpory file, or `purpory project use`")
)

type Project struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
}

func RequestedID(explicitID string) string {
	if id := strings.TrimSpace(explicitID); id != "" {
		return id
	}
	if id := strings.TrimSpace(os.Getenv("PURPORY_PROJECT_ID")); id != "" {
		return id
	}
	cwd, err := os.Getwd()
	if err != nil {
		return ""
	}
	return MarkerProjectID(cwd)
}

// MarkerProjectID walks upward from startDir toward the filesystem root to find
// the nearest regular `.purpory` file and returns its first non-empty, non-#
// line. Directories named `.purpory` (such as ~/.purpory) are skipped and `.git`
// is never inspected.
func MarkerProjectID(startDir string) string {
	dir := strings.TrimSpace(startDir)
	if dir == "" {
		return ""
	}
	absDir, err := filepath.Abs(dir)
	if err != nil {
		return ""
	}
	for {
		candidate := filepath.Join(absDir, MarkerFileName)
		info, statErr := os.Stat(candidate)
		if statErr == nil && info.Mode().IsRegular() {
			return readMarkerFile(candidate)
		}
		parent := filepath.Dir(absDir)
		if parent == absDir {
			return ""
		}
		absDir = parent
	}
}

func readMarkerFile(path string) string {
	file, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer file.Close()
	scanner := bufio.NewScanner(io.LimitReader(file, 8*1024))
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		return line
	}
	return ""
}

func ValidateID(id string) (string, error) {
	id = strings.TrimSpace(id)
	if id == "" || len(id) > 120 || strings.ContainsAny(id, " \t\r\n") {
		return "", errors.New("project ID must be 1-120 non-whitespace characters")
	}
	return id, nil
}
