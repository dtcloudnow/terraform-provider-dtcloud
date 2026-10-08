package vm_test

import (
	"context"
	"fmt"
	"strings"
	"testing"

	dtgo "github.com/dtcloudnow/dt-go/v26"
	"github.com/dtcloudnow/terraform-provider-dtcloud/dtcloud/internal/acctest"
	"github.com/dtcloudnow/terraform-provider-dtcloud/dtcloud/internal/dterr"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
)

// vmImportIgnore lists what a VM's API does not report back: the boot disk
// request, the provisioning inputs and two settings that only steer how the
// provider acts.
var vmImportIgnore = []string{
	"block_device", "user_data", "script",
	"is_gpu_image", "graceful_shutdown",
}

// testAccVM is what every VM test needs from the environment.
type testAccVM struct {
	name      string
	publicKey string
	flavorID  string
	image     acctest.Image
	policy    string
}

func newTestAccVM(t *testing.T) testAccVM {
	return testAccVM{
		name:      acctest.RandomName("vm"),
		publicKey: acctest.RandSSHPublicKey(t),
		flavorID:  acctest.FlavorID(t),
		image:     acctest.BootImage(t),
		policy:    acctest.StoragePolicy(t),
	}
}

func TestAccDtcloudVM_basic(t *testing.T) {
	vm := newTestAccVM(t)
	resourceName := "dtcloud_vm.test"

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:          func() { acctest.PreCheck(t) },
		ProviderFactories: acctest.ProviderFactories(),
		CheckDestroy:      testAccCheckVMDestroy,
		Steps: []resource.TestStep{
			{
				Config: testAccDtcloudVMConfig(vm, vm.name, "running", ""),
				Check: resource.ComposeAggregateTestCheckFunc(
					acctest.CheckExists(resourceName, testAccVMExists),
					resource.TestCheckResourceAttr(resourceName, "name", vm.name),
					resource.TestCheckResourceAttr(resourceName, "flavor_id", vm.flavorID),
					resource.TestCheckResourceAttr(resourceName, "state", "running"),
					resource.TestCheckResourceAttr(resourceName, "status", "ACTIVE"),
					resource.TestCheckResourceAttrPair(resourceName, "key_name", "dtcloud_ssh_key.test", "name"),
					resource.TestCheckResourceAttrSet(resourceName, "flavor_name"),
					resource.TestCheckResourceAttrSet(resourceName, "vcpus"),
					resource.TestCheckResourceAttrSet(resourceName, "ram"),
					resource.TestCheckResourceAttrSet(resourceName, "primary_ip"),
					resource.TestCheckResourceAttr(resourceName, "network_interface.#", "1"),
					resource.TestCheckResourceAttrPair(resourceName, "network_interface.0.network_id", "dtcloud_network.test", "id"),
					resource.TestCheckResourceAttr(resourceName, "volume.#", "1"),
					resource.TestCheckResourceAttr(resourceName, "volume.0.size", fmt.Sprint(vm.image.MinDiskGB)),
					resource.TestCheckResourceAttrSet(resourceName, "created_at"),
				),
			},
			{
				ResourceName:            resourceName,
				ImportState:             true,
				ImportStateVerify:       true,
				ImportStateVerifyIgnore: vmImportIgnore,
			},
		},
	})
}

// TestAccDtcloudVM_update renames the machine, stops it and starts it again. A
// VM holds a disk and an address, so each of these has to be an update.
func TestAccDtcloudVM_update(t *testing.T) {
	vm := newTestAccVM(t)
	renamed := acctest.RandomName("vm")
	resourceName := "dtcloud_vm.test"

	update := []plancheck.PlanCheck{
		plancheck.ExpectResourceAction(resourceName, plancheck.ResourceActionUpdate),
	}

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:          func() { acctest.PreCheck(t) },
		ProviderFactories: acctest.ProviderFactories(),
		CheckDestroy:      testAccCheckVMDestroy,
		Steps: []resource.TestStep{
			{
				Config: testAccDtcloudVMConfig(vm, vm.name, "running", ""),
				Check:  acctest.CheckExists(resourceName, testAccVMExists),
			},
			{
				Config:           testAccDtcloudVMConfig(vm, renamed, "running", ""),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: update},
				Check:            resource.TestCheckResourceAttr(resourceName, "name", renamed),
			},
			{
				Config:           testAccDtcloudVMConfig(vm, renamed, "stopped", ""),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: update},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(resourceName, "state", "stopped"),
					resource.TestCheckResourceAttr(resourceName, "status", "SHUTOFF"),
				),
			},
			{
				Config:           testAccDtcloudVMConfig(vm, renamed, "running", ""),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: update},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(resourceName, "state", "running"),
					resource.TestCheckResourceAttr(resourceName, "status", "ACTIVE"),
				),
			},
		},
	})
}

