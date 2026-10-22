package vm_test

import (
	"fmt"
	"net/http/httptest"
	"regexp"
	"testing"

	"github.com/dtcloudnow/terraform-provider-dtcloud/dtcloud/internal/acctest"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
)

// TestOfflineDtcloudVM_lifecycle drives create (including the wait for ACTIVE) →
// read → re-plan → in-place rename → ForceNew on flavor → import → destroy.
func TestOfflineDtcloudVM_lifecycle(t *testing.T) {
	api := newFakeVMAPI()
	server := httptest.NewServer(api)
	defer server.Close()

	resource.UnitTest(t, resource.TestCase{
		ProviderFactories: acctest.ProviderFactories(),
		CheckDestroy: func(*terraform.State) error {
			api.mu.Lock()
			defer api.mu.Unlock()
			for id, v := range api.vms {
				if !v.deleted {
					return fmt.Errorf("VM %s still exists in the API after destroy", id)
				}
			}
			return nil
		},
		Steps: []resource.TestStep{
			{
				Config: testVMConfig(server.URL, "tf-acc-vm", "flavor-small"),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("dtcloud_vm.test", "name", "tf-acc-vm"),
					resource.TestCheckResourceAttr("dtcloud_vm.test", "flavor_id", "flavor-small"),
					// Proves the create waiter ran: the first read reported BUILD, so
					// ACTIVE here means it polled until settled.
					resource.TestCheckResourceAttr("dtcloud_vm.test", "status", "ACTIVE"),
					resource.TestCheckResourceAttr("dtcloud_vm.test", "image", fakeVMImage),
					resource.TestCheckResourceAttr("dtcloud_vm.test", "image_os_type", fakeVMOsType),
					resource.TestCheckResourceAttr("dtcloud_vm.test", "ssh_key", fakeVMKeyName),
					resource.TestCheckResourceAttr("dtcloud_vm.test", "flavor_name", "flavor-small"),
					resource.TestCheckResourceAttr("dtcloud_vm.test", "vcpus", "1"),
					resource.TestCheckResourceAttr("dtcloud_vm.test", "ram", "512 MB"),
					resource.TestCheckResourceAttr("dtcloud_vm.test", "created_at", "2026-07-08T10:35:17Z"),

					// hotPlugEnabled and metadata come from the raw body; dt-go's typed
					// details struct carries neither.
					resource.TestCheckResourceAttr("dtcloud_vm.test", "enable_hot_plug", "false"),
					resource.TestCheckResourceAttr("dtcloud_vm.test", "metadata.ha_enabled", "true"),

					// The event log. `status` is missing from the list and only the
					// detail endpoint has it, which is why there are two.
					resource.TestCheckResourceAttr("data.dtcloud_vm_history.test", "entries.#", "2"),
					resource.TestCheckResourceAttr("data.dtcloud_vm_history.test", "entries.0.activity", "Start"),
					resource.TestCheckResourceAttr("data.dtcloud_vm_history.test", "entries.1.id", "hist-1"),
					resource.TestCheckNoResourceAttr("data.dtcloud_vm_history.test", "entries.0.status"),
					resource.TestCheckResourceAttr("data.dtcloud_vm_history_entry.first", "activity", "Create"),
					resource.TestCheckResourceAttr("data.dtcloud_vm_history_entry.first", "status", "Success"),

					// Read pulls these from their own endpoints, not from details.
					resource.TestCheckResourceAttr("dtcloud_vm.test", "primary_ip", "10.0.0.10"),
					resource.TestCheckResourceAttr("dtcloud_vm.test", "network_interface.#", "1"),
					resource.TestCheckResourceAttr("dtcloud_vm.test", "network_interface.0.primary_ip", "10.0.0.10"),
					resource.TestCheckResourceAttr("dtcloud_vm.test", "network_interface.0.is_public", "true"),
					resource.TestCheckResourceAttr("dtcloud_vm.test", "volume.#", "1"),
					resource.TestCheckResourceAttr("dtcloud_vm.test", "volume.0.size", "20"),
					resource.TestCheckResourceAttr("dtcloud_vm.test", "state", "running"),

					resource.TestCheckResourceAttr("data.dtcloud_vm.test", "primary_ip", "10.0.0.10"),
					resource.TestCheckResourceAttr("data.dtcloud_vm.test", "name", "tf-acc-vm"),
					resource.TestCheckResourceAttr("data.dtcloud_vm.test", "flavor_name", "flavor-small"),

					func(*terraform.State) error {
						api.mu.Lock()
						defer api.mu.Unlock()
						if len(api.createdNames) != 1 {
							return fmt.Errorf("expected exactly 1 VM to be created, got %d", len(api.createdNames))
						}
						return nil
					},
				),
			},
			{
				// Re-applying the same config must be a no-op.
				Config:   testVMConfig(server.URL, "tf-acc-vm", "flavor-small"),
				PlanOnly: true,
			},
			{
				// name is updatable, so this must NOT recreate the VM.
				Config: testVMConfig(server.URL, "tf-acc-vm-renamed", "flavor-small"),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("dtcloud_vm.test", "name", "tf-acc-vm-renamed"),
					func(*terraform.State) error {
						api.mu.Lock()
						defer api.mu.Unlock()
						if api.renames != 1 {
							return fmt.Errorf("expected 1 rename call, got %d", api.renames)
						}
						if len(api.createdNames) != 1 {
							return fmt.Errorf("rename should not have created a VM; %d creates seen", len(api.createdNames))
						}
						return nil
					},
				),
			},
			{
				// flavor_id now resizes in place; the VM must NOT be recreated.
				Config: testVMConfig(server.URL, "tf-acc-vm-renamed", "flavor-large") + vmOutputs,
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("dtcloud_vm.test", "flavor_id", "flavor-large"),
					resource.TestCheckResourceAttr("dtcloud_vm.test", "flavor_name", "flavor-large"),
					// Checked right after apply, before a refresh could hide it: without
					// CustomizeDiff marking them unknown, these would keep the old flavor's values.
					resource.TestCheckResourceAttr("dtcloud_vm.test", "vcpus", "4"),
					resource.TestCheckResourceAttr("dtcloud_vm.test", "ram", "8192 MB"),
					resource.TestCheckOutput("vm_vcpus", "4"),
					resource.TestCheckOutput("vm_ram", "8192 MB"),
					// The VM must end up running again: resizeVM stops it because the
					// platform requires that, and the power step restores the configured
					// state afterwards.
					resource.TestCheckResourceAttr("dtcloud_vm.test", "status", "ACTIVE"),
					func(*terraform.State) error {
						api.mu.Lock()
						defer api.mu.Unlock()
						if api.resizes != 1 {
							return fmt.Errorf("expected 1 resize call, got %d", api.resizes)
						}
						if len(api.createdNames) != 1 {
							return fmt.Errorf("resize must not recreate the VM; %d creates seen", len(api.createdNames))
						}
						// stop before the resize, start after it.
						if len(api.powerOps) < 2 {
							return fmt.Errorf("resize should have stopped then started the VM, got %v", api.powerOps)
						}
						last2 := api.powerOps[len(api.powerOps)-2:]
						if last2[0] != "softStop" || last2[1] != "start" {
							return fmt.Errorf("expected softStop then start around the resize, got %v", api.powerOps)
						}
						return nil
					},
				),
			},
			{
				// state drives the power actions.
				Config: testVMConfigState(server.URL, "tf-acc-vm-renamed", "flavor-large", "stopped"),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("dtcloud_vm.test", "state", "stopped"),
					resource.TestCheckResourceAttr("dtcloud_vm.test", "status", "SHUTOFF"),
					func(*terraform.State) error {
						api.mu.Lock()
						defer api.mu.Unlock()
						if len(api.powerOps) == 0 || api.powerOps[len(api.powerOps)-1] != "softStop" {
							return fmt.Errorf("expected a softStop (graceful_shutdown defaults to true), got %v", api.powerOps)
						}
						return nil
					},
				),
			},
			{
				// and back on again
				Config: testVMConfigState(server.URL, "tf-acc-vm-renamed", "flavor-large", "running"),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("dtcloud_vm.test", "state", "running"),
					resource.TestCheckResourceAttr("dtcloud_vm.test", "status", "ACTIVE"),
					func(*terraform.State) error {
						api.mu.Lock()
						defer api.mu.Unlock()
						if api.powerOps[len(api.powerOps)-1] != "start" {
							return fmt.Errorf("expected a start, got %v", api.powerOps)
						}
						return nil
					},
				),
			},
			{
				ResourceName:      "dtcloud_vm.test",
				ImportState:       true,
				ImportStateVerify: true,
				// Only these cannot be read back: block_device (the image id is not reported),
				// user_data and script (never echoed), and configuration-only arguments.
				// key_name and network are recovered, which this step proves.
				ImportStateVerifyIgnore: []string{
					"block_device", "user_data", "script",
					"is_gpu_image", "graceful_shutdown",
				},
			},
		},
	})
}

