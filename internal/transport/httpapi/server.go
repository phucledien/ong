// Package httpapi serves the JSON API and the server-sent event stream. It
// translates HTTP to application calls and holds no business logic.
package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strconv"
	"time"

	"github.com/phucledien/ong/internal/app/commands"
	"github.com/phucledien/ong/internal/app/ports"
	"github.com/phucledien/ong/internal/domain/agent"
)

// Queries are the read models the API serves. Every call is owner-scoped.
type Queries interface {
	Ready(ctx context.Context) error
	ListSwarms(ctx context.Context, owner, after string, limit int) ([]ports.SwarmRecord, error)
	GetSwarm(ctx context.Context, owner, id string) (ports.SwarmRecord, error)
	ListAgents(ctx context.Context, owner, swarmID string) ([]agent.State, error)
	OwnedAgent(ctx context.Context, owner, id string) (agent.State, error)
	AgentEvents(ctx context.Context, owner, agentID string, afterSeq int64, limit int) ([]ports.StoredEvent, error)
	SwarmEventsAfter(ctx context.Context, owner, swarmID string, after int64, limit int) ([]ports.SwarmEvent, error)
	Artifact(ctx context.Context, owner, id string) (ports.ArtifactRecord, error)
}

// Creator creates swarms.
type Creator interface {
	Execute(ctx context.Context, owner, idempotencyKey string, req commands.CreateSwarmRequest) (commands.Result, error)
}

// Controller cancels swarms and resumes paused agents.
type Controller interface {
	CancelSwarm(ctx context.Context, owner, swarmID, reason string) (ports.SwarmRecord, error)
	ResumeAgent(ctx context.Context, owner, agentID string, req commands.ResumeRequest) (agent.State, error)
}

// Server is the HTTP API.
type Server struct {
	Queries      Queries
	Create       Creator
	Control      Controller
	IDs          ports.IDGenerator
	Log          *slog.Logger
	SSEPoll      time.Duration
	SSEHeartbeat time.Duration
	// Done, when closed, ends open event streams so shutdown is not held
	// up by long-lived SSE connections.
	Done <-chan struct{}
	// Auth, when set, requires a bearer token on /v1/ and takes the owner
	// from it. When nil (no ONG_API_TOKENS), every request acts as Owner.
	Auth  *Authenticator
	Owner string
	// Artifacts serves artifact downloads.
	Artifacts ports.ArtifactStore
	// MaxArtifactBytes bounds a download, which is verified in memory.
	MaxArtifactBytes int64
}

// MaxBodyBytes bounds request bodies.
const MaxBodyBytes = 1 << 20

// Handler returns the routed handler with middleware.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", s.healthz)
	mux.HandleFunc("GET /readyz", s.readyz)
	mux.HandleFunc("POST /v1/swarms", s.createSwarm)
	mux.HandleFunc("GET /v1/swarms", s.listSwarms)
	mux.HandleFunc("GET /v1/swarms/{id}", s.getSwarm)
	mux.HandleFunc("GET /v1/swarms/{id}/agents", s.listAgents)
	mux.HandleFunc("GET /v1/swarms/{id}/events", s.streamEvents)
	mux.HandleFunc("POST /v1/swarms/{id}/cancel", s.cancelSwarm)
	mux.HandleFunc("GET /v1/agents/{id}/events", s.agentEvents)
	mux.HandleFunc("POST /v1/agents/{id}/resume", s.resumeAgent)
	mux.HandleFunc("GET /v1/artifacts/{id}", s.downloadArtifact)
	return s.middleware(s.authenticate(mux))
}

type ctxKey struct{}

func requestID(ctx context.Context) string { v, _ := ctx.Value(ctxKey{}).(string); return v }

