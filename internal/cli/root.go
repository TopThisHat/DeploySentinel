package cli

import (
	"fmt"
	"os"

	"github.com/spf13/cobra"
)

var (
	kubeconfig string
	namespace  string
	apiKey     string
)

func NewRootCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "deploysentinel",
		Short: "AI-powered Kubernetes diagnostic tool",
		Long:  "DeploySentinel helps developers diagnose Kubernetes deployment failures using AI-powered root cause analysis.",
	}

	cmd.PersistentFlags().StringVar(&kubeconfig, "kubeconfig", "", "path to kubeconfig file (default: ~/.kube/config)")
	cmd.PersistentFlags().StringVarP(&namespace, "namespace", "n", "default", "kubernetes namespace")
	cmd.PersistentFlags().StringVar(&apiKey, "api-key", "", "Anthropic API key (or set DEPLOYSENTINEL_API_KEY)")

	cmd.AddCommand(newDiagnoseCommand())

	return cmd
}

func Execute() {
	if err := NewRootCommand().Execute(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func resolveKubeconfig() string {
	if kubeconfig != "" {
		return kubeconfig
	}
	if kc := os.Getenv("KUBECONFIG"); kc != "" {
		return kc
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return home + "/.kube/config"
}

func resolveAPIKey() string {
	if apiKey != "" {
		return apiKey
	}
	return os.Getenv("DEPLOYSENTINEL_API_KEY")
}
