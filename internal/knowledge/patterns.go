package knowledge

import (
	_ "embed"
	"fmt"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"
	corev1 "k8s.io/api/core/v1"

	"github.com/deploysentinel/deploysentinel/internal/model"
)

//go:embed catalog/patterns.yaml
var patternsYAML []byte

// ConfidenceLevel buckets a raw match ratio into one of three human-readable
// categories. Downstream consumers filter by this rather than the raw score.
type ConfidenceLevel string

const (
	ConfidenceHigh   ConfidenceLevel = "high"
	ConfidenceMedium ConfidenceLevel = "medium"
	ConfidenceLow    ConfidenceLevel = "low"
)

type PatternCatalog struct {
	Patterns []Pattern `yaml:"patterns"`
}

// Pattern is a known diagnostic condition. `Category` groups related patterns
// for UI/JSON consumers; the matcher ignores it.
type Pattern struct {
	ID          string   `yaml:"id"`
	Name        string   `yaml:"name"`
	Category    string   `yaml:"category"`
	Severity    string   `yaml:"severity"`
	Signals     []string `yaml:"signals"`
	Context     string   `yaml:"context"`
	Remediation []string `yaml:"remediation"`
}

// Match is the result of evaluating one pattern against a ClusterState. It
// carries enough information for callers to surface confidence to users and
// to decide which matches are strong enough to pass to the LLM.
type Match struct {
	Pattern        Pattern
	Score          float64         // matched_signals / total_signals, in [0, 1]
	Confidence     ConfidenceLevel // bucketed Score
	MatchedSignals []string        // signals that actually matched
}

type Matcher struct {
	catalog PatternCatalog
}

func NewMatcher() (*Matcher, error) {
	var catalog PatternCatalog
	if err := yaml.Unmarshal(patternsYAML, &catalog); err != nil {
		return nil, fmt.Errorf("failed to parse pattern catalog: %w", err)
	}
	return &Matcher{catalog: catalog}, nil
}

// Patterns returns the full catalog (useful for tests and for listing
// supported patterns in CLI `--help` output).
func (m *Matcher) Patterns() []Pattern {
	return m.catalog.Patterns
}

// Match evaluates every pattern against state and returns patterns that had
// at least one matching signal, sorted by (score × severity-weight)
// descending. Use MatchDetailed for the same ranking with full Match structs.
func (m *Matcher) Match(state *model.ClusterState) []Pattern {
	detailed := m.MatchDetailed(state)
	out := make([]Pattern, 0, len(detailed))
	for _, d := range detailed {
		out = append(out, d.Pattern)
	}
	return out
}

// MatchDetailed evaluates every pattern and returns Match records that
// include confidence info. Patterns with zero matched signals are dropped.
// The slice is sorted by score × severity weight, highest first.
func (m *Matcher) MatchDetailed(state *model.ClusterState) []Match {
	if state == nil {
		return nil
	}
	var matches []Match
	for _, p := range m.catalog.Patterns {
		if len(p.Signals) == 0 {
			continue
		}
		matched := matchedSignals(state, p.Signals)
		if len(matched) == 0 {
			continue
		}
		score := float64(len(matched)) / float64(len(p.Signals))
		matches = append(matches, Match{
			Pattern:        p,
			Score:          score,
			Confidence:     bucketConfidence(score),
			MatchedSignals: matched,
		})
	}
	sort.SliceStable(matches, func(i, j int) bool {
		return rankScore(matches[i]) > rankScore(matches[j])
	})
	return matches
}

// rankScore blends the raw match ratio with the pattern's severity so that a
// high-confidence low-severity match doesn't outrank a medium-confidence
// critical issue. Severity weights are intentionally coarse.
func rankScore(m Match) float64 {
	return m.Score * severityWeight(m.Pattern.Severity)
}

func severityWeight(s string) float64 {
	switch strings.ToLower(s) {
	case "critical":
		return 1.5
	case "high":
		return 1.3
	case "medium":
		return 1.0
	case "low":
		return 0.7
	default:
		return 1.0
	}
}

func bucketConfidence(score float64) ConfidenceLevel {
	switch {
	case score >= 0.8:
		return ConfidenceHigh
	case score >= 0.5:
		return ConfidenceMedium
	default:
		return ConfidenceLow
	}
}

