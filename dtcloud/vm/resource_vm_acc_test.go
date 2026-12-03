package vm_test

import (
	"context"
	"fmt"
	"strings"
	"testing"

	dtgo "github.com/dtcloudnow/dt-go/v26"
	"github.com/dtcloudnow/terraform-provider-dtcloud/dtcloud/internal/acctest"
	"github.com/dtcloudnow/terraform-provider-dtcloud/dtcloud/internal/dterr"
	sdkacctest "github.com/hashicorp/terraform-plugin-testing/helper/acctest"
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

// TestAccDtcloudVM_complete boots a machine that gets its credentials from
// user_data, on a pinned address behind groups of its own. The groups and the
// address then change in place, on the port the machine already has.
func TestAccDtcloudVM_complete(t *testing.T) {
	vm := newTestAccVM(t)
	resourceName := "dtcloud_vm.test"

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:          func() { acctest.PreCheck(t) },
		ProviderFactories: acctest.ProviderFactories(),
		CheckDestroy:      testAccCheckVMDestroy,
		Steps: []resource.TestStep{
			{
				Config: testAccDtcloudVMConfig_complete(vm, "10.40.0.20", "dtcloud_security_group.a.id"),
				Check: resource.ComposeAggregateTestCheckFunc(
					acctest.CheckExists(resourceName, testAccVMExists),
					resource.TestCheckResourceAttr(resourceName, "status", "ACTIVE"),
					resource.TestCheckResourceAttr(resourceName, "key_name", ""),
					resource.TestCheckResourceAttr(resourceName, "user_data", testAccVMUserData),
					resource.TestCheckResourceAttr(resourceName, "primary_ip", "10.40.0.20"),
					resource.TestCheckResourceAttr(resourceName, "network.0.fixed_ip.0.ip_address", "10.40.0.20"),
					resource.TestCheckResourceAttr(resourceName, "network.0.security_groups.#", "1"),
					resource.TestCheckResourceAttrPair(resourceName, "network.0.security_groups.0", "dtcloud_security_group.a", "id"),
				),
			},
			{
				Config: testAccDtcloudVMConfig_complete(vm, "10.40.0.21", "dtcloud_security_group.a.id, dtcloud_security_group.b.id"),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(resourceName, plancheck.ResourceActionUpdate),
					},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(resourceName, "primary_ip", "10.40.0.21"),
					resource.TestCheckResourceAttr(resourceName, "network.0.fixed_ip.0.ip_address", "10.40.0.21"),
					resource.TestCheckResourceAttr(resourceName, "network.0.security_groups.#", "2"),
					resource.TestCheckTypeSetElemAttrPair(resourceName, "network.0.security_groups.*", "dtcloud_security_group.a", "id"),
					resource.TestCheckTypeSetElemAttrPair(resourceName, "network.0.security_groups.*", "dtcloud_security_group.b", "id"),
				),
			},
			{
				ResourceName:      resourceName,
				ImportState:       true,
				ImportStateVerify: true,
				// The import cannot know the configured order of the groups; the
				// plan ignores the order, so only the members are compared.
				ImportStateVerifyIgnore: append([]string{"network.0.security_groups"}, vmImportIgnore...),
				ImportStateCheck: func(states []*terraform.InstanceState) error {
					for _, st := range states {
						if st.Ephemeral.Type == "dtcloud_vm" && st.Attributes["network.0.security_groups.#"] != "2" {
							return fmt.Errorf("imported %s security groups, want 2", st.Attributes["network.0.security_groups.#"])
						}
					}
					return nil
				},
			},
		},
	})
}

// TestAccDtcloudVM_script boots a machine that gets its credentials from a
// script block, the platform's own way of writing the first-boot setup. The
// guest itself is not reached, so this proves the platform takes the block.
func TestAccDtcloudVM_script(t *testing.T) {
	vm := newTestAccVM(t)
	password := "Tf1-" + sdkacctest.RandStringFromCharSet(16, sdkacctest.CharSetAlphaNum)
	resourceName := "dtcloud_vm.test"

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:          func() { acctest.PreCheck(t) },
		ProviderFactories: acctest.ProviderFactories(),
		CheckDestroy:      testAccCheckVMDestroy,
		Steps: []resource.TestStep{
			{
				Config: testAccDtcloudVMConfig_script(vm, password),
				Check: resource.ComposeAggregateTestCheckFunc(
					acctest.CheckExists(resourceName, testAccVMExists),
					resource.TestCheckResourceAttr(resourceName, "status", "ACTIVE"),
					resource.TestCheckResourceAttr(resourceName, "key_name", ""),
					resource.TestCheckResourceAttr(resourceName, "script.#", "1"),
					resource.TestCheckResourceAttr(resourceName, "script.0.os", "linux"),
					resource.TestCheckResourceAttr(resourceName, "script.0.username", "tfacc"),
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

// testAccVMUserData is cloud-init the guest can run without reaching anything.
const testAccVMUserData = "#cloud-config\nruncmd:\n  - echo tf-acc-test > /tmp/tf-acc-test\n"

// testAccDtcloudVMConfig_complete builds the machine with user_data and no key,
// pinned to address and behind groups, a comma-separated list of references.
// Both groups exist from the start, so changing groups changes only the port.
func testAccDtcloudVMConfig_complete(vm testAccVM, address, groups string) string {
	return testAccDtcloudVMConfig_base(vm) + fmt.Sprintf(`
resource "dtcloud_security_group" "a" {
  name = "%[1]s-a"
}

resource "dtcloud_security_group" "b" {
  name = "%[1]s-b"
}

resource "dtcloud_vm" "test" {
  name      = %[1]q
  flavor_id = %[2]q
  user_data = %[3]q

  network {
    uuid            = dtcloud_network.test.id
    security_groups = [%[4]s]

    fixed_ip {
      ip_address = %[5]q
    }
  }

  block_device {
    boot_index            = 0
    source_type           = "image"
    destination_type      = "volume"
    device_type           = "disk"
    uuid                  = %[6]q
    volume_size           = %[7]d
    volume_type           = %[8]q
    delete_on_termination = true
  }
}
`, vm.name, vm.flavorID, testAccVMUserData, groups, address, vm.image.ID, vm.image.MinDiskGB, vm.policy)
}

// testAccDtcloudVMConfig_script builds the machine with a script block and no
// key. A Linux image needs username, hostname and disable_root as well.
func testAccDtcloudVMConfig_script(vm testAccVM, password string) string {
	return testAccDtcloudVMConfig_base(vm) + fmt.Sprintf(`
resource "dtcloud_vm" "test" {
  name      = %[1]q
  flavor_id = %[2]q

  script {
    os           = "linux"
    username     = "tfacc"
    password     = %[3]q
    hostname     = %[1]q
    disable_root = true
  }

  network {
    uuid = dtcloud_network.test.id
  }

  block_device {
    boot_index            = 0
    source_type           = "image"
    destination_type      = "volume"
    device_type           = "disk"
    uuid                  = %[4]q
    volume_size           = %[5]d
    volume_type           = %[6]q
    delete_on_termination = true
  }
}
`, vm.name, vm.flavorID, password, vm.image.ID, vm.image.MinDiskGB, vm.policy)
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
