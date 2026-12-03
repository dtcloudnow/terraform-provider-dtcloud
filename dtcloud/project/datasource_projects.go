// Package project exposes the projects on the account and their resource usage.
// Switching between them is the provider's project_id, settled when the
// provider is configured; see config/project.go.
package project

import (
	"context"
	"crypto/sha256"
	"fmt"
	"strings"

	"github.com/dtcloudnow/terraform-provider-dtcloud/dtcloud/config"
	"github.com/hashicorp/terraform-plugin-sdk/v2/diag"
	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/schema"
)

// DataSourceDtcloudProjects lists the projects on the account.
func DataSourceDtcloudProjects() *schema.Resource {
	return &schema.Resource{
		Description: "Lists the projects this API key reaches in the provider's region, and reports which one the provider works in.",

		ReadContext: dataSourceDtcloudProjectsRead,
		Schema: map[string]*schema.Schema{
			"projects": {
				Type:        schema.TypeList,
				Computed:    true,
				Description: "The projects this API key reaches in the region; `id` is the value `project_id` takes.",
				Elem: &schema.Resource{
					Schema: map[string]*schema.Schema{
						"id":        {Type: schema.TypeString, Computed: true},
						"name":      {Type: schema.TypeString, Computed: true},
						"domain_id": {Type: schema.TypeString, Computed: true},
					},
				},
			},
			"active_project_id": {
				Type:     schema.TypeString,
				Computed: true,
				Description: "The project this provider works in: everything it creates lands there. It is `project_id` " +
					"when that is set; otherwise the region's only project, since `project_id` is required when there are more.",
			},
			"active_project_name": {Type: schema.TypeString, Computed: true, Description: "Name of that project."},
			"active_region_id":    {Type: schema.TypeInt, Computed: true, Description: "The region of the project selected for the key's user, which is not necessarily the provider's region."},
		},
	}
}

func dataSourceDtcloudProjectsRead(ctx context.Context, d *schema.ResourceData, meta interface{}) diag.Diagnostics {
	client := meta.(*config.CombinedConfig).DTClient()

	resp, _, err := client.Project.ListProjects(ctx, nil)
	if err != nil {
		return diag.Errorf("Error listing projects: %s", err)
	}

	out := make([]interface{}, 0, len(resp.Projects))
	ids := make([]string, 0, len(resp.Projects))
	for _, p := range resp.Projects {
		out = append(out, map[string]interface{}{
			"id": p.ID, "name": p.Name, "domain_id": p.DomainID,
		})
		ids = append(ids, p.ID)
	}

	if err := d.Set("projects", out); err != nil {
		return diag.FromErr(err)
	}
	// What the provider settled on when it was configured. A switch made since
	// then fails the run's other requests (see config.projectGuard), so as long
	// as the run goes on, this is the project in use.
	active := meta.(*config.CombinedConfig).Project()
	if active.ID == "" {
		active = config.Project{ID: resp.LastProjectID, Name: resp.LastProject}
	}
	d.Set("active_project_id", active.ID)
	d.Set("active_project_name", active.Name)
	d.Set("active_region_id", resp.LastServerID)

	sum := sha256.Sum256([]byte(strings.Join(ids, ",")))
	d.SetId(fmt.Sprintf("%x", sum[:8]))

	return nil
}
