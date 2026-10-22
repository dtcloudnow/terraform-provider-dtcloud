// Package vpn implements the dtcloud_vpn resource and its data sources: a
// site-to-site IPsec VPN from a router to a peer gateway.
//
// The platform's VPN endpoint is an aggregate, and three facts about it shape
// the package. Creating a VPN creates its IKE policy, IPsec policy and the two
// endpoint groups inside the same request, plus a VPN service on the router if
// the router has none. Deleting a VPN deletes all of those again, each one as
// soon as no other VPN uses it. And updating a VPN's endpoints deletes every
// endpoint group in the project that no VPN uses. So those parts cannot be
// resources of their own -- the platform deletes them out from under
// Terraform -- and they are blocks and arguments of the one resource instead.
//
// The same behaviours race when two VPNs are written at once. A create builds
// its endpoint groups before its connection, and an update landing in between
// deletes them as unused; a create reuses the router's VPN service, and a delete
// landing in between removes it as unused. Either way the create fails. Every
// write therefore holds one lock for the length of its request.
package vpn

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

	dtgo "github.com/dtcloudnow/dt-go/v26"
	"github.com/dtcloudnow/terraform-provider-dtcloud/dtcloud/config"
	"github.com/dtcloudnow/terraform-provider-dtcloud/dtcloud/internal/dterr"
	"github.com/dtcloudnow/terraform-provider-dtcloud/dtcloud/internal/wait"
	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/retry"
	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/schema"
)

// writeLock is the key every VPN write is serialised on; see the package
// comment. It names the whole project rather than a router, because the
// endpoint-group cleanup an update runs reaches every VPN in it.
const writeLock = "dtcloud_vpn"

// The VPN routes carry a VPN id in the path of the policy and endpoint-group
// routes as well, and ignore it there. This stands in for it where there is
// no VPN to name.
const anyVPN = "-"

// Defaults the platform applies when a value is left out. The provider sends
// them explicitly so the plan shows what the VPN will run with.
const (
	defaultInitiator   = "bi-directional"
	defaultDPDAction   = "hold"
	defaultDPDInterval = 30
	defaultDPDTimeout  = 120
	defaultIKEVersion  = "v1"
	defaultLifetime    = 3600
)

// maxNameLength keeps a name short enough for everything the platform derives
// from it: the VPN service it may create on the router is named
// "<name> - <router id>", and the network layer caps names at 255 characters.
const maxNameLength = 216

// vpnSettled reports whether the platform has finished with a VPN. DOWN counts:
// it means the tunnel is configured and the peer has not answered, which is the
// normal state until the other side is set up. ACTIVE needs the peer.
func vpnSettled(status string) bool {
	s := strings.ToUpper(strings.TrimSpace(status))
	return s == "ACTIVE" || s == "DOWN"
}

// vpnFailed reports whether a status means the platform gave up.
func vpnFailed(status string) bool {
	return strings.Contains(strings.ToLower(status), "error")
}

// waitForVPN blocks until the VPN is at rest and `settled` agrees the requested
// change has landed. A nil `settled` accepts any resting state.
func waitForVPN(ctx context.Context, client *dtgo.Client, id string, timeout time.Duration, settled func(*dtgo.GetVPNDetails) bool) error {
	stateConf := &retry.StateChangeConf{
		Pending: []string{"waiting"},
		Target:  []string{"done"},
		Refresh: func() (interface{}, string, error) {
			details, _, err := client.VPN.GetVPNDetails(ctx, id, nil)
			if err != nil {
				if dterr.IsNotFound(err) || dterr.IsTransient(err) {
					return "waiting", "waiting", nil
				}
				return nil, "", err
			}
			status := details.Details.Status
			if vpnFailed(status) {
				return nil, "", fmt.Errorf("VPN %q entered %s state", id, status)
			}
			// PENDING_CREATE, PENDING_UPDATE and anything unfamiliar are waited out.
			if !vpnSettled(status) {
				return "waiting", "waiting", nil
			}
			if settled != nil && !settled(&details) {
				return "waiting", "waiting", nil
			}
			return "done", "done", nil
		},
		Timeout:    timeout,
		Delay:      wait.Pace(2 * time.Second),
		MinTimeout: wait.Pace(3 * time.Second),
		// Two readings in a row, so a poll landing between an update being accepted
		// and the VPN leaving its resting state cannot end the wait.
		ContinuousTargetOccurence: 2,
	}
	_, err := stateConf.WaitForStateContext(ctx)
	return err
}

// waitForVPNGone blocks until the VPN stops resolving.
func waitForVPNGone(ctx context.Context, client *dtgo.Client, id string, timeout time.Duration) error {
	stateConf := &retry.StateChangeConf{
		Pending: []string{"waiting"},
		Target:  []string{"done"},
		Refresh: func() (interface{}, string, error) {
			details, _, err := client.VPN.GetVPNDetails(ctx, id, nil)
			if err != nil {
				if dterr.IsNotFound(err) {
					return "done", "done", nil
				}
				if dterr.IsTransient(err) {
					return "waiting", "waiting", nil
				}
				return nil, "", err
			}
			if details.Details.ID == "" {
				return "done", "done", nil
			}
			return "waiting", "waiting", nil
		},
		Timeout:    timeout,
		Delay:      wait.Pace(1 * time.Second),
		MinTimeout: wait.Pace(2 * time.Second),
	}
	_, err := stateConf.WaitForStateContext(ctx)
	return err
}

