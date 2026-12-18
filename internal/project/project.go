// Package project defines lightweight project metadata and selection helpers.
package project

import (
	"errors"
	"os"
	"strings"
)

var (
	ErrNotRegistered = errors.New("project is not registered")
	ErrAmbiguous     = errors.New("multiple projects exist; select one with --project or `purpory project use`")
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
	return strings.TrimSpace(os.Getenv("PURPORY_PROJECT_ID"))
}

func ValidateID(id string) (string, error) {
	id = strings.TrimSpace(id)
	if id == "" || len(id) > 120 || strings.ContainsAny(id, " \t\r\n") {
		return "", errors.New("project ID must be 1-120 non-whitespace characters")
	}
	return id, nil
}