// TestOfflineDtcloudVM_createError checks that a VM landing in ERROR fails the
// apply promptly instead of blocking until the create timeout.
func TestOfflineDtcloudVM_createError(t *testing.T) {
	api := newFakeVMAPI()
	api.buildPolls = 0
	api.failWithError = true
	server := httptest.NewServer(api)
	defer server.Close()

	resource.UnitTest(t, resource.TestCase{
		ProviderFactories: acctest.ProviderFactories(),
		Steps: []resource.TestStep{
			{
				Config:      testVMConfig(server.URL, "tf-acc-vm-broken", "flavor-small"),
				ExpectError: regexp.MustCompile("entered ERROR state: Exceeded maximum number of retries"),
			},
		},
	})
}

// TestOfflineDtcloudVM_userDataAndScript pins a rule no schema can express:
// cloud-init is built from `script` only when `user_data` is absent, so setting
// both discards the script without a word.
func TestOfflineDtcloudVM_userDataAndScript(t *testing.T) {
	api := newFakeVMAPI()
	server := httptest.NewServer(api)
	defer server.Close()

	resource.UnitTest(t, resource.TestCase{
		ProviderFactories: acctest.ProviderFactories(),
		Steps: []resource.TestStep{
			{
				Config: acctest.ProviderConfig(server.URL) + `
resource "dtcloud_vm" "both" {
  name      = "tf-acc-both"
  flavor_id = "flavor-small"
  user_data = "#cloud-config\n"

  script {
    os       = "linux"
    password = "hunter2"
  }

  network {
    uuid            = "11111111-2222-3333-4444-555555555555"
    security_groups = ["sg-default"]

    fixed_ip {
      ip_version = 4
    }
  }

  block_device {
    boot_index            = 0
    volume_size           = 20
    source_type           = "image"
    device_type           = "disk"
    destination_type      = "volume"
    delete_on_termination = true
    volume_type           = "standard"
    uuid                  = "img-0001"
  }
}
`,
				ExpectError: regexp.MustCompile("user_data and script cannot both be set"),
			},
		},
	})
}

