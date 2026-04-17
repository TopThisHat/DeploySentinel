package renderer

import (
	"encoding/json"
	"fmt"
	"io"
	"strings"

	"github.com/deploysentinel/deploysentinel/internal/model"
)

// ScanRenderer writes a scan report (multiple findings) to a Writer. The
// text and JSON paths share the same input shape so the CLI can pick
// either one at runtime without re-sorting or re-filtering.
type ScanRenderer struct {
	out io.Writer
}

// NewScan returns a ScanRenderer writing to out.
func NewScan(out io.Writer) *ScanRenderer {
	return &ScanRenderer{out: out}
}

// RenderText prints a human-readable scan report grouped by severity.
func (r *ScanRenderer) RenderText(scan *model.ScanState) {
	if scan == nil {
		return
	}
	fmt.Fprintln(r.out)
	fmt.Fprintln(r.out, titleStyle.Render(" DeploySentinel Scan "))
	fmt.Fprintln(r.out)

	scopeLine := "Namespace: " + strings.Join(scan.Namespaces, ", ")
	fmt.Fprintln(r.out, dimStyle.Render(scopeLine))
	fmt.Fprintln(r.out, dimStyle.Render(fmt.Sprintf("Findings: %d", len(scan.Findings))))
	if scan.Partial {
		fmt.Fprintln(r.out, dimStyle.Render(fmt.Sprintf("Partial scan: %d collection error(s)", len(scan.CollectionErrors))))
	}
	fmt.Fprintln(r.out)

	if len(scan.Findings) == 0 {
		fmt.Fprintln(r.out, evidenceStyle.Render("No unhealthy resources detected."))
		return
	}

	grouped := groupBySeverity(scan.Findings)
	for _, sev := range []string{
		model.SeverityCriticalStr,
		model.SeverityErrorStr,
		model.SeverityWarningStr,
		model.SeverityInfoStr,
	} {
		findings, ok := grouped[sev]
		if !ok {
			continue
		}
		label := sectionStyle.Render(strings.ToUpper(sev) + fmt.Sprintf(" (%d)", len(findings)))
		fmt.Fprintln(r.out, label)
		for _, f := range findings {
			fmt.Fprintf(r.out, "  %s\n", f.Ref.String())
			if f.Summary != "" {
				fmt.Fprintf(r.out, "    %s\n", evidenceStyle.Render(f.Summary))
			}
			if len(f.Related) > 0 {
				related := make([]string, 0, len(f.Related))
				for _, rr := range f.Related {
					related = append(related, rr.String())
				}
				fmt.Fprintf(r.out, "    %s %s\n", dimStyle.Render("→"), dimStyle.Render(strings.Join(related, ", ")))
			}
		}
		fmt.Fprintln(r.out)
	}

	if len(scan.CollectionErrors) > 0 {
		fmt.Fprintln(r.out, dimStyle.Render("Collection errors:"))
		for _, e := range scan.CollectionErrors {
			fmt.Fprintln(r.out, dimStyle.Render("  - "+e))
		}
	}
}

// scanJSONPayload is the JSON schema for scan output. Version is pinned to
// SchemaVersion from the diagnose renderer so consumers have a single
// version tag to care about across the tool.
type scanJSONPayload struct {
	SchemaVersion    string                  `json:"schema_version"`
	Timestamp        string                  `json:"timestamp"`
	Namespaces       []string                `json:"namespaces"`
	Findings         []model.ResourceFinding `json:"findings"`
	Partial          bool                    `json:"partial,omitempty"`
	CollectionErrors []string                `json:"collection_errors,omitempty"`
}

// RenderJSON writes the scan as indented JSON.
func (r *ScanRenderer) RenderJSON(scan *model.ScanState) error {
	if scan == nil {
		return fmt.Errorf("nil scan")
	}
	payload := scanJSONPayload{
		SchemaVersion:    SchemaVersion,
		Timestamp:        scan.Timestamp.UTC().Format("2006-01-02T15:04:05Z"),
		Namespaces:       nonNilStrings(scan.Namespaces),
		Findings:         nonNilFindings(scan.Findings),
		Partial:          scan.Partial,
		CollectionErrors: nonNilStrings(scan.CollectionErrors),
	}
	enc := json.NewEncoder(r.out)
	enc.SetIndent("", "  ")
	return enc.Encode(payload)
}

func groupBySeverity(findings []model.ResourceFinding) map[string][]model.ResourceFinding {
	out := make(map[string][]model.ResourceFinding, 4)
	for _, f := range findings {
		out[f.Severity] = append(out[f.Severity], f)
	}
	return out
}

func nonNilFindings(f []model.ResourceFinding) []model.ResourceFinding {
	if f == nil {
		return []model.ResourceFinding{}
	}
	return f
}

// HighestSeverity returns the strongest severity string present in a scan,
// or "" when there are no findings. Used by the CLI to choose an exit code.
func HighestSeverity(scan *model.ScanState) string {
	best := ""
	bestRank := 0
	for _, f := range scan.Findings {
		if r := model.SeverityRank(f.Severity); r > bestRank {
			bestRank = r
			best = f.Severity
		}
	}
	return best
}
