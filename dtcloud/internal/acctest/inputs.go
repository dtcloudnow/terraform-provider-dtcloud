package acctest

import (
	"context"
	"fmt"
	"math"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/dtcloudnow/terraform-provider-dtcloud/dtcloud/config"
)

// Test inputs are the things a test needs but does not create: a storage
// policy, an external network, a flavor, an image. They differ between regions
// and environments, so none of them is written into a test. Each one is taken
// from an environment variable when set, and otherwise looked up; a test that
// cannot get what it needs is skipped, with the reason, rather than failed.
//
// They are called while a test builds its configuration, before the framework
// has looked at TF_ACC, so each one first skips the test when TF_ACC is unset
// rather than reach for an API the offline run has no credentials for.

// EnvTestStoragePolicy names the storage policy test volumes are created with.
const EnvTestStoragePolicy = "DTCLOUD_TEST_STORAGE_POLICY"

// StoragePolicy returns the storage policy name test volumes are created with:
// DTCLOUD_TEST_STORAGE_POLICY when set, otherwise the first one the region
// lists.
func StoragePolicy(t *testing.T) string {
	t.Helper()
	return StoragePolicies(t, 1)[0]
}

// StoragePolicies returns n distinct storage policy names, starting with the
// one StoragePolicy returns. A test that moves a volume between policies needs
// two, and is skipped in a region that offers fewer.
func StoragePolicies(t *testing.T, n int) []string {
	t.Helper()
	skipUnlessAcceptance(t)

	var names []string
	if v := strings.TrimSpace(os.Getenv(EnvTestStoragePolicy)); v != "" {
		names = append(names, v)
	}

	meta := metaOrFatal(t)
	policies, _, err := meta.DTClient().Volume.ListStoragePolicies(context.Background(), nil)
	if err != nil {
		t.Fatalf("listing storage policies: %s", err)
	}
	for _, p := range policies {
		if len(names) == n {
			break
		}
		if !slices.Contains(names, p.Name) {
			names = append(names, p.Name)
		}
	}
	if len(names) < n {
		t.Skipf("the region offers %d storage policies and this test needs %d", len(names), n)
	}
	return names
}

// EnvTestExternalNetworkID names the external network routers and elastic IPs
// are attached to.
const EnvTestExternalNetworkID = "DTCLOUD_TEST_EXTERNAL_NETWORK_ID"

// ExternalNetworkID returns the external network routers get a gateway on and
// elastic IPs are allocated from: DTCLOUD_TEST_EXTERNAL_NETWORK_ID when set,
// otherwise the first by name of the region's Physical networks, which is what
// the platform calls the networks that reach the outside.
func ExternalNetworkID(t *testing.T) string {
	t.Helper()
	skipUnlessAcceptance(t)

	if v := strings.TrimSpace(os.Getenv(EnvTestExternalNetworkID)); v != "" {
		return v
	}

	meta := metaOrFatal(t)
	opt := struct {
		NetworkType string `url:"networkType,omitempty"`
	}{NetworkType: "Physical"}
	networks, _, err := meta.DTClient().Network.ListNetworks(context.Background(), opt)
	if err != nil {
		t.Fatalf("listing external networks: %s", err)
	}
	if len(networks) == 0 {
		t.Skipf("the region has no external network; set %s to run this test", EnvTestExternalNetworkID)
	}
	first := networks[0]
	for _, n := range networks[1:] {
		if n.Name < first.Name {
			first = n
		}
	}
	return first.ID
}

// EnvTestFlavorID names the flavor test VMs are built on.
const EnvTestFlavorID = "DTCLOUD_TEST_FLAVOR_ID"

