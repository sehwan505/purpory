// Package memory defines durable project memory, simple links, and validation rules.
package memory

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"regexp"
	"strings"
)

type Kind string

type Status string

const (
	Note      Kind = "note"
	Decision  Kind = "decision"
	Reference Kind = "reference"

	StatusDraft    Status = "draft"
	StatusVerified Status = "verified"

	DefaultLinkRelation = "related_to"
	RelationDependsOn   = "depends_on"
	RelationContradicts = "contradicts"
	RelationSupersedes  = "supersedes"
)

var ErrPinned = errors.New("memory is pinned")

func (k Kind) NodeKind() string {
	switch k {
	case Decision:
		return "intent"
	case Reference:
		return "reference"
	case Note:
		return "knowledge"
	default:
		return ""
	}
}

var keyPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]*(\.[A-Za-z0-9][A-Za-z0-9_-]*)*$`)

type Memory struct {
	ProjectID  string  `json:"projectId"`
	Key        string  `json:"key"`
	Kind       Kind    `json:"kind"`
	Value      *string `json:"value,omitempty"`
	Source     *string `json:"source,omitempty"`
	Pinned     bool    `json:"pinned"`
	Status     Status  `json:"status"`
	Hash       string  `json:"hash"`
	CreatedAt  string  `json:"createdAt"`
	UpdatedAt  string  `json:"updatedAt"`
	UpdatedSeq int64   `json:"-"`
}

type Version struct {
	ID        int64   `json:"id"`
	Key       string  `json:"key"`
	Kind      Kind    `json:"kind"`
	Value     *string `json:"value,omitempty"`
	Source    *string `json:"source,omitempty"`
	Pinned    bool    `json:"pinned"`
	Status    Status  `json:"status"`
	Hash      string  `json:"hash"`
	CreatedAt string  `json:"createdAt"`
}

type Link struct {
	FromKey   string `json:"fromKey"`
	ToKey     string `json:"toKey"`
	Relation  string `json:"relation"`
	CreatedAt string `json:"createdAt,omitempty"`
}

type BatchChange struct {
	Key             string  `json:"key"`
	Kind            Kind    `json:"kind"`
	Value           *string `json:"value,omitempty"`
	Source          *string `json:"source,omitempty"`
	Status          Status  `json:"status,omitempty"`
	ExpectedHash    *string `json:"expectedHash"`
	ExpectedHashSet bool    `json:"-"`
}

func (c *BatchChange) UnmarshalJSON(content []byte) error {
	type raw BatchChange
	var value raw
	if err := json.Unmarshal(content, &value); err != nil {
		return err
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(content, &fields); err != nil {
		return err
	}
	*c = BatchChange(value)
	_, c.ExpectedHashSet = fields["expectedHash"]
	return nil
}

type BatchItem struct {
	Key          string  `json:"key"`
	Action       string  `json:"action"`
	CurrentHash  *string `json:"currentHash"`
	ProposedHash string  `json:"proposedHash"`
	ExpectedHash *string `json:"expectedHash"`
	VersionID    int64   `json:"versionId,omitempty"`
}

type BatchResult struct {
	Applied   bool        `json:"applied"`
	ProjectID string      `json:"projectId"`
	Changes   []BatchItem `json:"changes"`
}

func New(projectID, key string, kind Kind, value, source *string) (Memory, error) {
	projectID = strings.TrimSpace(projectID)
	var err error
	key, err = ValidateKey(key)
	if projectID == "" {
		return Memory{}, errors.New("validate memory: project ID is empty")
	}
	if err != nil {
		return Memory{}, err
	}
	if kind != Note && kind != Decision && kind != Reference {
		return Memory{}, errors.New("validate memory: unsupported kind")
	}
	if value == nil && source == nil {
		return Memory{}, errors.New("validate memory: at least one of value or source is required")
	}
	if value != nil {
		normalized := strings.TrimSpace(*value)
		if normalized == "" {
			return Memory{}, errors.New("validate memory: value is empty")
		}
		value = &normalized
	}
	if source != nil {
		normalized := strings.TrimSpace(*source)
		if normalized == "" {
			return Memory{}, errors.New("validate memory: source is empty")
		}
		source = &normalized
	}
	payload := string(kind) + "\x00" + text(value) + "\x00" + text(source)
	sum := sha256.Sum256([]byte(payload))
	return Memory{
		ProjectID: projectID,
		Key:       key,
		Kind:      kind,
		Value:     value,
		Source:    source,
		Status:    StatusDraft,
		Hash:      hex.EncodeToString(sum[:]),
	}, nil
}

func ValidateStatus(status Status) (Status, error) {
	normalized := Status(strings.TrimSpace(string(status)))
	if normalized == "" {
		return StatusDraft, nil
	}
	if normalized != StatusDraft && normalized != StatusVerified {
		return "", errors.New("validate memory: unsupported status")
	}
	return normalized, nil
}

func ValidateKey(key string) (string, error) {
	key = strings.TrimSpace(key)
	if len(key) > 255 || !keyPattern.MatchString(key) {
		return "", errors.New("validate memory: key must be a dot-separated address using letters, numbers, dashes, or underscores")
	}
	return key, nil
}

func ValidateLink(fromKey, toKey, relation string) (Link, error) {
	from, err := ValidateKey(fromKey)
	if err != nil {
		return Link{}, err
	}
	to, err := ValidateKey(toKey)
	if err != nil {
		return Link{}, err
	}
	if from == to {
		return Link{}, errors.New("validate link: self links are not supported")
	}
	relation = strings.TrimSpace(relation)
	if relation == "" {
		relation = DefaultLinkRelation
	}
	if len(relation) > 64 {
		return Link{}, errors.New("validate link: relation must be at most 64 characters")
	}
	return Link{FromKey: from, ToKey: to, Relation: relation}, nil
}

func text(value *string) string {
	if value == nil {
		return ""
	}
	return *value
}
