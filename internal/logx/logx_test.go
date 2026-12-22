package logx

import (
	"bytes"
	"encoding/json"
	"testing"
)

func TestNewEmitsJSONAndRespectsLevel(t *testing.T) {
	var output bytes.Buffer
	logger, err := New("debug", &output)
	if err != nil {
		t.Fatalf("New(debug) error = %v", err)
	}
	logger.Debug("debug event", "component", "test")
	var record map[string]any
	if err := json.Unmarshal(output.Bytes(), &record); err != nil {
		t.Fatalf("output is not JSON: %v", err)
	}
	if record["msg"] != "debug event" || record["level"] != "DEBUG" || record["component"] != "test" {
		t.Errorf("record = %#v", record)
	}

	output.Reset()
	logger, err = New("info", &output)
	if err != nil {
		t.Fatalf("New(info) error = %v", err)
	}
	logger.Debug("should be filtered")
	logger.Info("visible event")
	if bytes.Contains(output.Bytes(), []byte("should be filtered")) || !bytes.Contains(output.Bytes(), []byte("visible event")) {
		t.Errorf("level filtering failed: %s", output.Bytes())
	}
}

func TestNewRejectsUnknownLevel(t *testing.T) {
	if _, err := New("verbose", &bytes.Buffer{}); err == nil {
		t.Fatal("New(verbose) error = nil, want invalid-level error")
	}
}
