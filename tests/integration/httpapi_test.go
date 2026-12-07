package integration

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/phucledien/ong/internal/ids"
	"github.com/phucledien/ong/internal/transport/httpapi"
)

func (e *env) api(owner string) *httptest.Server { return e.apiWith(owner, nil) }

func (e *env) apiWith(owner string, auth *httpapi.Authenticator) *httptest.Server {
	srv := &httpapi.Server{Queries: e.store, Create: e.create, Control: e.control, IDs: ids.Generator{}, Owner: owner,
		Auth: auth, Artifacts: e.artifacts, MaxArtifactBytes: 1 << 20,
		Log:     slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelWarn})),
		SSEPoll: 20 * time.Millisecond, SSEHeartbeat: time.Second}
	ts := httptest.NewServer(srv.Handler())
	e.t.Cleanup(ts.Close)
	return ts
}

func call(t *testing.T, method, url, body string, headers map[string]string) (*http.Response, map[string]any) {
	t.Helper()
	req, _ := http.NewRequest(method, url, strings.NewReader(body))
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var out map[string]any
	raw, _ := io.ReadAll(resp.Body)
	_ = json.Unmarshal(raw, &out)
	return resp, out
}

type sseEvent struct {
	ID   int64
	Type string
	Data string
}

// readSSE reads events until stop returns true or the timeout passes.
func readSSE(t *testing.T, url, lastID string, stop func(sseEvent) bool) []sseEvent {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if lastID != "" {
		req.Header.Set("Last-Event-ID", lastID)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if ct := resp.Header.Get("Content-Type"); ct != "text/event-stream" {
		t.Fatalf("content type %q", ct)
	}
	var out []sseEvent
	var cur sseEvent
	sc := bufio.NewScanner(resp.Body)
	for sc.Scan() {
		line := sc.Text()
		switch {
		case strings.HasPrefix(line, "id: "):
			fmt.Sscan(line[4:], &cur.ID)
		case strings.HasPrefix(line, "event: "):
			cur.Type = line[7:]
		case strings.HasPrefix(line, "data: "):
			cur.Data = line[6:]
		case line == "" && cur.Type != "":
			out = append(out, cur)
			if stop(cur) {
				return out
			}
			cur = sseEvent{}
		}
	}
	t.Fatalf("stream ended early after %d events: %v", len(out), sc.Err())
	return nil
}

func TestHTTPAPI(t *testing.T) {
	e := newEnv(t)
	ts := e.api("local")
	body := `{"goal":"Analyze two sample documents and synthesize findings","template":"scripted-single","policy":{"max_agents":6,"max_depth":2,"max_total_steps":30,"max_cost_microusd":500000},"inputs":{"fixture":"scripted-single"}}`
	key := map[string]string{"Idempotency-Key": "k1"}

	for path, want := range map[string]int{"/healthz": 200, "/readyz": 200} {
		if resp, _ := call(t, "GET", ts.URL+path, "", nil); resp.StatusCode != want {
			t.Fatalf("%s = %d", path, resp.StatusCode)
		}
	}

	resp, sw := call(t, "POST", ts.URL+"/v1/swarms", body, key)
	if resp.StatusCode != 201 || sw["status"] != "running" || resp.Header.Get("X-Request-ID") == "" {
		t.Fatalf("create: %d %v", resp.StatusCode, sw)
	}
	id := sw["id"].(string)
	if p := sw["policy"].(map[string]any); p["max_total_steps"].(float64) != 30 || p["max_steps_per_agent"].(float64) != 20 {
		t.Fatalf("policy %v", p)
	}
	resp, again := call(t, "POST", ts.URL+"/v1/swarms", body, key)
	if resp.StatusCode != 200 || again["id"] != id || resp.Header.Get("Idempotent-Replayed") != "true" {
		t.Fatalf("replay: %d %v", resp.StatusCode, again)
	}
	resp, errBody := call(t, "POST", ts.URL+"/v1/swarms", strings.Replace(body, "two", "three", 1), key)
	if resp.StatusCode != 409 || errBody["error"].(map[string]any)["code"] != "idempotency_conflict" {
		t.Fatalf("conflict: %d %v", resp.StatusCode, errBody)
	}

	for name, bad := range map[string]struct {
		body, ct string
		code     int
	}{
		"unknown field":   {`{"goal":"x","template":"scripted-single","shell":"rm"}`, "application/json", 400},
		"bad json":        {`{"goal":`, "application/json", 400},
		"empty goal":      {`{"goal":" ","template":"scripted-single"}`, "application/json", 400},
		"bad template":    {`{"goal":"x","template":"nope"}`, "application/json", 400},
		"bad fixture":     {`{"goal":"x","template":"scripted-single","inputs":{"fixture":"../x"}}`, "application/json", 400},
		"bad policy":      {`{"goal":"x","template":"scripted-single","policy":{"max_agents":0}}`, "application/json", 400},
		"wrong mediatype": {`{"goal":"x","template":"scripted-single"}`, "text/plain", 415},
	} {
		req, _ := http.NewRequest("POST", ts.URL+"/v1/swarms", strings.NewReader(bad.body))
		req.Header.Set("Content-Type", bad.ct)
		r, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		r.Body.Close()
		if r.StatusCode != bad.code {
			t.Errorf("%s: status %d, want %d", name, r.StatusCode, bad.code)
		}
	}

	// Stream from the start while the worker runs; stop at swarm.completed.
	e.startWorker()
	all := readSSE(t, ts.URL+"/v1/swarms/"+id+"/events", "", func(ev sseEvent) bool { return ev.Type == "swarm.completed" })
	for i, ev := range all {
		if ev.ID != int64(i+1) {
			t.Fatalf("event %d has cursor %d", i, ev.ID)
		}
	}
	if len(all) != len(happyJournal)+2 {
		t.Fatalf("streamed %d events", len(all))
	}
	// Reconnect from a cursor: only later events arrive, none skipped.
	resumed := readSSE(t, ts.URL+"/v1/swarms/"+id+"/events", "5", func(ev sseEvent) bool { return ev.Type == "swarm.completed" })
	if resumed[0].ID != 6 || len(resumed) != len(all)-5 {
		t.Fatalf("resume from 5 gave first %d, %d events", resumed[0].ID, len(resumed))
	}

	_, got := call(t, "GET", ts.URL+"/v1/swarms/"+id, "", nil)
	res, ok := got["result"].(map[string]any)
	if got["status"] != "completed" || !ok || res["artifact"].(map[string]any)["size_bytes"].(float64) != float64(len(strings.ToUpper("Analyze two sample documents and synthesize findings"))) {
		t.Fatalf("swarm detail %v", got)
	}
	_, list := call(t, "GET", ts.URL+"/v1/swarms?limit=10", "", nil)
	if n := len(list["swarms"].([]any)); n != 1 {
		t.Fatalf("list has %d swarms", n)
	}
	_, agents := call(t, "GET", ts.URL+"/v1/swarms/"+id+"/agents", "", nil)
	agentID := agents["agents"].([]any)[0].(map[string]any)["id"].(string)

	// Journal pagination.
	_, page := call(t, "GET", ts.URL+"/v1/agents/"+agentID+"/events?limit=5", "", nil)
	if len(page["events"].([]any)) != 5 || page["next_after"].(float64) != 5 {
		t.Fatalf("page 1 %v", page)
	}
	_, page = call(t, "GET", ts.URL+"/v1/agents/"+agentID+"/events?after=5&limit=100", "", nil)
	if len(page["events"].([]any)) != len(happyJournal)-5 || page["next_after"] != nil {
		t.Fatalf("page 2 %v", page)
	}

	// Another owner sees nothing: every lookup is a 404, the list is empty.
	other := e.api("someone-else")
	for _, p := range []string{"/v1/swarms/" + id, "/v1/swarms/" + id + "/agents", "/v1/swarms/" + id + "/events", "/v1/agents/" + agentID + "/events"} {
		if r, _ := call(t, "GET", other.URL+p, "", nil); r.StatusCode != 404 {
			t.Errorf("other owner %s: %d", p, r.StatusCode)
		}
	}
	if _, l := call(t, "GET", other.URL+"/v1/swarms", "", nil); len(l["swarms"].([]any)) != 0 {
		t.Error("other owner lists swarms")
	}
	if r, _ := call(t, "GET", ts.URL+"/v1/swarms/sw_missing", "", nil); r.StatusCode != 404 {
		t.Errorf("missing swarm: %d", r.StatusCode)
	}
}
