package kubernetes

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	dtgo "github.com/dtcloudnow/dt-go/v26"
	"github.com/dtcloudnow/terraform-provider-dtcloud/dtcloud/config"
	"github.com/dtcloudnow/terraform-provider-dtcloud/dtcloud/internal/dterr"
	"github.com/hashicorp/terraform-plugin-sdk/v2/diag"
	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/schema"
	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/validation"
)

// ResourceDtcloudKubernetesNodeGroup manages a worker node group of a cluster,
// beside the default one dtcloud_kubernetes_cluster owns.
//
// The size, or the autoscaling bounds, change in place; the flavor and the
// labels are fixed. The id is "<cluster id>:<node group id>".
func ResourceDtcloudKubernetesNodeGroup() *schema.Resource {
	return &schema.Resource{
		Description: "Manages a worker node group of a Kubernetes cluster: a set of identical worker nodes beside the cluster's default group.",

		CreateContext: resourceDtcloudKubernetesNodeGroupCreate,
		ReadContext:   resourceDtcloudKubernetesNodeGroupRead,
		UpdateContext: resourceDtcloudKubernetesNodeGroupUpdate,
		DeleteContext: resourceDtcloudKubernetesNodeGroupDelete,
		Importer: &schema.ResourceImporter{
			StateContext: schema.ImportStatePassthroughContext,
		},

		Schema: map[string]*schema.Schema{
			"cluster_id": {
				Type:         schema.TypeString,
				Required:     true,
				ForceNew:     true,
				ValidateFunc: validation.IsUUID,
				Description:  "ID of the cluster the group belongs to.",
			},
			"name": {
				Type:         schema.TypeString,
				Required:     true,
				ForceNew:     true,
				ValidateFunc: validation.StringMatch(nameRule, "name "+nameRuleMessage),
				Description:  "Name of the group, unique within the cluster. It " + nameRuleMessage + ".",
			},
			"flavor": {
				Type:         schema.TypeString,
				Required:     true,
				ForceNew:     true,
				ValidateFunc: validation.NoZeroValues,
				Description:  "Flavor name of the group's nodes, such as `large`.",
			},
			"node_count": {
				Type:          schema.TypeInt,
				Optional:      true,
				Computed:      true,
				ValidateFunc:  validation.IntAtLeast(1),
				ConflictsWith: []string{"autoscaling"},
				Description: "Number of nodes. Can be changed in place. " +
					"Required unless `autoscaling` is set, in which case it reports the size the autoscaler chose.",
			},
			"autoscaling": autoscalingSchema("Let the autoscaler size the group between two bounds, instead of `node_count`. The cluster needs `autoscaling_enabled`. Can be added, changed and removed in place; removing it keeps the current size."),
			"labels": {
				Type:     schema.TypeMap,
				Optional: true,
				ForceNew: true,
				Elem:     &schema.Schema{Type: schema.TypeString},
				Description: "Extra labels for the group's nodes, applied over the cluster's own. " +
					"One with the name of a platform label replaces it. Never reported back.",
			},

			"node_group_id": {
				Type:        schema.TypeString,
				Computed:    true,
				Description: "ID of the node group on its own, without the cluster prefix.",
			},
		},

		CustomizeDiff: func(_ context.Context, d *schema.ResourceDiff, _ interface{}) error {
			minCount, maxCount, autoscaled := bounds(d.Get("autoscaling"))
			if autoscaled && minCount > maxCount {
				return fmt.Errorf("autoscaling.min_count (%d) is larger than max_count (%d)", minCount, maxCount)
			}
			if d.Id() == "" && !autoscaled && d.GetRawConfig().GetAttr("node_count").IsNull() {
				return fmt.Errorf("set node_count, or autoscaling to let the autoscaler size the group")
			}
			if d.Id() != "" && d.HasChange("autoscaling") && d.GetRawConfig().GetAttr("node_count").IsNull() {
				return d.SetNewComputed("node_count")
			}
			return nil
		},

		Timeouts: &schema.ResourceTimeout{
			Create: schema.DefaultTimeout(45 * time.Minute),
			Update: schema.DefaultTimeout(45 * time.Minute),
			Delete: schema.DefaultTimeout(30 * time.Minute),
		},
	}
}

