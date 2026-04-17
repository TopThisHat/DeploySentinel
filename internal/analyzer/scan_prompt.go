package analyzer

import (
	"fmt"
	"sort"
	"strings"

	"github.com/deploysentinel/deploysentinel/internal/model"
)

// BuildScanSummaryPrompt renders the prompt used for cluster-scan
// diagnosis. It deliberately omits container logs (scan does not collect
// them) and instead asks the model to rank findings and surface
// cross-resource correlations. Exported so the CLI's --dry-run path can
// print it.
func BuildScanSummaryPrompt(scan *model.ScanState) string {
	if scan == nil {
		return ""
	}
	var sb strings.Builder

	sb.WriteString("## Scan Scope\n")
	if len(scan.Namespaces) == 1 {
		fmt.Fprintf(&sb, "Namespace: %s\n", scan.Namespaces[0])
	} else {
		fmt.Fprintf(&sb, "Namespaces (%d): %s\n", len(scan.Namespaces), strings.Join(scan.Namespaces, ", "))
	}
	if scan.Partial {
		fmt.Fprintf(&sb, "Partial scan: %d collection error(s)\n", len(scan.CollectionErrors))
	}
	sb.WriteString("\n")

	sb.WriteString("## Findings\n")
	grouped := groupFindingsByKind(scan.Findings)
	for _, kind := range sortedKinds(grouped) {
		fmt.Fprintf(&sb, "### %s (%d)\n", kind, len(grouped[kind]))
		for _, f := range grouped[kind] {
			fmt.Fprintf(&sb, "- [%s] %s — %s\n", f.Severity, f.Ref.String(), f.Summary)
			if len(f.Related) > 0 {
				names := make([]string, 0, len(f.Related))
				for _, r := range f.Related {
					names = append(names, r.String())
				}
				fmt.Fprintf(&sb, "    related: %s\n", strings.Join(names, ", "))
			}
		}
	}
	sb.WriteString("\n")

	if state := scan.State; state != nil {
		if len(state.Events) > 0 {
			sb.WriteString("## Recent Events (top 20)\n")
			for i, e := range state.Events {
				if i >= 20 {
					break
				}
				fmt.Fprintf(&sb, "[%s] %s %s: %s\n", e.Type, e.Object, e.Reason, e.Message)
			}
			sb.WriteString("\n")
		}
	}

	sb.WriteString("## Task\n")
	sb.WriteString(scanTaskInstructions)
	return sb.String()
}

// scanTaskInstructions is the scan-mode analogue of systemPrompt — it
// tells the model how to shape its output when it has multiple findings
// to summarize rather than a single target to diagnose.
const scanTaskInstructions = `You are analyzing a multi-resource Kubernetes scan. Your job:

1. Identify cross-resource correlations (e.g., a pending PVC blocking a StatefulSet replica → surface as one root cause, not two).
2. Rank the findings so the most impactful issues come first.
3. For each root cause, cite the specific refs (Kind/namespace/name) and the evidence that proves it.
4. Suggest the single highest-leverage remediation before the long list.

Respond with a JSON object in this exact structure:
{
  "summary": "One-line cluster health summary",
  "severity": "critical|high|medium|low",
  "root_causes": [
    {
      "title": "Short title",
      "severity": "critical|high|medium|low",
      "refs": [{"kind": "...", "namespace": "...", "name": "..."}],
      "evidence_chain": ["..."],
      "remediation": ["kubectl command or action"]
    }
  ],
  "healthy_observations": ["Optional notes about what's OK"]
}

Do NOT include any text outside the JSON object.`

// groupFindingsByKind keeps the renderer/prompt output readable on big
// scans by grouping related findings together. Order inside each group is
// preserved from the caller (already severity-sorted).
func groupFindingsByKind(findings []model.ResourceFinding) map[string][]model.ResourceFinding {
	out := make(map[string][]model.ResourceFinding)
	for _, f := range findings {
		out[f.Ref.Kind] = append(out[f.Ref.Kind], f)
	}
	return out
}

func sortedKinds(grouped map[string][]model.ResourceFinding) []string {
	kinds := make([]string, 0, len(grouped))
	for k := range grouped {
		kinds = append(kinds, k)
	}
	// Highest-severity present in each group drives the ordering; ties
	// break alphabetically so output is deterministic.
	sort.SliceStable(kinds, func(i, j int) bool {
		si := topSeverity(grouped[kinds[i]])
		sj := topSeverity(grouped[kinds[j]])
		ri := model.SeverityRank(si)
		rj := model.SeverityRank(sj)
		if ri != rj {
			return ri > rj
		}
		return kinds[i] < kinds[j]
	})
	return kinds
}

func topSeverity(findings []model.ResourceFinding) string {
	best := ""
	bestRank := 0
	for _, f := range findings {
		if r := model.SeverityRank(f.Severity); r > bestRank {
			bestRank = r
			best = f.Severity
		}
	}
	return best
}
