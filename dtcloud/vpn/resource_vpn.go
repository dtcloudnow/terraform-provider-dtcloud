package vpn

import (
	"context"
	"fmt"
	"time"

	dtgo "github.com/dtcloudnow/dt-go/v26"
	"github.com/dtcloudnow/terraform-provider-dtcloud/dtcloud/config"
	"github.com/dtcloudnow/terraform-provider-dtcloud/dtcloud/internal/dterr"
	"github.com/hashicorp/go-cty/cty"
	"github.com/hashicorp/terraform-plugin-sdk/v2/diag"
	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/schema"
	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/validation"
)

// ResourceDtcloudVPN manages a site-to-site IPsec VPN.
//
// The VPN, its two policies and its two endpoint groups are one resource
// because the platform creates and deletes them as one; see the package
// comment. The policies cannot change in place -- the network layer refuses to
// update a policy a connection is using -- so the policy blocks force a new
// VPN. Everything else is updated in place.
func ResourceDtcloudVPN() *schema.Resource {
	return &schema.Resource{
		Description: "Manages a site-to-site IPsec VPN between a router and a peer gateway, together with its IKE and IPsec policies.",

		CreateContext: resourceDtcloudVPNCreate,
		ReadContext:   resourceDtcloudVPNRead,
		UpdateContext: resourceDtcloudVPNUpdate,
		DeleteContext: resourceDtcloudVPNDelete,
		Importer: &schema.ResourceImporter{
			StateContext: schema.ImportStatePassthroughContext,
		},

		Schema: mergeSchemas(map[string]*schema.Schema{
			"name": {
				Type:         schema.TypeString,
				Required:     true,
				ValidateFunc: validation.StringLenBetween(1, maxNameLength),
				Description: "Name of the VPN. Can be changed in place. Also names the policies and endpoint " +
					"groups created with it, and the router's VPN service when this VPN creates it.",
			},
			"router_id": {
				Type:         schema.TypeString,
				Required:     true,
				ForceNew:     true,
				ValidateFunc: validation.NoZeroValues,
				Description: "ID of the router this end of the tunnel runs on. It needs an external gateway, and " +
					"every subnet in `local_subnet_ids` has to be attached to it.",
			},
			"peer_address": {
				Type:         schema.TypeString,
				Required:     true,
				ValidateFunc: validation.NoZeroValues,
				Description:  "Public address or FQDN of the peer gateway. Can be changed in place.",
			},
			"peer_id": {
				Type:         schema.TypeString,
				Optional:     true,
				Computed:     true,
				ValidateFunc: validation.NoZeroValues,
				Description: "Identity the peer presents during IKE. Defaults to `peer_address`, and follows it " +
					"when `peer_address` changes while this is left unset. Can be changed in place.",
			},
			"local_id": {
				Type:     schema.TypeString,
				Optional: true,
				Description: "Identity this end presents during IKE. Defaults to the external address. Can be set " +
					"or changed in place; removing it once set replaces the VPN, because the platform cannot clear it.",
			},
			"psk": {
				Type:         schema.TypeString,
				Required:     true,
				Sensitive:    true,
				ValidateFunc: validation.StringLenBetween(1, 255),
				Description:  "Pre-shared key both ends authenticate with. Can be changed in place.",
			},
			"initiator": {
				Type:         schema.TypeString,
				Optional:     true,
				Default:      defaultInitiator,
				ValidateFunc: validation.StringInSlice([]string{"bi-directional", "response-only"}, false),
				Description: "Whether this end starts the tunnel (`bi-directional`) or only answers the peer " +
					"(`response-only`). Defaults to `bi-directional`. Can be changed in place.",
			},
			"dpd_action": {
				Type:         schema.TypeString,
				Optional:     true,
				Default:      defaultDPDAction,
				ValidateFunc: validation.StringInSlice([]string{"hold", "clear", "restart", "restart-by-peer", "disabled"}, false),
				Description: "What dead peer detection does when the peer stops answering: `hold`, `clear`, " +
					"`restart`, `restart-by-peer`, or `disabled` to turn detection off. Defaults to `hold`. Can be " +
					"changed in place.",
			},
			"dpd_interval": {
				Type:         schema.TypeInt,
				Optional:     true,
				Default:      defaultDPDInterval,
				ValidateFunc: validation.IntAtLeast(1),
				Description:  "Seconds between dead peer detection probes. Defaults to 30. Can be changed in place.",
			},
			"dpd_timeout": {
				Type:         schema.TypeInt,
				Optional:     true,
				Default:      defaultDPDTimeout,
				ValidateFunc: validation.IntAtLeast(1),
				Description: "Seconds without an answer before the peer is declared dead. Must be greater than " +
					"`dpd_interval`. Defaults to 120. Can be changed in place.",
			},
			"local_subnet_ids": {
				Type:     schema.TypeSet,
				Required: true,
				MinItems: 1,
				Elem: &schema.Schema{
					Type:         schema.TypeString,
					ValidateFunc: validation.NoZeroValues,
				},
				Description: "IDs of the subnets behind the router that the tunnel carries. Each has to be " +
					"attached to `router_id`. Can be changed in place.",
			},
			"peer_cidrs": {
				Type:     schema.TypeSet,
				Required: true,
				MinItems: 1,
				Elem: &schema.Schema{
					Type:         schema.TypeString,
					ValidateFunc: validation.IsCIDR,
				},
				Description: "Networks behind the peer gateway, as CIDRs, that the tunnel carries. Can be " +
					"changed in place.",
			},
			"ike_policy": {
				Type:     schema.TypeList,
				Required: true,
				ForceNew: true,
				MinItems: 1,
				MaxItems: 1,
				Elem:     ikePolicySchema(),
				Description: "Phase 1 (IKE) settings. They have to match the peer's, and cannot change in place: " +
					"the platform refuses to update a policy a VPN is using.",
			},
			"ipsec_policy": {
				Type:     schema.TypeList,
				Required: true,
				ForceNew: true,
				MinItems: 1,
				MaxItems: 1,
				Elem:     ipsecPolicySchema(),
				Description: "Phase 2 (IPsec) settings. They have to match the peer's, and cannot change in place: " +
					"the platform refuses to update a policy a VPN is using.",
			},
		}, vpnAttributesSchema()),

		CustomizeDiff: customizeVPNDiff,

		Timeouts: &schema.ResourceTimeout{
			Create: schema.DefaultTimeout(10 * time.Minute),
			Update: schema.DefaultTimeout(10 * time.Minute),
			Delete: schema.DefaultTimeout(10 * time.Minute),
		},
	}
}

