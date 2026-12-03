# Changelog

## 26.0.1

NOTES:

* **`project_id` is now required when the API key reaches more than one project
  in the region.** The API works in the project last selected for the key's
  user -- the one the console shows -- so a configuration without `project_id`
  followed whatever was selected there. The provider now refuses to start
  without it, and its error lists the projects with their ids. With a single
  project nothing changes. Setting `project_id` switches the user's selected
  project, and the console shows that project too afterwards.
* `project_id` belongs to the configuration, not to the machine: it is read from
  the `provider` block or `DTCLOUD_PROJECT_ID`, never from `config.yaml`, so two
  configurations on one machine can work in two projects. `configure` asks which
  project to use and prints the `project_id` line for the provider block instead
  of saving it. A `project_id` left in `config.yaml` is reported with the line to
  move.
* Upgrading from 26.0.0: resources get their project recorded on the first
  refresh. Run the first plan with `project_id` set to the project they live in.
  A resource that is not found while the key reaches other projects stops the run
  instead of being planned again, since it may live in one of them.
* Two configurations with different `project_id` and the same API key cannot run
  at the same moment, because the selection belongs to the key's user. Give each
  project its own sub-user and key, saved as `configure -profile` profiles, to
  run them side by side.
* Kubernetes clusters cannot be upgraded on the platform, so changing
  `kubernetes_version` replaces the cluster.

FEATURES:

* **New Resource:** `dtcloud_kubernetes_cluster`
* **New Resource:** `dtcloud_kubernetes_node_group`
* **New Data Source:** `dtcloud_kubernetes_cluster`
* **New Data Source:** `dtcloud_kubernetes_clusters`
* **New Data Source:** `dtcloud_kubernetes_kubeconfig`
* **New Data Source:** `dtcloud_kubernetes_versions`
* **New Resource:** `dtcloud_vpn` -- a site-to-site IPsec VPN from a router to a
  peer gateway, with its IKE and IPsec policies.
* **New Data Source:** `dtcloud_vpn`
* **New Data Source:** `dtcloud_vpns`
* **New Resource:** `dtcloud_s3_bucket` -- an object storage bucket with its
  versioning, lifecycle rules and CORS rules.
* **New Resource:** `dtcloud_s3_bucket_policy`
* **New Resource:** `dtcloud_s3_access_key` -- an access key on an S3 service,
  for an application to use.
* provider: New optional `s3` block (`DTCLOUD_S3_ENDPOINT`,
  `DTCLOUD_S3_ACCESS_KEY`, `DTCLOUD_S3_SECRET_KEY`, `DTCLOUD_S3_REGION`) for
  the object storage resources, which talk S3 to the service's own endpoint.
  Configurations without them need none of it.
* provider: New `project_id` argument (`DTCLOUD_PROJECT_ID`). The project is
  settled when the provider starts, and if it is switched elsewhere while
  Terraform runs -- in the console, say -- the run stops instead of sending its
  requests to the other project.
* All resources: New computed `project_id` attribute recording the project the
  resource lives in. A run configured for another project refuses to touch it,
  instead of finding it missing and planning to build it again.

ENHANCEMENTS:

* provider: `api_endpoint` defaults to production,
  `https://console.dt.net.tr/api/v1`, instead of being required. Set it, or
  `DTCLOUD_API_URL` or the configuration file's `base_url`, to work in another
  environment.
* data-source/dtcloud_projects: `active_project_id` and `active_project_name`
  report the project the provider actually works in.
* resource/dtcloud_image: New `source_snapshot_id` argument to build an image from
  a volume snapshot. `source_volume_id` is now optional (exactly one of the two is
  required); `disk_format` is required with a volume and refused with a
  snapshot, whose format the platform chooses.
* resource/dtcloud_lb: `floating_ip = "NEW"` together with `external_network_id`
  allocates a public address and attaches it to the VIP, and the address is
  released when the load balancer is destroyed. The address of an existing,
  unassigned elastic IP can be given instead and outlives the load balancer. New
  computed `floating_ip_allocated` attribute. Both mistakes the API only found
  after building the load balancer -- `"NEW"` without `external_network_id`, an
  address not in the project -- are caught first.
* resource/dtcloud_lb: `vip_port_id` is read back on every refresh, so a
  `dtcloud_elastic_ip` can be attached to the load balancer through it.
* resource/dtcloud_lb_balancing_pool: The listener's settings (connection limit,
  allowed CIDRs, headers, timeouts), the pool's algorithm and session
  persistence, the health monitor's settings and the members now change in place
  instead of replacing the pool. New `update` timeout.
* resource/dtcloud_network: New `no_gateway` argument. `allocation_pools = []`
  removes every allocation pool, and `dns_nameservers` can be removed. The block
  syntax for `allocation_pools` still works.
* resource/dtcloud_router: Removing `external_network_id` detaches the external
  gateway, and setting it again attaches one. It is still required on create.
* resource/dtcloud_router_static_route: `destination` and `next_hop` change in
  place instead of replacing the route. New `update` timeout.
* resource/dtcloud_vm: Booting from an existing volume is supported:
  `block_device.volume_type` is optional and left out for `source_type =
  "volume"`.
