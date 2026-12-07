package httpapi

import (
	"crypto/sha256"
	"encoding/hex"
	"strings"
	"testing"
)

func entry(owner, token string) string {
	s := sha256.Sum256([]byte(token))
	return owner + ":" + hex.EncodeToString(s[:])
}

func TestParseTokensRejectsMalformed(t *testing.T) {
	tok := strings.Repeat("x", 40)
	good := entry("local", tok)
	for name, spec := range map[string]string{
		"empty":         "",
		"no colon":      "local",
		"short digest":  "local:abcd",
		"bad hex":       "local:" + strings.Repeat("z", 64),
		"upper owner":   strings.Replace(good, "local", "Local", 1),
		"duplicate":     good + "," + strings.Replace(good, "local", "other", 1),
		"trailing junk": good + ",",
		"raw token":     "local:" + tok,
	} {
		if _, err := ParseTokens(spec); err == nil {
			t.Errorf("%s: accepted %q", name, spec)
		}
	}
	a, err := ParseTokens(good + " , " + entry("ci", strings.Repeat("y", 40)))
	if err != nil {
		t.Fatal(err)
	}
	for header, want := range map[string]string{
		"Bearer " + tok:                     "local",
		"Bearer " + strings.Repeat("y", 40): "ci",
		"Bearer " + strings.Repeat("z", 40): "",
		"bearer " + tok:                     "",
		tok:                                 "",
		"Bearer short":                      "",
	} {
		got, ok := a.Owner(header)
		if got != want || ok != (want != "") {
			t.Errorf("%q: got %q %v", header, got, ok)
		}
	}
}
