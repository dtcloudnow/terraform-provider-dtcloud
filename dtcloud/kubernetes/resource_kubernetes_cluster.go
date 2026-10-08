package kubernetes

import (
	"context"
	"fmt"
	"net"
	"net/url"
	"strings"
	"time"

	dtgo "github.com/dtcloudnow/dt-go/v26"
	"github.com/dtcloudnow/terraform-provider-dtcloud/dtcloud/config"
	"github.com/dtcloudnow/terraform-provider-dtcloud/dtcloud/internal/dterr"
	"github.com/hashicorp/go-cty/cty"
	"github.com/hashicorp/terraform-plugin-sdk/v2/diag"
	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/schema"
	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/validation"
)

// ResourceDtcloudKubernetesCluster manages a Kubernetes cluster together with
// its default worker node group. Further worker groups are
// dtcloud_kubernetes_node_group resources.
//
// In place: the default worker group's size or autoscaling bounds. Everything
// else is fixed when the cluster is built, the Kubernetes version included: the
// platform does not offer upgrades yet.
//
// network_id, subnet_id, external_network_id, floating_ip_enabled,
// master_lb_floating_ip_enabled, monitoring_enabled and labels are never
// reported back, so they cannot drift and an import recovers only the network.
func ResourceDtcloudKubernetesCluster() *schema.Resource {
	return &schema.Resource{
		Description: "Manages a Kubernetes cluster: its control plane, its default worker node group, and a kubeconfig to reach it.",

		CreateContext: resourceDtcloudKubernetesClusterCreate,
		ReadContext:   resourceDtcloudKubernetesClusterRead,
		UpdateContext: resourceDtcloudKubernetesClusterUpdate,
		DeleteContext: resourceDtcloudKubernetesClusterDelete,
		Importer: &schema.ResourceImporter{
			StateContext: schema.ImportStatePassthroughContext,
		},

		Schema: map[string]*schema.Schema{
			"name": {
				Type:         schema.TypeString,
				Required:     true,
				ForceNew:     true,
				ValidateFunc: validation.StringMatch(nameRule, "name "+nameRuleMessage),
				Description:  "Name of the cluster. It " + nameRuleMessage + ".",
			},
			"kubernetes_version": {
				Type:         schema.TypeString,
				Required:     true,
				ForceNew:     true,
				ValidateFunc: validation.StringMatch(versionRule, `must look like "v1.33.10"`),
				Description: "Kubernetes version, such as `v1.33.10`; `dtcloud_kubernetes_versions` lists the ones on offer. " +
					"The platform does not upgrade a cluster in place, so changing it builds a new cluster.",
			},
			"key_name": {
				Type:         schema.TypeString,
				Required:     true,
				ForceNew:     true,
				ValidateFunc: validation.NoZeroValues,
				Description:  "Name of the SSH key installed on every node.",
			},

			"network_id": {
				Type:         schema.TypeString,
				Required:     true,
				ForceNew:     true,
				ValidateFunc: validation.IsUUID,
				Description:  "Virtual network the nodes are placed on. It needs a router to `external_network_id`: the nodes pull their images from the internet.",
			},
			"subnet_id": {
				Type:         schema.TypeString,
				Optional:     true,
				Computed:     true,
				ForceNew:     true,
				ValidateFunc: validation.IsUUID,
				Description:  "Subnet of `network_id` the nodes take their addresses from. Defaults to the network's subnet.",
			},
			"external_network_id": {
				Type:         schema.TypeString,
				Required:     true,
				ForceNew:     true,
				ValidateFunc: validation.IsUUID,
				Description:  "Public network the cluster's floating IPs and load balancers take their addresses from.",
			},
			"floating_ip_enabled": {
				Type:     schema.TypeBool,
				Optional: true,
				Default:  false,
				ForceNew: true,
				Description: "Give the nodes public addresses. Without one the Kubernetes API of a cluster without `high_availability` " +
					"is reachable only from inside its network. Each address counts against the public IP quota.",
			},
			"worker_floating_ip_disabled": {
				Type:        schema.TypeBool,
				Optional:    true,
				Default:     false,
				ForceNew:    true,
				Description: "Keep the worker nodes private while the control plane gets public addresses. Needs `floating_ip_enabled`.",
			},
			"high_availability": {
				Type:     schema.TypeBool,
				Optional: true,
				Default:  false,
				ForceNew: true,
				Description: "Run three control plane nodes behind a load balancer instead of one. " +
					"The load balancer uses the platform's active-standby flavor, the one a high-availability `dtcloud_lb` uses.",
			},
			"master_lb_floating_ip_enabled": {
				Type:     schema.TypeBool,
				Optional: true,
				ForceNew: true,
				Description: "Give the control plane's load balancer a public address, which is what makes the Kubernetes API reachable from outside a high-availability cluster. " +
					"Needs `high_availability`. Left unset, the platform decides.",
			},

			"master_flavor": {
				Type:         schema.TypeString,
				Required:     true,
				ForceNew:     true,
				ValidateFunc: validation.NoZeroValues,
				Description:  "Flavor name of the control plane nodes, such as `medium`. The platform refuses the smallest flavors here.",
			},
			"worker_flavor": {
				Type:         schema.TypeString,
				Required:     true,
				ForceNew:     true,
				ValidateFunc: validation.NoZeroValues,
				Description:  "Flavor name of the default worker group's nodes, such as `small`.",
			},
			"worker_count": {
				Type:          schema.TypeInt,
				Optional:      true,
				Computed:      true,
				ValidateFunc:  validation.IntAtLeast(1),
				ConflictsWith: []string{"worker_autoscaling"},
				Description: "Number of nodes in the default worker group. Can be changed in place. " +
					"Required unless `worker_autoscaling` is set, in which case it reports the size the autoscaler chose.",
			},
			"worker_autoscaling": autoscalingSchema("Let the autoscaler size the default worker group between two bounds, instead of `worker_count`. Needs `autoscaling_enabled`. Can be added, changed and removed in place; removing it keeps the current size."),
			"autoscaling_enabled": {
				Type:     schema.TypeBool,
				Optional: true,
				Default:  false,
				ForceNew: true,
				Description: "Install the cluster autoscaler. Required for any node group of the cluster to autoscale, " +
					"the default one included.",
			},

			"storage_policy": {
				Type:         schema.TypeString,
				Required:     true,
				ForceNew:     true,
				ValidateFunc: validation.NoZeroValues,
				Description:  "Storage policy of every node's disks; `dtcloud_storage_policies` lists them.",
			},
			"container_volume_size": {
				Type:         schema.TypeInt,
				Required:     true,
				ForceNew:     true,
				ValidateFunc: validation.IntBetween(3, 8192),
				Description:  "Size in GB of each node's volume for container images and data, between 3 and 8192.",
			},
			"monitoring_enabled": {
				Type:        schema.TypeBool,
				Optional:    true,
				Default:     false,
				ForceNew:    true,
				Description: "Turn on the platform's monitoring for the cluster.",
			},
			"labels": {
				Type:     schema.TypeMap,
				Optional: true,
				ForceNew: true,
				Elem:     &schema.Schema{Type: schema.TypeString},
				Description: "Extra cluster labels. They are applied last, so one with the name of a platform label replaces it -- " +
					"a way to break a cluster, so use it only with a label you know. Never reported back.",
			},

			"status": {
				Type:        schema.TypeString,
				Computed:    true,
				Description: "Status of the cluster, such as `CREATE_COMPLETE` or `UPDATE_IN_PROGRESS`.",
			},
			"master_count": {
				Type:        schema.TypeInt,
				Computed:    true,
				Description: "Number of control plane nodes: 3 with `high_availability`, 1 without.",
			},
			"boot_volume_size": {
				Type:        schema.TypeInt,
				Computed:    true,
				Description: "Size in GB of each node's system volume, set by the platform for the Kubernetes version.",
			},
			"worker_node_group_id": {
				Type:        schema.TypeString,
				Computed:    true,
				Description: "ID of the default worker node group.",
			},
			"kubeconfig": {
				Type:      schema.TypeMap,
				Computed:  true,
				Sensitive: true,
				Elem:      &schema.Schema{Type: schema.TypeString},
				Description: "Administrator credentials for the cluster: `raw_config` (a whole kubeconfig file), `host`, " +
					"`cluster_ca_certificate`, `client_certificate` and `client_key`, the last three PEM-encoded. " +
					"Issued once, when the cluster is created, and kept in the state, which therefore has to be protected.",
			},
		},

		CustomizeDiff: customizeClusterDiff,

		// Creating a cluster takes 15 to 30 minutes on the platform; the API gives
		// Magnum an hour before it calls the attempt failed.
		Timeouts: &schema.ResourceTimeout{
			Create: schema.DefaultTimeout(75 * time.Minute),
			Update: schema.DefaultTimeout(60 * time.Minute),
			Delete: schema.DefaultTimeout(30 * time.Minute),
		},
	}
}

