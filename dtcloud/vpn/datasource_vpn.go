package vpn

import (
	"context"

	"github.com/hashicorp/terraform-plugin-sdk/v2/diag"
	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/schema"
	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/validation"
)

// DataSourceDtcloudVPN looks up one VPN by id.
//
// It reads the same four endpoints as the resource and reports the same
// fields, except the pre-shared key: a data source is for referencing a VPN,
// such as reading the address the peer has to connect to, not for copying its
// secret into another part of the configuration.
func DataSourceDtcloudVPN() *schema.Resource {
	s := map[string]*schema.Schema{
		"id": {
			Type:         schema.TypeString,
			Required:     true,
			ValidateFunc: validation.NoZeroValues,
			Description:  "ID of the VPN to look up.",
		},
		"name":         {Type: schema.TypeString, Computed: true, Description: "Name of the VPN."},
		"router_id":    {Type: schema.TypeString, Computed: true, Description: "ID of the router this end of the tunnel runs on."},
		"peer_address": {Type: schema.TypeString, Computed: true, Description: "Public address or FQDN of the peer gateway."},
		"peer_id":      {Type: schema.TypeString, Computed: true, Description: "Identity the peer presents during IKE."},
		"local_id": {
			Type:        schema.TypeString,
			Computed:    true,
			Description: "Identity this end presents during IKE. Empty when it is the external address.",
		},
		"initiator":    {Type: schema.TypeString, Computed: true, Description: "`bi-directional` or `response-only`."},
		"dpd_action":   {Type: schema.TypeString, Computed: true, Description: "What dead peer detection does when the peer stops answering."},
		"dpd_interval": {Type: schema.TypeInt, Computed: true, Description: "Seconds between dead peer detection probes."},
		"dpd_timeout":  {Type: schema.TypeInt, Computed: true, Description: "Seconds without an answer before the peer is declared dead."},
		"local_subnet_ids": {
			Type:        schema.TypeSet,
			Computed:    true,
			Elem:        &schema.Schema{Type: schema.TypeString},
			Description: "IDs of the subnets behind the router that the tunnel carries.",
		},
		"peer_cidrs": {
			Type:        schema.TypeSet,
			Computed:    true,
			Elem:        &schema.Schema{Type: schema.TypeString},
			Description: "Networks behind the peer gateway that the tunnel carries.",
		},
		"ike_policy": {
			Type:        schema.TypeList,
			Computed:    true,
			Elem:        computedIKEPolicySchema(),
			Description: "Phase 1 (IKE) settings.",
		},
		"ipsec_policy": {
			Type:        schema.TypeList,
			Computed:    true,
			Elem:        computedIPsecPolicySchema(),
			Description: "Phase 2 (IPsec) settings.",
		},
	}
	for name, attr := range vpnAttributesSchema() {
		s[name] = attr
	}

	return &schema.Resource{
		Description: "Looks up one site-to-site IPsec VPN by ID.",

		ReadContext: dataSourceDtcloudVPNRead,
		Schema:      s,
	}
}

func dataSourceDtcloudVPNRead(ctx context.Context, d *schema.ResourceData, meta interface{}) diag.Diagnostics {
	id := d.Get("id").(string)

	found, err := readVPNInto(ctx, d, meta, id)
	if err != nil {
		return diag.Errorf("Error retrieving VPN %q: %s", id, err)
	}
	if !found {
		return diag.Errorf("VPN %q not found", id)
	}

	d.SetId(id)
	return nil
}
