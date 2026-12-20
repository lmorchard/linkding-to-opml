package config

import (
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/sirupsen/logrus"
	"github.com/spf13/viper"
)

// Config holds all configuration for the application
type Config struct {
	// Linkding API settings
	Linkding struct {
		Token   string        `mapstructure:"token"`
		URL     string        `mapstructure:"url"`
		Timeout time.Duration `mapstructure:"timeout"`
	} `mapstructure:"linkding"`

	// Cache settings
	Cache struct {
		FilePath string `mapstructure:"file_path"`
		MaxAge   int    `mapstructure:"max_age"` // in hours
	} `mapstructure:"cache"`

	// HTTP client settings
	HTTP struct {
		Timeout      time.Duration `mapstructure:"timeout"`
		UserAgent    string        `mapstructure:"user_agent"`
		MaxRedirects int           `mapstructure:"max_redirects"`
	} `mapstructure:"http"`

	// Output settings
	Output string `mapstructure:"output"`

	// Multi-view export: a file describing several scoped OPML outputs to
	// produce in one pass. When set, it supersedes Output and Tags.
	ViewsFile string `mapstructure:"views_file"`

	// FeedspoolMetadata is the path to an optional freshness sidecar written by
	// feedspool's `export --format json`. Empty means the integration is off and
	// the export behaves exactly as it did before the integration existed.
	FeedspoolMetadata string `mapstructure:"feedspool_metadata"`

	// Processing settings
	Tags                []string      `mapstructure:"tags"`
	SharedOnly          bool          `mapstructure:"shared_only"`
	Concurrency         int           `mapstructure:"concurrency"`
	RetryAttempts       int           `mapstructure:"retry_attempts"`
	BookmarkDelay       time.Duration `mapstructure:"bookmark_delay"`
	VerifyAfterCreation bool          `mapstructure:"verify_after_creation"`

	// Logging settings
	Verbose bool `mapstructure:"verbose"`
	Debug   bool `mapstructure:"debug"`
	Quiet   bool `mapstructure:"quiet"`

	// Debug settings
	SaveFailedHTML bool   `mapstructure:"save_failed_html"`
	DebugOutputDir string `mapstructure:"debug_output_dir"`
}

// LoadConfig loads configuration from file and merges with command-line flags
func LoadConfig(configFile string) (*Config, error) {
	// Set defaults
	viper.SetDefault("cache.file_path", "./linkding-to-opml.gob")
	viper.SetDefault("cache.max_age", 720) // 30 days in hours
	viper.SetDefault("output", "feeds.opml")
	viper.SetDefault("concurrency", 16)
	viper.SetDefault("retry_attempts", 5)
	viper.SetDefault("bookmark_delay", "100ms")
	viper.SetDefault("http.timeout", "30s")
	viper.SetDefault("http.user_agent", "Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/120.0.0.0 Safari/537.36")
	viper.SetDefault("http.max_redirects", 3)
	viper.SetDefault("linkding.timeout", "30s")
	viper.SetDefault("linkding.url", "")
	viper.SetDefault("linkding.token", "")
	viper.SetDefault("tags", []string{})
	viper.SetDefault("shared_only", false)
	viper.SetDefault("views_file", "")
	viper.SetDefault("feedspool_metadata", "")
	viper.SetDefault("save_failed_html", false)
	viper.SetDefault("debug_output_dir", "./debug")
	viper.SetDefault("verify_after_creation", true)

	// Set config file only if explicitly given or an explicit .yaml/.yml exists
	// (avoids Viper accidentally reading an extensionless binary named linkding-to-opml).
	if configFile != "" {
		viper.SetConfigFile(configFile)
	} else {
		for _, candidate := range []string{"linkding-to-opml.yaml", "linkding-to-opml.yml"} {
			if info, err := os.Stat(candidate); err == nil && !info.IsDir() {
				viper.SetConfigFile(candidate)
				break
			}
		}
	}

	// Read config file if configured/present
	if viper.ConfigFileUsed() != "" {
		if err := viper.ReadInConfig(); err != nil {
			return nil, fmt.Errorf("error reading config file: %w", err)
		}
	} else {
		logrus.Debug("No config file found, using defaults, env vars, and command-line flags")
	}

	// Bind environment variables with prefix, mapping dots to underscores
	viper.SetEnvPrefix("LINKDING_TO_OPML")
	viper.SetEnvKeyReplacer(strings.NewReplacer(".", "_"))
	viper.AutomaticEnv()

	var config Config
	if err := viper.Unmarshal(&config); err != nil {
		return nil, fmt.Errorf("error unmarshalling config: %w", err)
	}

	// Standard shared Linkding env var fallbacks
	if config.Linkding.URL == "" {
		if v := strings.TrimSpace(os.Getenv("LINKDING_URL_INTERNAL")); v != "" {
			config.Linkding.URL = v
		} else if v := strings.TrimSpace(os.Getenv("LINKDING_URL")); v != "" {
			config.Linkding.URL = v
		}
	}
	if config.Linkding.Token == "" {
		if v := strings.TrimSpace(os.Getenv("LINKDING_TOKEN")); v != "" {
			config.Linkding.Token = v
		}
	}
	// Normalize comma-separated LINKDING_TO_OPML_TAGS if Viper passed a single CSV item
	if len(config.Tags) == 1 && strings.Contains(config.Tags[0], ",") {
		var split []string
		for _, part := range strings.Split(config.Tags[0], ",") {
			if s := strings.TrimSpace(part); s != "" {
				split = append(split, s)
			}
		}
		config.Tags = split
	} else if len(config.Tags) == 0 {
		if raw := strings.TrimSpace(os.Getenv("LINKDING_TO_OPML_TAGS")); raw != "" {
			for _, part := range strings.Split(raw, ",") {
				if s := strings.TrimSpace(part); s != "" {
					config.Tags = append(config.Tags, s)
				}
			}
		}
	}

	return &config, nil
}

// Validate checks that required configuration is present
func (c *Config) Validate() error {
	if c.Linkding.Token == "" {
		return fmt.Errorf("linkding token is required (set via --linkding-token flag or linkding.token in config)")
	}

	if c.Linkding.URL == "" {
		return fmt.Errorf("linkding URL is required (set via --linkding-url flag or linkding.url in config)")
	}

	return nil
}

// SetupLogging configures logrus based on the logging settings
func (c *Config) SetupLogging() {
	logrus.SetOutput(os.Stdout)
	logrus.SetFormatter(&logrus.TextFormatter{
		FullTimestamp: true,
	})

	if c.Debug {
		logrus.SetLevel(logrus.DebugLevel)
	} else if c.Verbose {
		logrus.SetLevel(logrus.InfoLevel)
	} else {
		logrus.SetLevel(logrus.WarnLevel)
	}
}
