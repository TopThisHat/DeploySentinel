package knowledge

import (
	_ "embed"
	"fmt"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"
	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"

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
	if evaluatePodSignal(state, signal) {
		return true
	}
	if evaluateEventSignal(state, signal) {
		return true
	}
	if evaluateStatefulSetSignal(state, signal) {
		return true
	}
	if evaluateDaemonSetSignal(state, signal) {
		return true
	}
	if evaluateJobSignal(state, signal) {
		return true
	}
	if evaluateCronJobSignal(state, signal) {
		return true
	}
	if evaluatePVCSignal(state, signal) {
		return true
	}
	if evaluateIngressSignal(state, signal) {
		return true
	}
	return false
}

func evaluatePodSignal(state *model.ClusterState, signal string) bool {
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
	return false
}

func evaluateEventSignal(state *model.ClusterState, signal string) bool {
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

func evaluateStatefulSetSignal(state *model.ClusterState, signal string) bool {
	if !strings.HasPrefix(signal, "statefulset.") {
		return false
	}
	for _, sts := range state.StatefulSets {
		if sts == nil {
			continue
		}
		desired := int32(0)
		if sts.Spec.Replicas != nil {
			desired = *sts.Spec.Replicas
		}
		switch {
		case signal == "statefulset.status.readyReplicas < desired":
			if sts.Status.ReadyReplicas < desired {
				return true
			}
		case signal == "statefulset.spec.serviceName.missing":
			// Signal is asserted from the caller side — this is a placeholder
			// until we wire service lookups into STS context.
			if sts.Spec.ServiceName == "" {
				return true
			}
		case signal == "statefulset.volumeClaimTemplates.present":
			if len(sts.Spec.VolumeClaimTemplates) > 0 {
				return true
			}
		}
	}
	return false
}

func evaluateDaemonSetSignal(state *model.ClusterState, signal string) bool {
	if !strings.HasPrefix(signal, "daemonset.") {
		return false
	}
	for _, ds := range state.DaemonSets {
		if ds == nil {
			continue
		}
		switch signal {
		case "daemonset.status.numberMisscheduled > 0":
			if ds.Status.NumberMisscheduled > 0 {
				return true
			}
		case "daemonset.status.numberReady < desired":
			if ds.Status.NumberReady < ds.Status.DesiredNumberScheduled {
				return true
			}
		case "daemonset.nodeSelector.noMatch":
			if ds.Status.DesiredNumberScheduled == 0 && len(ds.Spec.Template.Spec.NodeSelector) > 0 {
				return true
			}
		}
	}
	return false
}

func evaluateJobSignal(state *model.ClusterState, signal string) bool {
	if !strings.HasPrefix(signal, "job.") {
		return false
	}
	for _, j := range state.Jobs {
		if j == nil {
			continue
		}
		for _, cond := range j.Status.Conditions {
			if cond.Status != "True" {
				continue
			}
			switch {
			case signal == "job.condition.type == Failed" && cond.Type == batchv1.JobFailed:
				return true
			case strings.HasPrefix(signal, "job.condition.reason == "):
				want := strings.TrimPrefix(signal, "job.condition.reason == ")
				if cond.Reason == want {
					return true
				}
			}
		}
		if signal == "job.status.failed >= backoffLimit" {
			limit := int32(6)
			if j.Spec.BackoffLimit != nil {
				limit = *j.Spec.BackoffLimit
			}
			if limit > 0 && j.Status.Failed >= limit {
				return true
			}
		}
	}
	return false
}

func evaluateCronJobSignal(state *model.ClusterState, signal string) bool {
	if !strings.HasPrefix(signal, "cronjob.") {
		return false
	}
	for _, cj := range state.CronJobs {
		if cj == nil {
			continue
		}
		switch signal {
		case "cronjob.spec.suspend == true":
			if cj.Spec.Suspend != nil && *cj.Spec.Suspend {
				return true
			}
		case "cronjob.status.lastSuccessful.absent":
			if cj.Status.LastSuccessfulTime == nil && cj.Status.LastScheduleTime != nil {
				return true
			}
		}
	}
	return false
}

func evaluatePVCSignal(state *model.ClusterState, signal string) bool {
	if !strings.HasPrefix(signal, "pvc.") {
		return false
	}
	for _, pvc := range state.PVCs {
		if pvc == nil {
			continue
		}
		switch signal {
		case "pvc.status.phase == Pending":
			if pvc.Status.Phase == corev1.ClaimPending {
				return true
			}
		case "pvc.status.phase == Lost":
			if pvc.Status.Phase == corev1.ClaimLost {
				return true
			}
		case "pvc.spec.storageClassName.empty":
			if pvc.Spec.StorageClassName == nil || *pvc.Spec.StorageClassName == "" {
				return true
			}
		}
	}
	return false
}

func evaluateIngressSignal(state *model.ClusterState, signal string) bool {
	if !strings.HasPrefix(signal, "ingress.") {
		return false
	}
	for _, ing := range state.Ingresses {
		if ing == nil {
			continue
		}
		backends := ingressBackends(ing)
		for _, backend := range backends {
			ep := findEndpointsByName(state, ing.Namespace, backend)
			switch signal {
			case "ingress.backend.missing":
				if ep == nil {
					return true
				}
			case "ingress.backend.endpointsEmpty":
				if ep != nil && endpointsAreEmpty(ep) {
					return true
				}
			}
		}
		if signal == "ingress.tls.missing" && len(ing.Spec.TLS) == 0 && len(ing.Spec.Rules) > 0 {
			return true
		}
	}
	return false
}

// ingressBackends returns the Service names referenced by an Ingress
// (defaultBackend + all rule/path backends). Duplicated by design from
// the collector package so the knowledge package stays free of reverse
// deps.
func ingressBackends(ing *networkingv1.Ingress) []string {
	seen := make(map[string]struct{})
	var out []string
	add := func(name string) {
		if name == "" {
			return
		}
		if _, dup := seen[name]; dup {
			return
		}
		seen[name] = struct{}{}
		out = append(out, name)
	}
	if ing.Spec.DefaultBackend != nil && ing.Spec.DefaultBackend.Service != nil {
		add(ing.Spec.DefaultBackend.Service.Name)
	}
	for _, rule := range ing.Spec.Rules {
		if rule.HTTP == nil {
			continue
		}
		for _, path := range rule.HTTP.Paths {
			if path.Backend.Service != nil {
				add(path.Backend.Service.Name)
			}
		}
	}
	return out
}

func findEndpointsByName(state *model.ClusterState, namespace, name string) *corev1.Endpoints {
	for _, ep := range state.Endpoints {
		if ep != nil && ep.Namespace == namespace && ep.Name == name {
			return ep
		}
	}
	return nil
}

func endpointsAreEmpty(ep *corev1.Endpoints) bool {
	for _, s := range ep.Subsets {
		if len(s.Addresses) > 0 {
			return false
		}
	}
	return true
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
