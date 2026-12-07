// Command ong is the CLI. It talks to ong-server over HTTP; only the local
// admin command "migrate" opens the database directly.
package main

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"text/tabwriter"
	"time"

	"github.com/phucledien/ong/internal/adapters/postgres"
)

const usage = `ong: command-line client for ong-server

Usage:
  ong demo     [--fixture scripted-single] [--goal TEXT]   create a swarm, stream it, show the result
  ong create   --goal TEXT [--template T] [--fixture F] [--idempotency-key K]
  ong list     [--json]
  ong inspect  SWARM_ID [--json]
  ong events   SWARM_ID [--after N] [--follow]
  ong migrate  [--database-url URL]                       apply migrations (local admin)

Environment:
  ONG_SERVER        server URL (default http://127.0.0.1:8080)
  ONG_DATABASE_URL  database URL for migrate
`

func main() {
	if len(os.Args) < 2 {
		fmt.Fprint(os.Stderr, usage)
		os.Exit(2)
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	c := &client{base: strings.TrimRight(envOr("ONG_SERVER", "http://127.0.0.1:8080"), "/"), http: &http.Client{Timeout: 30 * time.Second}, out: os.Stdout}
	var err error
	args := os.Args[2:]
	switch os.Args[1] {
	case "demo":
		err = c.demo(ctx, args)
	case "create":
		err = c.create(ctx, args)
	case "list":
		err = c.list(ctx, args)
	case "inspect":
		err = c.inspect(ctx, args)
	case "events":
		err = c.events(ctx, args)
	case "migrate":
		err = migrate(ctx, args)
	case "help", "-h", "--help":
		fmt.Print(usage)
	default:
		fmt.Fprint(os.Stderr, usage)
		os.Exit(2)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "ong:", err)
		os.Exit(1)
	}
}

// parse parses flags that may appear before or after positional arguments
// and returns the positionals.
func parse(fs *flag.FlagSet, args []string) []string {
	var pos []string
	for {
		_ = fs.Parse(args) // ExitOnError: exits on bad flags
		args = fs.Args()
		if len(args) == 0 {
			return pos
		}
		pos = append(pos, args[0])
		args = args[1:]
	}
}

func envOr(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}

type client struct {
	base string
	http *http.Client
	out  io.Writer
}

type apiError struct {
	Status int
	Code   string `json:"code"`
	Msg    string `json:"message"`
}

func (e *apiError) Error() string { return fmt.Sprintf("server: %d %s: %s", e.Status, e.Code, e.Msg) }

func (c *client) do(ctx context.Context, method, path string, body any, headers map[string]string, out any) (*http.Response, error) {
	var rd io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return nil, err
		}
		rd = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.base+path, rd)
	if err != nil {
		return nil, err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 16<<20))
	if err != nil {
		return resp, err
	}
	if resp.StatusCode >= 300 {
		var e struct {
			Error apiError `json:"error"`
		}
		_ = json.Unmarshal(raw, &e)
		e.Error.Status = resp.StatusCode
		return resp, &e.Error
	}
	if out != nil {
		return resp, json.Unmarshal(raw, out)
	}
	return resp, nil
}

type swarm struct {
	ID          string          `json:"id"`
	Goal        string          `json:"goal"`
	Template    string          `json:"template"`
	Status      string          `json:"status"`
	RootAgentID string          `json:"root_agent_id"`
	EventCursor int64           `json:"event_cursor"`
	CreatedAt   time.Time       `json:"created_at"`
	Inputs      json.RawMessage `json:"inputs"`
	Result      *struct {
		AgentID  string `json:"agent_id"`
		Summary  string `json:"summary"`
		Artifact struct {
			ID        string `json:"id"`
			SHA256    string `json:"sha256"`
			SizeBytes int64  `json:"size_bytes"`
			MediaType string `json:"media_type"`
		} `json:"artifact"`
	} `json:"result"`
	Failure *struct {
		AgentID string `json:"agent_id"`
		Code    string `json:"code"`
		Message string `json:"message"`
	} `json:"failure"`
}

func newKey() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	return "cli-" + hex.EncodeToString(b)
}

func (c *client) createSwarm(ctx context.Context, goal, template, fixture, key string) (swarm, error) {
	body := map[string]any{"goal": goal, "template": template, "inputs": map[string]string{"fixture": fixture}}
	var s swarm
	_, err := c.do(ctx, http.MethodPost, "/v1/swarms", body, map[string]string{"Idempotency-Key": key}, &s)
	return s, err
}

