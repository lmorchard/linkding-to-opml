package config

import (
	"reflect"
	"testing"

	"github.com/spf13/viper"
)

func TestLoadConfigStandardEnvFallbacks(t *testing.T) {
	viper.Reset()
	t.Cleanup(viper.Reset)

	t.Setenv("LINKDING_URL", "http://linkding:9090")
	t.Setenv("LINKDING_TOKEN", "secret-token")
	t.Setenv("LINKDING_TO_OPML_OUTPUT", "/out/feeds.opml")
	t.Setenv("LINKDING_TO_OPML_CACHE_FILE_PATH", "/data/linkding-to-opml.gob")
	t.Setenv("LINKDING_TO_OPML_TAGS", "feeds:subscriptions,rss")

	cfg, err := LoadConfig("")
	if err != nil {
		t.Fatalf("LoadConfig failed: %v", err)
	}
	if cfg.Linkding.URL != "http://linkding:9090" {
		t.Errorf("Linkding.URL = %q", cfg.Linkding.URL)
	}
	if cfg.Linkding.Token != "secret-token" {
		t.Errorf("Linkding.Token = %q", cfg.Linkding.Token)
	}
	if cfg.Output != "/out/feeds.opml" {
		t.Errorf("Output = %q", cfg.Output)
	}
	if cfg.Cache.FilePath != "/data/linkding-to-opml.gob" {
		t.Errorf("Cache.FilePath = %q", cfg.Cache.FilePath)
	}
	wantTags := []string{"feeds:subscriptions", "rss"}
	if !reflect.DeepEqual(cfg.Tags, wantTags) {
		t.Errorf("Tags = %#v, want %#v", cfg.Tags, wantTags)
	}
}