// autoscalingSchema is the bounds block shared by the cluster's default worker
// group and dtcloud_kubernetes_node_group.
func autoscalingSchema(description string) *schema.Schema {
	return &schema.Schema{
		Type:        schema.TypeList,
		Optional:    true,
		MaxItems:    1,
		Description: description,
		Elem: &schema.Resource{
			Schema: map[string]*schema.Schema{
				"min_count": {
					Type:         schema.TypeInt,
					Required:     true,
					ValidateFunc: validation.IntAtLeast(1),
					Description:  "Fewest nodes the autoscaler keeps. The group starts at this size.",
				},
				"max_count": {
					Type:         schema.TypeInt,
					Required:     true,
					ValidateFunc: validation.IntAtLeast(1),
					Description:  "Most nodes the autoscaler adds. Each one counts against the project's quotas.",
				},
			},
		},
	}
}

// bounds reads an autoscaling block. ok is false when there is none.
func bounds(raw interface{}) (minCount, maxCount int, ok bool) {
	list, _ := raw.([]interface{})
	if len(list) == 0 || list[0] == nil {
		return 0, 0, false
	}
	m := list[0].(map[string]interface{})
	return m["min_count"].(int), m["max_count"].(int), true
}

func flattenBounds(g workerGroup) []interface{} {
	if !g.autoscaled() {
		return []interface{}{}
	}
	return []interface{}{map[string]interface{}{"min_count": g.MinCount, "max_count": g.MaxCount}}
}

