package analyzer

import (
	"fmt"
	"strings"

	"github.com/deploysentinel/deploysentinel/internal/knowledge"
	"github.com/deploysentinel/deploysentinel/internal/model"
)

// FallbackDiagnosis produces a best-effort diagnosis using only the matched
// patterns and observed state, when Claude is unreachable. The returned
// diagnosis is marked with a clear caveat so downstream renderers and CI
// consumers can distinguish it from an AI-generated result.
//
// If no patterns match, the fallback still returns a non-nil diagnosis so
// the CLI can render something useful; severity degrades to low in that case.
func FallbackDiagnosis(state *model.ClusterState, patterns []knowledge.Pattern) *model.Diagnosis {
	d := &model.Diagnosis{}

	if len(patterns) == 0 {
		d.RootCause = "Claude unavailable and no known patterns matched; falling back to raw state summary."
		d.Severity = model.SeverityLow
		d.EvidenceChain = summarizeState(state)
		d.Prevention = []string{
			"Re-run diagnose when the Claude API is reachable for an AI-driven analysis.",
		}
		if state.Partial {
			d.EvidenceChain = append(d.EvidenceChain, "NOTE: cluster state was partially collected — some calls failed.")
		}
		return d
	}

	// Pick the highest-severity match as the primary cause.
	primary := patterns[0]
	highest := severityRank(primary.Severity)
	for i := 1; i < len(patterns); i++ {
		if r := severityRank(patterns[i].Severity); r > highest {
			highest = r
			primary = patterns[i]
		}
	}

	d.RootCause = fmt.Sprintf("Pattern match (fallback, Claude unavailable): %s", primary.Name)
	d.Severity = parseSeverity(primary.Severity)

	// Assemble evidence from matched patterns' context strings.
	d.EvidenceChain = make([]string, 0, len(patterns))
	for i := range patterns {
		d.EvidenceChain = append(d.EvidenceChain, fmt.Sprintf("[%s] %s",
			patterns[i].Name, strings.TrimSpace(patterns[i].Context)))
	}
	if state.Partial {
		d.EvidenceChain = append(d.EvidenceChain, "NOTE: cluster state was partially collected — some calls failed.")
	}

	// Promote every pattern's remediation items into structured steps so the
	// standard renderer and JSON output can display them unchanged.
	for i := range patterns {
		for _, r := range patterns[i].Remediation {
			d.RemediationSteps = append(d.RemediationSteps, model.RemediationStep{
				Description: r,
			})
		}
	}

	d.Prevention = []string{
		"Diagnosis was produced without Claude; re-run when the API is reachable for deeper analysis.",
	}
	for i := range patterns {
		d.PatternMatches = append(d.PatternMatches, patterns[i].Name)
	}
	return d
}

// severityRank provides a total order for severity labels so we can pick
// the most severe pattern match without depending on the matcher's order.
func severityRank(s string) int {
	switch strings.ToLower(s) {
	case "critical":
		return 4
	case "high":
		return 3
	case "medium":
		return 2
	case "low":
		return 1
	default:
		return 0
	}
}

// summarizeState extracts a compact bullet list from ClusterState for the
// no-pattern fallback path. Keeps the output actionable without the LLM.
func summarizeState(state *model.ClusterState) []string {
	if state == nil {
		return nil
	}

	out := make([]string, 0, 2+len(state.Pods))
	out = append(out, fmt.Sprintf("%s/%s in namespace %s", state.TargetKind, state.TargetName, state.Namespace))

	if state.Deployment != nil && state.Deployment.Spec.Replicas != nil {
		out = append(out, fmt.Sprintf("replicas desired=%d ready=%d available=%d",
			*state.Deployment.Spec.Replicas,
			state.Deployment.Status.ReadyReplicas,
			state.Deployment.Status.AvailableReplicas))
	}

	for i := range state.Pods {
		p := state.Pods[i].Pod
		if p == nil {
			continue
		}
		out = append(out, fmt.Sprintf("pod %s phase=%s", p.Name, p.Status.Phase))
		for j := range p.Status.ContainerStatuses {
			cs := &p.Status.ContainerStatuses[j]
			if cs.State.Waiting != nil {
				out = append(out, fmt.Sprintf("  %s waiting reason=%s", cs.Name, cs.State.Waiting.Reason))
			}
			if cs.LastTerminationState.Terminated != nil {
				out = append(out, fmt.Sprintf("  %s last-terminated reason=%s exitCode=%d",
					cs.Name,
					cs.LastTerminationState.Terminated.Reason,
					cs.LastTerminationState.Terminated.ExitCode))
			}
		}
	}
	return out
}
