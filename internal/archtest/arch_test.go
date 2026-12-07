// Package archtest enforces the package dependency rules (§4.5).
package archtest

import (
	"os/exec"
	"strings"
	"testing"
)

const mod = "github.com/phucledien/ong/"

// imports maps each package under pattern to its direct imports.
func imports(t *testing.T, pattern string) map[string][]string {
	t.Helper()
	out, err := exec.Command("go", "list", "-f", "{{.ImportPath}} {{join .Imports \" \"}}", pattern).Output()
	if err != nil {
		t.Fatalf("go list %s: %v", pattern, err)
	}
	m := map[string][]string{}
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		f := strings.Fields(line)
		m[f[0]] = f[1:]
	}
	return m
}

func check(t *testing.T, pattern string, forbidden ...string) {
	for pkg, imps := range imports(t, "../../"+pattern) {
		for _, imp := range imps {
			for _, f := range forbidden {
				if imp == f || strings.HasPrefix(imp, f+"/") {
					t.Errorf("%s imports %s", pkg, imp)
				}
			}
		}
	}
}

// The domain is pure: no database, HTTP, filesystem, process or clock access.
func TestDomainIsPure(t *testing.T) {
	check(t, "internal/domain/...",
		"github.com/jackc", "net", "net/http", "os", "os/exec", "io/fs", "path/filepath", "database/sql", "syscall", "log", "log/slog",
		"math/rand", "math/rand/v2", "crypto/rand",
		mod+"internal/app", mod+"internal/adapters", mod+"internal/transport", mod+"internal/host", mod+"internal/config")
}

// The application layer depends on ports, never on concrete adapters.
func TestAppDependsOnPortsOnly(t *testing.T) {
	check(t, "internal/app/...", "github.com/jackc", "net/http",
		mod+"internal/adapters", mod+"internal/transport", mod+"internal/host", mod+"internal/config")
}

// Transport translates HTTP to application calls; it does not reach adapters.
func TestTransportDoesNotUseAdapters(t *testing.T) {
	check(t, "internal/transport/...", "github.com/jackc", mod+"internal/adapters", mod+"internal/host")
}
