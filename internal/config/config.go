// Package config loads typed settings: defaults, then an optional YAML file
// (unknown keys rejected), then ONG_* environment variables, then flags
// applied by the caller. Validate fails fast on unsafe combinations.
package config

import (
	"bytes"
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"go.yaml.in/yaml/v3"

	"github.com/phucledien/ong/internal/domain/policy"
)

// Duration is a time.Duration written as "250ms" in YAML.
type Duration time.Duration

// UnmarshalYAML parses a Go duration string.
func (d *Duration) UnmarshalYAML(n *yaml.Node) error {
	v, err := time.ParseDuration(n.Value)
	if err != nil {
		return fmt.Errorf("line %d: %w", n.Line, err)
	}
	*d = Duration(v)
	return nil
}

// D returns the time.Duration.
func (d Duration) D() time.Duration { return time.Duration(d) }

// Config is the full runtime configuration.
type Config struct {
	HTTP struct {
		Addr string `yaml:"addr"`
	} `yaml:"http"`
	Database struct {
		URL      string `yaml:"url"`
		MaxConns int32  `yaml:"max_conns"`
	} `yaml:"database"`
	Artifacts struct {
		Dir string `yaml:"dir"`
	} `yaml:"artifacts"`
	OwnerID string `yaml:"owner_id"`
	Log     struct {
		Level  string `yaml:"level"`
		Format string `yaml:"format"`
	} `yaml:"log"`
	Runtime struct {
		WorkerEnabled        bool     `yaml:"worker_enabled"`
		AgentStepConcurrency int      `yaml:"agent_step_concurrency"`
		ModelConcurrency     int      `yaml:"model_concurrency"`
		ToolConcurrency      int      `yaml:"tool_concurrency"`
		ClaimBatchSize       int      `yaml:"claim_batch_size"`
		PollInterval         Duration `yaml:"poll_interval"`
		LeaseDuration        Duration `yaml:"lease_duration"`
		EffectTimeout        Duration `yaml:"effect_timeout"`
		ShutdownGrace        Duration `yaml:"shutdown_grace"`
		HeartbeatInterval    Duration `yaml:"heartbeat_interval"`
		ReaperInterval       Duration `yaml:"reaper_interval"`
		MaxEffectAttempts    int      `yaml:"max_effect_attempts"`
		RetryBaseDelay       Duration `yaml:"retry_base_delay"`
		RetryMaxDelay        Duration `yaml:"retry_max_delay"`
		SnapshotEvery        int      `yaml:"snapshot_every"`
		MaxToolOutputBytes   int      `yaml:"max_tool_output_bytes"`
	} `yaml:"runtime"`
	SSE struct {
		PollInterval Duration `yaml:"poll_interval"`
		Heartbeat    Duration `yaml:"heartbeat"`
	} `yaml:"sse"`
	// APITokens holds owner:sha256hex entries. It is read from ONG_API_TOKENS
	// only, never from a file, and never logged.
	APITokens     string `yaml:"-"`
	SwarmDefaults struct {
		MaxAgents        int   `yaml:"max_agents"`
		MaxDepth         int   `yaml:"max_depth"`
		MaxStepsPerAgent int   `yaml:"max_steps_per_agent"`
		MaxTotalSteps    int   `yaml:"max_total_steps"`
		MaxCostMicroUSD  int64 `yaml:"max_cost_microusd"`
	} `yaml:"swarm_defaults"`
}

// Default returns the proposed defaults from the specification (§11.1).
func Default() Config {
	var c Config
	c.HTTP.Addr = "127.0.0.1:8080"
	c.Database.MaxConns = 16
	c.Artifacts.Dir = "./data/artifacts"
	c.OwnerID = "local"
	c.Log.Level = "info"
	c.Log.Format = "text"
	r := &c.Runtime
	r.WorkerEnabled = true
	r.AgentStepConcurrency, r.ModelConcurrency, r.ToolConcurrency, r.ClaimBatchSize = 16, 4, 4, 8
	r.PollInterval = Duration(250 * time.Millisecond)
	r.LeaseDuration = Duration(30 * time.Second)
	r.EffectTimeout = Duration(20 * time.Second)
	r.ShutdownGrace = Duration(15 * time.Second)
	r.HeartbeatInterval = Duration(10 * time.Second)
	r.ReaperInterval = Duration(5 * time.Second)
	r.MaxEffectAttempts = 3
	r.RetryBaseDelay = Duration(time.Second)
	r.RetryMaxDelay = Duration(30 * time.Second)
	r.SnapshotEvery = 50
	r.MaxToolOutputBytes = 262144
	c.SSE.PollInterval = Duration(250 * time.Millisecond)
	c.SSE.Heartbeat = Duration(15 * time.Second)
	d := policy.DefaultSwarmLimits()
	s := &c.SwarmDefaults
	s.MaxAgents, s.MaxDepth, s.MaxStepsPerAgent, s.MaxTotalSteps, s.MaxCostMicroUSD = d.MaxAgents, d.MaxDepth, d.MaxStepsPerAgent, d.MaxTotalSteps, d.MaxCostMicroUSD
	return c
}

