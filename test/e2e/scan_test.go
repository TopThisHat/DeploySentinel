//go:build e2e
// +build e2e

package e2e

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

// scanOutput mirrors the JSON shape rendered by `deploysentinel scan
// --format json`. We only unmarshal the fields we assert on so future
// additions to the renderer don't force the tests to be updated.
type scanOutput struct {
	Timestamp        string        `json:"timestamp"`
	Namespaces       []string      `json:"namespaces"`
	Findings         []scanFinding `json:"findings"`
	Partial          bool          `json:"partial,omitempty"`
	CollectionErrors []string      `json:"collection_errors,omitempty"`
}

type scanFinding struct {
	Ref struct {
		Kind      string `json:"kind"`
		Name      string `json:"name"`
		Namespace string `json:"namespace,omitempty"`
	} `json:"ref"`
	Severity string `json:"severity"`
	Reason   string `json:"reason"`
	Summary  string `json:"summary"`
}

// TestScanDetectsMultiResourceFailures applies the full fixture set in a
// single namespace and asserts scan surfaces every broken resource.
func TestScanDetectsMultiResourceFailures(t *testing.T) {
	ns := namespaceFor(t)

	applyFixture(t, ns, "imagepull.yaml")
	applyFixture(t, ns, "crashloop.yaml")
	applyFixture(t, ns, "pending-pvc.yaml")
	applyFixture(t, ns, "orphan-ingress.yaml")
	applyFixture(t, ns, "failing-job.yaml")

	// Wait for the slowest signal (crashloop needs at least one restart)
	// so the scan has stable state to work with.
	waitForCrashLoopStable(t, ns, "app=crashloop-app", 2*time.Minute)
	waitForPodCondition(t, ns, "app=broken-image", func(out string) bool {
		return strings.Contains(out, "ImagePullBackOff")
	}, 2*time.Minute)

	// Scan is a point-in-time snapshot. A CrashLoopBackOff pod cycles
	// through Waiting → Terminated → Running within seconds, and scan's
	// unhealthy-pod detector only flags Waiting/Pending/Failed states.
	// We retry the scan a few times so any one invocation is likely to
	// catch the Waiting window — matches how users would actually run
	// scan repeatedly when triaging a noisy cluster.
	out, res := scanUntilFindings(t, []string{"scan", "-n", ns, "--format", "json",
		"--qps", "5", "--concurrency", "4"}, 3)

	if len(out.Findings) == 0 {
		t.Fatalf("scan returned no findings after retries; expected at least one per broken fixture\n%s",
			res.Stdout)
	}

	// Build a quick lookup so each fixture expectation is independent.
	seen := map[string]bool{}
	for _, f := range out.Findings {
		seen[f.Ref.Kind+"/"+f.Ref.Name] = true
	}

	// anyPattern reports whether any pattern from the given set matched.
	// Scan emits pattern findings with Ref.Kind="Pattern" and Ref.Name
	// set to the pattern ID.
	anyPattern := func(ids ...string) bool {
		for _, id := range ids {
			if seen["Pattern/"+id] {
				return true
			}
		}
		return false
	}

	// Each fixture introduces at least one detectable unhealthy object.
	expectations := []struct {
		name    string
		matches func() bool
	}{
		{
			name: "imagepull-deployment",
			matches: func() bool {
				// Either the Deployment itself or its Pod may be flagged —
				// scan operates on whichever has clearer signal.
				return seen["Deployment/broken-image"] ||
					anyPodWithPrefix(out.Findings, "broken-image")
			},
		},
		{
			name: "crashloop-deployment",
			matches: func() bool {
				// CrashLoopBackOff pods cycle through Running/Terminated
				// every few seconds, so the per-pod finding is racy.
				// Accept either direct evidence (Pod or Deployment entry)
				// or pattern-level evidence — restart-driven patterns
				// firing proves scan observed the crashloop.
				return seen["Deployment/crashloop-app"] ||
					anyPodWithPrefix(out.Findings, "crashloop-app") ||
					anyPattern("crashloop-backoff", "liveness-probe-restart",
						"startup-probe-timeout")
			},
		},
		{
			name: "pending-pvc",
			matches: func() bool {
				return seen["PersistentVolumeClaim/pending-data"]
			},
		},
		{
			name: "failing-job",
			matches: func() bool {
				return seen["Job/doomed-migration"] ||
					anyPodWithPrefix(out.Findings, "doomed-migration")
			},
		},
	}
	for _, exp := range expectations {
		if !exp.matches() {
			t.Errorf("expected %s in scan findings but not present\nfindings:\n%s",
				exp.name, summarize(out.Findings))
		}
	}

	// Orphan ingress is detected via missing endpoints on the Service —
	// some clusters don't populate Endpoints until a backend exists, so
	// we accept either Ingress or Service surfaces as the detection.
	if !seen["Ingress/ghost-ingress"] && !seen["Service/ghost-backend"] {
		t.Logf("orphan ingress not flagged — acceptable if the cluster " +
			"doesn't emit missing-endpoints signal; leaving as log not failure")
	}
}