// TestOfflineDtcloudVM_userDataIsEncodedOnce: the provider base64-encodes
// user_data, so it must not also be encoded in the configuration. A double
// encoding would be accepted silently and the guest would get the encoded
// string. The fake decodes the request, so breaking either half fails the test.
func TestOfflineDtcloudVM_userDataIsEncodedOnce(t *testing.T) {
	api := newFakeVMAPI()
	server := httptest.NewServer(api)
	defer server.Close()

	const cloudConfig = "#cloud-config\npackage_update: true\n"

	resource.UnitTest(t, resource.TestCase{
		ProviderFactories: acctest.ProviderFactories(),
		Steps: []resource.TestStep{
			{
				Config: acctest.ProviderConfig(server.URL) + fmt.Sprintf(`
resource "dtcloud_vm" "userdata" {
  name      = "tf-acc-userdata"
  flavor_id = "flavor-small"
  user_data = %q
  // The fake reports a key on every VM, so the configuration has to carry it or
  // the follow-up plan proposes a replacement for a reason unrelated to this test.
  key_name = "tf-acc-key"

  network {
    uuid            = "11111111-2222-3333-4444-555555555555"
    security_groups = ["sg-default"]

    fixed_ip {
      ip_version = 4
    }
  }

  block_device {
    boot_index            = 0
    volume_size           = 20
    source_type           = "image"
    device_type           = "disk"
    destination_type      = "volume"
    delete_on_termination = true
    volume_type           = "standard"
    uuid                  = "img-0001"
  }
}
`, cloudConfig),
				Check: func(*terraform.State) error {
					api.mu.Lock()
					defer api.mu.Unlock()
					for _, v := range api.vms {
						if v.Name != "tf-acc-userdata" {
							continue
						}
						if v.userData != cloudConfig {
							return fmt.Errorf("the guest would receive %q, not the configured document %q",
								v.userData, cloudConfig)
						}
						return nil
					}
					return fmt.Errorf("the VM never reached the API")
				},
			},
		},
	})
}

