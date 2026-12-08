package integration

import (
	"crypto/sha256"
	"encoding/hex"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/phucledien/ong/internal/transport/httpapi"
)

func tokenEntry(owner, token string) string {
	sum := sha256.Sum256([]byte(token))
	return owner + ":" + hex.EncodeToString(sum[:])
}

func get(t *testing.T, url, token string) (*http.Response, []byte) {
	t.Helper()
	req, _ := http.NewRequest(http.MethodGet, url, nil)
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	return resp, raw
}

// TestArtifactIsolation: tokens resolve owners; another owner's swarm and
// artifact are 404; path tricks never reach the filesystem; a corrupted
// blob is refused before any byte is sent.
func TestArtifactIsolation(t *testing.T) {
	e := newEnv(t)
	alice, bob := strings.Repeat("a1", 16), strings.Repeat("b2", 16)
	auth, err := httpapi.ParseTokens(tokenEntry("alice", alice) + "," + tokenEntry("bob", bob))
	if err != nil {
		t.Fatal(err)
	}
	ts := e.apiWith("unused", auth)
	resp, body := call(t, http.MethodPost, ts.URL+"/v1/swarms", `{"goal":"secret plans","template":"scripted-single"}`,
		map[string]string{"Authorization": "Bearer " + alice})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create: %d %v", resp.StatusCode, body)
	}
	id := body["id"].(string)
	e.startWorker()
	e.waitCount(1, `SELECT count(*) FROM swarms WHERE id = $1 AND status = 'completed' AND owner_id = 'alice'`, id)
	var artifactID string
	if err := e.pool.QueryRow(t.Context(), `SELECT id FROM artifacts WHERE swarm_id = $1`, id).Scan(&artifactID); err != nil {
		t.Fatal(err)
	}

	for name, tok := range map[string]string{"none": "", "wrong": strings.Repeat("c3", 16), "short": "abc"} {
		if r, _ := get(t, ts.URL+"/v1/swarms", tok); r.StatusCode != http.StatusUnauthorized || r.Header.Get("WWW-Authenticate") == "" {
			t.Fatalf("%s token: %d", name, r.StatusCode)
		}
	}
	if r, _ := get(t, ts.URL+"/healthz", ""); r.StatusCode != http.StatusOK {
		t.Fatal("healthz needs no token")
	}

	for _, path := range []string{"/v1/swarms/" + id, "/v1/swarms/" + id + "/agents", "/v1/artifacts/" + artifactID} {
		if r, _ := get(t, ts.URL+path, bob); r.StatusCode != http.StatusNotFound {
			t.Fatalf("bob GET %s: %d", path, r.StatusCode)
		}
	}
	if r, raw := get(t, ts.URL+"/v1/swarms", bob); r.StatusCode != http.StatusOK || strings.Contains(string(raw), id) {
		t.Fatalf("bob's list shows alice's swarm: %s", raw)
	}
	if r, _ := call(t, http.MethodPost, ts.URL+"/v1/swarms/"+id+"/cancel", `{}`, map[string]string{"Authorization": "Bearer " + bob}); r.StatusCode != http.StatusNotFound {
		t.Fatalf("bob cancel: %d", r.StatusCode)
	}

	r, raw := get(t, ts.URL+"/v1/artifacts/"+artifactID, alice)
	if r.StatusCode != http.StatusOK || strings.TrimSpace(string(raw)) == "" {
		t.Fatalf("alice download: %d", r.StatusCode)
	}
	sum := sha256.Sum256(raw)
	if r.Header.Get("Digest") != "sha-256="+hex.EncodeToString(sum[:]) ||
		r.Header.Get("X-Content-Type-Options") != "nosniff" ||
		!strings.HasPrefix(r.Header.Get("Content-Disposition"), "attachment;") {
		t.Fatalf("download headers: %v", r.Header)
	}
	if !strings.Contains(string(raw), "SECRET PLANS") {
		t.Fatalf("content: %q", raw)
	}

	for _, p := range []string{"../../etc/passwd", "..%2F..%2Fetc%2Fpasswd", "%2e%2e%2fobjects", "objects/" + hex.EncodeToString(sum[:])} {
		r, raw := get(t, ts.URL+"/v1/artifacts/"+p, alice)
		if r.StatusCode == http.StatusOK || strings.Contains(string(raw), "root:") {
			t.Fatalf("path %q: %d", p, r.StatusCode)
		}
	}

	// Corrupt the stored blob: the server refuses to serve it.
	var blob string
	_ = filepath.WalkDir(e.artDir, func(p string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() && strings.Contains(p, "objects") {
			blob = p
		}
		return nil
	})
	if err := os.Chmod(blob, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(blob, []byte("tampered"), 0o600); err != nil {
		t.Fatal(err)
	}
	if r, raw := get(t, ts.URL+"/v1/artifacts/"+artifactID, alice); r.StatusCode != http.StatusInternalServerError || strings.Contains(string(raw), "tampered") {
		t.Fatalf("tampered blob served: %d %s", r.StatusCode, raw)
	}
}
