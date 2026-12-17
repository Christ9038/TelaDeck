package resident

import (
	"testing"

	"teladeck/internal/jobs"
	"teladeck/internal/schema"
)

func TestTranslateStrict(t *testing.T) {
	req := jobs.Request{Type: "render", Params: schema.Params{"prompt": {"x"}, "quant": {"dit=int8", "vae-video-dec=int8"}}}
	args := []string{"--quant=dit=int8", "--quant", "vae-video-dec=int8"}

	if body, ok := translate(req, false, nil); !ok || body["quant"] == nil {
		t.Errorf("older servers take quant per request: %v %v", body, ok)
	}
	if _, ok := translate(req, true, nil); ok {
		t.Error("quant the server was not started with must go to the CLI")
	}
	if body, ok := translate(req, true, args); !ok || body["quant"] != nil {
		t.Errorf("matching start arguments: %v %v", body, ok)
	}
	if len(req.Params["quant"]) != 2 {
		t.Error("translate modified the job")
	}
}

// serve's JSON has no field for these flags, so they must run through the CLI
// instead of being dropped silently.
func TestNewFlagsFallBackToTheCLI(t *testing.T) {
	for _, k := range []string{"extend", "dub", "guidance", "slg", "dial", "controlnet", "control", "metadata", "from",
		"offline", "spectral", "refiner-residency", "spark-reblock-reuse", "swiglu-quant", "latent-upscaler"} {
		req := jobs.Request{Type: "render", Params: schema.Params{"prompt": {"x"}, k: {"v"}}}
		if _, ok := translate(req, false, nil); ok {
			t.Errorf("--%s was accepted by the resident server", k)
		}
	}
}
