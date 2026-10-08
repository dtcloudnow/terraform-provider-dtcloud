package project_test

import (
	"os"
	"testing"

	"github.com/dtcloudnow/terraform-provider-dtcloud/dtcloud/internal/wait"
)

// TestMain shortens the pacing for the offline suite: the project guard
// rechecks the selection every few seconds in production, and a test that
// switches the project mid-run needs it to recheck at once.
func TestMain(m *testing.M) {
	if os.Getenv("TF_ACC") == "" {
		wait.ShortenForTests()
	}
	os.Exit(m.Run())
}
