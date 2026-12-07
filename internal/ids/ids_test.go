package ids

import (
	"regexp"
	"testing"
)

func TestNewID(t *testing.T) {
	re := regexp.MustCompile(`^sw_[0-9a-f]{12}7[0-9a-f]{3}[89ab][0-9a-f]{15}$`)
	seen := map[string]bool{}
	prev := ""
	for range 1000 {
		id := Generator{}.NewID("sw")
		if !re.MatchString(id) {
			t.Fatalf("bad id %q", id)
		}
		if seen[id] {
			t.Fatalf("duplicate %q", id)
		}
		if id[:15] < prev[:min(15, len(prev))] {
			t.Fatalf("not time ordered: %q after %q", id, prev)
		}
		seen[id], prev = true, id
	}
}
