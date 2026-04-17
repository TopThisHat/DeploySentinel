package renderer

import (
	"fmt"
	"strings"

	"github.com/deploysentinel/deploysentinel/internal/model"
)

type TerminalRenderer struct{}

func New() *TerminalRenderer {
	return &TerminalRenderer{}
}

func (r *TerminalRenderer) Render(d *model.Diagnosis) {
	fmt.Println()
	fmt.Println(titleStyle.Render(" DeploySentinel Diagnosis "))
	fmt.Println()

	fmt.Println(sectionStyle.Render("Root Cause"))
	icon := severityIcon(d.Severity)
	style := severityStyle(d.Severity)
	fmt.Printf("  %s %s\n", style.Render(icon), d.RootCause)
	fmt.Printf("  Severity: %s\n", style.Render(string(d.Severity)))

	if len(d.EvidenceChain) > 0 {
		fmt.Println()
		fmt.Println(sectionStyle.Render("Evidence Chain"))
		for i, evidence := range d.EvidenceChain {
			fmt.Println(evidenceStyle.Render(fmt.Sprintf("%d. %s", i+1, evidence)))
		}
	}

	if len(d.RemediationSteps) > 0 {
		fmt.Println()
		fmt.Println(sectionStyle.Render("Remediation Steps"))
		for i, step := range d.RemediationSteps {
			fmt.Println(evidenceStyle.Render(fmt.Sprintf("%d. %s", i+1, step.Description)))
			if step.Command != "" {
				fmt.Println(commandStyle.Render("$ " + step.Command))
			}
		}
	}

	if len(d.Prevention) > 0 {
		fmt.Println()
		fmt.Println(sectionStyle.Render("Prevention"))
		for _, p := range d.Prevention {
			fmt.Println(evidenceStyle.Render("- " + p))
		}
	}

	if len(d.PatternMatches) > 0 {
		fmt.Println()
		fmt.Println(dimStyle.Render("Matched patterns: " + strings.Join(d.PatternMatches, ", ")))
	}

	fmt.Println()
}