// customizeClusterDiff holds the rules the schema cannot express. Each is one
// the API would refuse only after the cluster exists, or never, building a
// cluster that is not what was asked for.
func customizeClusterDiff(_ context.Context, d *schema.ResourceDiff, _ interface{}) error {
	minCount, maxCount, autoscaled := bounds(d.Get("worker_autoscaling"))
	if autoscaled {
		if !d.Get("autoscaling_enabled").(bool) {
			return fmt.Errorf("worker_autoscaling needs autoscaling_enabled = true: without it the cluster has no autoscaler")
		}
		if minCount > maxCount {
			return fmt.Errorf("worker_autoscaling.min_count (%d) is larger than max_count (%d)", minCount, maxCount)
		}
	}
	if d.Id() == "" && !autoscaled && d.GetRawConfig().GetAttr("worker_count").IsNull() {
		return fmt.Errorf("set worker_count, or worker_autoscaling to let the autoscaler size the default worker group")
	}
	if d.Get("worker_floating_ip_disabled").(bool) && !d.Get("floating_ip_enabled").(bool) {
		return fmt.Errorf("worker_floating_ip_disabled needs floating_ip_enabled = true: without it no node has a public address to begin with")
	}
	if lb, set := rawBool(d.GetRawConfig().GetAttr("master_lb_floating_ip_enabled")); set && lb && !d.Get("high_availability").(bool) {
		return fmt.Errorf("master_lb_floating_ip_enabled needs high_availability = true: only a high-availability control plane has a load balancer")
	}

	// Moving between bounds and a fixed size, the size is the autoscaler's to
	// choose, or the current one kept -- unless the configuration names it.
	if d.Id() != "" && d.HasChange("worker_autoscaling") && d.GetRawConfig().GetAttr("worker_count").IsNull() {
		return d.SetNewComputed("worker_count")
	}
	return nil
}

