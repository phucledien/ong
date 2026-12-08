package httpapi

import (
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"
)

const ssePage = 500

// streamEvents serves GET /v1/swarms/{id}/events as server-sent events. It
// polls committed rows after the client's cursor (Last-Event-ID or ?after);
// the database, not process memory, is the source, so a reconnect resumes
// exactly where the client stopped.
func (s *Server) streamEvents(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	id := r.PathValue("id")
	after, err := intParam(r, "after", 0, 1<<62)
	if err != nil {
		writeError(w, r, http.StatusBadRequest, "invalid_request", err.Error())
		return
	}
	if h := strings.TrimSpace(r.Header.Get("Last-Event-ID")); h != "" {
		if after, err = strconv.ParseInt(h, 10, 64); err != nil || after < 0 {
			writeError(w, r, http.StatusBadRequest, "invalid_request", "Last-Event-ID must be a non-negative integer")
			return
		}
	}
	if _, err := s.Queries.GetSwarm(ctx, s.owner(r), id); err != nil {
		s.fail(w, r, err)
		return
	}
	flusher, ok := w.(http.Flusher)
	if !ok {
		writeError(w, r, http.StatusInternalServerError, "internal", "streaming unsupported")
		return
	}
	h := w.Header()
	h.Set("Content-Type", "text/event-stream")
	h.Set("Cache-Control", "no-cache")
	h.Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	fmt.Fprint(w, "retry: 2000\n\n")
	flusher.Flush()

	heartbeat := time.NewTicker(s.SSEHeartbeat)
	defer heartbeat.Stop()
	for {
		evs, err := s.Queries.SwarmEventsAfter(ctx, s.owner(r), id, after, ssePage)
		if err != nil {
			if ctx.Err() == nil {
				s.Log.Error("sse query failed", "swarm_id", id, "error", err)
			}
			return
		}
		for _, e := range evs {
			fmt.Fprintf(w, "id: %d\nevent: %s\ndata: %s\n\n", e.Cursor, e.Type, e.Payload)
			after = e.Cursor
		}
		if len(evs) > 0 {
			flusher.Flush()
		}
		if len(evs) == ssePage {
			continue
		}
		select {
		case <-ctx.Done():
			return
		case <-s.Done:
			return
		case <-heartbeat.C:
			fmt.Fprint(w, ": ping\n\n")
			flusher.Flush()
		case <-time.After(s.SSEPoll):
		}
	}
}