func nodeGroupID(clusterID, groupID string) string { return clusterID + ":" + groupID }

func parseNodeGroupID(id string) (string, string, error) {
	clusterID, groupID, ok := strings.Cut(id, ":")
	if !ok || clusterID == "" || groupID == "" {
		return "", "", fmt.Errorf("unexpected id %q: want <cluster id>:<node group id>", id)
	}
	return clusterID, groupID, nil
}

// clusterAutoscaling reads whether a cluster runs the autoscaler, which decides
// the shape of every node group request.
func clusterAutoscaling(ctx context.Context, client *dtgo.Client, clusterID string) (bool, error) {
	details, _, err := client.Kubernetes.GetDetails(ctx, clusterID, nil)
	if err != nil {
		return false, err
	}
	return labelTrue(details.Overview.Details.AutoScaling), nil
}

func nodeGroupSpec(d *schema.ResourceData) groupSpec {
	want := groupSpec{count: d.Get("node_count").(int)}
	want.min, want.max, want.autoscaled = bounds(d.Get("autoscaling"))
	return want
}

func resourceDtcloudKubernetesNodeGroupCreate(ctx context.Context, d *schema.ResourceData, meta interface{}) diag.Diagnostics {
	client := meta.(*config.CombinedConfig).DTClient()
	clusterID := d.Get("cluster_id").(string)
	defer lockCluster(meta, clusterID)()
	timeout := d.Timeout(schema.TimeoutCreate)

	if err := waitSettled(ctx, client, clusterID, timeout); err != nil {
		return diag.Errorf("Error waiting for Kubernetes cluster %q to finish its current operation: %s", clusterID, err)
	}
	autoscalingOn, err := clusterAutoscaling(ctx, client, clusterID)
	if err != nil {
		return diag.Errorf("Error reading Kubernetes cluster %q: %s", clusterID, err)
	}

	want := nodeGroupSpec(d)
	if want.autoscaled && !autoscalingOn {
		return diag.Errorf("Kubernetes cluster %q was created without autoscaling_enabled, so its node groups cannot autoscale: set node_count instead", clusterID)
	}
	params := dtgo.AddNodeGroupKubernetesParams{
		Name:     d.Get("name").(string),
		FlavorID: d.Get("flavor").(string),
	}
	if autoscalingOn {
		params.AutoScaling = dtgo.PtrTo(want.autoscaled)
	}
	if want.autoscaled {
		params.MinNodeCount = dtgo.PtrTo(want.min)
		params.MaxNodeCount = dtgo.PtrTo(want.max)
	} else {
		params.NodeCount = dtgo.PtrTo(want.count)
	}
	if labels := expandLabels(d.Get("labels")); len(labels) > 0 {
		params.ExtraLabels = &labels
	}

	body, err := client.Kubernetes.AddNodeGroup(ctx, clusterID, params, nil)
	if err != nil {
		return diag.Errorf("Error adding node group %q to Kubernetes cluster %q: %s", params.Name, clusterID, err)
	}
	var created struct {
		UUID string `json:"uuid"`
	}
	if err := json.Unmarshal([]byte(body), &created); err != nil || created.UUID == "" {
		return diag.Errorf("The API accepted node group %q but returned no id (body: %s)", params.Name, body)
	}
	d.SetId(nodeGroupID(clusterID, created.UUID))

	if err := waitForGroup(ctx, client, clusterID, created.UUID, want, timeout); err != nil {
		return diag.Errorf("Error waiting for node group %q of Kubernetes cluster %q to be ready: %s", params.Name, clusterID, err)
	}

	return resourceDtcloudKubernetesNodeGroupRead(ctx, d, meta)
}

