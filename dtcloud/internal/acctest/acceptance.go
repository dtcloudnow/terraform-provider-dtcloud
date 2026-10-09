package acctest

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"fmt"
	"math/big"
	"os"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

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
// The project the API works in is the key's user's selection, not a property of
// the key, and the provider switches that selection to its project_id when it is
// configured. So the run is pinned to DTCLOUD_TEST_PROJECT_ID twice over: this
// client is configured with it, and so is every provider the tests start, through
// DTCLOUD_PROJECT_ID.
func Meta() (*config.CombinedConfig, error) {
	sharedOnce.Do(func() {
		sharedMeta, sharedErr = configure()
	})
	return sharedMeta, sharedErr
}

func configure() (*config.CombinedConfig, error) {
	var missing []string
	for _, name := range connectionEnv {
		if strings.TrimSpace(os.Getenv(name)) == "" {
			missing = append(missing, name)
		}
	}
	if len(missing) > 0 {
		return nil, fmt.Errorf("acceptance tests need %s set", strings.Join(missing, ", "))
	}

	// The providers the tests start read their project from DTCLOUD_PROJECT_ID.
	// One left in the shell for everyday work would send them to that project, so
	// it has to be unset or name the test project; unset, it is set here.
	want := TestProjectID()
	if p := strings.TrimSpace(os.Getenv(envProjectID)); p != "" && p != want {
		return nil, fmt.Errorf("%s is %s but %s is %s; acceptance tests only create and delete "+
			"resources in the test project, so unset %s or make the two the same",
			envProjectID, p, EnvTestProjectID, want, envProjectID)
	}
	if err := os.Setenv(envProjectID, want); err != nil {
		return nil, err
	}

	conf := config.Config{
		AccessKey:   os.Getenv("DTCLOUD_ACCESS_KEY"),
		SecretKey:   os.Getenv("DTCLOUD_SECRET_KEY"),
		APIEndpoint: os.Getenv("DTCLOUD_API_URL"),
		RegionID:    os.Getenv("DTCLOUD_REGION_ID"),
		ProjectID:   want,
	}
	meta, _, err := conf.Client()
	if err != nil {
		return nil, err
	}
	if got := meta.Project(); got.ID != want {
		return nil, fmt.Errorf("configured for project %s, but the API works in %q (%s); acceptance "+
			"tests only create and delete resources in the test project", want, got.Name, got.ID)
	}
	return meta, nil
}

// envProjectID is where the provider reads project_id from when the provider
// block leaves it out, as test configurations do.
const envProjectID = "DTCLOUD_PROJECT_ID"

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

// RandTLSCert returns a self-signed certificate for commonName and its private
// key, both PEM-encoded, valid for a day. Like RandSSHPublicKey it makes a
// 2048-bit key where the test framework's helper makes a 1024-bit one.
func RandTLSCert(t *testing.T, commonName string) (certificate, privateKey string) {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("generating a TLS key: %s", err)
	}
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 62))
	if err != nil {
		t.Fatalf("generating a certificate serial number: %s", err)
	}
	template := &x509.Certificate{
		SerialNumber:          serial,
		Subject:               pkix.Name{CommonName: commonName},
		DNSNames:              []string{commonName},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(24 * time.Hour),
		KeyUsage:              x509.KeyUsageKeyEncipherment | x509.KeyUsageDigitalSignature,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		BasicConstraintsValid: true,
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		t.Fatalf("creating a TLS certificate: %s", err)
	}
	certificate = string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}))
	privateKey = string(pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)}))
	return certificate, privateKey
}