func resourceDtcloudKubernetesClusterCreate(ctx context.Context, d *schema.ResourceData, meta interface{}) diag.Diagnostics {
	client := meta.(*config.CombinedConfig).DTClient()

	subnetID := d.Get("subnet_id").(string)
	if subnetID == "" {
		network, _, err := client.Network.GetNetworkDetails(ctx, d.Get("network_id").(string))
		if err != nil {
			return diag.Errorf("Error reading network %q to find its subnet: %s", d.Get("network_id").(string), err)
		}
		if network.Subnets == nil || network.Subnets.ID == "" {
			return diag.Errorf("Network %q has no subnet: a cluster needs one with IPAM enabled", d.Get("network_id").(string))
		}
		subnetID = network.Subnets.ID
	}

	autoscalingEnabled := d.Get("autoscaling_enabled").(bool)
	minCount, maxCount, autoscaled := bounds(d.Get("worker_autoscaling"))
	params := &dtgo.CreateKubernetesParams{
		KubernetesVersion: d.Get("kubernetes_version").(string),
		ClusterName:       d.Get("name").(string),
		SshKey:            d.Get("key_name").(string),
		NetworkId:         d.Get("network_id").(string),
		NetworkSubnetId:   subnetID,
		ExternalNetworkId: d.Get("external_network_id").(string),
		HighAvailability:  d.Get("high_availability").(bool),
		FloatingIpEnabled: d.Get("floating_ip_enabled").(bool),
		MasterFlavor:      d.Get("master_flavor").(string),
		WorkerFlavor:      d.Get("worker_flavor").(string),
		StoragePolicy:     d.Get("storage_policy").(string),
		DiskSize:          d.Get("container_volume_size").(int),
		NumberOfWorker:    d.Get("worker_count").(int),
		Monitoring:        d.Get("monitoring_enabled").(bool),
		AutoScaling:       autoscalingEnabled,
	}
	if autoscaled {
		params.NumberOfWorker = minCount
		params.MaxNodeCount = &maxCount
	} else if autoscalingEnabled {
		// The API asks an autoscaling cluster for a maximum; the group is made fixed
		// right after.
		params.MaxNodeCount = &params.NumberOfWorker
	}
	if d.Get("worker_floating_ip_disabled").(bool) {
		params.MinionFloatingIpDisabled = dtgo.PtrTo(true)
	}
	if lb, set := rawBool(d.GetRawConfig().GetAttr("master_lb_floating_ip_enabled")); set {
		params.MasterLbFloatingIpEnabled = dtgo.PtrTo(lb)
	}
	if labels := expandLabels(d.Get("labels")); len(labels) > 0 {
		params.ExtraLabels = &labels
	}

	created, body, err := client.Kubernetes.Create(ctx, params, nil)
	if err != nil {
		return diag.Errorf("Error creating Kubernetes cluster %q: %s", params.ClusterName, err)
	}
	if created.Uuid == "" {
		return diag.Errorf("The API accepted Kubernetes cluster %q but returned no id (body: %s)", params.ClusterName, body)
	}
	d.SetId(created.Uuid)
	d.Set("subnet_id", subnetID)

	if err := waitFor(ctx, client, d.Id(), d.Timeout(schema.TimeoutCreate), true, func(v clusterView) (bool, error) {
		if v.gone {
			return false, fmt.Errorf("the cluster disappeared while it was being created")
		}
		return v.status() == statusCreateComplete, nil
	}); err != nil {
		return diag.Errorf("Error waiting for Kubernetes cluster %q to be created: %s", d.Id(), err)
	}

	if diags := alignDefaultGroup(ctx, d, meta); diags.HasError() {
		return diags
	}

	if err := setKubeconfig(ctx, client, d); err != nil {
		return diag.Errorf("Kubernetes cluster %q was created, but its kubeconfig could not be issued: %s", d.Id(), err)
	}

	return resourceDtcloudKubernetesClusterRead(ctx, d, meta)
}

// alignDefaultGroup brings a new cluster's default worker group to what the
// configuration says, where the create request could not carry it: a fixed
// group on an autoscaling cluster, and bounds the platform did not keep.
func alignDefaultGroup(ctx context.Context, d *schema.ResourceData, meta interface{}) diag.Diagnostics {
	client := meta.(*config.CombinedConfig).DTClient()
	if !d.Get("autoscaling_enabled").(bool) {
		return nil
	}
	view, err := readCluster(ctx, client, d.Id())
	if err != nil {
		return diag.Errorf("Error reading Kubernetes cluster %q: %s", d.Id(), err)
	}
	group, ok := findWorkerGroup(view.groups, "")
	if !ok {
		return diag.Errorf("Kubernetes cluster %q reports no default worker group", d.Id())
	}
	want := groupSpec{count: d.Get("worker_count").(int)}
	want.min, want.max, want.autoscaled = bounds(d.Get("worker_autoscaling"))
	if want.matches(group) {
		return nil
	}
	if err := updateWorkerGroup(ctx, client, d.Id(), group.ID, want, true, d.Timeout(schema.TimeoutCreate)); err != nil {
		return diag.Errorf("Kubernetes cluster %q was created, but its default worker group could not be set up: %s", d.Id(), err)
	}
	return nil
}