// TestOfflineDtcloudVM_bootFromExistingVolume boots from a volume that already
// exists. Found live: the platform refuses volume_type for such a disk, so the
// field must not be sent — and must still be required for every other source.
func TestOfflineDtcloudVM_bootFromExistingVolume(t *testing.T) {
	api := newFakeVMAPI()
	server := httptest.NewServer(api)
	defer server.Close()

	vm := func(source, volumeType string) string {
		return acctest.ProviderConfig(server.URL) + fmt.Sprintf(`
resource "dtcloud_vm" "test" {
  name      = "tf-acc-volboot"
  flavor_id = "flavor-small"
  key_name  = "tf-acc-key"

  network {
    uuid            = "11111111-2222-3333-4444-555555555555"
    security_groups = ["sg-default"]
    fixed_ip {
      ip_version = 4
    }
  }

  block_device {
    boot_index            = 0
    volume_size           = 20
    source_type           = %q
    device_type           = "disk"
    destination_type      = "volume"
    delete_on_termination = false
    uuid                  = "vol-0001"
    %s
  }
}
`, source, volumeType)
	}

	resource.UnitTest(t, resource.TestCase{
		ProviderFactories: acctest.ProviderFactories(),
		Steps: []resource.TestStep{
			{
				Config:      vm("image", ""),
				PlanOnly:    true,
				ExpectError: regexp.MustCompile(`volume_type is required unless source_type is "volume"`),
			},
			{
				Config: vm("volume", ""),
				Check: func(*terraform.State) error {
					api.mu.Lock()
					defer api.mu.Unlock()
					if n := len(api.createTypes); n != 1 || api.createTypes[0] != "volume" {
						return fmt.Errorf("create requests carried type %q, want one \"volume\"", api.createTypes)
					}
					return nil
				},
			},
			{
				Config:   vm("volume", ""),
				PlanOnly: true,
			},
		},
	})
}

// TestOfflineDtcloudVM_credentialsNotAskedForAnISO keeps asking for key_name,
// user_data or script, except for an install from an ISO: the installer runs on
// the console and none of the three reaches it.
func TestOfflineDtcloudVM_credentialsNotAskedForAnISO(t *testing.T) {
	api := newFakeVMAPI()
	server := httptest.NewServer(api)
	defer server.Close()

	vm := func(deviceType string) string {
		return acctest.ProviderConfig(server.URL) + fmt.Sprintf(`
resource "dtcloud_vm" "test" {
  name      = "tf-acc-nocreds"
  flavor_id = "flavor-small"

  network {
    uuid            = "11111111-2222-3333-4444-555555555555"
    security_groups = ["sg-default"]
    fixed_ip {
      ip_version = 4
    }
  }

  block_device {
    boot_index            = 0
    volume_size           = 20
    source_type           = "image"
    device_type           = %q
    destination_type      = "volume"
    delete_on_termination = true
    volume_type           = "standard"
    uuid                  = "img-0001"
  }
}
`, deviceType)
	}

	resource.UnitTest(t, resource.TestCase{
		ProviderFactories: acctest.ProviderFactories(),
		Steps: []resource.TestStep{
			{
				Config:      vm("disk"),
				PlanOnly:    true,
				ExpectError: regexp.MustCompile(`one of key_name, user_data or script is required`),
			},
			{
				Config:             vm("cdrom"),
				PlanOnly:           true,
				ExpectNonEmptyPlan: true,
			},
		},
	})
}

// TestOfflineDtcloudVM_isoInstallVolumes: an ISO install lists disks before the
// cdrom whatever boots, so volumes must be matched by size and policy, not
// position. Matched by position, every plan, destroy included, failed with
// "cannot be decreased".
func TestOfflineDtcloudVM_isoInstallVolumes(t *testing.T) {
	for name, tc := range map[string]struct {
		cdromBoot, cdromSize, diskBoot, diskSize int
	}{
		// The fake reports the device with boot_index 0 at 20 GB.
		"boot from disk":  {cdromBoot: 1, cdromSize: 10, diskBoot: 0, diskSize: 20},
		"boot from cdrom": {cdromBoot: 0, cdromSize: 20, diskBoot: 1, diskSize: 64},
	} {
		t.Run(name, func(t *testing.T) {
			api := newFakeVMAPI()
			server := httptest.NewServer(api)
			defer server.Close()

			config := acctest.ProviderConfig(server.URL) + fmt.Sprintf(`
resource "dtcloud_vm" "test" {
  name      = "tf-acc-iso-install"
  flavor_id = "flavor-small"

  network {
    uuid            = "11111111-2222-3333-4444-555555555555"
    security_groups = ["sg-default"]
    fixed_ip {
      ip_version = 4
    }
  }

  block_device {
    boot_index            = %d
    volume_size           = %d
    source_type           = "image"
    device_type           = "cdrom"
    destination_type      = "volume"
    delete_on_termination = true
    volume_type           = "standard"
    uuid                  = "img-0001"
  }
  block_device {
    boot_index            = %d
    volume_size           = %d
    source_type           = "blank"
    device_type           = "disk"
    destination_type      = "volume"
    delete_on_termination = true
    volume_type           = "standard"
  }
}
`, tc.cdromBoot, tc.cdromSize, tc.diskBoot, tc.diskSize)

			resource.UnitTest(t, resource.TestCase{
				ProviderFactories: acctest.ProviderFactories(),
				Steps: []resource.TestStep{
					{
						Config: config,
						Check: resource.ComposeTestCheckFunc(
							resource.TestCheckResourceAttr("dtcloud_vm.test", "block_device.0.volume_size", fmt.Sprint(tc.cdromSize)),
							resource.TestCheckResourceAttr("dtcloud_vm.test", "block_device.0.uuid", "img-0001"),
							resource.TestCheckResourceAttr("dtcloud_vm.test", "block_device.1.volume_size", fmt.Sprint(tc.diskSize)),
						),
					},
					{
						Config:   config,
						PlanOnly: true,
					},
				},
			})
		})
	}
}

