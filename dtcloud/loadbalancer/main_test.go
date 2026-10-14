package loadbalancer_test

import (
	"os"
	"testing"

	"github.com/dtcloudnow/terraform-provider-dtcloud/dtcloud/internal/wait"
)

// TestMain shortens the waiters for the offline suite; acceptance runs keep
// the production pacing.
func TestMain(m *testing.M) {
	if os.Getenv("TF_ACC") == "" {
		wait.ShortenForTests()
	}
	os.Exit(m.Run())
}
