package main

import (
	"os"
	"os/exec"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestStartupLogsGodxDiagnostics(t *testing.T) {
	if os.Getenv("IMPROVMX_LOG_DIAGNOSTICS_TEST") == "1" {
		os.Args = []string{"improvmx-log", "version"}
		main()
		return
	}

	executable, err := os.Executable()
	if !assert.NoError(t, err) {
		return
	}
	cmd := exec.CommandContext(t.Context(), executable, "-test.run=^TestStartupLogsGodxDiagnostics$")
	cmd.Dir = t.TempDir()
	cmd.Env = []string{
		"PATH=" + os.Getenv("PATH"),
		"HOME=" + t.TempDir(),
		"LOG_LEVEL=info",
		"IMPROVMX_API_KEY=example-test-key",
		"IMPROVMX_LOG_DIAGNOSTICS_TEST=1",
	}
	output, err := cmd.CombinedOutput()
	assert.NoError(t, err)

	logs := string(output)
	assert.True(t, strings.Contains(logs, `"msg":"Diagnostics"`))
	assert.True(t, strings.Contains(logs, `"IMPROVMX_API_KEY":"********"`))
	assert.False(t, strings.Contains(logs, "example-test-key"))
}
