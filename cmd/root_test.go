package cmd

import (
	"bytes"
	"strings"
	"testing"
)

func TestVersionPrintsVersionAndCommit(t *testing.T) {
	root := NewRootCmd("1.2.3", "abc123")
	var output bytes.Buffer
	root.SetOut(&output)
	root.SetArgs([]string{"version"})

	if err := root.Execute(); err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	for _, want := range []string{"version: 1.2.3", "commit: abc123"} {
		if !strings.Contains(output.String(), want) {
			t.Errorf("output %q does not contain %q", output.String(), want)
		}
	}
}

func TestUnknownCommandReturnsError(t *testing.T) {
	root := NewRootCmd("dev", "none")
	root.SetArgs([]string{"unknown"})

	if err := root.Execute(); err == nil {
		t.Fatal("Execute() error = nil, want unknown-command error")
	}
}
