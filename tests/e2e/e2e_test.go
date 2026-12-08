// Package e2e builds the real binaries and runs the M1 acceptance flow:
// migrate, start ong-server, run "ong demo", stop the server with SIGTERM,
// start it again and retrieve the result with "ong inspect".
package e2e

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/phucledien/ong/internal/testutil/pgtest"
)

func build(t *testing.T, tags ...string) string {
	t.Helper()
	dir := t.TempDir()
	args := []string{"build"}
	if len(tags) > 0 {
		args = append(args, "-tags", strings.Join(tags, ","))
	}
	cmd := exec.Command("go", append(args, "-o", dir+string(os.PathSeparator), "../../cmd/...")...)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("build: %v\n%s", err, out)
	}
	return dir
}

func freeAddr(t *testing.T) string {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	return l.Addr().String()
}

type server struct {
	cmd *exec.Cmd
	log *syncBuffer
}

// syncBuffer is a bytes.Buffer safe for the process's output goroutines.
type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}
func (s *syncBuffer) String() string { s.mu.Lock(); defer s.mu.Unlock(); return s.b.String() }

func start(t *testing.T, bin string, env []string, addr string, args ...string) *server {
	t.Helper()
	s := &server{cmd: exec.Command(filepath.Join(bin, "ong-server"), args...), log: &syncBuffer{}}
	s.cmd.Env = env
	s.cmd.Stdout, s.cmd.Stderr = s.log, s.log
	if err := s.cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.cmd.Process.Kill(); s.cmd.Wait() })
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		if resp, err := http.Get("http://" + addr + "/readyz"); err == nil {
			resp.Body.Close()
			if resp.StatusCode == 200 {
				return s
			}
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("server not ready:\n%s", s.log)
	return nil
}

func (s *server) stop(t *testing.T) {
	t.Helper()
	if err := s.cmd.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- s.cmd.Wait() }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("server exited with %v:\n%s", err, s.log)
		}
	case <-time.After(20 * time.Second):
		t.Fatalf("server did not stop:\n%s", s.log)
	}
	if !strings.Contains(s.log.String(), "stopped") {
		t.Fatalf("no clean shutdown log:\n%s", s.log)
	}
}

func run(t *testing.T, env []string, bin string, args ...string) string {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, filepath.Join(bin, "ong"), args...)
	cmd.Env = env
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("ong %v: %v\n%s", args, err, out)
	}
	return string(out)
}

func TestServerRestartPreservesResult(t *testing.T) {
	_, dbURL := pgtest.Schema(t)
	bin := build(t)
	addr := freeAddr(t)
	env := append(os.Environ(),
		"ONG_DATABASE_URL="+dbURL,
		"ONG_HTTP_ADDR="+addr,
		"ONG_ARTIFACT_DIR="+t.TempDir(),
		"ONG_SERVER=http://"+addr,
		"ONG_LOG_LEVEL=info",
	)
	t.Log(run(t, env, bin, "migrate"))

	srv := start(t, bin, env, addr)
	demo := run(t, env, bin, "demo", "--fixture", "scripted-single")
	t.Logf("ong demo output:\n%s", demo)
	m := regexp.MustCompile(`created swarm (sw_[0-9a-f]{32})`).FindStringSubmatch(demo)
	if m == nil || !strings.Contains(demo, "swarm.completed") || !strings.Contains(demo, "status   completed") {
		t.Fatalf("demo did not complete:\n%s", demo)
	}
	id := m[1]
	srv.stop(t)
	t.Logf("first server log:\n%s", srv.log)

	// After a full restart, the result is still there, from PostgreSQL and the artifact store.
	srv = start(t, bin, env, addr)
	var out struct {
		Swarm struct {
			Status string `json:"status"`
			Result struct {
				Summary  string `json:"summary"`
				Artifact struct {
					ID     string `json:"id"`
					SHA256 string `json:"sha256"`
				} `json:"artifact"`
			} `json:"result"`
		} `json:"swarm"`
		Journals map[string][]json.RawMessage `json:"journals"`
	}
	raw := run(t, env, bin, "inspect", id, "--json")
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		t.Fatalf("inspect json: %v\n%s", err, raw)
	}
	if out.Swarm.Status != "completed" || out.Swarm.Result.Artifact.ID == "" || out.Swarm.Result.Artifact.SHA256 == "" {
		t.Fatalf("after restart: %+v", out.Swarm)
	}
	for agentID, j := range out.Journals {
		if len(j) != 13 {
			t.Fatalf("agent %s journal has %d events", agentID, len(j))
		}
	}
	human := run(t, env, bin, "inspect", id)
	t.Logf("ong inspect after restart:\n%s", human)
	if list := run(t, env, bin, "list"); !strings.Contains(list, id) {
		t.Fatalf("list misses %s:\n%s", id, list)
	}
	srv.stop(t)
	fmt.Fprintln(os.Stderr, "e2e: result", out.Swarm.Result.Artifact.ID, "survived restart")
}
