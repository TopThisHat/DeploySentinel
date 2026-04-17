//go:build e2e
// +build e2e

package e2e

import (
	"strings"
	"testing"
	"time"
)

// TestDiagnoseImagePullBackoff applies a deployment referencing a
// nonexistent image, waits for kubelet to transition it into
// ImagePullBackOff, then runs `deploysentinel diagnose --dry-run` and
// asserts that the rendered prompt surfaces the pull failure.
func TestDiagnoseImagePullBackoff(t *testing.T) {
	ns := namespaceFor(t)
	applyFixture(t, ns, "imagepull.yaml")

	// ImagePullBackOff is the stable terminal state; ErrImagePull is a
	// transient predecessor the kubelet retries through. Scan keys off
	// the full ContainerStatus, so wait for the stable reason.
	waitForPodCondition(t, ns, "app=broken-image", func(out string) bool {
		return strings.Contains(out, "ImagePullBackOff")
	}, 2*time.Minute)

	res := runDeploysentinel(t, "diagnose", "deployment/broken-image",
		"-n", ns, "--dry-run")
	if res.ExitCode != 0 {
		t.Fatalf("diagnose --dry-run exit=%d\nstderr:\n%s\nstdout:\n%s",
			res.ExitCode, res.Stderr, res.Stdout)
	}
	mustContain(t, res.Stderr, "DRY RUN")
	// The prompt should cite the target and at least one ImagePull signal
	// picked up from Events or container status.
	mustContain(t, res.Stdout, "broken-image", ns)
	if !strings.Contains(res.Stdout, "ImagePull") &&
		!strings.Contains(res.Stdout, "pull") {
		t.Fatalf("prompt did not mention image pull failure\n%s", res.Stdout)
	}
}

// TestDiagnoseCrashLoopBackoff applies a deployment that exits non-zero
// immediately. We wait for at least one restart before diagnosing so logs
// and the CrashLoopBackOff status are stable.
func TestDiagnoseCrashLoopBackoff(t *testing.T) {
	ns := namespaceFor(t)
	applyFixture(t, ns, "crashloop.yaml")

	waitForCrashLoopStable(t, ns, "app=crashloop-app", 2*time.Minute)

	res := runDeploysentinel(t, "diagnose", "deployment/crashloop-app",
		"-n", ns, "--dry-run")
	if res.ExitCode != 0 {
		t.Fatalf("diagnose --dry-run exit=%d\nstderr:\n%s\nstdout:\n%s",
			res.ExitCode, res.Stderr, res.Stdout)
	}
	mustContain(t, res.Stderr, "DRY RUN")
	mustContain(t, res.Stdout, "crashloop-app", ns)

	// CrashLoop or the log marker written by the fixture must appear —
	// either proves we correlated container logs with the pod state.
	if !strings.Contains(res.Stdout, "CrashLoopBackOff") &&
		!strings.Contains(res.Stdout, "E2E_CRASHLOOP_MARKER") {
		t.Fatalf("prompt did not reflect crashloop state or container logs\n%s",
			res.Stdout)
	}
}

// TestDiagnoseMissingDeploymentReturnsExecError confirms that asking to
// diagnose a non-existent target surfaces a clean exit code 2 (execution
// error), not a panic or exit 1 (problem found).
func TestDiagnoseMissingDeploymentReturnsExecError(t *testing.T) {
	ns := namespaceFor(t)
	res := runDeploysentinel(t, "diagnose", "deployment/does-not-exist",
		"-n", ns, "--dry-run")
	if res.ExitCode != 2 {
		t.Fatalf("expected exit 2 for missing target, got %d\nstderr:\n%s",
			res.ExitCode, res.Stderr)
	}
	mustContain(t, res.Stderr, "does-not-exist")
}
