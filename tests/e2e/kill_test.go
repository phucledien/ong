package e2e

// Process-kill tests (§20.1). They build ong-server with -tags faultinject,
// which adds ONG_FAULT_KILL_AT (SIGKILL at a named protocol barrier) and a
// non-idempotent tool, test.remote_append, that writes to a fake remote
// service run by this test process. The remote outlives the killed server, so
// it is the witness for duplicate writes. No sleeps decide the sequence: the
// server kills itself at the barrier and the test waits for exit and state.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/phucledien/ong/internal/testutil/pgtest"
)

// remote is the fake external service: every POST appends one record.
type remote struct {
	mu     sync.Mutex
	writes []string
	srv    *httptest.Server
}

func newRemote(t *testing.T) *remote {
	r := &remote{}
	r.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		body, _ := io.ReadAll(req.Body)
		r.mu.Lock()
		r.writes = append(r.writes, string(body))
		n := len(r.writes)
		r.mu.Unlock()
		fmt.Fprintf(w, `{"write":%d}`, n)
	}))
	t.Cleanup(r.srv.Close)
	return r
}

func (r *remote) count() int { r.mu.Lock(); defer r.mu.Unlock(); return len(r.writes) }

type killRig struct {
	t      *testing.T
	bin    string
	env    []string
	addr   string
	config string
	pool   *pgxpool.Pool
	remote *remote
}

func newKillRig(t *testing.T) *killRig {
	pool, dbURL := pgtest.Schema(t)
	addr := freeAddr(t)
	rem := newRemote(t)
	cfg := filepath.Join(t.TempDir(), "config.yaml")
	// Short leases so recovery happens within the test; heartbeat and reaper
	// scaled to match.
	if err := os.WriteFile(cfg, []byte(`runtime:
  poll_interval: 20ms
  lease_duration: 2s
  heartbeat_interval: 500ms
  reaper_interval: 100ms
  effect_timeout: 5s
  shutdown_grace: 1s
  retry_base_delay: 50ms
  retry_max_delay: 200ms
`), 0o600); err != nil {
		t.Fatal(err)
	}
	return &killRig{t: t, bin: build(t, "faultinject"), addr: addr, config: cfg, pool: pool, remote: rem,
		env: append(os.Environ(), "ONG_DATABASE_URL="+dbURL, "ONG_HTTP_ADDR="+addr, "ONG_ARTIFACT_DIR="+t.TempDir(),
			"ONG_FAULT_REMOTE_URL="+rem.srv.URL, "ONG_LOG_LEVEL=info")}
}

func (k *killRig) start(killAt string) *server {
	env := k.env
	if killAt != "" {
		env = append(slicesClone(env), "ONG_FAULT_KILL_AT="+killAt)
	}
	return start(k.t, k.bin, env, k.addr, "--config", k.config)
}

func slicesClone(s []string) []string { return append([]string(nil), s...) }

func (k *killRig) createSwarm() string {
	k.t.Helper()
	body := `{"goal":"kill test","template":"fault-remote-append"}`
	resp, err := http.Post("http://"+k.addr+"/v1/swarms", "application/json", strings.NewReader(body))
	if err != nil {
		k.t.Fatal(err)
	}
	defer resp.Body.Close()
	var out struct {
		ID string `json:"id"`
	}
	raw, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusCreated || json.Unmarshal(raw, &out) != nil || out.ID == "" {
		k.t.Fatalf("create: %d %s", resp.StatusCode, raw)
	}
	return out.ID
}

// waitKilled waits for the server to die by SIGKILL at its barrier.
func (k *killRig) waitKilled(s *server, point string) {
	k.t.Helper()
	done := make(chan error, 1)
	go func() { done <- s.cmd.Wait() }()
	select {
	case err := <-done:
		var ee *exec.ExitError
		if !errors.As(err, &ee) {
			k.t.Fatalf("server exited without a signal (%v):\n%s", err, s.log)
		}
		ws, ok := ee.Sys().(syscall.WaitStatus)
		if !ok || !ws.Signaled() || ws.Signal() != syscall.SIGKILL {
			k.t.Fatalf("server exit %v, want SIGKILL:\n%s", err, s.log)
		}
		if !strings.Contains(s.log.String(), "faultinject: SIGKILL at "+point) {
			k.t.Fatalf("killed, but not at %s:\n%s", point, s.log)
		}
	case <-time.After(30 * time.Second):
		k.t.Fatalf("server never reached %s:\n%s", point, s.log)
	}
}

func (k *killRig) query(sql string, args ...any) string {
	k.t.Helper()
	var v any
	if err := k.pool.QueryRow(context.Background(), sql, args...).Scan(&v); err != nil {
		k.t.Fatalf("%s: %v", sql, err)
	}
	return fmt.Sprint(v)
}

