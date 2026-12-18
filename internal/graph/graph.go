// Package graph defines the structural graph shared by memory links, optional ingestion, and retrieval.
package graph

import "strings"

const (
	KindIntent    = "intent"
	KindMaterial  = "material"
	KindKnowledge = "knowledge"
	KindReference = "reference"

	OwnerObserved = "observed"
	OwnerDurable  = "durable"
	StateActive   = "active"
	StateMissing  = "missing"
	StateRetired  = "retired"

	RelationAppliesTo      = "applies_to"
	RelationRealizedBy     = "realized_by"
	RelationVerifiedBy     = "verified_by"
	RelationContradictedBy = "contradicted_by"
	RelationRefines        = "refines"
	RelationDependsOn      = "depends_on"
	RelationConflictsWith  = "conflicts_with"
	RelationContradicts    = "contradicts"
	RelationSupersedes     = "supersedes"
)

// ReferenceID is stable within a project and keeps graph identities inspectable.
func ReferenceID(kind, ref string) string { return kind + ":" + ref }

type Node struct {
	ID          string `json:"id"`
	Path        string `json:"path,omitempty"`
	Label       string `json:"label"`
	Kind        string `json:"kind"`
	Subkind     string `json:"subkind,omitempty"`
	Ref         string `json:"ref"`
	Owner       string `json:"owner"`
	State       string `json:"state"`
	Provenance  string `json:"provenance,omitempty"`
	MaterialID  string `json:"materialId,omitempty"`
	MaterialURI string `json:"materialUri,omitempty"`
	Locator     string `json:"locator,omitempty"`
	Content     string `json:"content,omitempty"`
}

// TopicPath projects a durable memory key as a kind-independent path. Observed
// nodes keep their stable Material address instead of inventing a taxonomy.
func TopicPath(node Node) string {
	if node.Owner == OwnerDurable {
		return strings.TrimPrefix(node.Ref, node.Kind+".")
	}
	if node.MaterialURI != "" && node.Locator != "" {
		return node.MaterialURI + "#" + node.Locator
	}
	return node.MaterialURI
}

type Edge struct {
	SourceID   string `json:"sourceId"`
	TargetID   string `json:"targetId"`
	Relation   string `json:"relation"`
	Owner      string `json:"owner"`
	Provenance string `json:"provenance,omitempty"`
}

// Claim is an extracted relationship before project-wide resolution.
type Claim struct {
	MaterialID  string `json:"materialId"`
	SourceID    string `json:"sourceId"`
	TargetID    string `json:"targetId,omitempty"`
	TargetLabel string `json:"target,omitempty"`
	Relation    string `json:"relation"`
}
