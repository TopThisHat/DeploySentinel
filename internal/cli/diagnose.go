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
	"github.com/deploysentinel/deploysentinel/internal/renderer"
)

func newDiagnoseCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "diagnose <kind/name>",
		Short: "Diagnose a failing Kubernetes resource",
		Long:  "Analyze a Kubernetes deployment or pod to identify the root cause of failure.",
		Example: `  deploysentinel diagnose deployment/my-app
  deploysentinel diagnose pod/my-app-7d6f5b7b8-x2k4p
  deploysentinel diagnose deployment/my-app -n production`,
		Args: cobra.ExactArgs(1),
		RunE: runDiagnose,
	}
	return cmd
}

func runDiagnose(_ *cobra.Command, args []string) error {
	target := args[0]
	parts := strings.SplitN(target, "/", 2)
	if len(parts) != 2 {
		return fmt.Errorf("invalid target format: use <kind>/<name> (e.g., deployment/my-app)")
	}

	kind := strings.ToLower(parts[0])
	name := parts[1]

	cfg, err := config.Load()
	if err != nil {
		return fmt.Errorf("loading config: %w", err)
	}

	if cfg.APIKey == "" {
		return fmt.Errorf("API key required: set DEPLOYSENTINEL_API_KEY or use --api-key")
	}

	slog.Debug("connecting to cluster", "kubeconfig", cfg.Kubeconfig)
	fmt.Fprintf(os.Stderr, "Connecting to cluster (kubeconfig: %s)...\n", cfg.Kubeconfig)

	c, err := collector.New(cfg.Kubeconfig)
	if err != nil {
		return fmt.Errorf("failed to connect to cluster: %w", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	slog.Info("collecting cluster state", "kind", kind, "name", name, "namespace", cfg.Namespace)
	fmt.Fprintf(os.Stderr, "Collecting state for %s/%s in namespace %s...\n", kind, name, cfg.Namespace)

	var state *model.ClusterState
	switch kind {
	case "deployment", "deploy":
		state, err = c.CollectDeployment(ctx, cfg.Namespace, name)
		if err != nil {
			return err
		}
	case "pod", "po":
		state, err = c.CollectPod(ctx, cfg.Namespace, name)
		if err != nil {
			return err
		}
	default:
		return fmt.Errorf("unsupported resource kind: %s (supported: deployment, pod)", kind)
	}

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

	slog.Info("analyzing with AI", "model", cfg.Model)
	fmt.Fprintf(os.Stderr, "Analyzing with AI...\n")

	a := analyzer.NewClaudeAnalyzer(cfg.APIKey, cfg.Model)
	diagnosis, err := a.Diagnose(ctx, state, patternContext)
	if err != nil {
		return fmt.Errorf("analysis failed: %w", err)
	}

	diagnosis.PatternMatches = matchedPatternNames

	r := renderer.New()
	r.Render(diagnosis)

	return nil
}