// Limits returns the swarm defaults as domain limits.
func (c Config) Limits() policy.SwarmLimits {
	s := c.SwarmDefaults
	return policy.SwarmLimits{MaxAgents: s.MaxAgents, MaxDepth: s.MaxDepth, MaxStepsPerAgent: s.MaxStepsPerAgent, MaxTotalSteps: s.MaxTotalSteps, MaxCostMicroUSD: s.MaxCostMicroUSD}
}

// Load builds a config from defaults, an optional file and the environment.
func Load(path string, getenv func(string) (string, bool)) (Config, error) {
	c := Default()
	if path != "" {
		raw, err := os.ReadFile(path)
		if err != nil {
			return c, err
		}
		dec := yaml.NewDecoder(bytes.NewReader(raw))
		dec.KnownFields(true)
		if err := dec.Decode(&c); err != nil {
			return c, fmt.Errorf("config %s: %w", path, err)
		}
	}
	str := map[string]*string{
		"ONG_DATABASE_URL": &c.Database.URL, "ONG_HTTP_ADDR": &c.HTTP.Addr, "ONG_ARTIFACT_DIR": &c.Artifacts.Dir,
		"ONG_OWNER_ID": &c.OwnerID, "ONG_LOG_LEVEL": &c.Log.Level, "ONG_LOG_FORMAT": &c.Log.Format,
	}
	for k, dst := range str {
		if v, ok := getenv(k); ok {
			*dst = v
		}
	}
	if v, ok := getenv("ONG_API_TOKENS"); ok {
		c.APITokens = v
		if strings.TrimSpace(v) == "" {
			return c, fmt.Errorf("ONG_API_TOKENS is set but empty; unset it to run without authentication")
		}
	}
	if v, ok := getenv("ONG_WORKER_ENABLED"); ok {
		b, err := strconv.ParseBool(v)
		if err != nil {
			return c, fmt.Errorf("ONG_WORKER_ENABLED: %w", err)
		}
		c.Runtime.WorkerEnabled = b
	}
	return c, nil
}

// Validate checks the configuration is complete and safe.
func (c Config) Validate() error {
	var errs []error
	bad := func(format string, a ...any) { errs = append(errs, fmt.Errorf(format, a...)) }
	if c.Database.URL == "" {
		bad("database.url (ONG_DATABASE_URL) is required")
	}
	host, _, err := net.SplitHostPort(c.HTTP.Addr)
	if err != nil {
		bad("http.addr: %v", err)
	} else if ip := net.ParseIP(host); host != "localhost" && (ip == nil || !ip.IsLoopback()) {
		bad("http.addr %q is not a loopback address: without TLS and rate limiting the API must stay on loopback, with or without tokens", c.HTTP.Addr)
	}
	if c.OwnerID == "" || c.Artifacts.Dir == "" {
		bad("owner_id and artifacts.dir are required")
	}
	switch c.Log.Level {
	case "debug", "info", "warn", "error":
	default:
		bad("log.level %q", c.Log.Level)
	}
	if c.Log.Format != "text" && c.Log.Format != "json" {
		bad("log.format %q", c.Log.Format)
	}
	r := c.Runtime
	for name, v := range map[string]int{"agent_step_concurrency": r.AgentStepConcurrency, "model_concurrency": r.ModelConcurrency,
		"tool_concurrency": r.ToolConcurrency, "claim_batch_size": r.ClaimBatchSize, "max_tool_output_bytes": r.MaxToolOutputBytes} {
		if v < 1 {
			bad("runtime.%s must be positive", name)
		}
	}
	if r.PollInterval.D() <= 0 || c.SSE.PollInterval.D() <= 0 || c.SSE.Heartbeat.D() <= 0 {
		bad("poll intervals and heartbeat must be positive")
	}
	if r.EffectTimeout.D() <= 0 {
		bad("runtime.effect_timeout must be positive")
	}
	// The heartbeat renews the lease during a call; at least two renewals
	// must fit in one lease so a single slow renewal does not lose it.
	if r.HeartbeatInterval.D() <= 0 || 3*r.HeartbeatInterval.D() > r.LeaseDuration.D() {
		bad("runtime.heartbeat_interval (%s) must be positive and at most a third of lease_duration (%s)", r.HeartbeatInterval.D(), r.LeaseDuration.D())
	}
	if r.ReaperInterval.D() <= 0 || r.RetryBaseDelay.D() <= 0 || r.RetryMaxDelay.D() < r.RetryBaseDelay.D() {
		bad("runtime.reaper_interval and retry delays must be positive, with retry_max_delay >= retry_base_delay")
	}
	if r.MaxEffectAttempts < 1 || r.SnapshotEvery < 0 {
		bad("runtime.max_effect_attempts must be >= 1 and snapshot_every >= 0")
	}
	if r.ShutdownGrace.D() <= 0 || r.ShutdownGrace.D() >= r.LeaseDuration.D() {
		bad("runtime.shutdown_grace must be positive and shorter than lease_duration")
	}
	if err := c.Limits().Validate(); err != nil {
		bad("swarm_defaults: %v", err)
	}
	return errors.Join(errs...)
}

// RedactedDatabaseURL hides the password for logging.
func (c Config) RedactedDatabaseURL() string {
	u, err := url.Parse(c.Database.URL)
	if err != nil {
		return "<unparseable>"
	}
	return u.Redacted()
}
