package app

import (
	"strings"
	"testing"
)

// The public build checks nothing; the full build refuses to start when its
// light node keeper lacks the reward streaming migration.
func TestRequireLightnodeRewardStreamingCapability(t *testing.T) {
	type none struct{}
	requireLightnodeRewardStreamingCapability(none{}, false)
	defer func() {
		r, _ := recover().(string)
		if !strings.Contains(r, "MigrateRewardStreaming") {
			t.Errorf("full build without the step: panic %q", r)
		}
	}()
	requireLightnodeRewardStreamingCapability(none{}, true)
	t.Fatal("the full build started without the light node reward streaming step")
}
