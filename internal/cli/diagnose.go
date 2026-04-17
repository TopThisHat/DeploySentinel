package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/deploysentinel/deploysentinel/internal/analyzer"
	"github.com/deploysentinel/deploysentinel/internal/collector"
	"github.com/deploysentinel/deploysentinel/internal/config"
	"github.com/deploysentinel/deploysentinel/internal/knowledge"
	"github.com/deploysentinel/deploysentinel/internal/model"
	"github.com/deploysentinel/deploysentinel/internal/redactor"
	"github.com/deploysentinel/deploysentinel/internal/renderer"
)

// diagnoseFlags captures the command-local flags that don't belong in the
// shared config (they're per-invocation rather than per-user).
type diagnoseFlags struct {
	dryRun bool
}

// Collector abstracts the cluster-state gatherer so diagnose can be driven by
// a fake in tests. The real implementation lives in internal/collector.
type Collector interface {
	CollectDeployment(ctx context.Context, namespace, name string) (*model.ClusterState, error)
	CollectPod(ctx context.Context, namespace, name string) (*model.ClusterState, error)
}

// Analyzer abstracts the LLM-backed diagnostic step for the same reason.
type Analyzer interface {
	Diagnose(ctx context.Context, state *model.ClusterState, patternContext string) (*model.Diagnosis, error)
}

// Matcher abstracts the pattern matcher. Only the two methods diagnose calls
// are exposed; the full knowledge.Matcher type satisfies this interface.
type Matcher interface {
	MatchDetailed(state *model.ClusterState) []knowledge.Match
	FormatMatches(matches []knowledge.Match) string
}

// diagnoseOptions bundles the inputs runDiagnoseCore needs. Everything the
// orchestrator touches that is not a pure computation lives behind one of
// these fields so tests can wire fakes.
type diagnoseOptions struct {
	kind      string
	name      string
	namespace string
	format    string
	dryRun    bool

	redactor  *redactor.Redactor
	collector Collector
	analyzer  Analyzer
	matcher   Matcher

	stdout io.Writer
	stderr io.Writer
}

func newDiagnoseCommand() *cobra.Command {
	flags := &diagnoseFlags{}

	cmd := &cobra.Command{
		Use:   "diagnose <kind/name>",
		Short: "Diagnose a failing Kubernetes resource",
		Long:  "Analyze a Kubernetes deployment or pod to identify the root cause of failure.",
		Example: `  deploysentinel diagnose deployment/my-app
  deploysentinel diagnose pod/my-app-7d6f5b7b8-x2k4p
  deploysentinel diagnose deployment/my-app -n production
  deploysentinel diagnose deployment/my-app --dry-run
  deploysentinel diagnose deployment/my-app --format json`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return runDiagnose(cmd, args, flags)
		},
	}
	cmd.Flags().BoolVar(&flags.dryRun, "dry-run", false,
		"collect + redact + pattern-match and print the exact payload that would be sent to Claude, without calling the API")
	return cmd
}

// runDiagnose is the cobra entrypoint. It builds the real dependencies from
// config and hands the orchestration to runDiagnoseCore so tests can drive
// the logic with fakes.
func runDiagnose(_ *cobra.Command, args []string, flags *diagnoseFlags) error {
	target := args[0]
	parts := strings.SplitN(target, "/", 2)
	if len(parts) != 2 {
		return cliError(fmt.Errorf("invalid target format: use <kind>/<name> (e.g., deployment/my-app)"))
	}

	kind := normalizeKind(parts[0])
	name := parts[1]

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
		// The matcher is optional — a missing catalog shouldn't block diagnosis.
		slog.Warn("failed to load pattern catalog", "error", err)
	}

	// In dry-run mode we skip provider construction entirely — it's never
	// called, and we don't want to force the user to supply a key just to
	// preview the sanitized payload.
	var a analyzer.Provider
	if !flags.dryRun {
		a, err = analyzer.NewFromSelection(analyzer.ProviderSelection{
			Name:       cfg.Provider,
			APIKey:     cfg.APIKey,
			Model:      cfg.Model,
			BaseURL:    cfg.BaseURL,
			AuthHeader: cfg.AuthHeader,
			AuthPrefix: cfg.AuthPrefix,
		})
		if err != nil {
			return cliError(err)
		}
	}

	opts := diagnoseOptions{
		kind:      kind,
		name:      name,
		namespace: cfg.Namespace,
		format:    cfg.Format,
		dryRun:    flags.dryRun,
		redactor:  red,
		collector: c,
		analyzer:  a,
		matcher:   matcher,
		stdout:    os.Stdout,
		stderr:    os.Stderr,
	}

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	return runDiagnoseCore(ctx, opts)
}

