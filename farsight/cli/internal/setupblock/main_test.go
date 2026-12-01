package setupblock

import (
	"os"
	"testing"

	"github.com/sofmon/farcast/farsight/cli/internal/setupblock/gcloudtest"
)

// TestMain answers as the fake gcloud when the harness's wrapper started
// this test binary as gcloud (gcloudtest.IfInvoked exits then), and
// otherwise runs the tests.
func TestMain(m *testing.M) {
	gcloudtest.IfInvoked()
	os.Exit(m.Run())
}