func (c *client) create(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("create", flag.ExitOnError)
	goal := fs.String("goal", "", "swarm goal (required)")
	template := fs.String("template", "scripted-single", "swarm template")
	fixture := fs.String("fixture", "", "scripted fixture (template default if empty)")
	key := fs.String("idempotency-key", "", "Idempotency-Key (random if empty)")
	fs.Parse(args)
	if *goal == "" {
		return errors.New("--goal is required")
	}
	if *key == "" {
		*key = newKey()
	}
	s, err := c.createSwarm(ctx, *goal, *template, *fixture, *key)
	if err != nil {
		return err
	}
	fmt.Fprintln(c.out, s.ID)
	return nil
}

func (c *client) demo(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("demo", flag.ExitOnError)
	fixture := fs.String("fixture", "scripted-single", "scripted fixture")
	goal := fs.String("goal", "Analyze two sample documents and synthesize findings", "swarm goal")
	fs.Parse(args)
	s, err := c.createSwarm(ctx, *goal, "scripted-single", *fixture, newKey())
	if err != nil {
		return err
	}
	fmt.Fprintf(c.out, "created swarm %s (root agent %s)\n\n", s.ID, s.RootAgentID)
	status, err := c.stream(ctx, s.ID, 0, false)
	if err != nil {
		return err
	}
	fmt.Fprintln(c.out)
	if err := c.inspect(ctx, []string{s.ID}); err != nil {
		return err
	}
	if status != "swarm.completed" {
		return fmt.Errorf("swarm ended with %s", status)
	}
	return nil
}

func (c *client) list(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("list", flag.ExitOnError)
	asJSON := fs.Bool("json", false, "print JSON")
	fs.Parse(args)
	var res struct {
		Swarms []swarm `json:"swarms"`
	}
	if _, err := c.do(ctx, http.MethodGet, "/v1/swarms?limit=100", nil, nil, &res); err != nil {
		return err
	}
	if *asJSON {
		return json.NewEncoder(c.out).Encode(res)
	}
	tw := tabwriter.NewWriter(c.out, 0, 2, 2, ' ', 0)
	fmt.Fprintln(tw, "ID\tSTATUS\tTEMPLATE\tCREATED\tGOAL")
	for _, s := range res.Swarms {
		goal := s.Goal
		if len(goal) > 50 {
			goal = goal[:47] + "..."
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\n", s.ID, s.Status, s.Template, s.CreatedAt.Local().Format(time.DateTime), goal)
	}
	return tw.Flush()
}

type event struct {
	Seq        int64           `json:"seq"`
	Type       string          `json:"type"`
	Payload    json.RawMessage `json:"payload"`
	OccurredAt time.Time       `json:"occurred_at"`
}

func (c *client) inspect(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("inspect", flag.ExitOnError)
	asJSON := fs.Bool("json", false, "print JSON")
	pos := parse(fs, args)
	if len(pos) != 1 {
		return errors.New("usage: ong inspect SWARM_ID [--json]")
	}
	id := pos[0]
	var s swarm
	var raw json.RawMessage
	if _, err := c.do(ctx, http.MethodGet, "/v1/swarms/"+id, nil, nil, &raw); err != nil {
		return err
	}
	if err := json.Unmarshal(raw, &s); err != nil {
		return err
	}
	var agents struct {
		Agents []json.RawMessage `json:"agents"`
	}
	if _, err := c.do(ctx, http.MethodGet, "/v1/swarms/"+id+"/agents", nil, nil, &agents); err != nil {
		return err
	}
	journals := map[string][]event{}
	type agentHead struct {
		ID     string `json:"id"`
		Role   string `json:"role"`
		Status string `json:"status"`
		Steps  int    `json:"steps"`
	}
	heads := make([]agentHead, len(agents.Agents))
	for i, a := range agents.Agents {
		json.Unmarshal(a, &heads[i])
		var after int64
		for {
			var page struct {
				Events    []event `json:"events"`
				NextAfter *int64  `json:"next_after"`
			}
			if _, err := c.do(ctx, http.MethodGet, fmt.Sprintf("/v1/agents/%s/events?after=%d&limit=500", heads[i].ID, after), nil, nil, &page); err != nil {
				return err
			}
			journals[heads[i].ID] = append(journals[heads[i].ID], page.Events...)
			if page.NextAfter == nil {
				break
			}
			after = *page.NextAfter
		}
	}
	if *asJSON {
		return json.NewEncoder(c.out).Encode(map[string]any{"swarm": raw, "agents": agents.Agents, "journals": journals})
	}
	fmt.Fprintf(c.out, "swarm    %s\nstatus   %s\ngoal     %s\ntemplate %s  inputs %s\n", s.ID, s.Status, s.Goal, s.Template, s.Inputs)
	if r := s.Result; r != nil {
		fmt.Fprintf(c.out, "result   %s\n         artifact %s  %s  %d bytes  sha256:%s\n", r.Summary, r.Artifact.ID, r.Artifact.MediaType, r.Artifact.SizeBytes, r.Artifact.SHA256)
	}
	if f := s.Failure; f != nil {
		fmt.Fprintf(c.out, "failure  %s: %s\n", f.Code, f.Message)
	}
	for _, h := range heads {
		fmt.Fprintf(c.out, "\nagent %s  role=%s  status=%s  steps=%d\n", h.ID, h.Role, h.Status, h.Steps)
		for _, e := range journals[h.ID] {
			fmt.Fprintf(c.out, "  %3d  %-22s %s\n", e.Seq, e.Type, compact(e.Payload))
		}
	}
	return nil
}

func compact(raw json.RawMessage) string {
	var b bytes.Buffer
	if json.Compact(&b, raw) != nil {
		return string(raw)
	}
	s := b.String()
	if len(s) > 160 {
		s = s[:157] + "..."
	}
	return s
}

func (c *client) events(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("events", flag.ExitOnError)
	after := fs.Int64("after", 0, "resume after this cursor")
	follow := fs.Bool("follow", false, "keep streaming after the swarm finishes")
	pos := parse(fs, args)
	if len(pos) != 1 {
		return errors.New("usage: ong events SWARM_ID [--after N] [--follow]")
	}
	_, err := c.stream(ctx, pos[0], *after, *follow)
	return err
}

// stream prints SSE events until a terminal swarm event (unless follow). It
// reconnects with Last-Event-ID when the connection drops.
func (c *client) stream(ctx context.Context, id string, after int64, follow bool) (string, error) {
	sseClient := &http.Client{} // no overall timeout for a stream
	failures := 0
	for {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.base+"/v1/swarms/"+id+"/events", nil)
		if err != nil {
			return "", err
		}
		req.Header.Set("Accept", "text/event-stream")
		req.Header.Set("Last-Event-ID", fmt.Sprint(after))
		resp, err := sseClient.Do(req)
		if err == nil && resp.StatusCode != http.StatusOK {
			resp.Body.Close()
			return "", fmt.Errorf("events: server returned %s", resp.Status)
		}
		if err == nil {
			failures = 0
			terminal, last, serr := c.readSSE(resp.Body, after, follow)
			resp.Body.Close()
			after = last
			if terminal != "" {
				return terminal, nil
			}
			err = serr
		}
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		failures++
		if failures > 5 {
			return "", fmt.Errorf("events: giving up after repeated failures: %v", err)
		}
		fmt.Fprintf(os.Stderr, "ong: stream interrupted (%v); reconnecting after cursor %d\n", err, after)
		time.Sleep(time.Duration(failures) * 500 * time.Millisecond)
	}
}

