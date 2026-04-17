package cli

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"os"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/deploysentinel/deploysentinel/internal/collector"
	"github.com/deploysentinel/deploysentinel/internal/config"
	"github.com/deploysentinel/deploysentinel/internal/knowledge"
	"github.com/deploysentinel/deploysentinel/internal/model"
	"github.com/deploysentinel/deploysentinel/internal/redactor"
	"github.com/deploysentinel/deploysentinel/internal/renderer"
)

// scanFlags captures per-invocation scan knobs. Everything else comes from
// the shared config package.
type scanFlags struct {
	allNamespaces bool
	qps           float32
	concurrency   int
	dryRun        bool
}

// Scanner abstracts the scan collector surface for tests.
type Scanner interface {
	CollectScan(ctx context.Context, namespace string, opts collector.ScanOptions) (*model.ScanState, error)
	CollectScanAllNamespaces(ctx context.Context, opts collector.ScanOptions) (*model.ScanState, error)
}

type scanOptions struct {
	namespace     string
	allNamespaces bool
	format        string
	dryRun        bool
	qps           float32
	concurrency   int

	redactor *redactor.Redactor
	scanner  Scanner
	matcher  Matcher

	stdout io.Writer
	stderr io.Writer
}

func newScanCommand() *cobra.Command {
	flags := &scanFlags{}
	cmd := &cobra.Command{
		Use:   "scan",
		Short: "Scan a namespace (or the whole cluster) for unhealthy resources",
		Long: "Scan detects unhealthy resources across multiple kinds " +
			"(StatefulSet, DaemonSet, Job/CronJob, Ingress, PVC, Pod) and " +
			"produces a prioritized report. Scan does not call the LLM — " +
			"use `diagnose` on a specific target for AI-powered analysis.",
		Example: `  deploysentinel scan
  deploysentinel scan -n production
  deploysentinel scan --all-namespaces
  deploysentinel scan --all-namespaces --format json
  deploysentinel scan --qps 2 --concurrency 6
  deploysentinel scan --dry-run`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return runScan(cmd, flags)
		},
	}
	cmd.Flags().BoolVar(&flags.allNamespaces, "all-namespaces", false,
		"scan every namespace the caller can see (default: current namespace only)")
	cmd.Flags().Float32Var(&flags.qps, "qps", collector.DefaultScanQPS,
		"client-side rate limit (requests per second) against the Kubernetes API; keep low on small clusters")
	cmd.Flags().IntVar(&flags.concurrency, "concurrency", collector.DefaultScanConcurrency,
		"max concurrent list calls per namespace (the QPS limiter still applies globally)")
	cmd.Flags().BoolVar(&flags.dryRun, "dry-run", false,
		"collect + redact the scan state and print the sanitized JSON that would be used for prompting, without any LLM call")
	return cmd
}

// runScan is the cobra entrypoint. It builds real dependencies from config
// and hands off to runScanCore so tests can drive the logic with fakes.
func runScan(_ *cobra.Command, flags *scanFlags) error {
	cfg, err := config.Load()
	if err != nil {
		return cliError(fmt.Errorf("loading config: %w", err))
	}

	red, err := redactor.New(cfg.Redaction.Enabled, cfg.Redaction.Patterns)
	if err != nil {
		return cliError(fmt.Errorf("invalid redaction config: %w", err))
	}

	slog.Debug("connecting to cluster", "kubeconfig", cfg.Kubeconfig)
	fmt.Fprintf(os.Stderr, "Connecting to cluster (kubeconfig: %s)...\n", cfg.Kubeconfig)

	c, err := collector.New(cfg.Kubeconfig)
	if err != nil {
		return cliError(fmt.Errorf("failed to connect to cluster: %w", err))
	}

	matcher, err := knowledge.NewMatcher()
	if err != nil {
		slog.Warn("failed to load pattern catalog", "error", err)
	}

	opts := scanOptions{
		namespace:     cfg.Namespace,
		allNamespaces: flags.allNamespaces,
		format:        cfg.Format,
		dryRun:        flags.dryRun,
		qps:           flags.qps,
		concurrency:   flags.concurrency,
		redactor:      red,
		scanner:       c,
		matcher:       matcher,
		stdout:        os.Stdout,
		stderr:        os.Stderr,
	}

	// Scans hit more API endpoints than diagnose, so give them a looser
	// outer budget. The per-call timeout in the collector still bounds any
	// single request.
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	return runScanCore(ctx, opts)
}