// The policy fields the API takes. Algorithm names are not validated here: the
// set the network layer accepts grows between releases, and it names the
// accepted values when it refuses one.
func ikePolicySchema() *schema.Resource {
	return &schema.Resource{Schema: map[string]*schema.Schema{
		"auth_algorithm": {
			Type:         schema.TypeString,
			Required:     true,
			ForceNew:     true,
			ValidateFunc: validation.NoZeroValues,
			Description:  "Authentication algorithm, e.g. `sha256`.",
		},
		"encryption_algorithm": {
			Type:         schema.TypeString,
			Required:     true,
			ForceNew:     true,
			ValidateFunc: validation.NoZeroValues,
			Description:  "Encryption algorithm, e.g. `aes-256`.",
		},
		"pfs": {
			Type:         schema.TypeString,
			Required:     true,
			ForceNew:     true,
			ValidateFunc: validation.NoZeroValues,
			Description:  "Diffie-Hellman group, e.g. `group14`.",
		},
		"ike_version": {
			Type:         schema.TypeString,
			Optional:     true,
			ForceNew:     true,
			Default:      defaultIKEVersion,
			ValidateFunc: validation.StringInSlice([]string{"v1", "v2"}, false),
			Description:  "IKE version: `v1` or `v2`. Defaults to `v1`.",
		},
		"lifetime": {
			Type:         schema.TypeInt,
			Optional:     true,
			ForceNew:     true,
			Default:      defaultLifetime,
			ValidateFunc: validation.IntAtLeast(60),
			Description:  "Lifetime of the IKE security association, in seconds. Defaults to 3600.",
		},
		"id": {
			Type:        schema.TypeString,
			Computed:    true,
			Description: "ID of the IKE policy.",
		},
		"name": {
			Type:        schema.TypeString,
			Computed:    true,
			Description: "Name of the IKE policy: the VPN's name with `-ike` appended.",
		},
		"phase1_negotiation_mode": {
			Type:        schema.TypeString,
			Computed:    true,
			Description: "Phase 1 negotiation mode. Set by the platform; `main`.",
		},
	}}
}