// TestAccDtcloudVM_resize moves the machine to another flavor in place, which
// takes it through a resize and a confirm on the platform.
func TestAccDtcloudVM_resize(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping a long-running test in short mode")
	}

	vm := newTestAccVM(t)
	larger := acctest.LargerFlavorID(t, vm.flavorID)
	resourceName := "dtcloud_vm.test"

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:          func() { acctest.PreCheck(t) },
		ProviderFactories: acctest.ProviderFactories(),
		CheckDestroy:      testAccCheckVMDestroy,
		Steps: []resource.TestStep{
			{
				Config: testAccDtcloudVMConfig(vm, vm.name, "running", ""),
				Check:  acctest.CheckExists(resourceName, testAccVMExists),
			},
			{
				Config: testAccDtcloudVMConfig(vm, vm.name, "running", larger),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(resourceName, plancheck.ResourceActionUpdate),
					},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(resourceName, "flavor_id", larger),
					resource.TestCheckResourceAttr(resourceName, "status", "ACTIVE"),
				),
			},
		},
	})
}

// The key is injected at first boot, so another key means another machine.
func TestAccDtcloudVM_forceNew(t *testing.T) {
	vm := newTestAccVM(t)
	resourceName := "dtcloud_vm.test"

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:          func() { acctest.PreCheck(t) },
		ProviderFactories: acctest.ProviderFactories(),
		CheckDestroy:      testAccCheckVMDestroy,
		Steps: []resource.TestStep{
			{
				Config: testAccDtcloudVMConfig_keys(vm, "test"),
				Check:  acctest.CheckExists(resourceName, testAccVMExists),
			},
			{
				Config: testAccDtcloudVMConfig_keys(vm, "other"),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(resourceName, plancheck.ResourceActionDestroyBeforeCreate),
					},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					acctest.CheckExists(resourceName, testAccVMExists),
					resource.TestCheckResourceAttrPair(resourceName, "key_name", "dtcloud_ssh_key.other", "name"),
				),
			},
		},
	})
}

func TestAccDtcloudVM_disappears(t *testing.T) {
	vm := newTestAccVM(t)
	resourceName := "dtcloud_vm.test"

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:          func() { acctest.PreCheck(t) },
		ProviderFactories: acctest.ProviderFactories(),
		CheckDestroy:      testAccCheckVMDestroy,
		Steps: []resource.TestStep{
			{
				Config: testAccDtcloudVMConfig(vm, vm.name, "running", ""),
				Check: resource.ComposeTestCheckFunc(
					acctest.CheckExists(resourceName, testAccVMExists),
					acctest.CheckResourceDisappears("dtcloud_vm", resourceName),
				),
				ExpectNonEmptyPlan: true,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PostApplyPostRefresh: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(resourceName, plancheck.ResourceActionCreate),
					},
				},
			},
		},
	})
}

// testAccVMExists follows the resource's Read: a 404 and an answer without an
// id both mean the machine is gone.
func testAccVMExists(ctx context.Context, client *dtgo.Client, rs *terraform.ResourceState) (bool, error) {
	details, _, err := client.VirtualMachine.GetVirtualMachineDetails(ctx, rs.Primary.ID, nil)
	if dterr.IsNotFound(err) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return details.ID != "", nil
}

// testAccVMVolumeAttachmentExists follows the attachment's Read: the volume has
// to be among the machine's volumes.
func testAccVMVolumeAttachmentExists(ctx context.Context, client *dtgo.Client, rs *terraform.ResourceState) (bool, error) {
	vmID, volumeID, ok := strings.Cut(rs.Primary.ID, ":")
	if !ok {
		return false, fmt.Errorf("unexpected volume attachment id %q", rs.Primary.ID)
	}
	volumes, _, err := client.VirtualMachine.GetVmVolumeAttachments(ctx, vmID, nil)
	if dterr.IsNotFound(err) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	for _, v := range volumes {
		if v.ID == volumeID {
			return true, nil
		}
	}
	return false, nil
}

