//go:build e2e
// +build e2e

package e2e

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// namespaceFor creates an ephemeral namespace for a test and registers a
// cleanup that deletes it. Namespace names are short + random to stay
// under the 63-char label limit even when tests run in parallel.
func namespaceFor(t *testing.T) string {
	t.Helper()
	suffix := randomSuffix()
	// Derive a short, DNS-1123-compliant prefix from the test name. Go
	// test names may contain `/` (subtests) and slashes aren't valid.
	prefix := strings.ToLower(strings.ReplaceAll(t.Name(), "/", "-"))
	prefix = strings.ReplaceAll(prefix, "_", "-")
	if len(prefix) > 40 {
		prefix = prefix[:40]
	}
	ns := fmt.Sprintf("e2e-%s-%s", prefix, suffix)

	kubectl(t, "create", "namespace", ns)
	t.Cleanup(func() {
		// Best-effort teardown; a leaked namespace is less bad than a
		// flaky test failure on cleanup. The kind cluster is disposable.
		_ = exec.Command(kubectlPath, "--kubeconfig", kubeconfigPath,
			"delete", "namespace", ns, "--wait=false", "--ignore-not-found").Run()
	})
	return ns
}

func randomSuffix() string {
	b := make([]byte, 3)
	if _, err := rand.Read(b); err != nil {
		// Random failing is an OS-level problem; fall back to a timestamp.
		return fmt.Sprintf("%x", time.Now().UnixNano())[:6]
	}
	return hex.EncodeToString(b)
}

// kubectl runs kubectl with the test's kubeconfig and fails the test on
// non-zero exit. Output (stdout+stderr merged) is returned for inspection.
func kubectl(t *testing.T, args ...string) string {
	t.Helper()
	full := append([]string{"--kubeconfig", kubeconfigPath}, args...)
	cmd := exec.Command(kubectlPath, full...)
	var buf bytes.Buffer
	cmd.Stdout = &buf
	cmd.Stderr = &buf
	if err := cmd.Run(); err != nil {
		t.Fatalf("kubectl %s failed: %v\noutput:\n%s",
			strings.Join(args, " "), err, buf.String())
	}
	return buf.String()
}

// applyFixture renders a fixture with ${NAMESPACE} replaced, then applies
// it to the cluster. Fixtures live under test/e2e/fixtures/.
func applyFixture(t *testing.T, namespace, fixtureFile string) {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(repoRoot, "test", "e2e", "fixtures", fixtureFile))
	if err != nil {
		t.Fatalf("read fixture %s: %v", fixtureFile, err)
	}
	rendered := strings.ReplaceAll(string(raw), "${NAMESPACE}", namespace)
	cmd := exec.Command(kubectlPath, "--kubeconfig", kubeconfigPath,
		"apply", "-n", namespace, "-f", "-")
	cmd.Stdin = strings.NewReader(rendered)
	var buf bytes.Buffer
	cmd.Stdout = &buf
	cmd.Stderr = &buf
	if err := cmd.Run(); err != nil {
		t.Fatalf("apply %s: %v\n%s", fixtureFile, err, buf.String())
	}
}

// waitForPodCondition blocks until the predicate returns true twice in a
// row (1s apart) on the pods matching the label selector. Two consecutive
// hits keeps us from accepting transient states: the API briefly exposes
// "ImagePullBackOff" or "CrashLoopBackOff" in the jsonpath before the full
// ContainerStatus object is populated, and scan's detectors key off that
// full object. Requiring a stable read avoids flakes where the scan runs
// a few milliseconds after the predicate first sees the reason string but
// before the container status is fully committed.
func waitForPodCondition(t *testing.T, namespace, labelSelector string,
	accept func(jsonPath string) bool, timeout time.Duration) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	hits := 0
	for time.Now().Before(deadline) {
		out := kubectlIgnoreErr(t, "-n", namespace, "get", "pods",
			"-l", labelSelector,
			"-o", "jsonpath={range .items[*]}"+
				"{.metadata.name}|{.status.phase}|"+
				"{range .status.containerStatuses[*]}{.state.waiting.reason},{.state.terminated.reason},rc={.restartCount}{end}"+
				"\n{end}")
		if accept(out) {
			hits++
			if hits >= 2 {
				return
			}
		} else {
			hits = 0
		}
		time.Sleep(1 * time.Second)
	}
	final := kubectlIgnoreErr(t, "-n", namespace, "get", "pods",
		"-l", labelSelector, "-o", "wide")
	t.Fatalf("pods with %s did not reach expected condition within %s\n%s",
		labelSelector, timeout, final)
}

