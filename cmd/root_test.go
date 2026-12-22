package cmd

import (
	"bytes"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestVersionPrintsVersionAndCommit(t *testing.T) {
	root := NewRootCmd("1.2.3", "abc123")
	var output bytes.Buffer
	root.SetOut(&output)
	root.SetArgs([]string{"version"})

	require.NoError(t, root.Execute())
	for _, want := range []string{"version: 1.2.3", "commit: abc123"} {
		assert.Contains(t, output.String(), want)
	}
}

func TestUnknownCommandReturnsError(t *testing.T) {
	root := NewRootCmd("dev", "none")
	root.SetArgs([]string{"unknown"})

	assert.Error(t, root.Execute())
}