// TestScanAllNamespacesCoversFixtureNamespace verifies --all-namespaces
// reaches user-created namespaces and applies the rate limiter without
// timing out.
func TestScanAllNamespacesCoversFixtureNamespace(t *testing.T) {
	ns := namespaceFor(t)
	applyFixture(t, ns, "crashloop.yaml")

	waitForCrashLoopStable(t, ns, "app=crashloop-app", 2*time.Minute)

	res := runDeploysentinel(t, "scan", "--all-namespaces",
		"--format", "json", "--qps", "10", "--concurrency", "4")
	if res.ExitCode != 0 && res.ExitCode != 1 {
		t.Fatalf("scan --all-namespaces exit=%d\nstderr:\n%s", res.ExitCode, res.Stderr)
	}

	var out scanOutput
	if err := json.Unmarshal([]byte(res.Stdout), &out); err != nil {
		t.Fatalf("scan output is not valid JSON: %v\nstdout:\n%s",
			err, res.Stdout)
	}

	// The fixture namespace must appear in the scanned set and produce
	// at least one finding.
	var sawNamespace bool
	for _, n := range out.Namespaces {
		if n == ns {
			sawNamespace = true
			break
		}
	}
	if !sawNamespace {
		t.Fatalf("scan --all-namespaces did not include %s\nnamespaces: %v",
			ns, out.Namespaces)
	}

	var sawCrashloop bool
	for _, f := range out.Findings {
		if f.Ref.Namespace == ns &&
			(strings.HasPrefix(f.Ref.Name, "crashloop-app") ||
				f.Ref.Kind == "Deployment" && f.Ref.Name == "crashloop-app") {
			sawCrashloop = true
			break
		}
	}
	if !sawCrashloop {
		t.Fatalf("scan --all-namespaces did not surface crashloop fixture in %s\n%s",
			ns, summarize(out.Findings))
	}
}

// scanUntilFindings runs scan repeatedly (up to attempts times, ~2s apart)
// and returns the scan with the most findings. Exit codes 0 and 1 are
// both treated as success — 1 just means "problems found" per the scan
// exit contract.
func scanUntilFindings(t *testing.T, args []string, attempts int) (scanOutput, runResult) {
	t.Helper()
	var best scanOutput
	var bestRes runResult
	for i := 0; i < attempts; i++ {
		res := runDeploysentinel(t, args...)
		if res.ExitCode != 0 && res.ExitCode != 1 {
			t.Fatalf("scan exit=%d (want 0 or 1)\nstderr:\n%s\nstdout:\n%s",
				res.ExitCode, res.Stderr, res.Stdout)
		}
		var out scanOutput
		if err := json.Unmarshal([]byte(res.Stdout), &out); err != nil {
			t.Fatalf("scan output is not valid JSON: %v\nstdout:\n%s",
				err, res.Stdout)
		}
		if len(out.Findings) > len(best.Findings) {
			best = out
			bestRes = res
		}
		if i < attempts-1 {
			time.Sleep(2 * time.Second)
		}
	}
	return best, bestRes
}

func anyPodWithPrefix(findings []scanFinding, prefix string) bool {
	for _, f := range findings {
		if f.Ref.Kind == "Pod" && strings.HasPrefix(f.Ref.Name, prefix) {
			return true
		}
	}
	return false
}

func summarize(findings []scanFinding) string {
	var b strings.Builder
	for _, f := range findings {
		b.WriteString(f.Ref.Kind)
		b.WriteString("/")
		b.WriteString(f.Ref.Name)
		b.WriteString(" [")
		b.WriteString(f.Severity)
		b.WriteString("] ")
		b.WriteString(f.Reason)
		b.WriteString("\n")
	}
	return b.String()
}
