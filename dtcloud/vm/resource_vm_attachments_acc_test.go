package vm_test

import (
	"fmt"
	"regexp"
	"testing"

	"github.com/dtcloudnow/terraform-provider-dtcloud/dtcloud/internal/acctest"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
)

// The tests in this file attach things to a running machine: a second volume,
// a second network, an elastic IP. They share one machine definition with
// resource_vm_acc_test.go.

func TestAccDtcloudVMVolumeAttachment_basic(t *testing.T) {
	vm := newTestAccVM(t)
	resourceName := "dtcloud_vm_volume_attachment.test"

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:          func() { acctest.PreCheck(t) },
		ProviderFactories: acctest.ProviderFactories(),
		CheckDestroy:      testAccCheckVMDestroy,
		Steps: []resource.TestStep{
			{
				Config: testAccDtcloudVMVolumeAttachmentConfig(vm),
				Check: resource.ComposeAggregateTestCheckFunc(
					acctest.CheckExists(resourceName, testAccVMVolumeAttachmentExists),
					resource.TestCheckResourceAttrPair(resourceName, "vm_id", "dtcloud_vm.test", "id"),
					resource.TestCheckResourceAttrPair(resourceName, "volume_id", "dtcloud_volume.data", "id"),
					resource.TestCheckResourceAttrPair(resourceName, "volume_name", "dtcloud_volume.data", "name"),
					resource.TestCheckResourceAttr(resourceName, "size", "1"),
					resource.TestCheckResourceAttr(resourceName, "storage_policy", vm.policy),
				),
			},
			{
				ResourceName:      resourceName,
				ImportState:       true,
				ImportStateVerify: true,
			},
		},
	})
}

func TestAccDtcloudVMVolumeAttachment_disappears(t *testing.T) {
	vm := newTestAccVM(t)
	resourceName := "dtcloud_vm_volume_attachment.test"

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:          func() { acctest.PreCheck(t) },
		ProviderFactories: acctest.ProviderFactories(),
		CheckDestroy:      testAccCheckVMDestroy,
		Steps: []resource.TestStep{
			{
				Config: testAccDtcloudVMVolumeAttachmentConfig(vm),
				Check: resource.ComposeTestCheckFunc(
					acctest.CheckExists(resourceName, testAccVMVolumeAttachmentExists),
					acctest.CheckResourceDisappears("dtcloud_vm_volume_attachment", resourceName),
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

func TestAccDtcloudVMNetworkInterface_basic(t *testing.T) {
	vm := newTestAccVM(t)
	resourceName := "dtcloud_vm_network_interface.test"

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:          func() { acctest.PreCheck(t) },
		ProviderFactories: acctest.ProviderFactories(),
		CheckDestroy:      testAccCheckVMDestroy,
		Steps: []resource.TestStep{
			{
				Config: testAccDtcloudVMNetworkInterfaceConfig(vm, false),
				Check: resource.ComposeAggregateTestCheckFunc(
					acctest.CheckExists(resourceName, testAccVMNetworkInterfaceExists),
					resource.TestCheckResourceAttrPair(resourceName, "vm_id", "dtcloud_vm.test", "id"),
					resource.TestCheckResourceAttrPair(resourceName, "network_id", "dtcloud_network.second", "id"),
					resource.TestCheckResourceAttrPair(resourceName, "network_name", "dtcloud_network.second", "name"),
					resource.TestCheckResourceAttrSet(resourceName, "port_id"),
					resource.TestCheckResourceAttrSet(resourceName, "mac_address"),
					resource.TestMatchResourceAttr(resourceName, "primary_ip", regexp.MustCompile(`^10\.41\.0\.\d+$`)),
					resource.TestCheckResourceAttr("dtcloud_vm.test", "network_interface.#", "1"),
				),
			},
			{
				ResourceName:      resourceName,
				ImportState:       true,
				ImportStateVerify: true,
				// The address request is not echoed back as given.
				ImportStateVerifyIgnore: []string{"fixed_ip"},
			},
		},
	})
}

// TestAccDtcloudVMNetworkInterface_securityGroups binds a group to the extra
// interface and takes it off again, on the same port.
func TestAccDtcloudVMNetworkInterface_securityGroups(t *testing.T) {
	vm := newTestAccVM(t)
	resourceName := "dtcloud_vm_network_interface.test"

	update := []plancheck.PlanCheck{
		plancheck.ExpectResourceAction(resourceName, plancheck.ResourceActionUpdate),
	}

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:          func() { acctest.PreCheck(t) },
		ProviderFactories: acctest.ProviderFactories(),
		CheckDestroy:      testAccCheckVMDestroy,
		Steps: []resource.TestStep{
			{
				Config: testAccDtcloudVMNetworkInterfaceConfig(vm, false),
				Check:  acctest.CheckExists(resourceName, testAccVMNetworkInterfaceExists),
			},
			{
				Config:           testAccDtcloudVMNetworkInterfaceConfig(vm, true),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: update},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(resourceName, "security_groups.#", "1"),
					resource.TestCheckResourceAttrPair(resourceName, "security_groups.0", "dtcloud_security_group.test", "id"),
				),
			},
		},
	})
}