// waitFor polls the database until sql returns want.
func (k *killRig) waitFor(s *server, want, sql string, args ...any) {
	k.t.Helper()
	deadline := time.Now().Add(30 * time.Second)
	got := ""
	for time.Now().Before(deadline) {
		if got = k.query(sql, args...); got == want {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	k.t.Fatalf("%s = %q, want %q\nserver log:\n%s", sql, got, want, s.log)
}

const (
	toolEffectStatus = `SELECT coalesce(max(status), 'none') FROM effect_intents WHERE swarm_id = $1 AND kind = 'tool.invoke' AND request->>'tool' = 'test.remote_append'`
	swarmStatus      = `SELECT status FROM swarms WHERE id = $1`
	maxAttempts      = `SELECT coalesce(max(n), 0) FROM (SELECT count(*) AS n FROM effect_attempts a JOIN effect_intents e ON e.id = a.effect_id WHERE e.swarm_id = $1 GROUP BY a.effect_id) c`
)

// Kill after the work item is claimed but before the dispatch marker: the
// effect is still pending, so the restarted server invokes it normally, once.
func TestKillBeforeEffectDispatch(t *testing.T) {
	k := newKillRig(t)
	const point = "effect.before_marker:tool.invoke"
	s := k.start(point)
	id := k.createSwarm()
	k.waitKilled(s, point)
	if got := k.query(toolEffectStatus, id); got != "pending" {
		t.Fatalf("tool effect %s after kill", got)
	}
	if n := k.remote.count(); n != 0 {
		t.Fatalf("remote saw %d writes before dispatch", n)
	}
	s = k.start("")
	k.waitFor(s, "completed", swarmStatus, id)
	if n := k.remote.count(); n != 1 {
		t.Fatalf("remote writes = %d, want 1", n)
	}
	if got := k.query(maxAttempts, id); got != "1" {
		t.Fatalf("max attempts per effect = %s", got)
	}
	s.stop(t)
}

// Kill after the remote recorded the write but before the receipt commit.
// The restarted server must not repeat the non-idempotent write: the effect
// becomes unknown and the agent pauses for reconciliation.
func TestKillAfterRemoteWrite(t *testing.T) {
	k := newKillRig(t)
	const point = "effect.before_receipt:tool.invoke"
	s := k.start(point)
	id := k.createSwarm()
	k.waitKilled(s, point)
	if n := k.remote.count(); n != 1 {
		t.Fatalf("remote writes = %d before restart", n)
	}
	if got := k.query(toolEffectStatus, id); got != "dispatch_started" {
		t.Fatalf("tool effect %s after kill", got)
	}
	s = k.start("")
	k.waitFor(s, "unknown", toolEffectStatus, id)
	k.waitFor(s, "paused", `SELECT status FROM agents WHERE swarm_id = $1`, id)
	if n := k.remote.count(); n != 1 {
		t.Fatalf("remote writes = %d after restart, want 1 (no blind retry)", n)
	}
	if got := k.query(`SELECT count(*) FROM effect_receipts r JOIN effect_intents e ON e.id = r.effect_id
		WHERE e.swarm_id = $1 AND r.outcome = 'unknown' AND r.error_code = 'uncertain_dispatch'`, id); got != "1" {
		t.Fatalf("unknown receipts = %s", got)
	}
	resumeAfterReconcile(t, k, s, id)
	s.stop(t)
}

// Kill right after the receipt transaction commits. The restarted server
// continues from the receipt and never invokes the effect again.
func TestKillAfterReceiptCommit(t *testing.T) {
	k := newKillRig(t)
	const point = "effect.after_receipt:tool.invoke"
	s := k.start(point)
	id := k.createSwarm()
	k.waitKilled(s, point)
	if got := k.query(toolEffectStatus, id); got != "succeeded" {
		t.Fatalf("tool effect %s after kill", got)
	}
	s = k.start("")
	k.waitFor(s, "completed", swarmStatus, id)
	if n := k.remote.count(); n != 1 {
		t.Fatalf("remote writes = %d, want 1", n)
	}
	if got := k.query(maxAttempts, id); got != "1" {
		t.Fatalf("max attempts per effect = %s", got)
	}
	s.stop(t)
}

// The default build carries none of the fault-injection code.
func TestDefaultBinaryHasNoFaultHooks(t *testing.T) {
	for _, tc := range []struct {
		tags []string
		want bool
	}{{nil, false}, {[]string{"faultinject"}, true}} {
		raw, err := os.ReadFile(filepath.Join(build(t, tc.tags...), "ong-server"))
		if err != nil {
			t.Fatal(err)
		}
		for _, marker := range []string{"ONG_FAULT_KILL_AT", "test.remote_append"} {
			if got := bytes.Contains(raw, []byte(marker)); got != tc.want {
				t.Fatalf("tags %v: binary contains %q = %v", tc.tags, marker, got)
			}
		}
	}
}
