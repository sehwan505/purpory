// Package integration installs Purpory guidance into supported coding agents.
package integration

import (
	_ "embed"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

const (
	startMarker             = "<!-- purpory:start -->"
	endMarker               = "<!-- purpory:end -->"
	claudeSkillPolicyMarker = "# purpory:claude-invocation-policy"
	skillName               = "purpory-curate"
	previousSkillName       = "purpory-explore"
	section                 = startMarker + "\n## Purpory\n\n" +
		"- Before answering codebase questions, run `purpory query \"<question>\"`; it returns at most five content-free candidates.\n" +
		"- Load only selected evidence with `purpory explain \"<path or node ID>\"`; use `purpory path \"<A>\" \"<B>\"` for relationships.\n" +
		"- After modifying code, run `purpory update`.\n" + endMarker
)

//go:embed skills/purpory-curate/SKILL.md
var skill string

//go:embed skills/purpory-curate/agents/openai.yaml
var skillMetadata string

func Install(agent string) (string, error) {
	directory, err := configDirectory(agent)
	if err != nil {
		return "", err
	}
	path, err := agentFile(directory, agent)
	if err != nil {
		return "", err
	}
	content, mode, err := read(path)
	if err != nil {
		return "", err
	}
	updated := replace(content, section)
	changed := updated != content
	if changed {
		if err := atomicWrite(path, updated, mode); err != nil {
			return "", err
		}
	}
	skillChanged, err := configureSkill(directory, agent, true)
	if err != nil {
		return "", err
	}
	if changed || skillChanged {
		return "installed", nil
	}
	return "unchanged", nil
}

func Uninstall(agent string) (string, error) {
	directory, err := configDirectory(agent)
	if err != nil {
		return "", err
	}
	path, err := agentFile(directory, agent)
	if err != nil {
		return "", err
	}
	content, mode, err := read(path)
	if errors.Is(err, os.ErrNotExist) {
		return "unchanged", nil
	}
	if err != nil {
		return "", err
	}
	updated := strings.TrimSpace(remove(content))
	changed := updated != strings.TrimSpace(content)
	if changed {
		if updated != "" {
			updated += "\n"
		}
		if err := atomicWrite(path, updated, mode); err != nil {
			return "", err
		}
	}
	skillChanged, err := configureSkill(directory, agent, false)
	if err != nil {
		return "", err
	}
	if changed || skillChanged {
		return "uninstalled", nil
	}
	return "unchanged", nil
}

func configDirectory(agent string) (string, error) {
	agent = strings.ToLower(strings.TrimSpace(agent))
	if agent == "codex" {
		if directory := strings.TrimSpace(os.Getenv("CODEX_HOME")); directory != "" {
			return directory, nil
		}
	} else if agent != "claude" {
		return "", errors.New("configure integration: agent must be codex or claude")
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("configure integration: resolve home directory: %w", err)
	}
	if agent == "codex" {
		return filepath.Join(home, ".codex"), nil
	}
	return filepath.Join(home, ".claude"), nil
}

func agentFile(directory, agent string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(agent)) {
	case "codex":
		return filepath.Join(directory, "AGENTS.md"), nil
	case "claude":
		return filepath.Join(directory, "CLAUDE.md"), nil
	default:
		return "", errors.New("configure integration: agent must be codex or claude")
	}
}

func configureSkill(directory, agent string, install bool) (bool, error) {
	root := filepath.Join(directory, "skills", skillName)
	if !install {
		changed, err := removeSkill(root)
		if err != nil {
			return false, err
		}
		removed, err := removeSkill(filepath.Join(directory, "skills", previousSkillName))
		return changed || removed, err
	}
	content := skill
	if strings.EqualFold(strings.TrimSpace(agent), "claude") {
		content = strings.Replace(content, claudeSkillPolicyMarker, "disable-model-invocation: true", 1)
	}
	files := map[string]string{filepath.Join(root, "SKILL.md"): content}
	if strings.EqualFold(strings.TrimSpace(agent), "codex") {
		files[filepath.Join(root, "agents", "openai.yaml")] = skillMetadata
	}
	changed := false
	for path, content := range files {
		current, mode, err := read(path)
		if err != nil {
			return false, err
		}
		if current != content {
			if err := atomicWrite(path, content, mode); err != nil {
				return false, err
			}
			changed = true
		}
	}
	removed, err := removeSkill(filepath.Join(directory, "skills", previousSkillName))
	if err != nil {
		return false, err
	}
	return changed || removed, nil
}

func removeSkill(root string) (bool, error) {
	changed := false
	for _, path := range []string{filepath.Join(root, "SKILL.md"), filepath.Join(root, "agents", "openai.yaml")} {
		if err := os.Remove(path); err == nil {
			changed = true
		} else if !errors.Is(err, os.ErrNotExist) {
			return false, fmt.Errorf("configure integration: remove %s: %w", path, err)
		}
	}
	_ = os.Remove(filepath.Join(root, "agents"))
	_ = os.Remove(root)
	return changed, nil
}

func read(path string) (string, os.FileMode, error) {
	content, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return "", 0o600, nil
	}
	if err != nil {
		return "", 0, fmt.Errorf("configure integration: read %s: %w", path, err)
	}
	info, err := os.Stat(path)
	if err != nil {
		return "", 0, fmt.Errorf("configure integration: inspect %s: %w", path, err)
	}
	return string(content), info.Mode().Perm(), nil
}

func replace(content, section string) string {
	without := strings.TrimSpace(remove(content))
	if without == "" {
		return section + "\n"
	}
	return without + "\n\n" + section + "\n"
}

func remove(content string) string {
	from := strings.Index(content, startMarker)
	if from < 0 {
		return content
	}
	to := strings.Index(content[from:], endMarker)
	if to < 0 {
		return content
	}
	return content[:from] + content[from+to+len(endMarker):]
}

func atomicWrite(path, content string, mode os.FileMode) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return fmt.Errorf("configure integration: create directory: %w", err)
	}
	temporary, err := os.CreateTemp(filepath.Dir(path), ".purpory-*")
	if err != nil {
		return fmt.Errorf("configure integration: create temporary file: %w", err)
	}
	temporaryPath := temporary.Name()
	defer os.Remove(temporaryPath)
	if _, err := temporary.WriteString(content); err != nil {
		temporary.Close()
		return fmt.Errorf("configure integration: write temporary file: %w", err)
	}
	if err := temporary.Chmod(mode); err != nil {
		temporary.Close()
		return fmt.Errorf("configure integration: set permissions: %w", err)
	}
	if err := temporary.Close(); err != nil {
		return fmt.Errorf("configure integration: close temporary file: %w", err)
	}
	if err := os.Rename(temporaryPath, path); err != nil {
		return fmt.Errorf("configure integration: replace %s: %w", path, err)
	}
	return nil
}
