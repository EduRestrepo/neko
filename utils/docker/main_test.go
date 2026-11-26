package main

import (
	"testing"
)

func TestCopyAddCommandDeterministicAndMultiSource(t *testing.T) {
	line := "COPY --chown=neko:neko --chmod=0644 go.mod go.sum ./"
	cmd, err := ParseCopyAddCommand(line)
	if err != nil {
		t.Fatalf("ParseCopyAddCommand failed: %v", err)
	}
	want := "COPY --chmod=0644 --chown=neko:neko go.mod go.sum ./"
	for i := 0; i < 20; i++ {
		if got := cmd.String(); got != want {
			t.Fatalf("iteration %d: got %q, want %q", i, got, want)
		}
	}
}