// TestOfflineDtcloudVM_notDeletedMidTransition destroys a VM that is still
// rebooting. The delete must wait for the reboot to finish rather than land in
// the middle of it.
func TestOfflineDtcloudVM_notDeletedMidTransition(t *testing.T) {
	api := newFakeVMAPI()
	server := httptest.NewServer(api)
	defer server.Close()

	config := acctest.ProviderConfig(server.URL) + `
resource "dtcloud_vm" "test" {
  name      = "tf-acc-busy"
  flavor_id = "flavor-small"
  key_name  = "tf-acc-key"

  network {
    uuid            = "11111111-2222-3333-4444-555555555555"
    security_groups = ["sg-default"]
    fixed_ip {
      ip_version = 4
    }
  }

  block_device {
    boot_index            = 0
    volume_size           = 20
    source_type           = "image"
    device_type           = "disk"
    destination_type      = "volume"
    delete_on_termination = true
    volume_type           = "standard"
    uuid                  = "img-0001"
  }
}
`
	resource.UnitTest(t, resource.TestCase{
		ProviderFactories: acctest.ProviderFactories(),
		CheckDestroy: func(*terraform.State) error {
			api.mu.Lock()
			defer api.mu.Unlock()
			if api.deletesWhileBusy > 0 {
				return fmt.Errorf("%d delete(s) reached the VM while it was rebooting", api.deletesWhileBusy)
			}
			for id, v := range api.vms {
				if !v.deleted {
					return fmt.Errorf("VM %s survived the destroy", id)
				}
			}
			return nil
		},
		Steps: []resource.TestStep{
			{
				Config: config,
				Check: func(*terraform.State) error {
					// Busy through the post-step refresh and plan, and into the destroy.
					api.mu.Lock()
					defer api.mu.Unlock()
					for _, v := range api.vms {
						v.busyPolls = 8
					}
					return nil
				},
			},
		},
	})
}

// basicVMConfig is a VM booting from an image, with credentials and security
// groups spliced in as HCL.
func basicVMConfig(endpoint, credentials, groups string) string {
	return acctest.ProviderConfig(endpoint) + fmt.Sprintf(`
resource "dtcloud_vm" "test" {
  name      = "tf-acc-basic"
  flavor_id = "flavor-small"
%s

  network {
    uuid            = "11111111-2222-3333-4444-555555555555"
    security_groups = %s

    fixed_ip {
      ip_version = 4
    }
  }

  block_device {
    boot_index            = 0
    volume_size           = 20
    source_type           = "image"
    device_type           = "disk"
    destination_type      = "volume"
    delete_on_termination = true
    volume_type           = "standard"
    uuid                  = "img-0001"
  }
}
`, credentials, groups)
}