// matchedSignals returns the subset of signals that evaluated true against state.
// Duplicates are removed so confidence is bounded by [0, 1].
func matchedSignals(state *model.ClusterState, signals []string) []string {
	seen := make(map[string]struct{}, len(signals))
	var out []string
	for _, s := range signals {
		if _, dup := seen[s]; dup {
			continue
		}
		if evaluateSignal(state, s) {
			seen[s] = struct{}{}
			out = append(out, s)
		}
	}
	return out
}

func evaluateSignal(state *model.ClusterState, signal string) bool {
	for _, pod := range state.Pods {
		if pod.Pod == nil {
			continue
		}

		allStatuses := make([]corev1.ContainerStatus, 0, len(pod.Pod.Status.ContainerStatuses)+len(pod.Pod.Status.InitContainerStatuses))
		allStatuses = append(allStatuses, pod.Pod.Status.ContainerStatuses...)
		allStatuses = append(allStatuses, pod.Pod.Status.InitContainerStatuses...)
		for i := range allStatuses {
			cs := &allStatuses[i]
			if cs.State.Waiting != nil {
				if strings.Contains(signal, cs.State.Waiting.Reason) {
					return true
				}
			}
			if cs.LastTerminationState.Terminated != nil {
				term := cs.LastTerminationState.Terminated
				if strings.Contains(signal, term.Reason) {
					return true
				}
				if strings.Contains(signal, "exitCode != 0") && term.ExitCode != 0 {
					return true
				}
			}
			if strings.Contains(signal, "restartCount") && cs.RestartCount > 3 {
				return true
			}
		}

		phase := string(pod.Pod.Status.Phase)
		if strings.Contains(signal, "phase == "+phase) {
			return true
		}
	}

	for _, event := range state.Events {
		if strings.Contains(signal, "event.reason == "+event.Reason) {
			return true
		}
		if strings.Contains(signal, "event.message contains") {
			parts := strings.SplitN(signal, "contains ", 2)
			if len(parts) == 2 && strings.Contains(event.Message, strings.TrimSpace(parts[1])) {
				return true
			}
		}
	}

	return false
}

// FormatMatchedPatterns renders patterns for inclusion in the LLM prompt.
// Kept for backward compatibility with callers that don't yet consume Match.
func (m *Matcher) FormatMatchedPatterns(patterns []Pattern) string {
	if len(patterns) == 0 {
		return "No known patterns matched."
	}

	var sb strings.Builder
	for i, p := range patterns {
		if i > 0 {
			sb.WriteString("\n---\n")
		}
		fmt.Fprintf(&sb, "Pattern: %s (severity: %s)\n", p.Name, p.Severity)
		fmt.Fprintf(&sb, "Context: %s\n", strings.TrimSpace(p.Context))
		fmt.Fprintf(&sb, "Suggested remediation:\n")
		for _, r := range p.Remediation {
			fmt.Fprintf(&sb, "  - %s\n", r)
		}
	}
	return sb.String()
}

// FormatMatches renders Match records with confidence information. Preferred
// over FormatMatchedPatterns for new call sites — gives the LLM a signal
// about how sure we are about each hypothesis.
func (m *Matcher) FormatMatches(matches []Match) string {
	if len(matches) == 0 {
		return "No known patterns matched."
	}

	var sb strings.Builder
	for i, mm := range matches {
		if i > 0 {
			sb.WriteString("\n---\n")
		}
		fmt.Fprintf(&sb, "Pattern: %s (severity: %s, confidence: %s — %.0f%%)\n",
			mm.Pattern.Name, mm.Pattern.Severity, mm.Confidence, mm.Score*100)
		if mm.Pattern.Category != "" {
			fmt.Fprintf(&sb, "Category: %s\n", mm.Pattern.Category)
		}
		fmt.Fprintf(&sb, "Context: %s\n", strings.TrimSpace(mm.Pattern.Context))
		fmt.Fprintf(&sb, "Suggested remediation:\n")
		for _, r := range mm.Pattern.Remediation {
			fmt.Fprintf(&sb, "  - %s\n", r)
		}
	}
	return sb.String()
}