// testAccVMNetworkInterfaceExists follows the interface's Read: the port has to
// be among the machine's interfaces.
func testAccVMNetworkInterfaceExists(ctx context.Context, client *dtgo.Client, rs *terraform.ResourceState) (bool, error) {
	vmID, portID, ok := strings.Cut(rs.Primary.ID, ":")
	if !ok {
		return false, fmt.Errorf("unexpected network interface id %q", rs.Primary.ID)
	}
	interfaces, _, err := client.VirtualMachine.GetVmNetworkInterfaces(ctx, vmID, nil)
	if dterr.IsNotFound(err) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	for _, iface := range interfaces {
		if iface.PortID == portID {
			return true, nil
		}
	}
	return false, nil
}

// The VM tests create their attachments, interfaces and machines; all of them
// have to be gone at the end.
var testAccCheckVMDestroy = resource.ComposeTestCheckFunc(
	acctest.CheckDestroy("dtcloud_vm_volume_attachment", testAccVMVolumeAttachmentExists),
	acctest.CheckDestroy("dtcloud_vm_network_interface", testAccVMNetworkInterfaceExists),
	acctest.CheckDestroy("dtcloud_vm", testAccVMExists),
)

// testAccDtcloudVMConfig_base is what a machine stands on: a key to get
// credentials in, and a network.
func testAccDtcloudVMConfig_base(vm testAccVM) string {
	return fmt.Sprintf(`
resource "dtcloud_ssh_key" "test" {
  name       = %[1]q
  public_key = %[2]q
}

resource "dtcloud_network" "test" {
  name = %[1]q
  cidr = "10.40.0.0/24"
}
`, vm.name, vm.publicKey)
}

// testAccDtcloudVMConfig builds the machine under test. flavorID overrides the
// default flavor when set.
func testAccDtcloudVMConfig(vm testAccVM, name, state, flavorID string) string {
	if flavorID == "" {
		flavorID = vm.flavorID
	}
	return testAccDtcloudVMConfig_base(vm) + testAccDtcloudVMConfig_machine(vm, name, state, flavorID, "dtcloud_ssh_key.test.name")
}

func testAccDtcloudVMConfig_keys(vm testAccVM, key string) string {
	return testAccDtcloudVMConfig_base(vm) + fmt.Sprintf(`
resource "dtcloud_ssh_key" "other" {
  name       = "%[1]s-other"
  public_key = %[2]q
}
`, vm.name, vm.publicKey) + testAccDtcloudVMConfig_machine(vm, vm.name, "running", vm.flavorID, "dtcloud_ssh_key."+key+".name")
}

func testAccDtcloudVMConfig_machine(vm testAccVM, name, state, flavorID, keyName string) string {
	return fmt.Sprintf(`
resource "dtcloud_vm" "test" {
  name      = %[1]q
  flavor_id = %[2]q
  state     = %[3]q
  key_name  = %[4]s

  network {
    uuid = dtcloud_network.test.id
  }

  block_device {
    boot_index            = 0
    source_type           = "image"
    destination_type      = "volume"
    device_type           = "disk"
    uuid                  = %[5]q
    volume_size           = %[6]d
    volume_type           = %[7]q
    delete_on_termination = true
  }
}
`, name, flavorID, state, keyName, vm.image.ID, vm.image.MinDiskGB, vm.policy)
}

// TestAccDtcloudVM_upgradeFromLastRelease applies a machine with the last
// release and plans with this code, which has to find nothing to change: a
// provider upgrade must never propose rebuilding a machine.
func TestAccDtcloudVM_upgradeFromLastRelease(t *testing.T) {
	vm := newTestAccVM(t)
	config := testAccDtcloudVMConfig(vm, vm.name, "running", "")

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:     func() { acctest.PreCheck(t) },
		CheckDestroy: testAccCheckVMDestroy,
		Steps: []resource.TestStep{
			{
				ExternalProviders: acctest.LastReleaseProviders(),
				Config:            config,
				Check:             acctest.CheckExists("dtcloud_vm.test", testAccVMExists),
			},
			{
				ProviderFactories: acctest.ProviderFactories(),
				Config:            config,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
			},
		},
	})
}