func ipsecPolicySchema() *schema.Resource {
	return &schema.Resource{Schema: map[string]*schema.Schema{
		"auth_algorithm": {
			Type:         schema.TypeString,
			Required:     true,
			ForceNew:     true,
			ValidateFunc: validation.NoZeroValues,
			Description:  "Authentication algorithm, e.g. `sha256`.",
		},
		"encryption_algorithm": {
			Type:         schema.TypeString,
			Required:     true,
			ForceNew:     true,
			ValidateFunc: validation.NoZeroValues,
			Description:  "Encryption algorithm, e.g. `aes-256`.",
		},
		"pfs": {
			Type:         schema.TypeString,
			Required:     true,
			ForceNew:     true,
			ValidateFunc: validation.NoZeroValues,
			Description:  "Diffie-Hellman group used for perfect forward secrecy, e.g. `group14`.",
		},
		"lifetime": {
			Type:         schema.TypeInt,
			Optional:     true,
			ForceNew:     true,
			Default:      defaultLifetime,
			ValidateFunc: validation.IntAtLeast(60),
			Description:  "Lifetime of the IPsec security association, in seconds. Defaults to 3600.",
		},
		"id": {
			Type:        schema.TypeString,
			Computed:    true,
			Description: "ID of the IPsec policy.",
		},
		"name": {
			Type:        schema.TypeString,
			Computed:    true,
			Description: "Name of the IPsec policy: the VPN's name with `-ipsec` appended.",
		},
		"encapsulation_mode": {
			Type:        schema.TypeString,
			Computed:    true,
			Description: "Encapsulation mode. Set by the platform; `tunnel`.",
		},
		"transform_protocol": {
			Type:        schema.TypeString,
			Computed:    true,
			Description: "Transform protocol. Set by the platform; `esp`.",
		},
	}}
}

// mergeSchemas joins the argument half of a resource with the shared read-only
// half. The two are disjoint.
func mergeSchemas(schemas ...map[string]*schema.Schema) map[string]*schema.Schema {
	out := map[string]*schema.Schema{}
	for _, s := range schemas {
		for k, v := range s {
			out[k] = v
		}
	}
	return out
}

func customizeVPNDiff(_ context.Context, d *schema.ResourceDiff, _ interface{}) error {
	// A check the platform would otherwise make halfway through an apply.
	if d.NewValueKnown("dpd_interval") && d.NewValueKnown("dpd_timeout") {
		interval, timeout := d.Get("dpd_interval").(int), d.Get("dpd_timeout").(int)
		if timeout <= interval {
			return fmt.Errorf("dpd_timeout (%d) must be greater than dpd_interval (%d)", timeout, interval)
		}
	}

	// Left unset, peer_id is the peer's address. Planning it from peer_address,
	// rather than leaving the platform's earlier value in place, is what keeps a
	// moved peer from being sent its old address as its identity.
	if peerIDLeftOut(d.GetRawConfig()) {
		if !d.NewValueKnown("peer_address") {
			if err := d.SetNewComputed("peer_id"); err != nil {
				return err
			}
		} else if want := d.Get("peer_address").(string); d.Id() == "" || d.Get("peer_id").(string) != want {
			if err := d.SetNew("peer_id", want); err != nil {
				return err
			}
		}
	}

	// The update endpoint reads an empty local_id as "leave it alone".
	if d.Id() != "" && d.HasChange("local_id") {
		if was, now := d.GetChange("local_id"); was.(string) != "" && now.(string) == "" {
			if err := d.ForceNew("local_id"); err != nil {
				return err
			}
		}
	}
	return nil
}

