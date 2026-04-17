package knowledge

import (
	"testing"

	corev1 "k8s.io/api/core/v1"
)

func TestMatchDetailed_ConfidenceScoring(t *testing.T) {
	m, err := NewMatcher()
	if err != nil {
		t.Fatalf("NewMatcher: %v", err)
	}

	t.Run("all signals match → high confidence", func(t *testing.T) {
		pod := newPod("p", corev1.PodRunning)
		withWaitingContainer(pod, "app", "CrashLoopBackOff", "back-off")
		withTerminatedContainer(pod, "app-prev", "OOMKilled", 137)
		state := newTestState()
		withPod(state, pod)

		matches := m.MatchDetailed(state)
		if len(matches) == 0 {
			t.Fatal("expected matches")
		}

		var oom *Match
		for i, mm := range matches {
			if mm.Pattern.ID == "crashloopbackoff-oom" {
				oom = &matches[i]
				break
			}
		}
		if oom == nil {
			t.Fatalf("expected crashloopbackoff-oom in matches, got %v", matchIDs(matches))
		}
		if oom.Score != 1.0 {
			t.Errorf("score = %f, want 1.0", oom.Score)
		}
		if oom.Confidence != ConfidenceHigh {
			t.Errorf("confidence = %q, want %q", oom.Confidence, ConfidenceHigh)
		}
	})

	t.Run("partial signals → medium confidence", func(t *testing.T) {
		// Fire only the waiting-reason signal for a 2-signal pattern → score 0.5.
		pod := newPod("p", corev1.PodRunning)
		withWaitingContainer(pod, "app", "CrashLoopBackOff", "back-off")
		state := newTestState()
		withPod(state, pod)

		matches := m.MatchDetailed(state)
		for _, mm := range matches {
			if mm.Pattern.ID == "crashloopbackoff-oom" {
				if mm.Score != 0.5 {
					t.Errorf("score = %f, want 0.5", mm.Score)
				}
				if mm.Confidence != ConfidenceMedium {
					t.Errorf("confidence = %q, want %q", mm.Confidence, ConfidenceMedium)
				}
				return
			}
		}
		t.Errorf("expected crashloopbackoff-oom with 1/2 match, got %v", matchIDs(matches))
	})

	t.Run("ranking prefers critical/high over medium at same score", func(t *testing.T) {
		// Trigger both readiness-probe-failing (medium) and liveness-probe-restart (high)
		// so we can verify severity weighting in the sort.
		pod := newPod("p", corev1.PodRunning)
		withRestartCount(pod, "app", 10)
		state := newTestState()
		withPod(state, pod)
		withEvent(state, "Unhealthy", "Liveness probe failed: HTTP 503")
		withEvent(state, "Unhealthy", "Readiness probe failed: HTTP 503")

		matches := m.MatchDetailed(state)
		if len(matches) < 2 {
			t.Fatalf("expected at least 2 matches, got %v", matchIDs(matches))
		}
		// The high-severity pattern with the higher score must come first.
		first := matches[0]
		if first.Pattern.Severity != "high" {
			t.Errorf("top match severity = %q, want high. All: %v", first.Pattern.Severity, matchIDs(matches))
		}
	})
}

func TestBucketConfidence(t *testing.T) {
	cases := []struct {
		score float64
		want  ConfidenceLevel
	}{
		{1.0, ConfidenceHigh},
		{0.8, ConfidenceHigh},
		{0.79, ConfidenceMedium},
		{0.5, ConfidenceMedium},
		{0.49, ConfidenceLow},
		{0.0, ConfidenceLow},
	}
	for _, tc := range cases {
		if got := bucketConfidence(tc.score); got != tc.want {
			t.Errorf("bucketConfidence(%v) = %q, want %q", tc.score, got, tc.want)
		}
	}
}

func TestSeverityWeight_Monotonic(t *testing.T) {
	if severityWeight("critical") <= severityWeight("high") {
		t.Error("critical must outweigh high")
	}
	if severityWeight("high") <= severityWeight("medium") {
		t.Error("high must outweigh medium")
	}
	if severityWeight("medium") <= severityWeight("low") {
		t.Error("medium must outweigh low")
	}
	if severityWeight("unknown") != severityWeight("medium") {
		t.Error("unknown severity should fall back to medium weight")
	}
}

func TestMatchDetailed_NilState(t *testing.T) {
	m, _ := NewMatcher()
	if got := m.MatchDetailed(nil); got != nil {
		t.Errorf("MatchDetailed(nil) = %v, want nil", got)
	}
}

func TestFormatMatches_IncludesConfidence(t *testing.T) {
	m, _ := NewMatcher()
	matches := []Match{
		{
			Pattern: Pattern{
				ID:       "test",
				Name:     "Test Pattern",
				Category: "testing",
				Severity: "high",
				Context:  "ctx",
			},
			Score:      0.66,
			Confidence: ConfidenceMedium,
		},
	}
	got := m.FormatMatches(matches)
	for _, want := range []string{"Test Pattern", "confidence: medium", "Category: testing"} {
		if !containsString(got, want) {
			t.Errorf("FormatMatches output missing %q:\n%s", want, got)
		}
	}
}

func TestFormatMatches_Empty(t *testing.T) {
	m, _ := NewMatcher()
	if s := m.FormatMatches(nil); s != "No known patterns matched." {
		t.Errorf("empty FormatMatches = %q", s)
	}
}

func TestPatterns_ExposesCatalog(t *testing.T) {
	m, _ := NewMatcher()
	if len(m.Patterns()) < 25 {
		t.Errorf("catalog has %d patterns; DEP-10 acceptance requires 25+", len(m.Patterns()))
	}
}

// Helpers ------------------------------------------------------------------

func matchIDs(matches []Match) []string {
	out := make([]string, len(matches))
	for i, m := range matches {
		out[i] = m.Pattern.ID
	}
	return out
}

func containsString(haystack, needle string) bool {
	// imported-free substring check keeps this test file independent of strings.
	return indexOf(haystack, needle) >= 0
}

func indexOf(s, sub string) int {
	if len(sub) == 0 {
		return 0
	}
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return i
		}
	}
	return -1
}
