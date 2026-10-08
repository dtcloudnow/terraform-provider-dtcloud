package acctest

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"fmt"
	"os"
	"sort"
	"strings"
	"sync"
	"testing"

	"github.com/dtcloudnow/terraform-provider-dtcloud/dtcloud/config"
	sdkacctest "github.com/hashicorp/terraform-plugin-testing/helper/acctest"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"golang.org/x/crypto/ssh"
)

// ResourcePrefix opens the name of everything an acceptance test creates. The
// sweepers delete by it, so a resource named without it is never cleaned up.
const ResourcePrefix = "tf-acc-test-"

// EnvTestProjectID names the one project acceptance tests and sweepers may
// create and delete in.
const EnvTestProjectID = "DTCLOUD_TEST_PROJECT_ID"

// connectionEnv is everything a real-API run has to take from the environment.
// All of it, not just whatever the provider would otherwise miss: with any one
// of the four connection settings empty the provider falls back to the
// configuration file, which on a developer's machine points at their own
// account.
var connectionEnv = []string{
	"DTCLOUD_ACCESS_KEY",
	"DTCLOUD_SECRET_KEY",
	"DTCLOUD_API_URL",
	"DTCLOUD_REGION_ID",
	EnvTestProjectID,
}

var (
	sharedOnce sync.Once
	sharedMeta *config.CombinedConfig
	sharedErr  error
)

// PreCheck fails the test unless the environment describes the test account
// and that account is pointed at the test project. Every acceptance TestCase
// calls it.
func PreCheck(t *testing.T) {
	t.Helper()
	if _, err := Meta(); err != nil {
		t.Fatal(err)
	}
}

// Meta returns a client configured the way the provider configures itself. The
// checks and the sweepers share it, and it is built once per test binary.
//
// The project an API key acts on is session state that the console can change,
// not a property of the key. So before anything is created or deleted, the
// active project is compared with DTCLOUD_TEST_PROJECT_ID.
func Meta() (*config.CombinedConfig, error) {
	sharedOnce.Do(func() {
		sharedMeta, sharedErr = configure(context.Background())
	})
	return sharedMeta, sharedErr
}

func configure(ctx context.Context) (*config.CombinedConfig, error) {
	var missing []string
	for _, name := range connectionEnv {
		if strings.TrimSpace(os.Getenv(name)) == "" {
			missing = append(missing, name)
		}
	}
	if len(missing) > 0 {
		return nil, fmt.Errorf("acceptance tests need %s set", strings.Join(missing, ", "))
	}

	conf := config.Config{
		AccessKey:   os.Getenv("DTCLOUD_ACCESS_KEY"),
		SecretKey:   os.Getenv("DTCLOUD_SECRET_KEY"),
		APIEndpoint: os.Getenv("DTCLOUD_API_URL"),
		RegionID:    os.Getenv("DTCLOUD_REGION_ID"),
	}
	meta, _, err := conf.Client()
	if err != nil {
		return nil, err
	}

	projects, _, err := meta.DTClient().Project.ListProjects(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("reading the active project: %w", err)
	}
	want := TestProjectID()
	if projects.LastProjectID != want {
		return nil, fmt.Errorf(
			"the API key is pointed at project %q (%s), not %s=%s; acceptance tests only "+
				"create and delete resources in the test project",
			projects.LastProject, projects.LastProjectID, EnvTestProjectID, want)
	}
	return meta, nil
}

// TestProjectID returns the id of the project acceptance tests run in.
func TestProjectID() string {
	return strings.TrimSpace(os.Getenv(EnvTestProjectID))
}

// LastRelease is the newest published version of the provider. Upgrade tests
// apply with it and then plan with the code under test, which has to find
// nothing to change. Move it on after every release.
const LastRelease = "26.0.0"

// LastReleaseProviders returns the provider as last released, fetched from the
// Registry, for the first step of an upgrade test. The step after it uses
// ProviderFactories.
//
// The provider under test has to carry the same address, or the state written
// by the release belongs to a different provider as far as Terraform is
// concerned; that is what TF_ACC_PROVIDER_NAMESPACE=dtcloudnow in the Makefile
// is for.
func LastReleaseProviders() map[string]resource.ExternalProvider {
	return map[string]resource.ExternalProvider{
		"dtcloud": {
			Source:            "dtcloudnow/dtcloud",
			VersionConstraint: LastRelease,
		},
	}
}

// RunSerialTests runs tests one after another, for resources the project's
// quota allows too few of to create in parallel. The tests use resource.Test
// rather than resource.ParallelTest and are named in lower case, so that the
// only way in is through the one exported *_serial test that calls this. They
// run in name order, so a failure is reproducible.
func RunSerialTests(t *testing.T, tests map[string]func(t *testing.T)) {
	t.Helper()
	names := make([]string, 0, len(tests))
	for name := range tests {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		t.Run(name, tests[name])
	}
}

// RandomName returns a name for a test resource: the sweep prefix, what kind of
// thing it is, and a random suffix so that parallel tests and repeated runs do
// not collide. The kind keeps a leaked resource recognisable in the console.
func RandomName(kind string) string {
	return ResourcePrefix + kind + "-" + sdkacctest.RandStringFromCharSet(8, sdkacctest.CharSetAlphaNum)
}

// RandSSHPublicKey returns a new RSA public key in authorized_keys form. The
// test framework's own helper makes 1024-bit keys, which a key service is
// entitled to refuse.
func RandSSHPublicKey(t *testing.T) string {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("generating an SSH key: %s", err)
	}
	pub, err := ssh.NewPublicKey(&key.PublicKey)
	if err != nil {
		t.Fatalf("encoding an SSH key: %s", err)
	}
	return strings.TrimSpace(string(ssh.MarshalAuthorizedKey(pub)))
}