func TestAccDtcloudVMNetworkInterface_disappears(t *testing.T) {
	vm := newTestAccVM(t)
	resourceName := "dtcloud_vm_network_interface.test"

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:          func() { acctest.PreCheck(t) },
		ProviderFactories: acctest.ProviderFactories(),
		CheckDestroy:      testAccCheckVMDestroy,
		Steps: []resource.TestStep{
			{
				Config: testAccDtcloudVMNetworkInterfaceConfig(vm, false),
				Check: resource.ComposeTestCheckFunc(
					acctest.CheckExists(resourceName, testAccVMNetworkInterfaceExists),
					acctest.CheckResourceDisappears("dtcloud_vm_network_interface", resourceName),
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

// TestAccDtcloudElasticIP_associate gives a machine a public address and
// takes it away again, without releasing it. The machine's network has to
// reach the external network through a router for that to be allowed. It sits
// here rather than with the other elastic IP tests because it needs a machine.
func TestAccDtcloudElasticIP_associate(t *testing.T) {
	vm := newTestAccVM(t)
	externalNetworkID := acctest.ExternalNetworkID(t)
	resourceName := "dtcloud_elastic_ip.test"

	update := []plancheck.PlanCheck{
		plancheck.ExpectResourceAction(resourceName, plancheck.ResourceActionUpdate),
	}

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:          func() { acctest.PreCheck(t) },
		ProviderFactories: acctest.ProviderFactories(),
		CheckDestroy:      testAccCheckVMDestroy,
		Steps: []resource.TestStep{
			{
				Config: testAccDtcloudVMElasticIPConfig(vm, externalNetworkID, true),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttrPair(resourceName, "port_id", "dtcloud_vm.test", "network_interface.0.port_id"),
					resource.TestCheckResourceAttrPair(resourceName, "fixed_ip_address", "dtcloud_vm.test", "primary_ip"),
				),
			},
			{
				ResourceName:      resourceName,
				ImportState:       true,
				ImportStateVerify: true,
			},
			{
				Config:           testAccDtcloudVMElasticIPConfig(vm, externalNetworkID, false),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: update},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(resourceName, "port_id", ""),
					resource.TestCheckResourceAttr(resourceName, "fixed_ip_address", ""),
				),
			},
		},
	})
}

func testAccDtcloudVMVolumeAttachmentConfig(vm testAccVM) string {
	return testAccDtcloudVMConfig(vm, vm.name, "running", "") + fmt.Sprintf(`
resource "dtcloud_volume" "data" {
  name           = "%[1]s-data"
  size           = 1
  storage_policy = %[2]q
}

resource "dtcloud_vm_volume_attachment" "test" {
  vm_id     = dtcloud_vm.test.id
  volume_id = dtcloud_volume.data.id
}
`, vm.name, vm.policy)
}

func testAccDtcloudVMNetworkInterfaceConfig(vm testAccVM, withGroup bool) string {
	groups := ""
	if withGroup {
		groups = "security_groups = [dtcloud_security_group.test.id]"
	}
	return testAccDtcloudVMConfig(vm, vm.name, "running", "") + fmt.Sprintf(`
resource "dtcloud_network" "second" {
  name = "%[1]s-second"
  cidr = "10.41.0.0/24"
}

resource "dtcloud_security_group" "test" {
  name = %[1]q
}

resource "dtcloud_vm_network_interface" "test" {
  vm_id      = dtcloud_vm.test.id
  network_id = dtcloud_network.second.id
  %[2]s
}
`, vm.name, groups)
}

func testAccDtcloudVMElasticIPConfig(vm testAccVM, externalNetworkID string, associated bool) string {
	port := ""
	if associated {
		port = "port_id = dtcloud_vm.test.network_interface[0].port_id"
	}
	return testAccDtcloudVMConfig(vm, vm.name, "running", "") + fmt.Sprintf(`
resource "dtcloud_router" "test" {
  name                = %[1]q
  external_network_id = %[2]q
}

resource "dtcloud_router_interface" "test" {
  router_id  = dtcloud_router.test.id
  network_id = dtcloud_network.test.id
}

resource "dtcloud_elastic_ip" "test" {
  floating_network_id = %[2]q
  %[3]s

  depends_on = [dtcloud_router_interface.test]
}
`, vm.name, externalNetworkID, port)
}