* resource/dtcloud_vm: `key_name`, `user_data` or `script` is no longer required
  for an install from an ISO (a `block_device` with `device_type = "cdrom"`).

BUG FIXES:

* provider: A single gateway error (such as `502 Bad Gateway`) while waiting for
  a change to finish failed the apply, although the change itself went through.
  A resource being created was then marked tainted and replaced on the next
  apply. The waits of VMs, volumes, snapshots, images, networks, routers,
  elastic IPs and load balancers now keep polling through up to five such
  errors in a row, as Kubernetes clusters already did.
* data-source/dtcloud_regions: Reading it moved the provider to the first
  region listed, so every later call of the same run went to that region:
  reads came back empty or failed ("is not a valid project"), and creates could
  land there. The region is now left as configured.
* resource/dtcloud_lb: `floating_ip` was sent under a field name the API ignores,
  so no address was ever attached on create.
* resource/dtcloud_lb: A load balancer in `ERROR` can be destroyed. A load
  balancer in a transition is still waited for.
* resource/dtcloud_lb_listener: `timeout_client_data`, `timeout_member_connect`
  and `timeout_member_data` were sent to the update endpoint in milliseconds
  although it takes seconds, so they arrived 1000 times too long and every plan
  showed a change. Values that are not whole seconds are refused at plan time.
* resource/dtcloud_lb_listener, resource/dtcloud_lb_pool,
  resource/dtcloud_lb_health_monitor, resource/dtcloud_lb_member,
  resource/dtcloud_lb_balancing_pool: Creates and deletes on the same load
  balancer run one at a time. Run together, members could record each other's
  ids and balancing pools could be left half deleted.
* resource/dtcloud_lb, resource/dtcloud_lb_listener, resource/dtcloud_lb_pool,
  resource/dtcloud_lb_health_monitor, resource/dtcloud_lb_member,
  resource/dtcloud_lb_balancing_pool: Destroying them after the load balancer
  had been deleted outside Terraform waited about two minutes and then failed,
  leaving them in state. They now count as deleted.
* resource/dtcloud_router_interface: Destroying an interface that had been
  detached outside Terraform failed with `RouterInterfaceNotFound`. It now counts
  as detached.
* resource/dtcloud_security_group: Renaming a group that has no description
  failed. A description of only spaces is refused at plan time.
* resource/dtcloud_image: Setting `os_distro` on an image that did not have the
  property failed with a conflict.
* resource/dtcloud_router_static_route: An update is checked against the route
  table before and after it is sent, because the API answers success for a route
  it does not find.
* resource/dtcloud_vm: A machine booted from an existing volume was planned for
  replacement on every run, because the boot disk's `uuid` was overwritten with
  the image id.
* resource/dtcloud_vm: With more than one `block_device`, volumes were matched to
  devices by position. The platform lists an ISO install's disks before its
  cdrom, so every plan of such a machine -- destroy included -- failed with
  "volume_size cannot be decreased". Volumes are now matched by size and storage
  policy.
* resource/dtcloud_vm: A destroy waits for a build, reboot, migration or resize
  in progress to finish instead of sending the delete in the middle of it.
* resource/dtcloud_vm, resource/dtcloud_vm_network_interface: With two or more
  `security_groups`, every plan showed the list being reordered, because the
  platform reports a port's groups in its own order. A list that only differs
  in order no longer shows a change, after an import as well.
* resource/dtcloud_vm: After a `state` change, anything referencing `status` --
  an output, another resource -- got the old value, and only the next run
  caught up. `status` now shows as known after apply in such a plan.
* resource/dtcloud_lb: With `floating_ip = "NEW"`, anything referencing
  `floating_ip` in the apply that created the load balancer got `NEW` instead of
  the address, and the create could finish before the platform attached it. The
  address is now planned as unknown and the create waits until it is reported.
* resource/dtcloud_lb_pool, resource/dtcloud_lb_member,
  resource/dtcloud_lb_health_monitor, resource/dtcloud_lb_listener: A sibling
  referenced by its `id` (`<lb-id>:<child-id>`) instead of `listener_id` or
  `pool_id` planned a replacement on every run. Both forms are now equivalent.
* resource/dtcloud_snapshot: Retyping the source volume changed the reported
  `storage_policy` of its existing snapshots, so a volume restored with
  `storage_policy = dtcloud_snapshot.x.storage_policy` was retyped too. The
  snapshot keeps the policy it was taken on.
* resource/dtcloud_kubernetes_cluster, resource/dtcloud_kubernetes_node_group:
  Right after a request the platform can still show the previous result, so
  deleting a cluster whose create had failed could stop with "is CREATE_FAILED".
  A failed status from before the request is no longer taken for the new one.
* provider: `terraform-provider-dtcloud configure` run without input (from a script or
  CI) with a key that reaches several projects and no `-project-id` asked for a
  project forever. It now stops and asks for `-project-id`.
* provider: The error for a project switched during a run names every cause,
  including a second `provider` block with another `project_id`, and how to
  work in two projects at once.
* resource/dtcloud_lb: A refresh no longer lists every load balancer of the
  project to find the VIP port; the port is read once, at create or import.
