package faye

import (
	"regexp"
	"testing"
)

func TestNewClientIDIsRandomAndPrefixed(t *testing.T) {
	format := regexp.MustCompile(`^client-[0-9a-f]{32}$`)
	seen := map[string]bool{}
	for range 1000 {
		id := newClientID()
		if !format.MatchString(id) {
			t.Fatalf("newClientID() = %q, want it to match %s", id, format)
		}
		if seen[id] {
			t.Fatalf("newClientID() returned %q twice", id)
		}
		seen[id] = true
	}
}
