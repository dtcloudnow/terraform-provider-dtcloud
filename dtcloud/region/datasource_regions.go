// Package region exposes the regions available to the account. Read-only: the
// endpoint that switches the active region changes session state rather than
// infrastructure, and the provider takes a region through `region_id`.
package region

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"sort"
	"strings"

	"github.com/dtcloudnow/terraform-provider-dtcloud/dtcloud/config"
	"github.com/hashicorp/terraform-plugin-sdk/v2/diag"
	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/schema"
)

// regionsPath is the endpoint dt-go's ListRegions calls. It is requested here
// directly because ListRegions also points the shared client at the first
// region listed, which would send every later call of the run there.
const regionsPath = "/openstack/regions"

// regionList is the response, with the services a region offers, which dt-go's
// typed ListRegionsResponse leaves out.
type regionList struct {
	Regions []struct {
		ID       int    `json:"id"`
		Name     string `json:"name"`
		Metadata struct {
			ServiceAvailability map[string]bool `json:"serviceAvailability"`
		} `json:"metadata"`
	} `json:"regions"`
}

// DataSourceDtcloudRegions lists the regions available to the account.
func DataSourceDtcloudRegions() *schema.Resource {
	return &schema.Resource{
		Description: "Lists the regions available to the account.",

		ReadContext: dataSourceDtcloudRegionsRead,
		Schema: map[string]*schema.Schema{
			"regions": {
				Type:        schema.TypeList,
				Computed:    true,
				Description: "The regions visible to the caller.",
				Elem: &schema.Resource{
					Schema: map[string]*schema.Schema{
						"id": {
							Type:        schema.TypeInt,
							Computed:    true,
							Description: "Numeric region id. This is what the provider's region_id argument takes.",
						},
						"name": {Type: schema.TypeString, Computed: true},
						"available_services": {
							Type:     schema.TypeList,
							Computed: true,
							Elem:     &schema.Schema{Type: schema.TypeString},
							Description: "Services this region offers, sorted. Empty when the platform " +
								"reports no availability information for the region.",
						},
					},
				},
			},
			"ids": {
				Type:        schema.TypeList,
				Computed:    true,
				Elem:        &schema.Schema{Type: schema.TypeInt},
				Description: "Just the ids.",
			},
		},
	}
}

func dataSourceDtcloudRegionsRead(ctx context.Context, d *schema.ResourceData, meta interface{}) diag.Diagnostics {
	client := meta.(*config.CombinedConfig).DTClient()

	req, err := client.NewRequest(ctx, http.MethodGet, regionsPath, nil)
	if err != nil {
		return diag.Errorf("Error listing regions: %s", err)
	}
	body, err := client.Do(ctx, req, nil)
	if err != nil {
		return diag.Errorf("Error listing regions: %s", err)
	}
	var regions regionList
	if err := json.Unmarshal([]byte(body), &regions); err != nil {
		return diag.Errorf("Error decoding the region list: %s", err)
	}

	out := make([]interface{}, 0, len(regions.Regions))
	ids := make([]interface{}, 0, len(regions.Regions))
	key := make([]string, 0, len(regions.Regions))
	for _, r := range regions.Regions {
		// Only the services reported as available, sorted.
		names := make([]string, 0, len(r.Metadata.ServiceAvailability))
		for name, available := range r.Metadata.ServiceAvailability {
			if available {
				names = append(names, name)
			}
		}
		sort.Strings(names)
		available := make([]interface{}, 0, len(names))
		for _, s := range names {
			available = append(available, s)
		}
		out = append(out, map[string]interface{}{
			"id": r.ID, "name": r.Name, "available_services": available,
		})
		ids = append(ids, r.ID)
		key = append(key, fmt.Sprint(r.ID))
	}

	if err := d.Set("regions", out); err != nil {
		return diag.FromErr(err)
	}
	if err := d.Set("ids", ids); err != nil {
		return diag.FromErr(err)
	}

	sum := sha256.Sum256([]byte(strings.Join(key, ",")))
	d.SetId(fmt.Sprintf("%x", sum[:8]))

	return nil
}
