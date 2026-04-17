package renderer

import (
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/deploysentinel/deploysentinel/internal/model"
)

// TerminalRenderer writes a human-readable diagnosis to a Writer (defaults
// to os.Stdout). The io.Writer is injected so tests can capture output
// without relying on process stdout redirection.
type TerminalRenderer struct {
	out io.Writer
}

// New returns a TerminalRenderer that writes to stdout.
func New() *TerminalRenderer {
	return &TerminalRenderer{out: os.Stdout}
}

// NewTo returns a TerminalRenderer that writes to out. Useful for tests or
// for redirecting diagnosis output to a log file.
func NewTo(out io.Writer) *TerminalRenderer {
	return &TerminalRenderer{out: out}
}

// Render prints the diagnosis in human-readable form. Structured errors are
// rare (only on an io.Writer failure), so the public signature stays void.
func (r *TerminalRenderer) Render(d *model.Diagnosis) {
	if d == nil {
		return
	}
	fmt.Fprintln(r.out)
	fmt.Fprintln(r.out, titleStyle.Render(" DeploySentinel Diagnosis "))
	fmt.Fprintln(r.out)

	fmt.Fprintln(r.out, sectionStyle.Render("Root Cause"))
	icon := severityIcon(d.Severity)
	style := severityStyle(d.Severity)
	fmt.Fprintf(r.out, "  %s %s\n", style.Render(icon), d.RootCause)
	fmt.Fprintf(r.out, "  Severity: %s\n", style.Render(string(d.Severity)))

	if len(d.EvidenceChain) > 0 {
		fmt.Fprintln(r.out)
		fmt.Fprintln(r.out, sectionStyle.Render("Evidence Chain"))
		for i, evidence := range d.EvidenceChain {
			fmt.Fprintln(r.out, evidenceStyle.Render(fmt.Sprintf("%d. %s", i+1, evidence)))
		}
	}

	if len(d.RemediationSteps) > 0 {
		fmt.Fprintln(r.out)
		fmt.Fprintln(r.out, sectionStyle.Render("Remediation Steps"))
		for i, step := range d.RemediationSteps {
			fmt.Fprintln(r.out, evidenceStyle.Render(fmt.Sprintf("%d. %s", i+1, step.Description)))
			if step.Command != "" {
				fmt.Fprintln(r.out, commandStyle.Render("$ "+step.Command))
			}
		}
	}

	if len(d.Prevention) > 0 {
		fmt.Fprintln(r.out)
		fmt.Fprintln(r.out, sectionStyle.Render("Prevention"))
		for _, p := range d.Prevention {
			fmt.Fprintln(r.out, evidenceStyle.Render("- "+p))
		}
	}

	if len(d.PatternMatches) > 0 {
		fmt.Fprintln(r.out)
		fmt.Fprintln(r.out, dimStyle.Render("Matched patterns: "+strings.Join(d.PatternMatches, ", ")))
	}

	fmt.Fprintln(r.out)
}
