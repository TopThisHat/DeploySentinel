package config

import (
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"
	"github.com/spf13/viper"
)

type Config struct {
	Kubeconfig string    `mapstructure:"kubeconfig"`
	Namespace  string    `mapstructure:"namespace"`
	APIKey     string    `mapstructure:"api_key"`
	Model      string    `mapstructure:"model"`
	LogLevel   string    `mapstructure:"log_level"`
	Format     string    `mapstructure:"format"`
	Redaction  Redaction `mapstructure:"redaction"`
}

type Redaction struct {
	Enabled  bool     `mapstructure:"enabled"`
	Patterns []string `mapstructure:"patterns"`
}

var defaults = map[string]any{
	"namespace":         "default",
	"model":             "claude-sonnet-4-20250514",
	"log_level":         "info",
	"format":            "terminal",
	"redaction.enabled": true,
	"redaction.patterns": []string{
		`(?i)(password|passwd|secret|token|api[_-]?key|auth)[=:]\S+`,
		`(?i)(mongodb|postgres|mysql|redis|amqp)://\S+`,
		`(?i)bearer\s+\S+`,
		`\b[A-Za-z0-9+/]{40,}={0,2}\b`,
	},
}

func BindFlags(cmd *cobra.Command) {
	pf := cmd.PersistentFlags()
	pf.String("kubeconfig", "", "path to kubeconfig file")
	pf.StringP("namespace", "n", "default", "kubernetes namespace")
	pf.String("api-key", "", "Anthropic API key (or set DEPLOYSENTINEL_API_KEY)")
	pf.String("model", "claude-sonnet-4-20250514", "Claude model to use for analysis")
	pf.String("log-level", "info", "log level (debug, info, warn, error)")
	pf.String("format", "terminal", "output format (terminal, json)")

	_ = viper.BindPFlag("kubeconfig", pf.Lookup("kubeconfig"))
	_ = viper.BindPFlag("namespace", pf.Lookup("namespace"))
	_ = viper.BindPFlag("api_key", pf.Lookup("api-key"))
	_ = viper.BindPFlag("model", pf.Lookup("model"))
	_ = viper.BindPFlag("log_level", pf.Lookup("log-level"))
	_ = viper.BindPFlag("format", pf.Lookup("format"))
}

func Init() error {
	for k, v := range defaults {
		viper.SetDefault(k, v)
	}

	viper.SetEnvPrefix("DEPLOYSENTINEL")
	viper.SetEnvKeyReplacer(strings.NewReplacer(".", "_", "-", "_"))
	viper.AutomaticEnv()

	home, err := os.UserHomeDir()
	if err == nil {
		viper.AddConfigPath(filepath.Join(home, ".config", "deploysentinel"))
		viper.AddConfigPath(home)
	}
	viper.SetConfigName(".deploysentinel")
	viper.SetConfigType("yaml")

	if err := viper.ReadInConfig(); err != nil {
		if _, ok := err.(viper.ConfigFileNotFoundError); !ok {
			return fmt.Errorf("reading config: %w", err)
		}
	}

	return nil
}

func Load() (*Config, error) {
	var cfg Config
	if err := viper.Unmarshal(&cfg); err != nil {
		return nil, fmt.Errorf("parsing config: %w", err)
	}

	if cfg.Kubeconfig == "" {
		if kc := os.Getenv("KUBECONFIG"); kc != "" {
			cfg.Kubeconfig = kc
		} else if home, err := os.UserHomeDir(); err == nil {
			cfg.Kubeconfig = filepath.Join(home, ".kube", "config")
		}
	}

	return &cfg, nil
}

func (c *Config) SlogLevel() slog.Level {
	switch strings.ToLower(c.LogLevel) {
	case "debug":
		return slog.LevelDebug
	case "warn", "warning":
		return slog.LevelWarn
	case "error":
		return slog.LevelError
	default:
		return slog.LevelInfo
	}
}