func (s *Server) middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id := s.IDs.NewID("req")
		w.Header().Set("X-Request-ID", id)
		r = r.WithContext(context.WithValue(r.Context(), ctxKey{}, id))
		start := time.Now()
		defer func() {
			if rec := recover(); rec != nil {
				s.Log.Error("panic", "request_id", id, "panic", fmt.Sprint(rec))
				writeError(w, r, http.StatusInternalServerError, "internal", "internal error")
			}
		}()
		next.ServeHTTP(w, r)
		s.Log.Debug("request", "request_id", id, "method", r.Method, "path", r.URL.Path, "duration", time.Since(start))
	})
}

type errorBody struct {
	Code      string `json:"code"`
	Message   string `json:"message"`
	RequestID string `json:"request_id"`
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, r *http.Request, status int, code, msg string) {
	writeJSON(w, status, map[string]errorBody{"error": {Code: code, Message: msg, RequestID: requestID(r.Context())}})
}

// fail maps application errors to HTTP. Internal details are logged, not
// returned.
func (s *Server) fail(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, ports.ErrNotFound):
		writeError(w, r, http.StatusNotFound, "not_found", "not found")
	case errors.Is(err, commands.ErrInvalidInput):
		writeError(w, r, http.StatusBadRequest, "invalid_request", err.Error())
	case errors.Is(err, commands.ErrInvalidState):
		writeError(w, r, http.StatusConflict, "invalid_state", err.Error())
	case errors.Is(err, ports.ErrIdempotencyConflict):
		writeError(w, r, http.StatusConflict, "idempotency_conflict", "Idempotency-Key was used with a different request")
	default:
		s.Log.Error("request failed", "request_id", requestID(r.Context()), "path", r.URL.Path, "error", err)
		writeError(w, r, http.StatusInternalServerError, "internal", "internal error")
	}
}