// peerIDLeftOut reports whether the configuration leaves peer_id out. With no
// configuration to look at it reports false, which leaves the value alone.
func peerIDLeftOut(raw cty.Value) bool {
	return !raw.IsNull() && raw.GetAttr("peer_id").IsNull()
}

// effectivePeerID is the identity to send: the one written in the
// configuration, or the peer's address when there is none.
func effectivePeerID(d *schema.ResourceData) string {
	if !peerIDLeftOut(d.GetRawConfig()) {
		if id := d.Get("peer_id").(string); id != "" {
			return id
		}
	}
	return d.Get("peer_address").(string)
}

// connectionBody is the vpn object of a create or update request.
func connectionBody(d *schema.ResourceData) dtgo.VPN {
	return dtgo.VPN{
		Name:        d.Get("name").(string),
		Psk:         d.Get("psk").(string),
		PeerAddress: d.Get("peer_address").(string),
		PeerID:      effectivePeerID(d),
		LocalID:     d.Get("local_id").(string),
		Initiator:   d.Get("initiator").(string),
		Dpd: &dtgo.DpdPolicy{
			Action:   d.Get("dpd_action").(string),
			Interval: d.Get("dpd_interval").(int),
			Timeout:  d.Get("dpd_timeout").(int),
		},
	}
}

// The endpoint groups are named after the VPN, so one left behind after a
// failure can be traced back to it.
func localEndpoint(d *schema.ResourceData) *dtgo.Endpoint {
	return &dtgo.Endpoint{Name: d.Get("name").(string) + "-local", Subnets: stringSet(d, "local_subnet_ids")}
}

func peerEndpoint(d *schema.ResourceData) *dtgo.Endpoint {
	return &dtgo.Endpoint{Name: d.Get("name").(string) + "-peer", Subnets: stringSet(d, "peer_cidrs")}
}

func resourceDtcloudVPNCreate(ctx context.Context, d *schema.ResourceData, meta interface{}) diag.Diagnostics {
	conf := meta.(*config.CombinedConfig)
	client := conf.DTClient()
	name := d.Get("name").(string)

	routerID := d.Get("router_id").(string)

	// The tunnel runs on the router's public address. Without a gateway the
	// endpoint swallows the reason, carries on, and fails later on an error about
	// an empty service id, so the reason is checked for here.
	router, _, err := client.Router.GetRouterDetails(ctx, routerID, nil)
	if err != nil {
		return diag.Errorf("Error reading router %q for VPN %q: %s", routerID, name, err)
	}
	if router == nil || router.ExternalGatewayInfo.NetworkID == "" {
		return diag.Errorf("Error creating VPN %q: router %q has no external gateway, and a VPN runs on "+
			"the router's public address. Give the router an external_network_id first", name, routerID)
	}

	ike := d.Get("ike_policy").([]interface{})[0].(map[string]interface{})
	ipsec := d.Get("ipsec_policy").([]interface{})[0].(map[string]interface{})

	// No *Id field is ever sent: an existing policy or endpoint group named by id
	// would be deleted along with this VPN if nothing else used it.
	params := dtgo.CreateVPNParams{
		RouterID: routerID,
		IkePolicy: &dtgo.IkePolicy{
			Name:                name + "-ike",
			AuthAlgorithm:       ike["auth_algorithm"].(string),
			EncryptionAlgorithm: ike["encryption_algorithm"].(string),
			Pfs:                 ike["pfs"].(string),
			IkeVersion:          ike["ike_version"].(string),
			Lifetime:            ike["lifetime"].(int),
		},
		IpsecPolicy: &dtgo.IpsecPolicy{
			Name:                name + "-ipsec",
			AuthAlgorithm:       ipsec["auth_algorithm"].(string),
			EncryptionAlgorithm: ipsec["encryption_algorithm"].(string),
			Pfs:                 ipsec["pfs"].(string),
			Lifetime:            ipsec["lifetime"].(int),
		},
		LocalEndpoint:  localEndpoint(d),
		RemoteEndpoint: peerEndpoint(d),
		VPN:            connectionBody(d),
	}

	conf.Lock(writeLock)
	body, err := client.VPN.CreateVPN(ctx, params, nil)
	conf.Unlock(writeLock)
	if err != nil {
		return diag.Errorf("Error creating VPN %q: %s", name, err)
	}

	// The endpoint answers with the connection itself, before it is provisioned.
	// That body carries the pre-shared key, so it is never quoted in an error.
	created, err := dtgo.UnmarshalJSON[dtgo.VPNConnection](body)
	if err != nil || created.ID == "" {
		return diag.Errorf("Error creating VPN %q: no VPN id in the API response. The VPN may exist "+
			"regardless; look for it with the dtcloud_vpns data source before applying again", name)
	}
	d.SetId(created.ID)

	if err := waitForVPN(ctx, client, created.ID, d.Timeout(schema.TimeoutCreate), nil); err != nil {
		return diag.Errorf("Error waiting for VPN %q to be provisioned: %s", created.ID, err)
	}

	return resourceDtcloudVPNRead(ctx, d, meta)
}