// FlavorID returns the flavor test VMs are built on: DTCLOUD_TEST_FLAVOR_ID
// when set, otherwise the smallest one with at least 1 GB of memory. The very
// smallest flavors are too small to boot an ordinary cloud image.
func FlavorID(t *testing.T) string {
	t.Helper()
	skipUnlessAcceptance(t)

	if v := strings.TrimSpace(os.Getenv(EnvTestFlavorID)); v != "" {
		return v
	}

	meta := metaOrFatal(t)
	flavors, _, err := meta.DTClient().Flavor.ListFlavors(context.Background(), nil)
	if err != nil {
		t.Fatalf("listing flavors: %s", err)
	}
	best, bestRAM := "", 0.0
	bestCPUs := 0
	for _, f := range flavors {
		ram := sizeInGB(f.RAM)
		if ram < 1 {
			continue
		}
		if best == "" || ram < bestRAM || (ram == bestRAM && f.VCPUs < bestCPUs) {
			best, bestRAM, bestCPUs = f.ID, ram, f.VCPUs
		}
	}
	if best == "" {
		t.Skipf("the region has no flavor with at least 1 GB of memory; set %s to run this test", EnvTestFlavorID)
	}
	return best
}

// LargerFlavorID returns the smallest flavor with more memory than current, for
// a test that resizes a VM.
func LargerFlavorID(t *testing.T, current string) string {
	t.Helper()
	skipUnlessAcceptance(t)

	meta := metaOrFatal(t)
	flavors, _, err := meta.DTClient().Flavor.ListFlavors(context.Background(), nil)
	if err != nil {
		t.Fatalf("listing flavors: %s", err)
	}
	currentRAM := -1.0
	for _, f := range flavors {
		if f.ID == current {
			currentRAM = sizeInGB(f.RAM)
		}
	}
	if currentRAM < 0 {
		t.Fatalf("flavor %s is not in the catalogue", current)
	}
	best, bestRAM := "", 0.0
	for _, f := range flavors {
		ram := sizeInGB(f.RAM)
		if ram > currentRAM && (best == "" || ram < bestRAM) {
			best, bestRAM = f.ID, ram
		}
	}
	if best == "" {
		t.Skip("the region has no flavor larger than the test flavor")
	}
	return best
}

// EnvTestKubernetesMasterFlavor and EnvTestKubernetesWorkerFlavor name the
// flavors of test Kubernetes clusters' nodes.
const (
	EnvTestKubernetesMasterFlavor = "DTCLOUD_TEST_K8S_MASTER_FLAVOR"
	EnvTestKubernetesWorkerFlavor = "DTCLOUD_TEST_K8S_WORKER_FLAVOR"
)

// KubernetesFlavors returns the flavor names test Kubernetes clusters build their
// control plane and worker nodes on. A cluster takes flavors by name, and the
// platform refuses the smallest ones for the control plane, so the defaults are
// named rather than picked by size: "medium" and "small", the ones the
// kubernetes example uses. The environment variables override them. A name the
// region does not offer skips the test.
func KubernetesFlavors(t *testing.T) (master, worker string) {
	t.Helper()
	skipUnlessAcceptance(t)

	master = strings.TrimSpace(os.Getenv(EnvTestKubernetesMasterFlavor))
	if master == "" {
		master = "medium"
	}
	worker = strings.TrimSpace(os.Getenv(EnvTestKubernetesWorkerFlavor))
	if worker == "" {
		worker = "small"
	}

	meta := metaOrFatal(t)
	flavors, _, err := meta.DTClient().Flavor.ListFlavors(context.Background(), nil)
	if err != nil {
		t.Fatalf("listing flavors: %s", err)
	}
	var names []string
	for _, f := range flavors {
		names = append(names, f.Name)
	}
	for _, name := range []string{master, worker} {
		if !slices.Contains(names, name) {
			t.Skipf("the region has no flavor named %q; set %s and %s to run this test",
				name, EnvTestKubernetesMasterFlavor, EnvTestKubernetesWorkerFlavor)
		}
	}
	return master, worker
}

// EnvTestLBFlavorID names the flavor test load balancers are built on.
const EnvTestLBFlavorID = "DTCLOUD_TEST_LB_FLAVOR_ID"

