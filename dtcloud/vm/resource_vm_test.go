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
					// Checked straight after the apply, before any refresh could paper
					// over it. Terraform plans a computed attribute as unchanged unless
					// CustomizeDiff marks it unknown, so without that these would still
					// hold the old flavor's numbers.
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
				// Only these are readable back from the details endpoint. key_name and
				// network are deliberately not ignored: both are recovered from the API,
				// and this step is what proves it. The rest cannot be — block_device
				// because the image id is never reported and image names are not unique,
				// user_data and script because nothing echoes them back, and the last
				// three because they only exist in configuration.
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

// TestOfflineDtcloudVM_userDataIsEncodedOnce pins where the base64 lives.
//
// The API refuses a raw cloud-config document — "'#cloud-config\n' is not a
// 'base64'" — so exactly one of the configuration and the provider has to
// encode it, and the provider does. Encoding it in the configuration as well
// costs nothing at apply time and is invisible afterwards: double-encoded text
// is still valid base64, the API accepts it, and the guest boots with the
// encoded string in place of its cloud-config. Nothing reports user_data back,
// so there is no drift to notice either.
//
// The fake decodes what arrives, which is the only place the two halves can be
// compared. Breaking either half fails this: drop encodeUserData and the fake
// rejects the raw document, encode in the configuration too and the decoded
// value is base64 rather than the document.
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

// TestOfflineDtcloudVM_isoInstallVolumes installs from an ISO onto a blank disk,
// booting either from the disk or from the installer, with the installer listed
// first. The platform lists an ISO install's disks before its cdrom, whichever
// boots, so volumes must be matched to devices by what they are, not by
// position: matched by position, the 10 GB device took the 20 GB one's size,
// and every plan -- destroy's as well -- failed on a volume that "cannot be
// decreased".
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