func resourceDtcloudVPNRead(ctx context.Context, d *schema.ResourceData, meta interface{}) diag.Diagnostics {
	client := meta.(*config.CombinedConfig).DTClient()

	state, found, err := readVPN(ctx, client, d.Id())
	if err != nil {
		return diag.Errorf("Error reading VPN %q: %s", d.Id(), err)
	}
	if !found {
		d.SetId("")
		return nil
	}

	setVPNAttributes(d, state)
	d.Set("psk", state.details.VpnParameters.Psk)
	return nil
}

func resourceDtcloudVPNUpdate(ctx context.Context, d *schema.ResourceData, meta interface{}) diag.Diagnostics {
	conf := meta.(*config.CombinedConfig)
	client := conf.DTClient()
	id := d.Id()

	// The endpoint fails without the vpn object, so it is sent every time. An
	// endpoint group is only sent when it changed: sending one makes a new group
	// and drops the old.
	body := connectionBody(d)
	params := dtgo.UpdateVPNParams{VPN: &body}
	if d.HasChange("local_subnet_ids") {
		params.LocalEndpoint = localEndpoint(d)
	}
	if d.HasChange("peer_cidrs") {
		params.RemoteEndpoint = peerEndpoint(d)
	}

	conf.Lock(writeLock)
	_, err := client.VPN.UpdateVPN(ctx, id, params, nil)
	conf.Unlock(writeLock)
	if err != nil {
		return diag.Errorf("Error updating VPN %q: %s", id, err)
	}

	settled := func(details *dtgo.GetVPNDetails) bool {
		p := details.VpnParameters
		return details.Details.Name == body.Name &&
			p.PubicIpv4Address == body.PeerAddress &&
			p.PeerID == body.PeerID &&
			p.Initiator == body.Initiator &&
			p.DpdPolicy == body.Dpd.Action &&
			p.DpdInterval == body.Dpd.Interval &&
			p.DpdTimeout == body.Dpd.Timeout
	}
	if err := waitForVPN(ctx, client, id, d.Timeout(schema.TimeoutUpdate), settled); err != nil {
		return diag.Errorf("Error waiting for the update of VPN %q to be applied: %s", id, err)
	}

	return resourceDtcloudVPNRead(ctx, d, meta)
}

func resourceDtcloudVPNDelete(ctx context.Context, d *schema.ResourceData, meta interface{}) diag.Diagnostics {
	conf := meta.(*config.CombinedConfig)
	client := conf.DTClient()
	id := d.Id()

	// The delete takes the policies, the endpoint groups and -- when this is the
	// router's last VPN -- the VPN service with it.
	conf.Lock(writeLock)
	_, err := client.VPN.DeleteVPN(ctx, id, nil)
	conf.Unlock(writeLock)
	if err != nil && !dterr.IsNotFound(err) {
		return diag.Errorf("Error deleting VPN %q: %s", id, err)
	}

	if err := waitForVPNGone(ctx, client, id, d.Timeout(schema.TimeoutDelete)); err != nil {
		return diag.Errorf("Error waiting for VPN %q to be deleted: %s", id, err)
	}

	d.SetId("")
	return nil
}