* docs: Examples no longer name storage policies that do not exist everywhere;
  they take one from `dtcloud_storage_policies`.
* docs: `dtcloud_kubernetes_cluster` explains node groups and autoscaling up
  front, with an example. `dtcloud_network` has a section on the subnet it
  manages.
* docs: The `configure` command was shown as if it were on the `PATH`, where
  Terraform never puts it. The guide, the provider page and the README now show
  how to run it from the folder `terraform init` downloads it into.
* docs: `dtcloud_lb` explains how to attach a `dtcloud_elastic_ip` from the same
  configuration (its `port_id` set to `vip_port_id`): putting its address into
  `floating_ip` made the elastic IP detach it again on the next apply.
  `dtcloud_security_group_rule` warns against declaring the default egress
  rules every group already has. `dtcloud_router_static_route` notes that its id
  changes with the route, and that the plan cannot show the new one.
* docs: The `dtcloud_image` page and example described the removed file upload
  and did not validate; the `dtcloud_lb_balancing_pool` example did not match the
  schema. The documented delete timeouts of `dtcloud_lb` and
  `dtcloud_lb_balancing_pool` now match the code. The `dtcloud_vm` page explains
  the boot order an ISO install needs: the blank disk at `boot_index = 0`, the
  cdrom at `boot_index = 1`.

## 26.0.0

First public release. The provider manages DT Cloud (CMP) infrastructure through
the `dt-go` SDK. Versions follow the DT Cloud release year: the major is the
year. The examples pin `~> 26.0.0`, which takes the patch releases of 26.0.0 and
leaves every larger step to a deliberate change.

NOTES:

* Credentials resolve highest first from the `provider` block, the `DTCLOUD_*`
  environment variables, and `~/.config/terraform-provider-dtcloud/config.yaml`,
  which `terraform-provider-dtcloud configure` writes. The environment wins over
  the file so a build agent never inherits a developer's account.
* `configure` defaults to the production endpoint. Pass `--api-url` to point it
  at another environment; credentials are verified against that endpoint before
  anything is written.
* Every resource supports `terraform import`.

FEATURES:

* **New Resource:** `dtcloud_elastic_ip`
* **New Resource:** `dtcloud_image`
* **New Resource:** `dtcloud_lb`
* **New Resource:** `dtcloud_lb_balancing_pool`
* **New Resource:** `dtcloud_lb_health_monitor`
* **New Resource:** `dtcloud_lb_listener`
* **New Resource:** `dtcloud_lb_member`
* **New Resource:** `dtcloud_lb_pool`
* **New Resource:** `dtcloud_network`
* **New Resource:** `dtcloud_router`
* **New Resource:** `dtcloud_router_interface`
* **New Resource:** `dtcloud_router_static_route`
* **New Resource:** `dtcloud_security_group`
* **New Resource:** `dtcloud_security_group_rule`
* **New Resource:** `dtcloud_snapshot`
* **New Resource:** `dtcloud_ssh_key`
* **New Resource:** `dtcloud_vm`
* **New Resource:** `dtcloud_vm_network_interface`
* **New Resource:** `dtcloud_vm_volume_attachment`
* **New Resource:** `dtcloud_volume`
* **New Data Source:** `dtcloud_elastic_ip`
* **New Data Source:** `dtcloud_elastic_ips`
* **New Data Source:** `dtcloud_flavors`
* **New Data Source:** `dtcloud_image`
* **New Data Source:** `dtcloud_image_versions`
* **New Data Source:** `dtcloud_images`
* **New Data Source:** `dtcloud_lb`
* **New Data Source:** `dtcloud_lb_flavors`
* **New Data Source:** `dtcloud_lb_vms`
* **New Data Source:** `dtcloud_lbs`
* **New Data Source:** `dtcloud_my_ip`
* **New Data Source:** `dtcloud_network`
* **New Data Source:** `dtcloud_networks`
* **New Data Source:** `dtcloud_project_limits`
* **New Data Source:** `dtcloud_project_quotas`
* **New Data Source:** `dtcloud_projects`
* **New Data Source:** `dtcloud_regions`
* **New Data Source:** `dtcloud_router`
* **New Data Source:** `dtcloud_router_interfaces`
* **New Data Source:** `dtcloud_router_static_routes`
* **New Data Source:** `dtcloud_routers`
* **New Data Source:** `dtcloud_security_group`
* **New Data Source:** `dtcloud_security_groups`
* **New Data Source:** `dtcloud_snapshot`
* **New Data Source:** `dtcloud_snapshots`
* **New Data Source:** `dtcloud_ssh_key`
* **New Data Source:** `dtcloud_ssh_keys`
* **New Data Source:** `dtcloud_storage_policies`
* **New Data Source:** `dtcloud_vm`
* **New Data Source:** `dtcloud_vm_history`
* **New Data Source:** `dtcloud_vm_history_entry`
* **New Data Source:** `dtcloud_vms`
* **New Data Source:** `dtcloud_volume`
* **New Data Source:** `dtcloud_volume_snapshots`
* **New Data Source:** `dtcloud_volumes`