// LBFlavorID returns the flavor test load balancers are built on:
// DTCLOUD_TEST_LB_FLAVOR_ID when set, otherwise the smallest one without high
// availability, which needs one instance rather than two.
func LBFlavorID(t *testing.T) string {
	t.Helper()
	skipUnlessAcceptance(t)

	if v := strings.TrimSpace(os.Getenv(EnvTestLBFlavorID)); v != "" {
		return v
	}

	meta := metaOrFatal(t)
	flavors, _, err := meta.DTClient().Flavor.ListLoadBalancerFlavors(context.Background(), nil)
	if err != nil {
		t.Fatalf("listing load balancer flavors: %s", err)
	}
	best, bestRAM := "", 0.0
	for _, f := range flavors {
		if f.HA {
			continue
		}
		ram := sizeInGB(f.RAM)
		if best == "" || ram < bestRAM {
			best, bestRAM = f.ID, ram
		}
	}
	if best == "" {
		t.Skipf("the region offers no load balancer flavor without high availability; set %s to run this test", EnvTestLBFlavorID)
	}
	return best
}

// EnvTestImageID and EnvTestImageName choose the image test VMs boot from.
const (
	EnvTestImageID   = "DTCLOUD_TEST_IMAGE_ID"
	EnvTestImageName = "DTCLOUD_TEST_IMAGE_NAME"
)

// defaultImageName is a minimal Linux image built for testing clouds: it boots
// on a 1 GB disk in seconds.
const defaultImageName = "CirrOS"

// Image is the image test VMs boot from, with the smallest boot disk it fits.
type Image struct {
	ID        string
	MinDiskGB int
}

// BootImage returns the image test VMs boot from: DTCLOUD_TEST_IMAGE_ID when
// set, otherwise the active image named DTCLOUD_TEST_IMAGE_NAME, or CirrOS.
func BootImage(t *testing.T) Image {
	t.Helper()
	skipUnlessAcceptance(t)

	id := strings.TrimSpace(os.Getenv(EnvTestImageID))
	name := strings.TrimSpace(os.Getenv(EnvTestImageName))
	if name == "" {
		name = defaultImageName
	}

	meta := metaOrFatal(t)
	images, _, err := meta.DTClient().Image.ListImages(context.Background(), nil)
	if err != nil {
		t.Fatalf("listing images: %s", err)
	}
	for _, img := range images {
		if id != "" && img.ID != id {
			continue
		}
		if id == "" && (img.Name != name || !strings.EqualFold(img.Status, "active")) {
			continue
		}
		minDisk := int(math.Ceil(sizeInGB(img.MinVolumeSize)))
		if minDisk < 1 {
			minDisk = 1
		}
		return Image{ID: img.ID, MinDiskGB: minDisk}
	}
	if id != "" {
		t.Skipf("image %s=%s is not in the catalogue", EnvTestImageID, id)
	}
	t.Skipf("no active image named %q; set %s or %s to run this test", name, EnvTestImageName, EnvTestImageID)
	return Image{}
}

// sizeInGB reads the "512 MB" and "2 GB" forms the catalogues use. Anything
// else reads as zero.
func sizeInGB(s string) float64 {
	var n float64
	var unit string
	if _, err := fmt.Sscan(strings.TrimSpace(s), &n, &unit); err != nil {
		return 0
	}
	switch strings.ToUpper(unit) {
	case "MB":
		return n / 1024
	case "GB":
		return n
	case "TB":
		return n * 1024
	}
	return 0
}

func skipUnlessAcceptance(t *testing.T) {
	t.Helper()
	if os.Getenv("TF_ACC") == "" {
		t.Skip("Acceptance tests skipped unless env 'TF_ACC' set")
	}
}

func metaOrFatal(t *testing.T) *config.CombinedConfig {
	t.Helper()
	meta, err := Meta()
	if err != nil {
		t.Fatal(err)
	}
	return meta
}