func (s *Server) healthz(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func (s *Server) readyz(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
	defer cancel()
	if err := s.Queries.Ready(ctx); err != nil {
		s.Log.Warn("not ready", "error", err)
		writeError(w, r, http.StatusServiceUnavailable, "not_ready", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ready"})
}

// decodeBody reads a strict JSON body. It writes the error response and
// returns false on failure.
func decodeBody(w http.ResponseWriter, r *http.Request, v any) bool {
	if ct := r.Header.Get("Content-Type"); ct != "application/json" && ct != "application/json; charset=utf-8" {
		writeError(w, r, http.StatusUnsupportedMediaType, "unsupported_media_type", "Content-Type must be application/json")
		return false
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, MaxBodyBytes))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		writeError(w, r, http.StatusBadRequest, "invalid_request", "invalid JSON body: "+err.Error())
		return false
	}
	return true
}

func (s *Server) createSwarm(w http.ResponseWriter, r *http.Request) {
	var req commands.CreateSwarmRequest
	if !decodeBody(w, r, &req) {
		return
	}
	res, err := s.Create.Execute(r.Context(), s.owner(r), r.Header.Get("Idempotency-Key"), req)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	status := http.StatusCreated
	if res.Replayed {
		w.Header().Set("Idempotent-Replayed", "true")
		status = http.StatusOK
	}
	w.Header().Set("Location", "/v1/swarms/"+res.Swarm.ID)
	writeJSON(w, status, swarmDTO(res.Swarm))
}

func intParam(r *http.Request, name string, def, max int64) (int64, error) {
	v := r.URL.Query().Get(name)
	if v == "" {
		return def, nil
	}
	n, err := strconv.ParseInt(v, 10, 64)
	if err != nil || n < 0 || n > max {
		return 0, fmt.Errorf("%s must be an integer between 0 and %d", name, max)
	}
	return n, nil
}

func (s *Server) listSwarms(w http.ResponseWriter, r *http.Request) {
	limit, err := intParam(r, "limit", 20, 100)
	if err != nil || limit == 0 {
		writeError(w, r, http.StatusBadRequest, "invalid_request", "limit must be between 1 and 100")
		return
	}
	list, err := s.Queries.ListSwarms(r.Context(), s.owner(r), r.URL.Query().Get("after"), int(limit))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	out := make([]SwarmDTO, len(list))
	for i, sw := range list {
		out[i] = swarmDTO(sw)
	}
	var next *string
	if len(list) == int(limit) {
		next = &list[len(list)-1].ID
	}
	writeJSON(w, http.StatusOK, map[string]any{"swarms": out, "next_cursor": next})
}

func (s *Server) getSwarm(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	sw, err := s.Queries.GetSwarm(ctx, s.owner(r), r.PathValue("id"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	dto := swarmDTO(sw)
	root, err := s.Queries.OwnedAgent(ctx, s.owner(r), sw.RootAgentID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	switch root.Status {
	case agent.StatusCompleted:
		a, err := s.Queries.Artifact(ctx, s.owner(r), *root.ResultRef)
		if err != nil {
			s.fail(w, r, err)
			return
		}
		dto.Result = &ResultDTO{AgentID: string(root.ID), Summary: *root.ResultSummary, Artifact: ArtifactDTO{
			ID: a.ID, SHA256: a.SHA256, SizeBytes: a.Size, MediaType: a.MediaType, CreatedAt: a.CreatedAt}}
	case agent.StatusFailed, agent.StatusPaused:
		dto.Failure = &FailureDTO{AgentID: string(root.ID), Code: deref(root.FailureCode), Message: deref(root.FailureMessage)}
	}
	writeJSON(w, http.StatusOK, dto)
}

func deref(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

func (s *Server) listAgents(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if _, err := s.Queries.GetSwarm(r.Context(), s.owner(r), id); err != nil {
		s.fail(w, r, err)
		return
	}
	agents, err := s.Queries.ListAgents(r.Context(), s.owner(r), id)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"agents": agents})
}

func (s *Server) agentEvents(w http.ResponseWriter, r *http.Request) {
	after, err := intParam(r, "after", 0, 1<<62)
	if err != nil {
		writeError(w, r, http.StatusBadRequest, "invalid_request", err.Error())
		return
	}
	limit, err := intParam(r, "limit", 100, 500)
	if err != nil || limit == 0 {
		writeError(w, r, http.StatusBadRequest, "invalid_request", "limit must be between 1 and 500")
		return
	}
	evs, err := s.Queries.AgentEvents(r.Context(), s.owner(r), r.PathValue("id"), after, int(limit))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	out := make([]EventDTO, len(evs))
	for i, e := range evs {
		out[i] = EventDTO{EventID: e.EventID, AgentID: e.AgentID, Seq: e.Seq, Type: e.Type, SchemaVersion: e.SchemaVersion,
			Payload: e.Payload, CommandID: e.CommandID, CausationID: e.CausationID, OccurredAt: e.OccurredAt}
	}
	var next *int64
	if len(evs) == int(limit) {
		next = &evs[len(evs)-1].Seq
	}
	writeJSON(w, http.StatusOK, map[string]any{"events": out, "next_after": next})
}

// cancelSwarm cancels a swarm. It is idempotent by state: cancelling a
// cancelled swarm returns it again with 200.
func (s *Server) cancelSwarm(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Reason string `json:"reason"`
	}
	if !decodeBody(w, r, &req) {
		return
	}
	sw, err := s.Control.CancelSwarm(r.Context(), s.owner(r), r.PathValue("id"), req.Reason)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, swarmDTO(sw))
}

// resumeAgent reconciles the unknown effect that paused an agent and resumes
// it. A repeated call finds the effect already reconciled and gets 409.
func (s *Server) resumeAgent(w http.ResponseWriter, r *http.Request) {
	var req commands.ResumeRequest
	if !decodeBody(w, r, &req) {
		return
	}
	st, err := s.Control.ResumeAgent(r.Context(), s.owner(r), r.PathValue("id"), req)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"agent": st})
}
