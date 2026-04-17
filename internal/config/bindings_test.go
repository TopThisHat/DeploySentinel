package config

import (
	"testing"

	"github.com/spf13/cobra"
)

func TestBindFlags_RegistersExpectedFlags(t *testing.T) {
	cmd := &cobra.Command{Use: "test"}
	BindFlags(cmd)

	expected := []string{"kubeconfig", "namespace", "api-key", "model", "log-level", "format"}
	for _, name := range expected {
		if cmd.PersistentFlags().Lookup(name) == nil {
			t.Errorf("BindFlags did not register flag %q", name)
		}
	}

	// Shorthand -n for namespace should be preserved.
	if f := cmd.PersistentFlags().ShorthandLookup("n"); f == nil || f.Name != "namespace" {
		t.Errorf("expected -n shorthand for namespace, got %v", f)
	}
}