// vpnState is one VPN as the provider sees it, put together from the four
// endpoints that each describe part of it.
type vpnState struct {
	details   dtgo.GetVPNDetails
	endpoints dtgo.GetVPNEndpoints
	policies  dtgo.GetVPNPolicies
	// The ids of the local subnets. The endpoints route reports them by network
	// name and CIDR only, so they come from the endpoint group itself.
	localSubnetIDs []string
}

// readVPN fetches a VPN. It reports found=false, with no error, when the VPN
// does not exist.
func readVPN(ctx context.Context, client *dtgo.Client, id string) (state *vpnState, found bool, err error) {
	details, _, err := client.VPN.GetVPNDetails(ctx, id, nil)
	if err != nil {
		if dterr.IsNotFound(err) {
			return nil, false, nil
		}
		return nil, false, err
	}
	if details.Details.ID == "" {
		return nil, false, nil
	}
	state = &vpnState{details: details}

	if state.endpoints, _, err = client.VPN.GetVPNEndpoints(ctx, id, nil); err != nil {
		return nil, false, fmt.Errorf("reading its endpoints: %w", err)
	}
	if state.policies, _, err = client.VPN.GetVPNPolicies(ctx, id, nil); err != nil {
		return nil, false, fmt.Errorf("reading its policies: %w", err)
	}

	if groupID := state.endpoints.LocalEndPoint.LocalID; groupID != "" {
		body, err := client.VPN.GetEndpointDetails(ctx, id, groupID, nil)
		if err != nil {
			return nil, false, fmt.Errorf("reading its local endpoint group %q: %w", groupID, err)
		}
		group, err := dtgo.UnmarshalJSON[dtgo.VPNEndpointGroup](body)
		if err != nil {
			return nil, false, fmt.Errorf("reading its local endpoint group %q: %w (body: %s)", groupID, err, body)
		}
		state.localSubnetIDs = group.Endpoints
	}
	return state, true, nil
}

// sortedStrings returns a sorted copy, for comparing the sets the API returns
// in its own order.
func sortedStrings(in []string) []string {
	out := append([]string(nil), in...)
	sort.Strings(out)
	return out
}

