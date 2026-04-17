package cli

import (
	"errors"
	"fmt"
	"log/slog"
	"os"

	"github.com/spf13/cobra"

	"github.com/deploysentinel/deploysentinel/internal/config"
)

var (
	Version = "dev"
	Commit  = "unknown"
	Date    = "unknown"
)

func NewRootCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "deploysentinel",
		Short: "AI-powered Kubernetes diagnostic tool",
		Long:  "DeploySentinel helps developers diagnose Kubernetes deployment failures using AI-powered root cause analysis.",
		// Execute() in this file is the single error reporter. Without these
		// silences, cobra would also print "Error: <msg>" + the full usage
		// dump on every non-nil RunE — which fires on the exit-code-1 path
		// ("scan found unhealthy resources") even though that's not a usage
		// error and shouldn't be visually noisy.
		SilenceUsage:  true,
		SilenceErrors: true,
		PersistentPreRunE: func(_ *cobra.Command, _ []string) error {
			if err := config.Init(); err != nil {
				return err
			}
			cfg, err := config.Load()
			if err != nil {
				return err
			}
			setupLogger(cfg)
			return nil
		},
	}

	config.BindFlags(cmd)
	cmd.AddCommand(newDiagnoseCommand())
	cmd.AddCommand(newScanCommand())
	cmd.AddCommand(newVersionCommand())

	return cmd
}

func Execute() {
	err := NewRootCommand().Execute()
	if err == nil {
		return
	}
	// An exitError carries both the message (if any) and the code to use.
	// We only print a message when there is one — a successful diagnosis that
	// simply flagged a problem doesn't need a noisy stderr line.
	var ee *exitError
	if errors.As(err, &ee) {
		if ee.err != nil {
			fmt.Fprintln(os.Stderr, ee.err)
		}
		os.Exit(ee.code)
	}
	fmt.Fprintln(os.Stderr, err)
	os.Exit(ExitExecErr)
}

func setupLogger(cfg *config.Config) {
	opts := &slog.HandlerOptions{Level: cfg.SlogLevel()}
	var handler slog.Handler
	if cfg.Format == "json" {
		handler = slog.NewJSONHandler(os.Stderr, opts)
	} else {
		handler = slog.NewTextHandler(os.Stderr, opts)
	}
	slog.SetDefault(slog.New(handler))
}
