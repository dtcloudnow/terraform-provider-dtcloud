package kubernetes

import (
	"context"

	"github.com/dtcloudnow/terraform-provider-dtcloud/dtcloud/config"
	"github.com/hashicorp/terraform-plugin-sdk/v2/diag"
	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/schema"
)

// DataSourceDtcloudKubernetesClusters lists the clusters in the region.
func DataSourceDtcloudKubernetesClusters() *schema.Resource {
	return &schema.Resource{
		Description: "Lists the Kubernetes clusters in the provider's region.",
		ReadContext: dataSourceDtcloudKubernetesClustersRead,
		Schema: map[string]*schema.Schema{
			"clusters": {
				Type:        schema.TypeList,
				Computed:    true,
				Description: "The clusters, as the platform lists them.",
				Elem: &schema.Resource{
					Schema: map[string]*schema.Schema{
						"id":                 {Type: schema.TypeString, Computed: true, Description: "ID of the cluster."},
						"name":               {Type: schema.TypeString, Computed: true, Description: "Name of the cluster."},
						"status":             {Type: schema.TypeString, Computed: true, Description: "Status of the cluster."},
						"kubernetes_version": {Type: schema.TypeString, Computed: true, Description: "Kubernetes version, empty while the cluster is being created."},
						"worker_count":       {Type: schema.TypeInt, Computed: true, Description: "Number of worker nodes, all groups together."},
						"network":            {Type: schema.TypeString, Computed: true, Description: "The nodes' network, as the platform displays it: `name: cidr`."},
					},
				},
			},
		},
	}
}

func dataSourceDtcloudKubernetesClustersRead(ctx context.Context, d *schema.ResourceData, meta interface{}) diag.Diagnostics {
	client := meta.(*config.CombinedConfig).DTClient()

	clusters, _, err := client.Kubernetes.List(ctx, nil)
	if err != nil {
		return diag.Errorf("Error listing Kubernetes clusters: %s", err)
	}
	out := make([]interface{}, 0, len(clusters))
	ids := make([]string, 0, len(clusters))
	for _, c := range clusters {
		ids = append(ids, c.Id)
		out = append(out, map[string]interface{}{
			"id": c.Id, "name": c.Name, "status": c.Status, "kubernetes_version": c.Version,
			"worker_count": c.Worker, "network": c.Network,
		})
	}
	d.SetId(hashIDs(ids))
	if err := d.Set("clusters", out); err != nil {
		return diag.FromErr(err)
	}
	return nil
}
