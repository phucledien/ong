package host

import (
	"github.com/phucledien/ong/internal/adapters/model/scripted"
	"github.com/phucledien/ong/internal/app/commands"
	"github.com/phucledien/ong/internal/app/ports"
	"github.com/phucledien/ong/internal/app/runtime"
)

// extension adds build-specific parts. It is nil in normal builds; the
// faultinject build tag sets it (see faultinject.go). Nothing here is
// reachable through configuration or the API.
type extension struct {
	faults    func() (runtime.Faults, error)
	tools     func(arts ports.ArtifactStore) []ports.Tool
	templates map[string]commands.Template
	fixtures  []scripted.Fixture
}

var ext *extension

// FaultInjectionEnabled reports whether this binary was built with the
// faultinject tag.
func FaultInjectionEnabled() bool { return ext != nil }