func runScanCore(ctx context.Context, o scanOptions) error {
	scope := o.namespace
	if o.allNamespaces {
		scope = "(all namespaces)"
	}
	fmt.Fprintf(o.stderr, "Scanning %s for unhealthy resources...\n", scope)

	scanOpts := collector.ScanOptions{QPS: o.qps, Burst: 0, Concurrency: o.concurrency}

	var (
		scan *model.ScanState
		err  error
	)
	if o.allNamespaces {
		scan, err = o.scanner.CollectScanAllNamespaces(ctx, scanOpts)
	} else {
		scan, err = o.scanner.CollectScan(ctx, o.namespace, scanOpts)
	}
	if err != nil {
		return cliError(fmt.Errorf("scan failed: %w", err))
	}

	if scan.Partial {
		slog.Warn("scan was partially collected", "errors", scan.CollectionErrors)
		fmt.Fprintf(o.stderr, "Note: %d scan call(s) failed; report is based on partial state.\n", len(scan.CollectionErrors))
	}

	// Always redact before anything downstream sees the state — same contract
	// as diagnose.
	if o.redactor != nil && scan.State != nil {
		o.redactor.RedactState(scan.State)
	}

	// Run the pattern matcher across the aggregated state. Patterns are
	// additive to the finding list — they enrich, not replace.
	if o.matcher != nil && scan.State != nil {
		matches := o.matcher.MatchDetailed(scan.State)
		for _, m := range matches {
			scan.Findings = append(scan.Findings, patternAsFinding(m))
		}
	}

	// Dry-run: emit the sanitized scan JSON without any LLM or text rendering.
	if o.dryRun {
		fmt.Fprintln(o.stderr, "--- DRY RUN: sanitized scan payload ---")
		return renderer.NewScan(o.stdout).RenderJSON(scan)
	}

	if strings.EqualFold(o.format, "json") {
		if err := renderer.NewScan(o.stdout).RenderJSON(scan); err != nil {
			return cliError(fmt.Errorf("rendering scan: %w", err))
		}
	} else {
		renderer.NewScan(o.stdout).RenderText(scan)
	}

	exitCode := scanExitCode(scan)
	if exitCode != ExitOK {
		return &exitError{code: exitCode}
	}
	return nil
}

// scanExitCode maps the highest-severity finding to the diagnose exit
// contract: critical/error → 1, anything else → 0. Execution errors
// (bad flags, bad kubeconfig) still surface through cliError → 2.
func scanExitCode(scan *model.ScanState) int {
	switch renderer.HighestSeverity(scan) {
	case model.SeverityCriticalStr, model.SeverityErrorStr:
		return ExitProblem
	default:
		return ExitOK
	}
}

// patternAsFinding lifts a pattern match into a ResourceFinding so the
// renderer has one unified list to emit. Matched patterns are not tied to
// a specific resource yet (the matcher is kind-level, not object-level);
// we encode the pattern name in Ref.Name so it's distinguishable in text.
func patternAsFinding(m knowledge.Match) model.ResourceFinding {
	return model.ResourceFinding{
		Ref:      model.ResourceRef{Kind: "Pattern", Name: m.Pattern.ID},
		Severity: normalizePatternSeverity(m.Pattern.Severity),
		Reason:   "pattern_matched",
		Summary:  fmt.Sprintf("%s (confidence: %s, %.0f%%)", m.Pattern.Name, m.Confidence, m.Score*100),
	}
}

// normalizePatternSeverity maps the pattern catalog's three-level severity
// onto the four-level scan severity used by ResourceFinding.
func normalizePatternSeverity(s string) string {
	switch strings.ToLower(s) {
	case "critical":
		return model.SeverityCriticalStr
	case "high":
		return model.SeverityErrorStr
	case "medium":
		return model.SeverityWarningStr
	case "low":
		return model.SeverityInfoStr
	default:
		return model.SeverityInfoStr
	}
}
