package e2e

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
)

// resumeAfterReconcile is the operator's half of TestKillAfterRemoteWrite:
// they check the remote, see the write happened, record that as the outcome
// and resume. The agent continues from there and completes; the remote still
// has exactly one write, and the unknown receipt is kept next to the
// reconciliation.
func resumeAfterReconcile(t *testing.T, k *killRig, s *server, swarmID string) {
	t.Helper()
	agentID := k.query(`SELECT id FROM agents WHERE swarm_id = $1`, swarmID)
	effectID := k.query(`SELECT id FROM effect_intents WHERE swarm_id = $1 AND status = 'unknown'`, swarmID)
	post := func(body string) (int, string) {
		resp, err := http.Post("http://"+k.addr+"/v1/agents/"+agentID+"/resume", "application/json", strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		raw, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(raw)
	}
	if code, raw := post(`{"effect_id":"` + effectID + `","outcome":"unknown"}`); code != http.StatusBadRequest {
		t.Fatalf("unknown outcome accepted: %d %s", code, raw)
	}
	body, _ := json.Marshal(map[string]any{"effect_id": effectID, "outcome": "succeeded",
		"result": map[string]int{"write": 1}, "note": "remote log shows write 1"})
	if code, raw := post(string(body)); code != http.StatusOK || !strings.Contains(raw, `"status":"ready"`) {
		t.Fatalf("resume: %d %s", code, raw)
	}
	if code, raw := post(string(body)); code != http.StatusConflict {
		t.Fatalf("second resume: %d %s", code, raw)
	}
	k.waitFor(s, "completed", swarmStatus, swarmID)
	if n := k.remote.count(); n != 1 {
		t.Fatalf("remote writes = %d after resume, want 1", n)
	}
	if got := k.query(`SELECT string_agg(source || ':' || outcome, ',' ORDER BY created_at) FROM effect_receipts WHERE effect_id = $1`, effectID); got != "dispatch:unknown,reconciliation:succeeded" {
		t.Fatalf("receipts for the reconciled effect: %s", got)
	}
}