func sameStrings(a, b []string) bool {
	a, b = sortedStrings(a), sortedStrings(b)
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func stringSet(d *schema.ResourceData, key string) []string {
	set, ok := d.Get(key).(*schema.Set)
	if !ok {
		return nil
	}
	out := make([]string, 0, set.Len())
	for _, v := range set.List() {
		out = append(out, v.(string))
	}
	return sortedStrings(out)
}

// flattenIKEPolicy and flattenIPsecPolicy turn the policies route into the
// blocks of the same name. A VPN without a policy -- possible only for one
// built outside this provider -- reads as no block.
func flattenIKEPolicy(p dtgo.GetVPNPolicies) []interface{} {
	ike := p.IkePolicy
	if ike.ID == "" {
		return []interface{}{}
	}
	return []interface{}{map[string]interface{}{
		"id":                      ike.ID,
		"name":                    ike.Name,
		"auth_algorithm":          ike.AuthAlgorithm,
		"encryption_algorithm":    ike.EncryptionAlgorithm,
		"pfs":                     ike.DhGroup,
		"ike_version":             ike.Version,
		"lifetime":                ike.Lifetime,
		"phase1_negotiation_mode": ike.MatchMode,
	}}
}

func flattenIPsecPolicy(p dtgo.GetVPNPolicies) []interface{} {
	ipsec := p.IpsecPolicy
	if ipsec.ID == "" {
		return []interface{}{}
	}
	return []interface{}{map[string]interface{}{
		"id":                   ipsec.ID,
		"name":                 ipsec.Name,
		"auth_algorithm":       ipsec.AuthAlgorithm,
		"encryption_algorithm": ipsec.EncryptionAlgorithm,
		"pfs":                  ipsec.DhGroup,
		"lifetime":             ipsec.Lifetime,
		"encapsulation_mode":   ipsec.EncapsulationMode,
		"transform_protocol":   ipsec.TransformProtocol,
	}}
}

// setVPNAttributes writes a VPN into state, arguments included, so a change
// made outside Terraform shows up as drift. The pre-shared key is left to the
// caller: the data sources do not report it.
func setVPNAttributes(d *schema.ResourceData, s *vpnState) {
	p := s.details.VpnParameters
	d.Set("name", s.details.Details.Name)
	d.Set("status", s.details.Details.Status)
	d.Set("peer_address", p.PubicIpv4Address)
	d.Set("peer_id", p.PeerID)
	d.Set("local_id", p.LocalID)
	d.Set("initiator", p.Initiator)
	d.Set("dpd_action", p.DpdPolicy)
	d.Set("dpd_interval", p.DpdInterval)
	d.Set("dpd_timeout", p.DpdTimeout)
	d.Set("mtu", p.Mtu)
	d.Set("route_mode", p.RotingMode)
	d.Set("external_ip_address", p.ExternalIPAddress)

	// The router is reported only while the VPN has a local endpoint group; a
	// VPN never loses it, so an empty value is not written over the known one.
	if routerID := s.endpoints.LocalEndPoint.RouterID; routerID != "" {
		d.Set("router_id", routerID)
	}
	d.Set("local_endpoint_group_id", s.endpoints.LocalEndPoint.LocalID)
	d.Set("local_subnet_ids", sortedStrings(s.localSubnetIDs))
	d.Set("peer_endpoint_group_id", s.endpoints.RemoteEndPoint.RemoteID)
	d.Set("peer_cidrs", sortedStrings(s.endpoints.RemoteEndPoint.RemoteSubnets))

	d.Set("ike_policy", flattenIKEPolicy(s.policies))
	d.Set("ipsec_policy", flattenIPsecPolicy(s.policies))
}

// readVPNInto is the read the resource and the singular data source share.
// It reports found=false when the VPN does not exist.
func readVPNInto(ctx context.Context, d *schema.ResourceData, meta interface{}, id string) (found bool, err error) {
	client := meta.(*config.CombinedConfig).DTClient()
	state, found, err := readVPN(ctx, client, id)
	if err != nil || !found {
		return found, err
	}
	setVPNAttributes(d, state)
	return true, nil
}

// vpnAttributesSchema is the read-only half of a VPN, shared by the resource
// and the singular data source so the two cannot drift apart.
func vpnAttributesSchema() map[string]*schema.Schema {
	return map[string]*schema.Schema{
		"status": {
			Type:     schema.TypeString,
			Computed: true,
			Description: "Status reported by the platform. `DOWN` means the tunnel is configured and the " +
				"peer has not answered yet -- the normal state until the other side is set up. `ACTIVE` " +
				"means the tunnel is up.",
		},
		"external_ip_address": {
			Type:     schema.TypeString,
			Computed: true,
			Description: "Public address of this end of the tunnel: the address the peer gateway has to " +
				"connect to. It is the router's VPN service address.",
		},
		"mtu": {
			Type:        schema.TypeInt,
			Computed:    true,
			Description: "MTU of the tunnel. Set by the platform and not configurable.",
		},
		"route_mode": {
			Type:        schema.TypeString,
			Computed:    true,
			Description: "How traffic is routed into the tunnel. Set by the platform; `static`.",
		},
		"local_endpoint_group_id": {
			Type:        schema.TypeString,
			Computed:    true,
			Description: "ID of the endpoint group holding `local_subnet_ids`. Created and deleted with the VPN.",
		},
		"peer_endpoint_group_id": {
			Type:        schema.TypeString,
			Computed:    true,
			Description: "ID of the endpoint group holding `peer_cidrs`. Created and deleted with the VPN.",
		},
	}
}

// computedIKEPolicySchema and computedIPsecPolicySchema are the policy blocks as
// the data source reports them.
func computedIKEPolicySchema() *schema.Resource {
	return &schema.Resource{Schema: map[string]*schema.Schema{
		"id":                      {Type: schema.TypeString, Computed: true, Description: "ID of the IKE policy."},
		"name":                    {Type: schema.TypeString, Computed: true, Description: "Name of the IKE policy."},
		"auth_algorithm":          {Type: schema.TypeString, Computed: true, Description: "Authentication algorithm."},
		"encryption_algorithm":    {Type: schema.TypeString, Computed: true, Description: "Encryption algorithm."},
		"pfs":                     {Type: schema.TypeString, Computed: true, Description: "Diffie-Hellman group used for perfect forward secrecy."},
		"ike_version":             {Type: schema.TypeString, Computed: true, Description: "IKE version."},
		"lifetime":                {Type: schema.TypeInt, Computed: true, Description: "Lifetime of the security association, in seconds."},
		"phase1_negotiation_mode": {Type: schema.TypeString, Computed: true, Description: "Phase 1 negotiation mode."},
	}}
}

func computedIPsecPolicySchema() *schema.Resource {
	return &schema.Resource{Schema: map[string]*schema.Schema{
		"id":                   {Type: schema.TypeString, Computed: true, Description: "ID of the IPsec policy."},
		"name":                 {Type: schema.TypeString, Computed: true, Description: "Name of the IPsec policy."},
		"auth_algorithm":       {Type: schema.TypeString, Computed: true, Description: "Authentication algorithm."},
		"encryption_algorithm": {Type: schema.TypeString, Computed: true, Description: "Encryption algorithm."},
		"pfs":                  {Type: schema.TypeString, Computed: true, Description: "Diffie-Hellman group used for perfect forward secrecy."},
		"lifetime":             {Type: schema.TypeInt, Computed: true, Description: "Lifetime of the security association, in seconds."},
		"encapsulation_mode":   {Type: schema.TypeString, Computed: true, Description: "Encapsulation mode."},
		"transform_protocol":   {Type: schema.TypeString, Computed: true, Description: "Transform protocol."},
	}}
}
