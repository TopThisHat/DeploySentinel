package cli

import (
	"context"
	"fmt"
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

func runDiagnose(_ *cobra.Command, args []string, flags *diagnoseFlags) error {
	target := args[0]
	parts := strings.SplitN(target, "/", 2)
	if len(parts) != 2 {
		return cliError(fmt.Errorf("invalid target format: use <kind>/<name> (e.g., deployment/my-app)"))
	}

	kind := strings.ToLower(parts[0])
	name := parts[1]

	cfg, err := config.Load()
	if err != nil {
		return cliError(fmt.Errorf("loading config: %w", err))
	}

	// API key is only required when we're actually going to call Claude.
	if !flags.dryRun && cfg.APIKey == "" {
		return cliError(fmt.Errorf("API key required: set DEPLOYSENTINEL_API_KEY or use --api-key"))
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

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	slog.Info("collecting cluster state", "kind", kind, "name", name, "namespace", cfg.Namespace)
	fmt.Fprintf(os.Stderr, "Collecting state for %s/%s in namespace %s...\n", kind, name, cfg.Namespace)

	var state *model.ClusterState
	switch kind {
	case "deployment", "deploy":
		state, err = c.CollectDeployment(ctx, cfg.Namespace, name)
	case "pod", "po":
		state, err = c.CollectPod(ctx, cfg.Namespace, name)
	default:
		return cliError(fmt.Errorf("unsupported resource kind: %s (supported: deployment, pod)", kind))
	}
	if err != nil {
		return cliError(err)
	}

	if state.Partial {
		slog.Warn("cluster state was partially collected", "errors", state.CollectionErrors)
		fmt.Fprintf(os.Stderr, "Note: %d collection call(s) failed; diagnosis will be based on partial state.\n", len(state.CollectionErrors))
	}

	// Redact BEFORE anything else touches the state — the prompt builder, the
	// dry-run printer, and the JSON renderer should all see sanitized content.
	red.RedactState(state)

	matcher, err := knowledge.NewMatcher()
	if err != nil {
		slog.Warn("failed to load pattern catalog", "error", err)
	}

	var patternContext string
	var matchedPatternNames []string
	if matcher != nil {
		patterns := matcher.Match(state)
		if len(patterns) > 0 {
			patternContext = matcher.FormatMatchedPatterns(patterns)
			for _, p := range patterns {
				matchedPatternNames = append(matchedPatternNames, p.Name)
			}
			slog.Debug("matched patterns", "count", len(patterns), "names", matchedPatternNames)
		}
	}

	if flags.dryRun {
		fmt.Fprintln(os.Stderr, "--- DRY RUN: payload that would be sent to Claude ---")
		fmt.Println(analyzer.BuildPromptForDryRun(state, patternContext))
		return nil
	}

	slog.Info("analyzing with AI", "model", cfg.Model)
	fmt.Fprintf(os.Stderr, "Analyzing with AI...\n")

	a := analyzer.NewClaudeAnalyzer(cfg.APIKey, cfg.Model)
	diagnosis, err := a.Diagnose(ctx, state, patternContext)
	if err != nil {
		// If Claude is unreachable after retries, degrade to a pattern-based
		// fallback diagnosis rather than failing the whole run. This keeps
		// DeploySentinel useful in air-gapped / rate-limited environments.
		if analyzer.IsClaudeUnavailable(err) {
			slog.Warn("claude unavailable, falling back to pattern-based diagnosis", "error", err)
			fmt.Fprintln(os.Stderr, "Claude API unavailable after retries — producing fallback diagnosis from pattern matches only.")
			var matchedPatterns []knowledge.Pattern
			if matcher != nil {
				matchedPatterns = matcher.Match(state)
			}
			diagnosis = analyzer.FallbackDiagnosis(state, matchedPatterns)
		} else {
			return cliError(fmt.Errorf("analysis failed: %w", err))
		}
	}
	diagnosis.PatternMatches = matchedPatternNames

	if err := renderDiagnosis(cfg.Format, state, diagnosis); err != nil {
		return cliError(fmt.Errorf("rendering output: %w", err))
	}

	// Translate severity into our exit-code contract. Returning nil here and
	// exiting from main keeps cobra's usage-on-error behavior clean (we only
	// want usage printed on arg-level failures).
	exitCode := ExitCodeForSeverity(diagnosis.Severity)
	if exitCode != ExitOK {
		return &exitError{code: exitCode}
	}
	return nil
}

func renderDiagnosis(format string, state *model.ClusterState, d *model.Diagnosis) error {
	switch strings.ToLower(format) {
	case "json":
		target := renderer.Target{
			Kind:      state.TargetKind,
			Name:      state.TargetName,
			Namespace: state.Namespace,
		}
		return renderer.NewJSON(os.Stdout).Render(target, d, state.Partial)
	default:
		renderer.New().Render(d)
		return nil
	}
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
