package httpapi

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"strconv"
)

// downloadArtifact streams an artifact owned by the caller. The lookup is by
// ID, scoped to the owner; another owner's artifact is a 404, never a 403.
// Storage paths never come from the request. The content is read and its
// hash verified before the first byte is sent.
func (s *Server) downloadArtifact(w http.ResponseWriter, r *http.Request) {
	rec, err := s.Queries.Artifact(r.Context(), s.owner(r), r.PathValue("id"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if rec.Size > s.MaxArtifactBytes {
		writeError(w, r, http.StatusRequestEntityTooLarge, "too_large", "artifact is larger than this server serves")
		return
	}
	rc, err := s.Artifacts.Open(r.Context(), rec.StorageKey)
	if err != nil {
		s.fail(w, r, fmt.Errorf("open artifact %s: %w", rec.ID, err))
		return
	}
	defer rc.Close()
	body, err := io.ReadAll(io.LimitReader(rc, rec.Size+1))
	if err != nil {
		s.fail(w, r, fmt.Errorf("read artifact %s: %w", rec.ID, err))
		return
	}
	sum := sha256.Sum256(body)
	if int64(len(body)) != rec.Size || hex.EncodeToString(sum[:]) != rec.SHA256 {
		s.Log.Error("artifact failed verification", "request_id", requestID(r.Context()), "artifact_id", rec.ID)
		writeError(w, r, http.StatusInternalServerError, "artifact_corrupt", "artifact content does not match its digest")
		return
	}
	h := w.Header()
	h.Set("Content-Type", "application/octet-stream")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Content-Disposition", `attachment; filename="`+rec.ID+`"`)
	h.Set("Content-Security-Policy", "default-src 'none'; sandbox")
	h.Set("Cache-Control", "private, max-age=0")
	h.Set("Digest", "sha-256="+rec.SHA256)
	h.Set("X-Artifact-Media-Type", rec.MediaType)
	h.Set("Content-Length", strconv.Itoa(len(body)))
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(body)
}
