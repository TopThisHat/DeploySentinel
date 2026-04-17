package renderer

import (
	"encoding/json"
	"fmt"
	"io"

	"github.com/deploysentinel/deploysentinel/internal/model"
)

// SchemaVersion is the stable version tag emitted in every JSON payload.
// Bump it when the shape changes in a way that breaks downstream parsers.
const SchemaVersion = "1"

// Target mirrors the subset of ClusterState that downstream consumers need
// to correlate a diagnosis back to the Kubernetes resource that was analyzed.
type Target struct {
	Kind      string `json:"kind"`
	Name      string `json:"name"`
	Namespace string `json:"namespace"`
}

type jsonDiagnosis struct {
	RootCause        string            `json:"root_cause"`
	Severity         string            `json:"severity"`
	EvidenceChain    []string          `json:"evidence_chain"`
	RemediationSteps []jsonRemediation `json:"remediation_steps"`
	Prevention       []string          `json:"prevention"`
	PatternMatches   []PatternMatch    `json:"pattern_matches"`
}

// PatternMatch is the JSON-facing shape for a matched diagnostic pattern.
// Kept as a named exported type so downstream consumers (CI scripts, dashboards)
// can validate their parsers against it.
type PatternMatch struct {
	ID         string  `json:"id,omitempty"`
	Name       string  `json:"name"`
	Category   string  `json:"category,omitempty"`
	Severity   string  `json:"severity,omitempty"`
	Confidence string  `json:"confidence,omitempty"` // high / medium / low
	Score      float64 `json:"score,omitempty"`      // 0..1
}

type jsonRemediation struct {
	Description string `json:"description"`
	Command     string `json:"command,omitempty"`
}

type jsonPayload struct {
	SchemaVersion string        `json:"schema_version"`
	Target        Target        `json:"target"`
	Diagnosis     jsonDiagnosis `json:"diagnosis"`
	Partial       bool          `json:"partial,omitempty"`
}

// JSONRenderer writes a machine-parseable diagnosis payload to a Writer.
type JSONRenderer struct {
	out io.Writer
}

// NewJSON returns a JSONRenderer writing to out.
func NewJSON(out io.Writer) *JSONRenderer {
	return &JSONRenderer{out: out}
}

// RenderOptions carries the optional fields the JSON renderer surfaces
// alongside the core diagnosis.
type RenderOptions struct {
	// Partial indicates the underlying ClusterState was partially collected.
	Partial bool
	// PatternMatches replaces the name-only list on Diagnosis when populated;
	// callers that have richer match info (confidence, category, etc.) should
	// pass it here so the JSON output exposes it to CI consumers.
	PatternMatches []PatternMatch
}

// Render writes the diagnosis as indented JSON. Returns an error if the
// encoder fails to write to out (rare: propagated so callers can decide).
//
// Callers that only have the legacy []string pattern_matches on Diagnosis can
// pass a zero-value RenderOptions and the renderer will derive name-only
// PatternMatch entries from d.PatternMatches.
func (r *JSONRenderer) Render(target Target, d *model.Diagnosis, opts RenderOptions) error {
	if d == nil {
		return fmt.Errorf("nil diagnosis")
	}

	matches := opts.PatternMatches
	if matches == nil {
		// Fall back to the legacy name-only field on Diagnosis for callers
		// that haven't migrated to the detailed matcher yet.
		matches = make([]PatternMatch, 0, len(d.PatternMatches))
		for _, name := range d.PatternMatches {
			matches = append(matches, PatternMatch{Name: name})
		}
	}

	payload := jsonPayload{
		SchemaVersion: SchemaVersion,
		Target:        target,
		Partial:       opts.Partial,
		Diagnosis: jsonDiagnosis{
			RootCause:      d.RootCause,
			Severity:       string(d.Severity),
			EvidenceChain:  nonNilStrings(d.EvidenceChain),
			Prevention:     nonNilStrings(d.Prevention),
			PatternMatches: nonNilMatches(matches),
		},
	}
	steps := make([]jsonRemediation, 0, len(d.RemediationSteps))
	for _, s := range d.RemediationSteps {
		steps = append(steps, jsonRemediation{Description: s.Description, Command: s.Command})
	}
	payload.Diagnosis.RemediationSteps = steps

	enc := json.NewEncoder(r.out)
	enc.SetIndent("", "  ")
	return enc.Encode(payload)
}

func nonNilStrings(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}

func nonNilMatches(m []PatternMatch) []PatternMatch {
	if m == nil {
		return []PatternMatch{}
	}
	return m
}
