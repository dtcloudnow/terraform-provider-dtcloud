package vpn

import (
	"context"
	"crypto/sha256"
	"fmt"
	"strings"

	"github.com/dtcloudnow/terraform-provider-dtcloud/dtcloud/config"
	"github.com/hashicorp/terraform-plugin-sdk/v2/diag"
	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/schema"
)

// DataSourceDtcloudVPNs lists every VPN visible to the caller.
//
// The listing reports each VPN's policies and endpoint groups by id and name
// only. dtcloud_vpn reads the rest.
func DataSourceDtcloudVPNs() *schema.Resource {
	return &schema.Resource{
		Description: "Lists every site-to-site IPsec VPN visible to the caller.",

		ReadContext: dataSourceDtcloudVPNsRead,
		Schema: map[string]*schema.Schema{
			"name": {
				Type:        schema.TypeString,
				Optional:    true,
				Description: "Only return VPNs with this exact name. Applied by the provider.",
			},
			"status": {
				Type:     schema.TypeString,
				Optional: true,
				Description: "Only return VPNs in this status, e.g. `ACTIVE` or `DOWN`. Applied by the platform; " +
					"case does not matter.",
			},
			"vpns": {
				Type:        schema.TypeList,
				Computed:    true,
				Description: "The VPNs that matched, in the order the platform returned them.",
				Elem: &schema.Resource{
					Schema: map[string]*schema.Schema{
						"id":                        {Type: schema.TypeString, Computed: true},
						"name":                      {Type: schema.TypeString, Computed: true},
						"status":                    {Type: schema.TypeString, Computed: true},
						"peer_address":              {Type: schema.TypeString, Computed: true},
						"local_endpoint_group_id":   {Type: schema.TypeString, Computed: true},
						"local_endpoint_group_name": {Type: schema.TypeString, Computed: true},
						"peer_endpoint_group_id":    {Type: schema.TypeString, Computed: true},
						"peer_endpoint_group_name":  {Type: schema.TypeString, Computed: true},
						"ike_policy_id":             {Type: schema.TypeString, Computed: true},
						"ike_policy_name":           {Type: schema.TypeString, Computed: true},
						"ipsec_policy_id":           {Type: schema.TypeString, Computed: true},
						"ipsec_policy_name":         {Type: schema.TypeString, Computed: true},
					},
				},
			},
		},
	}
}

func dataSourceDtcloudVPNsRead(ctx context.Context, d *schema.ResourceData, meta interface{}) diag.Diagnostics {
	client := meta.(*config.CombinedConfig).DTClient()

	// The platform matches status exactly, and reports it in upper case.
	var opts *struct {
		Status string `url:"status,omitempty"`
	}
	if status := strings.TrimSpace(d.Get("status").(string)); status != "" {
		opts = &struct {
			Status string `url:"status,omitempty"`
		}{Status: strings.ToUpper(status)}
	}

	list, _, err := client.VPN.ListVPNs(ctx, opts)
	if err != nil {
		return diag.Errorf("Error listing VPNs: %s", err)
	}

	nameFilter := d.Get("name").(string)
	out := make([]interface{}, 0, len(list))
	ids := make([]string, 0, len(list))
	for _, v := range list {
		if nameFilter != "" && v.Name != nameFilter {
			continue
		}
		out = append(out, map[string]interface{}{
			"id":                        v.ID,
			"name":                      v.Name,
			"status":                    v.Status,
			"peer_address":              v.PeerIP,
			"local_endpoint_group_id":   v.LocalEndpointID,
			"local_endpoint_group_name": v.LocalEndpoint,
			"peer_endpoint_group_id":    v.RemoteEndpointID,
			"peer_endpoint_group_name":  v.RemoteEndpoint,
			"ike_policy_id":             v.IkePolicyID,
			"ike_policy_name":           v.IkePolicy,
			"ipsec_policy_id":           v.VpnIpsecPolicyID,
			"ipsec_policy_name":         v.VpnIpsecPolicy,
		})
		ids = append(ids, v.ID)
	}

	if err := d.Set("vpns", out); err != nil {
		return diag.FromErr(err)
	}

	// A stable id keeps an unchanged result from showing up as a diff.
	sum := sha256.Sum256([]byte(strings.Join(ids, ",")))
	d.SetId(fmt.Sprintf("%x", sum[:8]))

	return nil
}
