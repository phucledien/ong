// Package artifactfs is a content-addressed artifact store on the local
// filesystem. Blobs are written to a temporary file, fsynced, then renamed
// into place under their SHA-256, so a published key always names complete
// content. Unreferenced blobs left by a crash before the database commit are
// harmless; garbage collection is deferred (see docs/durability.md).
package artifactfs

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"

	"github.com/phucledien/ong/internal/app/ports"
)

// Errors returned by the store.
var (
	ErrTooLarge   = errors.New("artifact exceeds size limit")
	ErrInvalidKey = errors.New("invalid storage key")
)

var keyPattern = regexp.MustCompile(`^sha256/([0-9a-f]{2})/([0-9a-f]{64})$`)

// Store implements ports.ArtifactStore.
type Store struct {
	objects string
	tmp     string
}

// New creates the store under root, creating directories with mode 0700.
func New(root string) (*Store, error) {
	abs, err := filepath.Abs(root)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(abs, 0o700); err != nil {
		return nil, err
	}
	if abs, err = filepath.EvalSymlinks(abs); err != nil {
		return nil, err
	}
	s := &Store{objects: filepath.Join(abs, "objects"), tmp: filepath.Join(abs, "tmp")}
	for _, d := range []string{s.objects, s.tmp} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			return nil, err
		}
	}
	return s, nil
}

// Put streams src into the store, up to maxBytes.
func (s *Store) Put(ctx context.Context, src io.Reader, maxBytes int64) (ports.Blob, error) {
	if err := ctx.Err(); err != nil {
		return ports.Blob{}, err
	}
	f, err := os.CreateTemp(s.tmp, "put-*")
	if err != nil {
		return ports.Blob{}, err
	}
	tmpName := f.Name()
	published := false
	defer func() {
		if !published {
			_ = os.Remove(tmpName)
		}
	}()
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(f, h), io.LimitReader(src, maxBytes+1))
	if err == nil && n > maxBytes {
		err = fmt.Errorf("%w: more than %d bytes", ErrTooLarge, maxBytes)
	}
	if err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return ports.Blob{}, err
	}
	sum := hex.EncodeToString(h.Sum(nil))
	key := "sha256/" + sum[:2] + "/" + sum
	dst := filepath.Join(s.objects, filepath.FromSlash(key))
	if err := os.MkdirAll(filepath.Dir(dst), 0o700); err != nil {
		return ports.Blob{}, err
	}
	if fi, err := os.Lstat(dst); err == nil && fi.Mode().IsRegular() && fi.Size() == n {
		return ports.Blob{SHA256: sum, Size: n, StorageKey: key}, nil // already published
	}
	if err := os.Rename(tmpName, dst); err != nil {
		return ports.Blob{}, err
	}
	published = true
	if err := syncDir(filepath.Dir(dst)); err != nil {
		return ports.Blob{}, err
	}
	return ports.Blob{SHA256: sum, Size: n, StorageKey: key}, nil
}

// Open returns the blob for key. Keys that are not canonical content
// addresses, and paths that resolve outside the store, are rejected.
func (s *Store) Open(ctx context.Context, key string) (io.ReadCloser, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	m := keyPattern.FindStringSubmatch(key)
	if m == nil || m[2][:2] != m[1] {
		return nil, fmt.Errorf("%w: %q", ErrInvalidKey, key)
	}
	p := filepath.Join(s.objects, filepath.FromSlash(key))
	real, err := filepath.EvalSymlinks(p)
	if err != nil {
		return nil, err
	}
	if real != p || !strings.HasPrefix(real, s.objects+string(filepath.Separator)) {
		return nil, fmt.Errorf("%w: %q escapes the store", ErrInvalidKey, key)
	}
	return os.OpenFile(p, os.O_RDONLY|syscall.O_NOFOLLOW, 0)
}

func syncDir(dir string) error {
	d, err := os.Open(dir)
	if err != nil {
		return err
	}
	err = d.Sync()
	if cerr := d.Close(); err == nil {
		err = cerr
	}
	return err
}