// waitForCrashLoopStable waits for a CrashLoopBackOff pod to have
// restarted at least minRestarts times. Each extra restart widens the
// kubelet's exponential backoff window (10s, 20s, 40s…), which makes it
// much more likely that a subsequent scan snapshot lands during the
// Waiting(CrashLoopBackOff) phase rather than the brief Terminated/Running
// transitions in between.
func waitForCrashLoopStable(t *testing.T, namespace, labelSelector string, timeout time.Duration) {
	t.Helper()
	const minRestarts = 2
	waitForPodCondition(t, namespace, labelSelector, func(out string) bool {
		if !strings.Contains(out, "CrashLoopBackOff") {
			return false
		}
		for _, line := range strings.Split(out, "\n") {
			if !strings.Contains(line, "CrashLoopBackOff") {
				continue
			}
			idx := strings.Index(line, "rc=")
			if idx < 0 {
				continue
			}
			rcStr := strings.TrimSpace(line[idx+3:])
			end := 0
			for end < len(rcStr) && rcStr[end] >= '0' && rcStr[end] <= '9' {
				end++
			}
			if end == 0 {
				continue
			}
			count := 0
			for i := 0; i < end; i++ {
				count = count*10 + int(rcStr[i]-'0')
			}
			if count >= minRestarts {
				return true
			}
		}
		return false
	}, timeout)
}

// kubectlIgnoreErr runs kubectl and returns its output regardless of exit
// status. Useful inside polling loops where a failed get is expected
// during startup and should not fail the test.
func kubectlIgnoreErr(t *testing.T, args ...string) string {
	t.Helper()
	full := append([]string{"--kubeconfig", kubeconfigPath}, args...)
	out, _ := exec.Command(kubectlPath, full...).CombinedOutput()
	return string(out)
}

// runResult captures a deploysentinel invocation for assertions.
type runResult struct {
	Stdout   string
	Stderr   string
	ExitCode int
}

// runDeploysentinel invokes the binary against the test cluster. It does
// NOT pass an API key — tests rely on --dry-run for diagnose and on scan
// (which never calls the LLM) for detection assertions.
func runDeploysentinel(t *testing.T, args ...string) runResult {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	full := append([]string{"--kubeconfig", kubeconfigPath}, args...)
	cmd := exec.CommandContext(ctx, binaryPath, full...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	// Clear env that could accidentally trigger a real API call or unexpected
	// namespace. Each test sets -n explicitly.
	cmd.Env = append(os.Environ(),
		"DEPLOYSENTINEL_API_KEY=", // keep dry-run honest
	)
	err := cmd.Run()
	result := runResult{Stdout: stdout.String(), Stderr: stderr.String()}
	if exitErr, ok := err.(*exec.ExitError); ok {
		result.ExitCode = exitErr.ExitCode()
	} else if err != nil {
		t.Fatalf("deploysentinel invocation failed: %v\nstderr:\n%s", err, stderr.String())
	}
	return result
}

// mustContain fails the test if `s` does not contain all of the given
// substrings. Reports all misses in a single failure to save round-trips.
func mustContain(t *testing.T, haystack string, needles ...string) {
	t.Helper()
	var missing []string
	for _, n := range needles {
		if !strings.Contains(haystack, n) {
			missing = append(missing, n)
		}
	}
	if len(missing) > 0 {
		t.Fatalf("output missing expected substrings %q\nfull output:\n%s", missing, haystack)
	}
}