func resourceDtcloudKubernetesClusterRead(ctx context.Context, d *schema.ResourceData, meta interface{}) diag.Diagnostics {
	client := meta.(*config.CombinedConfig).DTClient()

	view, err := readCluster(ctx, client, d.Id())
	if err != nil {
		return diag.Errorf("Error retrieving Kubernetes cluster %q: %s", d.Id(), err)
	}
	if view.gone {
		d.SetId("")
		return nil
	}

	info := view.details.Overview.Details
	d.Set("name", info.Name)
	d.Set("status", info.Status)
	// Empty until a create finishes.
	if info.KubernetesVersion != "" {
		d.Set("kubernetes_version", info.KubernetesVersion)
	}
	d.Set("key_name", info.SSHKey)
	if size, policy, ok := parseVolume(info.ContainerVolume); ok {
		d.Set("container_volume_size", size)
		d.Set("storage_policy", policy)
	}
	if size, _, ok := parseVolume(view.details.Overview.MasterNodeProperties.SystemVolume); ok {
		d.Set("boot_volume_size", size)
	}
	masters := view.details.Overview.MasterNodeProperties.NumberOfNodes
	d.Set("master_count", masters)
	d.Set("high_availability", masters > 1)
	d.Set("worker_floating_ip_disabled", labelTrue(info.MinionFloatingIpDisabled))
	d.Set("autoscaling_enabled", labelTrue(info.AutoScaling))
	if flavor := masterFlavor(view.groups); flavor != "" {
		d.Set("master_flavor", flavor)
	}

	if group, ok := findWorkerGroup(view.groups, ""); ok {
		d.Set("worker_node_group_id", group.ID)
		d.Set("worker_flavor", group.Flavor)
		d.Set("worker_count", group.NodeCount)
		d.Set("worker_autoscaling", flattenBounds(group))
	}

	// Nothing reports the network by id. An import starts with none, so it is
	// recovered from the "name: cidr" the details carry, when that names exactly
	// one network.
	if d.Get("network_id").(string) == "" {
		if networkID, subnetID := guessNetwork(ctx, client, info.Network); networkID != "" {
			d.Set("network_id", networkID)
			d.Set("subnet_id", subnetID)
		}
	}

	// An imported cluster has no kubeconfig yet. One still building cannot
	// issue one.
	if len(d.Get("kubeconfig").(map[string]interface{})) == 0 && settled(info.Status) && !failed(info.Status) {
		if err := setKubeconfig(ctx, client, d); err != nil {
			return diag.Errorf("Error issuing a kubeconfig for Kubernetes cluster %q: %s", d.Id(), err)
		}
	}

	// external_network_id is required in every configuration, so a state without
	// it is an import. What can be inferred is filled in.
	if d.Get("external_network_id").(string) == "" {
		inferAfterImport(ctx, client, d, info.Network, masters > 1)
	}

	return nil
}

// inferAfterImport fills in the write-only arguments an import can work out.
// The API address in the kubeconfig gives the floating IPs away: a cluster
// without a load balancer serves the API on its control plane node, so an
// address outside the cluster's network is a floating IP, and the public network
// is the one whose range holds it. Behind a load balancer the address says
// nothing about the nodes, so nothing is inferred there.
//
// monitoring_enabled is reported nowhere; it is recorded as its default, which
// is what an import of a cluster built without it needs to plan clean.
func inferAfterImport(ctx context.Context, client *dtgo.Client, d *schema.ResourceData, networkText string, ha bool) {
	d.Set("monitoring_enabled", false)
	d.Set("floating_ip_enabled", false)
	if ha {
		return
	}
	k := d.Get("kubeconfig").(map[string]interface{})
	host, _ := k["host"].(string)
	ip := hostIP(host)
	_, clusterCIDR, _ := strings.Cut(networkText, ": ")
	if ip == nil || cidrContains(clusterCIDR, ip) {
		return
	}
	d.Set("floating_ip_enabled", true)
	networks, _, err := client.Network.ListNetworks(ctx, nil)
	if err != nil {
		return
	}
	var match string
	matches := 0
	for _, n := range networks {
		if n.Type == "Physical" && cidrContains(n.Cidr, ip) {
			match = n.ID
			matches++
		}
	}
	if matches == 1 {
		d.Set("external_network_id", match)
	}
}

