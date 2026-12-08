package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func env(m map[string]string) func(string) (string, bool) {
	return func(k string) (string, bool) { v, ok := m[k]; return v, ok }
}

func TestLoadLayers(t *testing.T) {
	p := filepath.Join(t.TempDir(), "c.yaml")
	os.WriteFile(p, []byte("http:\n  addr: 127.0.0.1:9000\nruntime:\n  poll_interval: 50ms\n"), 0o600)
	c, err := Load(p, env(map[string]string{"ONG_DATABASE_URL": "postgres://u:secret@localhost/db", "ONG_HTTP_ADDR": "127.0.0.1:9001"}))
	if err != nil {
		t.Fatal(err)
	}
	if c.HTTP.Addr != "127.0.0.1:9001" || c.Runtime.PollInterval.D() != 50*time.Millisecond || c.Runtime.LeaseDuration.D() != 30*time.Second {
		t.Fatalf("layers wrong: %+v", c)
	}
	if err := c.Validate(); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(c.RedactedDatabaseURL(), "secret") {
		t.Fatal("password not redacted")
	}
}

func TestRejectsUnknownKeys(t *testing.T) {
	p := filepath.Join(t.TempDir(), "c.yaml")
	os.WriteFile(p, []byte("htp:\n  addr: x\n"), 0o600)
	if _, err := Load(p, env(nil)); err == nil {
		t.Fatal("unknown key accepted")
	}
}

func TestValidate(t *testing.T) {
	base := Default()
	base.Database.URL = "postgres://localhost/db"
	cases := map[string]func(*Config){
		"public bind":        func(c *Config) { c.HTTP.Addr = "0.0.0.0:8080" },
		"missing db":         func(c *Config) { c.Database.URL = "" },
		"heartbeat vs lease": func(c *Config) { c.Runtime.HeartbeatInterval = Duration(11 * time.Second) },
		"no retry attempts":  func(c *Config) { c.Runtime.MaxEffectAttempts = 0 },
		"retry delays":       func(c *Config) { c.Runtime.RetryMaxDelay = Duration(time.Millisecond) },
		"zero concurrency":   func(c *Config) { c.Runtime.ToolConcurrency = 0 },
		"bad swarm default":  func(c *Config) { c.SwarmDefaults.MaxAgents = 0 },
	}
	if err := base.Validate(); err != nil {
		t.Fatal(err)
	}
	for name, mut := range cases {
		c := base
		mut(&c)
		if c.Validate() == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	for _, ok := range []string{"localhost:1", "[::1]:1", "127.0.0.1:0"} {
		c := base
		c.HTTP.Addr = ok
		if err := c.Validate(); err != nil {
			t.Errorf("%s: %v", ok, err)
		}
	}
}

func TestAPITokensFromEnvironmentOnly(t *testing.T) {
	if _, err := Load("", env(map[string]string{"ONG_API_TOKENS": "  "})); err == nil {
		t.Fatal("empty ONG_API_TOKENS accepted")
	}
	c, err := Load("", env(map[string]string{"ONG_API_TOKENS": "local:abc"}))
	if err != nil || c.APITokens != "local:abc" {
		t.Fatalf("%q %v", c.APITokens, err)
	}
	p := filepath.Join(t.TempDir(), "c.yaml")
	if err := os.WriteFile(p, []byte("apitokens: local:abc\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(p, env(nil)); err == nil {
		t.Fatal("tokens accepted from a config file")
	}
}
