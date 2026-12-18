package models

import (
	"testing"

	"teladeck/internal/config"
)

// The runtime the catalog installs must be the one TelaDeck looks for.
func TestMatteRuntimeMatchesConfig(t *testing.T) {
	for _, it := range catalog() {
		if it.Dest == "onnxruntime" {
			if want := config.OnnxRuntimeDir + "/lib/libonnxruntime.so"; it.Marker != want {
				t.Errorf("marker %q, config looks for %q", it.Marker, want)
			}
			return
		}
	}
	t.Error("the catalog has no ONNX Runtime")
}