// TestOfflineDtcloudVM_securityGroupOrderKept: the platform lists a port's
// groups in its own order. The configured order must survive the read, or
// every plan shows the list being reordered.
func TestOfflineDtcloudVM_securityGroupOrderKept(t *testing.T) {
	api := newFakeVMAPI()
	server := httptest.NewServer(api)
	defer server.Close()

	config := basicVMConfig(server.URL, `  key_name  = "tf-acc-key"`, `["sg-a", "sg-b"]`)
	resource.UnitTest(t, resource.TestCase{
		ProviderFactories: acctest.ProviderFactories(),
		Steps: []resource.TestStep{
			{
				Config: config,
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("dtcloud_vm.test", "network.0.security_groups.0", "sg-a"),
					resource.TestCheckResourceAttr("dtcloud_vm.test", "network.0.security_groups.1", "sg-b"),
				),
			},
			{
				Config:   config,
				PlanOnly: true,
			},
			{
				// A group really removed outside Terraform still shows.
				PreConfig: func() {
					api.mu.Lock()
					defer api.mu.Unlock()
					for _, v := range api.vms {
						v.ifaces[0].SecGroups = []string{"sg-a"}
					}
				},
				Config:             config,
				PlanOnly:           true,
				ExpectNonEmptyPlan: true,
			},
		},
	})
}

// TestOfflineDtcloudVM_credentialsCheckedOnReplace: key_name is ForceNew, so
// removing the last of key_name, user_data and script from an existing VM plans
// a replacement nothing can log in to. The SDK plans a replacement as a create,
// so the create-time check refuses it; this pins that.
func TestOfflineDtcloudVM_credentialsCheckedOnReplace(t *testing.T) {
	api := newFakeVMAPI()
	server := httptest.NewServer(api)
	defer server.Close()

	resource.UnitTest(t, resource.TestCase{
		ProviderFactories: acctest.ProviderFactories(),
		Steps: []resource.TestStep{
			{
				Config: basicVMConfig(server.URL, `  key_name  = "tf-acc-key"`, `["sg-default"]`),
			},
			{
				Config:      basicVMConfig(server.URL, "", `["sg-default"]`),
				PlanOnly:    true,
				ExpectError: regexp.MustCompile(`one of key_name, user_data or script is required`),
			},
		},
	})
}

// TestOfflineDtcloudVM_importPlansCleanWhateverTheOrder: an import cannot know
// the order the configuration lists security groups in. A list that only
// differs in order must still plan clean.
func TestOfflineDtcloudVM_importPlansCleanWhateverTheOrder(t *testing.T) {
	api := newFakeVMAPI()
	server := httptest.NewServer(api)
	defer server.Close()

	config := basicVMConfig(server.URL, `  key_name  = "tf-acc-key"`, `["sg-b", "sg-a"]`)
	resource.UnitTest(t, resource.TestCase{
		ProviderFactories: acctest.ProviderFactories(),
		Steps: []resource.TestStep{
			{Config: config},
			{
				// Forget the VM without destroying it...
				Config: acctest.ProviderConfig(server.URL) + `
removed {
  from = dtcloud_vm.test
  lifecycle {
    destroy = false
  }
}
`,
			},
			{
				// ...and import it back the way a customer would. Only the order of
				// the groups differs, so nothing may be sent to change them.
				Config: config + fmt.Sprintf(`
import {
  to = dtcloud_vm.test
  id = "%s-0"
}
`, fakeVMID),
				Check: func(*terraform.State) error {
					api.mu.Lock()
					defer api.mu.Unlock()
					if api.groupUpdates != 0 {
						return fmt.Errorf("security groups were updated %d times for a reordering", api.groupUpdates)
					}
					return nil
				},
			},
			{
				Config:   config,
				PlanOnly: true,
			},
		},
	})
}

// TestOfflineDtcloudVM_statusFollowsStateChange: stopping a VM changes status,
// so anything reading it must see SHUTOFF after the same apply, not one later.
func TestOfflineDtcloudVM_statusFollowsStateChange(t *testing.T) {
	api := newFakeVMAPI()
	server := httptest.NewServer(api)
	defer server.Close()

	output := "\noutput \"status\" {\n  value = dtcloud_vm.test.status\n}\n"
	resource.UnitTest(t, resource.TestCase{
		ProviderFactories: acctest.ProviderFactories(),
		Steps: []resource.TestStep{
			{
				Config: testVMConfigState(server.URL, "tf-acc-power", "flavor-small", "running") + output,
				Check:  resource.TestCheckOutput("status", "ACTIVE"),
			},
			{
				Config: testVMConfigState(server.URL, "tf-acc-power", "flavor-small", "stopped") + output,
				Check:  resource.TestCheckOutput("status", "SHUTOFF"),
			},
			{
				Config: testVMConfigState(server.URL, "tf-acc-power", "flavor-small", "running") + output,
				Check:  resource.TestCheckOutput("status", "ACTIVE"),
			},
		},
	})
}
