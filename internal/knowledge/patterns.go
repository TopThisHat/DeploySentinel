package knowledge

import (
	_ "embed"
	"fmt"
	"strings"

	"gopkg.in/yaml.v3"
	corev1 "k8s.io/api/core/v1"

	"github.com/deploysentinel/deploysentinel/internal/model"
)

//go:embed catalog/patterns.yaml
var patternsYAML []byte

type PatternCatalog struct {
	Patterns []Pattern `yaml:"patterns"`
}

type Pattern struct {
	ID          string   `yaml:"id"`
	Name        string   `yaml:"name"`
	Severity    string   `yaml:"severity"`
	Signals     []string `yaml:"signals"`
	Context     string   `yaml:"context"`
	Remediation []string `yaml:"remediation"`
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

func (m *Matcher) Match(state *model.ClusterState) []Pattern {
	var matched []Pattern
	for _, pattern := range m.catalog.Patterns {
		if m.matchesPattern(state, pattern) {
			matched = append(matched, pattern)
		}
	}
	return matched
}

func (m *Matcher) matchesPattern(state *model.ClusterState, pattern Pattern) bool {
	for _, signal := range pattern.Signals {
		if m.evaluateSignal(state, signal) {
			return true
		}
	}
	return false
}

func (m *Matcher) evaluateSignal(state *model.ClusterState, signal string) bool {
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
				reason := cs.State.Waiting.Reason
				if strings.Contains(signal, reason) {
					return true
				}
			}
			if cs.LastTerminationState.Terminated != nil {
				reason := cs.LastTerminationState.Terminated.Reason
				if strings.Contains(signal, reason) {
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
