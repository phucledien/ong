package runtime

// These tests drive single handlers against a real PostgreSQL to pin down
// dispatch-time behaviour that the end-to-end flow never reaches.

import (
	"context"
	"io/fs"
	"log/slog"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/phucledien/ong/internal/adapters/artifactfs"
	"github.com/phucledien/ong/internal/adapters/model/scripted"
	"github.com/phucledien/ong/internal/adapters/postgres"
	"github.com/phucledien/ong/internal/adapters/tools"
	"github.com/phucledien/ong/internal/app/commands"
	"github.com/phucledien/ong/internal/app/ports"
	"github.com/phucledien/ong/internal/domain/agent"
	"github.com/phucledien/ong/internal/domain/policy"
	"github.com/phucledien/ong/internal/ids"
	"github.com/phucledien/ong/internal/testutil/pgtest"
)

type rig struct {
	t      *testing.T
	store  *postgres.Store
	w      *Worker
	artDir string
	swarm  ports.SwarmRecord
}

func newRig(t *testing.T) *rig {
	pool, _ := pgtest.Schema(t)
	dir := t.TempDir()
	arts, _ := artifactfs.New(dir)
	provider, err := scripted.New()
	if err != nil {
		t.Fatal(err)
	}
	reg, _ := tools.NewRegistry(tools.TextTransform{Artifacts: arts})
	store := postgres.New(pool)
	gen, clock := ids.Generator{}, ids.SystemClock{}
	tpl := map[string]commands.Template{"scripted-single": {Name: "scripted-single", Role: "worker", Provider: "scripted",
		Model: "scripted-v1", DefaultFixture: "scripted-single", Grants: []string{"text.transform"}}}
	create := &commands.CreateSwarm{Store: store, Clock: clock, IDs: gen, Templates: tpl, Fixtures: provider, Defaults: policy.DefaultSwarmLimits()}
	res, err := create.Execute(context.Background(), "local", "", commands.CreateSwarmRequest{Goal: "hello", Template: "scripted-single"})
	if err != nil {
		t.Fatal(err)
	}
	w := &Worker{Store: store, Clock: clock, IDs: gen, Model: provider, Tools: reg, Artifacts: arts,
		Log: slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelError})),
		Cfg: Config{WorkerID: "w1", PollInterval: 10 * time.Millisecond, LeaseDuration: time.Minute, EffectTimeout: 5 * time.Second, MaxToolOutputBytes: 1 << 18}}
	return &rig{t: t, store: store, w: w, artDir: dir, swarm: res.Swarm}
}

func (r *rig) claim(kind ports.WorkKind) ports.Lease {
	r.t.Helper()
	ls, err := r.store.ClaimWork(context.Background(), ports.ClaimRequest{Kinds: []ports.WorkKind{kind}, Owner: "w1", Limit: 1, LeaseDuration: time.Minute})
	if err != nil || len(ls) != 1 {
		r.t.Fatalf("claim %s: %v %v", kind, ls, err)
	}
	return ls[0]
}

func (r *rig) step() {
	r.t.Helper()
	if err := r.w.handleStep(context.Background(), r.claim(ports.WorkAgentStep)); err != nil {
		r.t.Fatal(err)
	}
}

func (r *rig) effect(kind ports.WorkKind) error {
	return r.w.handleEffect(context.Background(), r.claim(kind))
}

func (r *rig) count(sql string, args ...any) int {
	var n int
	if err := r.store.Pool().QueryRow(context.Background(), sql, args...).Scan(&n); err != nil {
		r.t.Fatal(err)
	}
	return n
}

// An effect already marked dispatch_started may have reached the provider.
// A re-claim must refuse it: no new attempt, no receipt, no agent change.
func TestUncertainDispatchIsNotRetried(t *testing.T) {
	r := newRig(t)
	r.step() // -> waiting_model, model effect pending
	if _, err := r.store.Pool().Exec(context.Background(), `UPDATE effect_intents SET status = 'dispatch_started'`); err != nil {
		t.Fatal(err)
	}
	err := r.effect(ports.WorkModelInvoke)
	if err == nil || !strings.Contains(err.Error(), "reconciliation") {
		t.Fatalf("err = %v", err)
	}
	if n := r.count(`SELECT count(*) FROM effect_attempts`); n != 0 {
		t.Fatalf("%d attempts", n)
	}
	if n := r.count(`SELECT count(*) FROM effect_receipts`); n != 0 {
		t.Fatalf("%d receipts", n)
	}
	st, _ := r.store.Agent(context.Background(), r.swarm.RootAgentID)
	if st.Status != agent.StatusWaitingModel {
		t.Fatalf("agent %s", st.Status)
	}
}

// Grants are checked again at dispatch: if the persisted grant is gone, the
// tool never runs and the receipt says policy_denied.
func TestDispatchRechecksGrants(t *testing.T) {
	r := newRig(t)
	ctx := context.Background()
	r.step()
	if err := r.effect(ports.WorkModelInvoke); err != nil { // scripted: tool_call text.transform
		t.Fatal(err)
	}
	r.step() // -> waiting_tool, tool effect pending
	if _, err := r.store.Pool().Exec(ctx, `UPDATE agents SET state = jsonb_set(state, '{grants}', '[]'::jsonb) WHERE id = $1`, r.swarm.RootAgentID); err != nil {
		t.Fatal(err)
	}
	if err := r.effect(ports.WorkToolInvoke); err != nil {
		t.Fatal(err)
	}
	if n := r.count(`SELECT count(*) FROM effect_receipts WHERE outcome = 'definitely_failed' AND error_code = 'policy_denied'`); n != 1 {
		t.Fatalf("policy_denied receipts = %d", n)
	}
	blobs := 0
	fs.WalkDir(os.DirFS(r.artDir), "objects", func(_ string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			blobs++
		}
		return nil
	})
	if blobs != 0 || r.count(`SELECT count(*) FROM artifacts`) != 0 {
		t.Fatal("denied tool produced an artifact")
	}
	r.step()
	st, _ := r.store.Agent(ctx, r.swarm.RootAgentID)
	if st.Status != agent.StatusFailed || *st.FailureCode != agent.FailToolFailed {
		t.Fatalf("agent %s %v", st.Status, st.FailureCode)
	}
}
