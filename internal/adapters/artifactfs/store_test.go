package artifactfs

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPutOpen(t *testing.T) {
	ctx := context.Background()
	s, err := New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	b, err := s.Put(ctx, strings.NewReader("hello"), 100)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256([]byte("hello"))
	if b.SHA256 != hex.EncodeToString(sum[:]) || b.Size != 5 || b.StorageKey != "sha256/"+b.SHA256[:2]+"/"+b.SHA256 {
		t.Fatalf("blob %+v", b)
	}
	again, err := s.Put(ctx, strings.NewReader("hello"), 100)
	if err != nil || again != b {
		t.Fatalf("dedupe: %+v %v", again, err)
	}
	r, err := s.Open(ctx, b.StorageKey)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	got, _ := io.ReadAll(r)
	if string(got) != "hello" {
		t.Fatalf("read %q", got)
	}
	left, _ := os.ReadDir(s.tmp)
	if len(left) != 0 {
		t.Fatalf("temp files left: %v", left)
	}
}

func TestPutTooLarge(t *testing.T) {
	s, _ := New(t.TempDir())
	if _, err := s.Put(context.Background(), strings.NewReader("123456"), 5); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("err = %v", err)
	}
	left, _ := os.ReadDir(s.tmp)
	if len(left) != 0 {
		t.Fatal("temp file not removed")
	}
}

func TestOpenRejectsTraversalAndSymlinks(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	s, _ := New(root)
	secret := filepath.Join(root, "secret")
	os.WriteFile(secret, []byte("x"), 0o600)
	for _, key := range []string{"../secret", "sha256/../../secret", "/etc/passwd", "sha256/ab/" + strings.Repeat("c", 64), "sha256/AA/" + strings.Repeat("a", 64)} {
		if _, err := s.Open(ctx, key); !errors.Is(err, ErrInvalidKey) {
			t.Errorf("%q: err = %v", key, err)
		}
	}
	h := strings.Repeat("d", 64)
	link := filepath.Join(s.objects, "sha256", "dd", h)
	os.MkdirAll(filepath.Dir(link), 0o700)
	if err := os.Symlink(secret, link); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Open(ctx, "sha256/dd/"+h); !errors.Is(err, ErrInvalidKey) {
		t.Fatalf("symlink escape: err = %v", err)
	}
}
