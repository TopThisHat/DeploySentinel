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
	PatternMatches   []string          `json:"pattern_matches"`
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

// Render writes the diagnosis as indented JSON. Returns an error if the
// encoder fails to write to out (rare: propagated so callers can decide).
func (r *JSONRenderer) Render(target Target, d *model.Diagnosis, partial bool) error {
	if d == nil {
		return fmt.Errorf("nil diagnosis")
	}
	payload := jsonPayload{
		SchemaVersion: SchemaVersion,
		Target:        target,
		Partial:       partial,
		Diagnosis: jsonDiagnosis{
			RootCause:      d.RootCause,
			Severity:       string(d.Severity),
			EvidenceChain:  nonNil(d.EvidenceChain),
			Prevention:     nonNil(d.Prevention),
			PatternMatches: nonNil(d.PatternMatches),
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

func nonNil(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}
