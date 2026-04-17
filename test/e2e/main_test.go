//go:build e2e
// +build e2e

// Package e2e contains end-to-end tests that exercise the deploysentinel
// binary against a real Kubernetes cluster (kind by default). These tests
// are gated behind the `e2e` build tag and are not part of the default
// `go test ./...` run.
//
// To run locally:
//
//	kind create cluster --name deploysentinel-e2e
//	make e2e
//
// Or, to provision kind automatically:
//
//	make e2e-kind
package e2e

import (
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

var (
	// binaryPath is the absolute path to the deploysentinel binary under test.
	// Set via -deploysentinel-binary or inferred by building from source.
	binaryPath string

	// kubeconfigPath is the kubeconfig the tests will use. Defaults to KUBECONFIG
	// or ~/.kube/config.
	kubeconfigPath string

	// kubectlPath is the absolute path to kubectl.
	kubectlPath string

	// repoRoot is the absolute path to the repo root (parent of test/e2e/).
	repoRoot string
)

func TestMain(m *testing.M) {
	flag.StringVar(&binaryPath, "deploysentinel-binary", os.Getenv("DEPLOYSENTINEL_BINARY"),
		"path to the deploysentinel binary under test (default: builds from source)")
	flag.StringVar(&kubeconfigPath, "kubeconfig", os.Getenv("KUBECONFIG"),
		"path to kubeconfig (default: $KUBECONFIG or ~/.kube/config)")
	flag.Parse()

	if err := bootstrap(); err != nil {
		fmt.Fprintf(os.Stderr, "e2e bootstrap failed: %v\n", err)
		os.Exit(1)
	}

	os.Exit(m.Run())
}

// bootstrap resolves all the external inputs the suite needs before any
// test runs. It intentionally fails loudly — E2E is not worth running if
// we can't produce a working binary or reach a cluster.
func bootstrap() error {
	root, err := findRepoRoot()
	if err != nil {
		return fmt.Errorf("find repo root: %w", err)
	}
	repoRoot = root

	if kubeconfigPath == "" {
		home, _ := os.UserHomeDir()
		kubeconfigPath = filepath.Join(home, ".kube", "config")
	}
	if _, err := os.Stat(kubeconfigPath); err != nil {
		return fmt.Errorf("kubeconfig %q not usable: %w", kubeconfigPath, err)
	}

	kc, err := exec.LookPath("kubectl")
	if err != nil {
		return fmt.Errorf("kubectl not in PATH: %w", err)
	}
	kubectlPath = kc

	// Confirm the cluster is actually reachable before the first test runs —
	// otherwise every individual test would fail with the same opaque error.
	out, err := exec.Command(kubectlPath, "--kubeconfig", kubeconfigPath,
		"cluster-info", "--request-timeout=5s").CombinedOutput()
	if err != nil {
		return fmt.Errorf("cluster unreachable via %s: %w\n%s", kubeconfigPath, err, string(out))
	}

	if binaryPath == "" {
		built, err := buildBinary(root)
		if err != nil {
			return fmt.Errorf("build binary: %w", err)
		}
		binaryPath = built
	}
	if _, err := os.Stat(binaryPath); err != nil {
		return fmt.Errorf("binary %q not usable: %w", binaryPath, err)
	}
	return nil
}

func findRepoRoot() (string, error) {
	// Walk up from the test file's directory until we find go.mod. Using
	// runtime.Caller here instead of os.Getwd is intentional — `go test`
	// can be invoked from anywhere and chdirs into the test package dir.
	wd, err := os.Getwd()
	if err != nil {
		return "", err
	}
	dir := wd
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir, nil
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", fmt.Errorf("no go.mod found above %s", wd)
		}
		dir = parent
	}
}

func buildBinary(root string) (string, error) {
	out := filepath.Join(root, "bin", "deploysentinel-e2e")
	if err := os.MkdirAll(filepath.Dir(out), 0o755); err != nil {
		return "", err
	}
	cmd := exec.Command("go", "build", "-o", out, "./cmd/deploysentinel")
	cmd.Dir = root
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	if err := cmd.Run(); err != nil {
		return "", err
	}
	return out, nil
}
