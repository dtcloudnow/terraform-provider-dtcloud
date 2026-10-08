package vm_test

import (
	"testing"

	"github.com/dtcloudnow/terraform-provider-dtcloud/dtcloud/internal/acctest"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
)

// TestAccDtcloudVMDataSource_basic reads a machine back by id, finds it in the
// list, and reads its history, which has at least the create in it.
func TestAccDtcloudVMDataSource_basic(t *testing.T) {
	vm := newTestAccVM(t)
	resourceName := "dtcloud_vm.test"
	byID := "data.dtcloud_vm.test"
	listName := "data.dtcloud_vms.all"
	history := "data.dtcloud_vm_history.test"

	resource.ParallelTest(t, resource.TestCase{
		PreCheck:          func() { acctest.PreCheck(t) },
		ProviderFactories: acctest.ProviderFactories(),
		CheckDestroy:      testAccCheckVMDestroy,
		Steps: []resource.TestStep{
			{
				Config: testAccDtcloudVMConfig(vm, vm.name, "running", "") + `
data "dtcloud_vm" "test" {
  id = dtcloud_vm.test.id
}

data "dtcloud_vms" "all" {
  depends_on = [dtcloud_vm.test]
}

data "dtcloud_vm_history" "test" {
  vm_id = dtcloud_vm.test.id
}
`,
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttrPair(byID, "name", resourceName, "name"),
					resource.TestCheckResourceAttrPair(byID, "status", resourceName, "status"),
					resource.TestCheckResourceAttrPair(byID, "flavor_name", resourceName, "flavor_name"),
					resource.TestCheckResourceAttrPair(byID, "primary_ip", resourceName, "primary_ip"),
					resource.TestCheckResourceAttrPair(byID, "vcpus", resourceName, "vcpus"),
					resource.TestCheckTypeSetElemAttrPair(listName, "vms.*.id", resourceName, "id"),
					acctest.CheckListNotEmpty(history, "entries"),
					resource.TestCheckResourceAttrSet(history, "entries.0.activity"),
				),
			},
		},
	})
}
