package logx

import (
	"bytes"
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestNewEmitsJSONAndRespectsLevel(t *testing.T) {
	var output bytes.Buffer
	logger, err := New("debug", &output)
	require.NoError(t, err)
	logger.Debug("debug event", "component", "test")
	var record map[string]any
	require.NoError(t, json.Unmarshal(output.Bytes(), &record))
	assert.Equal(t, "debug event", record["msg"])
	assert.Equal(t, "DEBUG", record["level"])
	assert.Equal(t, "test", record["component"])

	output.Reset()
	logger, err = New("info", &output)
	require.NoError(t, err)
	logger.Debug("should be filtered")
	logger.Info("visible event")
	assert.NotContains(t, output.String(), "should be filtered")
	assert.Contains(t, output.String(), "visible event")
}

func TestNewRejectsUnknownLevel(t *testing.T) {
	_, err := New("verbose", &bytes.Buffer{})
	assert.Error(t, err)
}