// hostIP takes the address out of "https://10.0.0.5:6443".
func hostIP(host string) net.IP {
	u, err := url.Parse(host)
	if err != nil {
		return nil
	}
	return net.ParseIP(u.Hostname())
}

func cidrContains(cidr string, ip net.IP) bool {
	_, n, err := net.ParseCIDR(strings.TrimSpace(cidr))
	return err == nil && n.Contains(ip)
}

func resourceDtcloudKubernetesClusterUpdate(ctx context.Context, d *schema.ResourceData, meta interface{}) diag.Diagnostics {
	client := meta.(*config.CombinedConfig).DTClient()
	defer lockCluster(meta, d.Id())()
	timeout := d.Timeout(schema.TimeoutUpdate)

	if err := waitSettled(ctx, client, d.Id(), timeout); err != nil {
		return diag.Errorf("Error waiting for Kubernetes cluster %q to finish its current operation: %s", d.Id(), err)
	}

	if d.HasChanges("worker_count", "worker_autoscaling") {
		want := groupSpec{count: d.Get("worker_count").(int)}
		want.min, want.max, want.autoscaled = bounds(d.Get("worker_autoscaling"))
		if !want.autoscaled && want.count == 0 {
			// The block was removed without a size: keep the size the autoscaler left.
			old, _ := d.GetChange("worker_count")
			want.count = old.(int)
		}
		groupID := d.Get("worker_node_group_id").(string)
		if err := updateWorkerGroup(ctx, client, d.Id(), groupID, want, d.Get("autoscaling_enabled").(bool), timeout); err != nil {
			return diag.Errorf("Error resizing the default worker group of Kubernetes cluster %q: %s", d.Id(), err)
		}
	}

	return resourceDtcloudKubernetesClusterRead(ctx, d, meta)
}

func resourceDtcloudKubernetesClusterDelete(ctx context.Context, d *schema.ResourceData, meta interface{}) diag.Diagnostics {
	client := meta.(*config.CombinedConfig).DTClient()
	defer lockCluster(meta, d.Id())()
	timeout := d.Timeout(schema.TimeoutDelete)

	// The platform would take a delete in the middle of another operation, and
	// what it leaves behind is then hard to clean up.
	if err := waitSettled(ctx, client, d.Id(), timeout); err != nil {
		return diag.Errorf("Error waiting for Kubernetes cluster %q to finish its current operation before deleting it: %s", d.Id(), err)
	}

	if _, err := client.Kubernetes.Delete(ctx, d.Id(), nil); err != nil && !dterr.IsNotFound(err) {
		return diag.Errorf("Error deleting Kubernetes cluster %q: %s", d.Id(), err)
	}

	if err := waitFor(ctx, client, d.Id(), timeout, true, func(v clusterView) (bool, error) {
		return v.gone, nil
	}); err != nil {
		return diag.Errorf("Error waiting for Kubernetes cluster %q to be deleted: %s", d.Id(), err)
	}

	d.SetId("")
	return nil
}

func setKubeconfig(ctx context.Context, client *dtgo.Client, d *schema.ResourceData) error {
	k, err := fetchKubeconfig(ctx, client, d.Id())
	if err != nil {
		return err
	}
	return d.Set("kubeconfig", k.asMap())
}

func expandLabels(raw interface{}) map[string]string {
	m, _ := raw.(map[string]interface{})
	out := make(map[string]string, len(m))
	for k, v := range m {
		out[k] = v.(string)
	}
	return out
}

// guessNetwork resolves the details endpoint's "name: cidr" to a network and
// its subnet. Names are not unique, so anything but exactly one match is no
// answer.
func guessNetwork(ctx context.Context, client *dtgo.Client, text string) (string, string) {
	name, cidr, ok := strings.Cut(text, ": ")
	if !ok {
		return "", ""
	}
	networks, _, err := client.Network.ListNetworks(ctx, nil)
	if err != nil {
		return "", ""
	}
	var networkID, subnetID string
	matches := 0
	for _, n := range networks {
		if n.Name == name && n.Cidr == cidr {
			networkID, subnetID = n.ID, n.SubnetID
			matches++
		}
	}
	if matches != 1 {
		return "", ""
	}
	return networkID, subnetID
}

// rawBool reads an optional boolean from the raw configuration, where unset and
// false are different things.
func rawBool(v cty.Value) (bool, bool) {
	if v.IsNull() || !v.IsKnown() {
		return false, false
	}
	return v.True(), true
}