func resourceDtcloudKubernetesNodeGroupRead(ctx context.Context, d *schema.ResourceData, meta interface{}) diag.Diagnostics {
	client := meta.(*config.CombinedConfig).DTClient()
	clusterID, groupID, err := parseNodeGroupID(d.Id())
	if err != nil {
		return diag.FromErr(err)
	}

	groups, _, err := client.Kubernetes.GetNodeGroups(ctx, clusterID, nil)
	if err != nil {
		if dterr.IsNotFound(err) {
			d.SetId("")
			return nil
		}
		return diag.Errorf("Error retrieving the node groups of Kubernetes cluster %q: %s", clusterID, err)
	}
	group, ok := findWorkerGroup(groups, groupID)
	if !ok {
		d.SetId("")
		return nil
	}

	d.Set("cluster_id", clusterID)
	d.Set("node_group_id", group.ID)
	d.Set("name", group.Name)
	d.Set("flavor", group.Flavor)
	d.Set("node_count", group.NodeCount)
	d.Set("autoscaling", flattenBounds(group))
	return nil
}

func resourceDtcloudKubernetesNodeGroupUpdate(ctx context.Context, d *schema.ResourceData, meta interface{}) diag.Diagnostics {
	client := meta.(*config.CombinedConfig).DTClient()
	clusterID, groupID, err := parseNodeGroupID(d.Id())
	if err != nil {
		return diag.FromErr(err)
	}
	defer lockCluster(meta, clusterID)()
	timeout := d.Timeout(schema.TimeoutUpdate)

	if d.HasChanges("node_count", "autoscaling") {
		want := nodeGroupSpec(d)
		if !want.autoscaled && want.count == 0 {
			// The block was removed without a size: keep the size the autoscaler left.
			old, _ := d.GetChange("node_count")
			want.count = old.(int)
		}
		if err := waitSettled(ctx, client, clusterID, timeout); err != nil {
			return diag.Errorf("Error waiting for Kubernetes cluster %q to finish its current operation: %s", clusterID, err)
		}
		autoscalingOn, err := clusterAutoscaling(ctx, client, clusterID)
		if err != nil {
			return diag.Errorf("Error reading Kubernetes cluster %q: %s", clusterID, err)
		}
		if err := updateWorkerGroup(ctx, client, clusterID, groupID, want, autoscalingOn, timeout); err != nil {
			return diag.Errorf("Error resizing node group %q: %s", d.Id(), err)
		}
	}

	return resourceDtcloudKubernetesNodeGroupRead(ctx, d, meta)
}

func resourceDtcloudKubernetesNodeGroupDelete(ctx context.Context, d *schema.ResourceData, meta interface{}) diag.Diagnostics {
	client := meta.(*config.CombinedConfig).DTClient()
	clusterID, groupID, err := parseNodeGroupID(d.Id())
	if err != nil {
		return diag.FromErr(err)
	}
	defer lockCluster(meta, clusterID)()
	timeout := d.Timeout(schema.TimeoutDelete)

	if err := waitSettled(ctx, client, clusterID, timeout); err != nil {
		return diag.Errorf("Error waiting for Kubernetes cluster %q to finish its current operation before removing node group %q: %s", clusterID, groupID, err)
	}

	if _, err := client.Kubernetes.DeleteNodeGroup(ctx, clusterID, groupID, nil); err != nil && !dterr.IsNotFound(err) {
		return diag.Errorf("Error removing node group %q: %s", d.Id(), err)
	}

	if err := waitFor(ctx, client, clusterID, timeout, true, func(v clusterView) (bool, error) {
		if v.gone {
			return true, nil
		}
		_, present := findWorkerGroup(v.groups, groupID)
		return !present && settled(v.status()), nil
	}); err != nil {
		return diag.Errorf("Error waiting for node group %q to be removed: %s", d.Id(), err)
	}

	d.SetId("")
	return nil
}
