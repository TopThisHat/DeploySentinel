package config

import (
	"log/slog"
	"os"
	"path/filepath"
	"testing"

	"github.com/spf13/viper"
)

func TestSlogLevel(t *testing.T) {
	tests := []struct {
		name     string
		logLevel string
		want     slog.Level
	}{
		{name: "debug", logLevel: "debug", want: slog.LevelDebug},
		{name: "debug_uppercase", logLevel: "DEBUG", want: slog.LevelDebug},
		{name: "debug_mixed_case", logLevel: "Debug", want: slog.LevelDebug},
		{name: "info", logLevel: "info", want: slog.LevelInfo},
		{name: "info_uppercase", logLevel: "INFO", want: slog.LevelInfo},
		{name: "warn", logLevel: "warn", want: slog.LevelWarn},
		{name: "warning", logLevel: "warning", want: slog.LevelWarn},
		{name: "warning_uppercase", logLevel: "WARNING", want: slog.LevelWarn},
		{name: "error", logLevel: "error", want: slog.LevelError},
		{name: "error_uppercase", logLevel: "ERROR", want: slog.LevelError},
		{name: "unknown_defaults_to_info", logLevel: "unknown", want: slog.LevelInfo},
		{name: "empty_defaults_to_info", logLevel: "", want: slog.LevelInfo},
		{name: "garbage_defaults_to_info", logLevel: "xyzzy", want: slog.LevelInfo},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := &Config{LogLevel: tt.logLevel}
			got := c.SlogLevel()
			if got != tt.want {
				t.Errorf("Config{LogLevel: %q}.SlogLevel() = %v, want %v", tt.logLevel, got, tt.want)
			}
		})
	}
}

func TestLoadDefaults(t *testing.T) {
	viper.Reset()

	if err := Init(); err != nil {
		t.Fatalf("Init() error: %v", err)
	}

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load() error: %v", err)
	}

	tests := []struct {
		name string
		got  string
		want string
	}{
		{name: "namespace", got: cfg.Namespace, want: "default"},
		{name: "model", got: cfg.Model, want: "claude-sonnet-4-20250514"},
		{name: "log_level", got: cfg.LogLevel, want: "info"},
		{name: "format", got: cfg.Format, want: "terminal"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if tt.got != tt.want {
				t.Errorf("default %s = %q, want %q", tt.name, tt.got, tt.want)
			}
		})
	}

	t.Run("redaction_enabled", func(t *testing.T) {
		if !cfg.Redaction.Enabled {
			t.Error("default redaction.enabled = false, want true")
		}
	})

	t.Run("redaction_patterns_nonempty", func(t *testing.T) {
		if len(cfg.Redaction.Patterns) == 0 {
			t.Error("default redaction.patterns is empty, want non-empty")
		}
	})

	t.Run("redaction_patterns_count", func(t *testing.T) {
		want := 4
		if got := len(cfg.Redaction.Patterns); got != want {
			t.Errorf("default redaction.patterns length = %d, want %d", got, want)
		}
	})
}

func TestLoadEnvVars(t *testing.T) {
	tests := []struct {
		name   string
		envKey string
		envVal string
		field  func(*Config) string
	}{
		{
			name:   "api_key_from_env",
			envKey: "DEPLOYSENTINEL_API_KEY",
			envVal: "sk-ant-test-key-123",
			field:  func(c *Config) string { return c.APIKey },
		},
		{
			name:   "namespace_from_env",
			envKey: "DEPLOYSENTINEL_NAMESPACE",
			envVal: "kube-system",
			field:  func(c *Config) string { return c.Namespace },
		},
		{
			name:   "model_from_env",
			envKey: "DEPLOYSENTINEL_MODEL",
			envVal: "claude-opus-4-20250514",
			field:  func(c *Config) string { return c.Model },
		},
		{
			name:   "log_level_from_env",
			envKey: "DEPLOYSENTINEL_LOG_LEVEL",
			envVal: "debug",
			field:  func(c *Config) string { return c.LogLevel },
		},
		{
			name:   "format_from_env",
			envKey: "DEPLOYSENTINEL_FORMAT",
			envVal: "json",
			field:  func(c *Config) string { return c.Format },
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			viper.Reset()
			t.Setenv(tt.envKey, tt.envVal)

			if err := Init(); err != nil {
				t.Fatalf("Init() error: %v", err)
			}

			// In production, BindFlags registers keys like "api_key"
			// with viper via BindPFlag before Init/Load are called.
			// Keys that have no entry in the defaults map need to be
			// explicitly bound so AutomaticEnv can resolve them.
			viper.BindEnv("api_key")

			cfg, err := Load()
			if err != nil {
				t.Fatalf("Load() error: %v", err)
			}

			got := tt.field(cfg)
			if got != tt.envVal {
				t.Errorf("env %s: got %q, want %q", tt.envKey, got, tt.envVal)
			}
		})
	}
}

func TestLoadKubeconfigFallback(t *testing.T) {
	tests := []struct {
		name       string
		setEnvKube bool
		envVal     string
		wantSuffix string
	}{
		{
			name:       "falls_back_to_home_kube_config",
			setEnvKube: false,
			wantSuffix: filepath.Join(".kube", "config"),
		},
		{
			name:       "respects_KUBECONFIG_env",
			setEnvKube: true,
			envVal:     "/custom/path/kubeconfig",
			wantSuffix: "/custom/path/kubeconfig",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			viper.Reset()

			if tt.setEnvKube {
				t.Setenv("KUBECONFIG", tt.envVal)
			} else {
				// Ensure KUBECONFIG is not set so the fallback to
				// ~/.kube/config takes effect.
				t.Setenv("KUBECONFIG", "")
				os.Unsetenv("KUBECONFIG")
			}

			if err := Init(); err != nil {
				t.Fatalf("Init() error: %v", err)
			}

			cfg, err := Load()
			if err != nil {
				t.Fatalf("Load() error: %v", err)
			}

			if tt.setEnvKube {
				if cfg.Kubeconfig != tt.envVal {
					t.Errorf("kubeconfig = %q, want %q", cfg.Kubeconfig, tt.envVal)
				}
			} else {
				home, err := os.UserHomeDir()
				if err != nil {
					t.Fatalf("UserHomeDir() error: %v", err)
				}
				want := filepath.Join(home, ".kube", "config")
				if cfg.Kubeconfig != want {
					t.Errorf("kubeconfig = %q, want %q", cfg.Kubeconfig, want)
				}
			}
		})
	}
}