func (c *client) readSSE(body io.Reader, after int64, follow bool) (string, int64, error) {
	sc := bufio.NewScanner(body)
	sc.Buffer(make([]byte, 0, 64<<10), 1<<20)
	var id int64
	var typ, data string
	for sc.Scan() {
		line := sc.Text()
		switch {
		case strings.HasPrefix(line, "id: "):
			fmt.Sscan(line[4:], &id)
		case strings.HasPrefix(line, "event: "):
			typ = line[7:]
		case strings.HasPrefix(line, "data: "):
			data = line[6:]
		case line == "" && typ != "":
			var p struct {
				AgentID string `json:"agent_id"`
				Status  string `json:"status"`
			}
			json.Unmarshal([]byte(data), &p)
			who := p.AgentID
			if who == "" {
				who = "swarm"
			}
			fmt.Fprintf(c.out, "[%3d] %-22s %-38s %s\n", id, typ, who, p.Status)
			after = id
			if !follow && (typ == "swarm.completed" || typ == "swarm.failed") {
				return typ, after, nil
			}
			typ, data = "", ""
		}
	}
	if err := sc.Err(); err != nil {
		return "", after, err
	}
	return "", after, io.ErrUnexpectedEOF
}

func migrate(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("migrate", flag.ExitOnError)
	url := fs.String("database-url", os.Getenv("ONG_DATABASE_URL"), "database URL")
	fs.Parse(args)
	if *url == "" {
		return errors.New("--database-url or ONG_DATABASE_URL is required")
	}
	pool, err := postgres.Open(ctx, *url, 2)
	if err != nil {
		return err
	}
	defer pool.Close()
	applied, err := postgres.Migrate(ctx, pool)
	if err != nil {
		return err
	}
	v, err := postgres.SchemaVersion(ctx, pool)
	if err != nil {
		return err
	}
	fmt.Printf("applied %d migration(s) %v; schema version %d\n", len(applied), applied, v)
	return nil
}
