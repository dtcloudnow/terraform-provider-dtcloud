package kubernetes

import (
	"context"

	"github.com/dtcloudnow/terraform-provider-dtcloud/dtcloud/config"
	"github.com/hashicorp/terraform-plugin-sdk/v2/diag"
	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/schema"
	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/validation"
)

// DataSourceDtcloudKubernetesCluster reads one cluster, by id or by name.
func DataSourceDtcloudKubernetesCluster() *schema.Resource {
	return &schema.Resource{
		Description: "Reads a Kubernetes cluster by id or by name. For its credentials, use `dtcloud_kubernetes_kubeconfig`.",
		ReadContext: dataSourceDtcloudKubernetesClusterRead,
		Schema: map[string]*schema.Schema{
			"id": {
				Type:         schema.TypeString,
				Optional:     true,
				Computed:     true,
				ExactlyOneOf: []string{"id", "name"},
				Description:  "ID of the cluster.",
			},
			"name": {
				Type:         schema.TypeString,
				Optional:     true,
				Computed:     true,
				ValidateFunc: validation.NoZeroValues,
				Description:  "Name of the cluster. Names are not unique: more than one match is an error.",
			},
			"status":                {Type: schema.TypeString, Computed: true, Description: "Status of the cluster, such as `CREATE_COMPLETE`."},
			"kubernetes_version":    {Type: schema.TypeString, Computed: true, Description: "Kubernetes version, empty while the cluster is being created."},
			"key_name":              {Type: schema.TypeString, Computed: true, Description: "SSH key installed on the nodes."},
			"network":               {Type: schema.TypeString, Computed: true, Description: "The nodes' network, as the platform displays it: `name: cidr`."},
			"master_count":          {Type: schema.TypeInt, Computed: true, Description: "Number of control plane nodes."},
			"master_flavor":         {Type: schema.TypeString, Computed: true, Description: "Flavor name of the control plane nodes."},
			"storage_policy":        {Type: schema.TypeString, Computed: true, Description: "Storage policy of the nodes' disks."},
			"container_volume_size": {Type: schema.TypeInt, Computed: true, Description: "Size in GB of each node's container volume."},
			"boot_volume_size":      {Type: schema.TypeInt, Computed: true, Description: "Size in GB of each node's system volume."},
			"autoscaling_enabled":   {Type: schema.TypeBool, Computed: true, Description: "Whether the cluster runs the autoscaler."},
			"node_groups": {
				Type:        schema.TypeList,
				Computed:    true,
				Description: "The cluster's worker node groups, the default one included.",
				Elem: &schema.Resource{
					Schema: map[string]*schema.Schema{
						"id":         {Type: schema.TypeString, Computed: true, Description: "ID of the node group."},
						"name":       {Type: schema.TypeString, Computed: true, Description: "Name of the node group."},
						"flavor":     {Type: schema.TypeString, Computed: true, Description: "Flavor name of its nodes."},
						"node_count": {Type: schema.TypeInt, Computed: true, Description: "Current number of nodes."},
						"min_count":  {Type: schema.TypeInt, Computed: true, Description: "Autoscaling minimum, 0 when the group does not autoscale."},
						"max_count":  {Type: schema.TypeInt, Computed: true, Description: "Autoscaling maximum, 0 when the group does not autoscale."},
						"is_default": {Type: schema.TypeBool, Computed: true, Description: "Whether this is the group the cluster was created with."},
					},
				},
			},
		},
	}
}

func dataSourceDtcloudKubernetesClusterRead(ctx context.Context, d *schema.ResourceData, meta interface{}) diag.Diagnostics {
	client := meta.(*config.CombinedConfig).DTClient()

	id := d.Get("id").(string)
	if id == "" {
		name := d.Get("name").(string)
		clusters, _, err := client.Kubernetes.List(ctx, nil)
		if err != nil {
			return diag.Errorf("Error listing Kubernetes clusters: %s", err)
		}
		var ids []string
		for _, c := range clusters {
			if c.Name == name {
				ids = append(ids, c.Id)
			}
		}
		switch len(ids) {
		case 0:
			return diag.Errorf("No Kubernetes cluster is named %q", name)
		case 1:
			id = ids[0]
		default:
			return diag.Errorf("%d Kubernetes clusters are named %q; look one up by id instead", len(ids), name)
		}
	}

	view, err := readCluster(ctx, client, id)
	if err != nil {
		return diag.Errorf("Error retrieving Kubernetes cluster %q: %s", id, err)
	}
	if view.gone {
		return diag.Errorf("Kubernetes cluster %q does not exist", id)
	}

	info := view.details.Overview.Details
	d.SetId(info.ID)
	d.Set("name", info.Name)
	d.Set("status", info.Status)
	d.Set("kubernetes_version", info.KubernetesVersion)
	d.Set("key_name", info.SSHKey)
	d.Set("network", info.Network)
	d.Set("master_count", view.details.Overview.MasterNodeProperties.NumberOfNodes)
	d.Set("master_flavor", masterFlavor(view.groups))
	if size, policy, ok := parseVolume(info.ContainerVolume); ok {
		d.Set("container_volume_size", size)
		d.Set("storage_policy", policy)
	}
	if size, _, ok := parseVolume(view.details.Overview.MasterNodeProperties.SystemVolume); ok {
		d.Set("boot_volume_size", size)
	}
	d.Set("autoscaling_enabled", labelTrue(info.AutoScaling))

	groups := []interface{}{}
	for _, g := range workerGroups(view.groups) {
		groups = append(groups, map[string]interface{}{
			"id": g.ID, "name": g.Name, "flavor": g.Flavor, "node_count": g.NodeCount,
			"min_count": g.MinCount, "max_count": g.MaxCount, "is_default": g.IsDefault,
		})
	}
	if err := d.Set("node_groups", groups); err != nil {
		return diag.FromErr(err)
	}
	return nil
}