// runDiagnoseCore runs the diagnose pipeline with already-built dependencies.
// This function contains zero I/O setup — it's pure orchestration, which
// makes it easy to cover with fakes.
func runDiagnoseCore(ctx context.Context, o diagnoseOptions) error {
	fmt.Fprintf(o.stderr, "Collecting state for %s/%s in namespace %s...\n", o.kind, o.name, o.namespace)
	slog.Info("collecting cluster state", "kind", o.kind, "name", o.name, "namespace", o.namespace)

	state, err := collectState(ctx, o)
	if err != nil {
		return cliError(err)
	}

	if state.Partial {
		slog.Warn("cluster state was partially collected", "errors", state.CollectionErrors)
		fmt.Fprintf(o.stderr, "Note: %d collection call(s) failed; diagnosis will be based on partial state.\n", len(state.CollectionErrors))
	}

	// Redact BEFORE anything downstream touches the state.
	if o.redactor != nil {
		o.redactor.RedactState(state)
	}

	var patternContext string
	var matchedPatternNames []string
	var detailedMatches []knowledge.Match
	if o.matcher != nil {
		detailedMatches = o.matcher.MatchDetailed(state)
		if len(detailedMatches) > 0 {
			patternContext = o.matcher.FormatMatches(detailedMatches)
			for _, mm := range detailedMatches {
				matchedPatternNames = append(matchedPatternNames, mm.Pattern.Name)
			}
			slog.Debug("matched patterns", "count", len(detailedMatches), "names", matchedPatternNames)
		}
	}

	if o.dryRun {
		fmt.Fprintln(o.stderr, "--- DRY RUN: payload that would be sent to Claude ---")
		fmt.Fprintln(o.stdout, analyzer.BuildPromptForDryRun(state, patternContext))
		return nil
	}

	if o.analyzer == nil {
		return cliError(errors.New("no analyzer configured"))
	}

	fmt.Fprintln(o.stderr, "Analyzing with AI...")
	diagnosis, err := o.analyzer.Diagnose(ctx, state, patternContext)
	if err != nil {
		// Degrade to a pattern-based fallback when Claude is unavailable —
		// keeps DeploySentinel useful in air-gapped / rate-limited environments.
		if analyzer.IsClaudeUnavailable(err) {
			slog.Warn("claude unavailable, falling back to pattern-based diagnosis", "error", err)
			fmt.Fprintln(o.stderr, "Claude API unavailable after retries — producing fallback diagnosis from pattern matches only.")
			matchedPatterns := make([]knowledge.Pattern, 0, len(detailedMatches))
			for _, mm := range detailedMatches {
				matchedPatterns = append(matchedPatterns, mm.Pattern)
			}
			diagnosis = analyzer.FallbackDiagnosis(state, matchedPatterns)
		} else {
			return cliError(fmt.Errorf("analysis failed: %w", err))
		}
	}
	diagnosis.PatternMatches = matchedPatternNames

	if err := renderDiagnosis(o.stdout, o.format, state, diagnosis, detailedMatches); err != nil {
		return cliError(fmt.Errorf("rendering output: %w", err))
	}

	exitCode := ExitCodeForSeverity(diagnosis.Severity)
	if exitCode != ExitOK {
		return &exitError{code: exitCode}
	}
	return nil
}

// collectState dispatches to the right collector call based on the target kind.
func collectState(ctx context.Context, o diagnoseOptions) (*model.ClusterState, error) {
	switch o.kind {
	case "deployment":
		return o.collector.CollectDeployment(ctx, o.namespace, o.name)
	case "pod":
		return o.collector.CollectPod(ctx, o.namespace, o.name)
	default:
		return nil, fmt.Errorf("unsupported resource kind: %s (supported: deployment, pod)", o.kind)
	}
}

// normalizeKind collapses the short aliases (deploy, po) into the canonical
// long form used internally by collectState.
func normalizeKind(raw string) string {
	switch strings.ToLower(raw) {
	case "deploy":
		return "deployment"
	case "po":
		return "pod"
	default:
		return strings.ToLower(raw)
	}
}

func renderDiagnosis(out io.Writer, format string, state *model.ClusterState, d *model.Diagnosis, matches []knowledge.Match) error {
	switch strings.ToLower(format) {
	case "json":
		target := renderer.Target{
			Kind:      state.TargetKind,
			Name:      state.TargetName,
			Namespace: state.Namespace,
		}
		opts := renderer.RenderOptions{
			Partial:        state.Partial,
			PatternMatches: toRendererMatches(matches),
		}
		return renderer.NewJSON(out).Render(target, d, opts)
	default:
		renderer.NewTo(out).Render(d)
		return nil
	}
}

// toRendererMatches converts knowledge.Match (internal) to renderer.PatternMatch
// (the JSON-stable shape). Kept in the CLI layer so the renderer stays free of
// dependencies on the knowledge package.
func toRendererMatches(matches []knowledge.Match) []renderer.PatternMatch {
	if len(matches) == 0 {
		return nil
	}
	out := make([]renderer.PatternMatch, 0, len(matches))
	for _, m := range matches {
		out = append(out, renderer.PatternMatch{
			ID:         m.Pattern.ID,
			Name:       m.Pattern.Name,
			Category:   m.Pattern.Category,
			Severity:   m.Pattern.Severity,
			Confidence: string(m.Confidence),
			Score:      m.Score,
		})
	}
	return out
}

// cliError wraps an execution-level error with exit code 2. Arg-level errors
// from cobra itself (unknown flags, bad args) continue to surface through the
// default cobra path and naturally exit 1 via Execute.
func cliError(err error) error {
	return &exitError{code: ExitExecErr, err: err}
}

type exitError struct {
	code int
	err  error
}

func (e *exitError) Error() string {
	if e.err == nil {
		return ""
	}
	return e.err.Error()
}

func (e *exitError) Unwrap() error { return e.err }
func (e *exitError) ExitCode() int { return e.code }
