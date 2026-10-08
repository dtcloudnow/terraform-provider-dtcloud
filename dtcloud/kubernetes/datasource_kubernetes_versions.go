package kubernetes

import (
	"context"

	"github.com/dtcloudnow/terraform-provider-dtcloud/dtcloud/config"
	"github.com/hashicorp/terraform-plugin-sdk/v2/diag"
	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/schema"
)

// DataSourceDtcloudKubernetesVersions lists the Kubernetes versions a new
// cluster can be built with in the provider's region.
func DataSourceDtcloudKubernetesVersions() *schema.Resource {
	return &schema.Resource{
		Description: "Lists the Kubernetes versions a cluster can be created with, newest first.",
		ReadContext: dataSourceDtcloudKubernetesVersionsRead,
		Schema: map[string]*schema.Schema{
			"latest_version": {
				Type:        schema.TypeString,
				Computed:    true,
				Description: "The newest version on offer.",
			},
			"versions": {
				Type:        schema.TypeList,
				Computed:    true,
				Description: "The versions on offer, newest first. Deprecated versions are not listed: a cluster cannot be created with one.",
				Elem: &schema.Resource{
					Schema: map[string]*schema.Schema{
						"version": {Type: schema.TypeString, Computed: true, Description: "Version, such as `v1.33.10`: the value `kubernetes_version` takes."},
						"name":    {Type: schema.TypeString, Computed: true, Description: "Display name."},
					},
				},
			},
		},
	}
}

func dataSourceDtcloudKubernetesVersionsRead(ctx context.Context, d *schema.ResourceData, meta interface{}) diag.Diagnostics {
	client := meta.(*config.CombinedConfig).DTClient()

	versions, _, err := client.Kubernetes.GetVersions(ctx, nil)
	if err != nil {
		return diag.Errorf("Error listing Kubernetes versions: %s", err)
	}

	out := make([]interface{}, 0, len(versions))
	for _, v := range versions {
		out = append(out, map[string]interface{}{"version": v.Version, "name": v.Name})
	}
	latest := ""
	if len(versions) > 0 {
		latest = versions[0].Version
	}

	ids := make([]string, 0, len(versions))
	for _, v := range versions {
		ids = append(ids, v.Version)
	}
	d.SetId(hashIDs(ids))
	d.Set("latest_version", latest)
	if err := d.Set("versions", out); err != nil {
		return diag.FromErr(err)
	}
	return nil
}
