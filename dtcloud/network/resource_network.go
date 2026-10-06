package network

import (
	"context"
	"encoding/json"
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

// ResourceDtcloudNetwork manages a network and, when IPAM is on, its subnet.
//
// In place: `name`, and the subnet's `gateway_ip`, `no_gateway`, `enable_dhcp`,
// `dns_nameservers` and `allocation_pools`. `ipam_enabled` and `cidr` are
// ForceNew.
//
// `gateway_ip` alone cannot say "no gateway": left out, the platform picks one.
// `no_gateway` says it. The create route does not take a null gateway, so a
// network created without one gets it removed by a subnet update right after.
//
// The subnet update takes all four fields at once, so Update sends the complete
// set and Read has to recover every one — a field it missed would go back empty
// on the next unrelated change.
func ResourceDtcloudNetwork() *schema.Resource {
	return &schema.Resource{
		Description: "Manages a network and, when IPAM is enabled, the subnet inside it.",

		CreateContext: resourceDtcloudNetworkCreate,
		ReadContext:   resourceDtcloudNetworkRead,
		UpdateContext: resourceDtcloudNetworkUpdate,
		DeleteContext: resourceDtcloudNetworkDelete,
		Importer: &schema.ResourceImporter{
			StateContext: schema.ImportStatePassthroughContext,
		},

		Schema: map[string]*schema.Schema{
			"name": {
				Type:         schema.TypeString,
				Required:     true,
				ValidateFunc: validation.NoZeroValues,
				Description:  "Name of the network. Can be changed in place.",
			},

			// One flag, two effects — see the package comment.
			"ipam_enabled": {
				Type:     schema.TypeBool,
				Optional: true,
				Default:  true,
				ForceNew: true,
				Description: "Whether the platform manages addressing on this network. " +
					"With it on, a subnet is created from `cidr` and port security is enabled. " +
					"With it off there is no subnet at all: no CIDR, no gateway, no DHCP.",
			},
			"cidr": {
				Type:         schema.TypeString,
				Optional:     true,
				ForceNew:     true,
				ValidateFunc: validation.IsCIDR,
				Description:  "IPv4 range for the subnet, e.g. 10.0.0.0/24. Required when ipam_enabled is true, and rejected when it is false.",
			},

			// Subnet settings. All updatable, all meaningless without IPAM.
			"gateway_ip": {
				Type:          schema.TypeString,
				Optional:      true,
				Computed:      true,
				ValidateFunc:  validation.IsIPv4Address,
				ConflictsWith: []string{"no_gateway"},
				Description:   "Gateway address. The platform picks the first usable address when omitted.",
			},
			"no_gateway": {
				Type:     schema.TypeBool,
				Optional: true,
				Default:  false,
				Description: "Remove the subnet's gateway, for a network that is not routed anywhere. " +
					"Machines on it get no default route, and a router interface cannot be attached to it. " +
					"Setting it back to false restores the first usable address unless `gateway_ip` names another.",
			},
			"enable_dhcp": {
				Type:        schema.TypeBool,
				Optional:    true,
				Default:     true,
				Description: "Whether the subnet hands out addresses over DHCP.",
			},
			"dns_nameservers": {
				Type:        schema.TypeList,
				Optional:    true,
				Elem:        &schema.Schema{Type: schema.TypeString, ValidateFunc: validation.IsIPAddress},
				Description: "DNS servers advertised to instances on this network.",
			},
			"allocation_pools": allocationPoolSchema(),

			"subnet_id": {
				Type:        schema.TypeString,
				Computed:    true,
				Description: "ID of the subnet, empty when ipam_enabled is false.",
			},
			"network_type": {
				Type:        schema.TypeString,
				Computed:    true,
				Description: "Virtual or Physical, as reported by the platform.",
			},
			"ip_version": {
				Type:        schema.TypeInt,
				Computed:    true,
				Description: "IP version of the subnet. The API creates IPv4 only.",
			},
		},

		// The two rules the schema cannot express, caught here so that they are
		// plan-time errors rather than a 500 from the API.
		CustomizeDiff: func(ctx context.Context, d *schema.ResourceDiff, meta interface{}) error {
			ipam := d.Get("ipam_enabled").(bool)
			cidr := d.Get("cidr").(string)

			if ipam && cidr == "" {
				return fmt.Errorf("cidr is required when ipam_enabled is true: the subnet has no address range to allocate from")
			}
			if !ipam {
				if cidr != "" {
					return fmt.Errorf("cidr must not be set when ipam_enabled is false: no subnet is created, so there is nothing to apply it to")
				}
				if !d.Get("enable_dhcp").(bool) {
					return fmt.Errorf("enable_dhcp must not be set when ipam_enabled is false: there is no subnet to configure")
				}
				if d.Get("no_gateway").(bool) {
					return fmt.Errorf("no_gateway must not be set when ipam_enabled is false: there is no subnet to configure")
				}
				for _, field := range []string{"gateway_ip", "dns_nameservers", "allocation_pools"} {
					if v, ok := d.GetOk(field); ok {
						if list, isList := v.([]interface{}); isList && len(list) == 0 {
							continue
						}
						return fmt.Errorf("%s must not be set when ipam_enabled is false: there is no subnet to configure", field)
					}
				}
			}

			// An empty list is the same as none to an Optional+Computed field, so a
			// written `allocation_pools = []` is only visible in the raw config.
			if d.Id() != "" && ipam && noPoolsWritten(d.GetRawConfig()) {
				if old, _ := d.GetChange("allocation_pools"); len(old.([]interface{})) > 0 {
					if err := d.SetNew("allocation_pools", []interface{}{}); err != nil {
						return err
					}
				}
			}

			// gateway_ip is Computed, so without this the plan would show the old
			// address surviving a switch of no_gateway.
			if d.HasChange("no_gateway") && d.Id() != "" {
				if d.Get("no_gateway").(bool) {
					return d.SetNew("gateway_ip", "")
				}
				if gw := d.GetRawConfig().GetAttr("gateway_ip"); gw.IsNull() {
					return d.SetNewComputed("gateway_ip")
				}
			}
			return nil
		},

		Timeouts: &schema.ResourceTimeout{
			Create: schema.DefaultTimeout(15 * time.Minute),
			Update: schema.DefaultTimeout(10 * time.Minute),
			Delete: schema.DefaultTimeout(15 * time.Minute),
		},
	}
}

// createdNetworkID digs the new network's id out of the create response, which
// has two shapes: `network_id` inside a wrapper with IPAM on, `id` on a bare
// object with it off. The bare one is read from the raw body.
func createdNetworkID(resp *dtgo.CreateNetworkResponse, body string) (string, error) {
	if resp != nil {
		if resp.Subnet != nil && resp.Subnet.NetworkID != "" {
			return resp.Subnet.NetworkID, nil
		}
		if resp.Network != nil && resp.Network.ID != "" {
			return resp.Network.ID, nil
		}
	}

	var bare struct {
		ID      string `json:"id"`
		Network struct {
			ID string `json:"id"`
		} `json:"network"`
		Subnet struct {
			NetworkID string `json:"network_id"`
		} `json:"subnet"`
	}
	if err := json.Unmarshal([]byte(body), &bare); err != nil {
		return "", fmt.Errorf("the API response was not a JSON object: %w (body: %s)", err, body)
	}
	for _, candidate := range []string{bare.Subnet.NetworkID, bare.Network.ID, bare.ID} {
		if candidate != "" {
			return candidate, nil
		}
	}
	return "", fmt.Errorf("no network id in the API response (body: %s)", body)
}

func resourceDtcloudNetworkCreate(ctx context.Context, d *schema.ResourceData, meta interface{}) diag.Diagnostics {
	client := meta.(*config.CombinedConfig).DTClient()

	req := dtgo.CreateNetworkRequest{
		IPAM: d.Get("ipam_enabled").(bool),
		Name: d.Get("name").(string),
	}
	if req.IPAM {
		req.CIDR = d.Get("cidr").(string)
		req.EnableDHCP = d.Get("enable_dhcp").(bool)
		req.GatewayIP = d.Get("gateway_ip").(string)
		req.DNSNameservers = expandStringList(d.Get("dns_nameservers").([]interface{}))
		req.AllocationPools = expandAllocationPools(d.Get("allocation_pools").([]interface{}))
		// The route fixes ip_version at 4 regardless of what is sent, so there is
		// no argument exposed for it.
		req.IPVersion = 4
	}

	resp, body, err := client.Network.CreateNetwork(ctx, req)
	if err != nil {
		return diag.Errorf("Error creating network: %s", err)
	}

	id, err := createdNetworkID(resp, body)
	if err != nil {
		return diag.Errorf("Error reading the created network's id: %s", err)
	}
	d.SetId(id)

	if err := waitForNetwork(ctx, client, id, d.Timeout(schema.TimeoutCreate)); err != nil {
		return diag.Errorf("Error waiting for network %q to become readable: %s", id, err)
	}

	// The create route fills in a gateway and pools for what it is not given, and
	// takes neither a null gateway nor an empty pool list as "none".
	noGateway, noPools := d.Get("no_gateway").(bool), noPoolsWritten(d.GetRawConfig())
	if req.IPAM && (noGateway || noPools) {
		// The update sends every subnet field, so start from what the platform
		// filled in rather than from the config's blanks.
		if diags := resourceDtcloudNetworkRead(ctx, d, meta); diags.HasError() {
			return diags
		}
		d.Set("no_gateway", noGateway)
		if noPools {
			d.Set("allocation_pools", []interface{}{})
		}
		if err := updateSubnet(ctx, client, d); err != nil {
			return diag.Errorf("Error applying the subnet settings of network %q: %s", id, err)
		}
	}

	return resourceDtcloudNetworkRead(ctx, d, meta)
}

func resourceDtcloudNetworkRead(ctx context.Context, d *schema.ResourceData, meta interface{}) diag.Diagnostics {
	client := meta.(*config.CombinedConfig).DTClient()

	details, _, err := client.Network.GetNetworkDetails(ctx, d.Id())
	if err != nil {
		if dterr.IsNotFound(err) {
			d.SetId("")
			return nil
		}
		return diag.Errorf("Error retrieving network %q: %s", d.Id(), err)
	}
	if details.NetworkConfiguration.ID == "" {
		d.SetId("")
		return nil
	}

	d.Set("name", details.NetworkConfiguration.Name)
	d.Set("network_type", details.NetworkConfiguration.Type)

	// A network without IPAM has no subnet, and the details endpoint omits the
	// whole object, so everything subnet-shaped stays at its zero value.
	if details.Subnets == nil {
		d.Set("ipam_enabled", false)
		d.Set("subnet_id", "")
		d.Set("no_gateway", false)
		// Recorded as empty rather than left unset: in attribute mode an unset
		// Computed list is planned as unknown on every run.
		d.Set("allocation_pools", []interface{}{})
		// enable_dhcp defaults to true in the schema and there is nothing to read
		// it from without a subnet. Left unset, an import lands on false and
		// applying that diff reaches the subnet update with no subnet.
		d.Set("enable_dhcp", true)
		return nil
	}

	d.Set("ipam_enabled", true)
	d.Set("subnet_id", details.Subnets.ID)
	d.Set("ip_version", details.Subnets.SubnetIPVersion)
	d.Set("cidr", details.Subnets.CIDR)
	d.Set("gateway_ip", details.Subnets.Gateway)
	d.Set("no_gateway", details.Subnets.Gateway == "")
	d.Set("enable_dhcp", details.Subnets.DHCP)
	d.Set("dns_nameservers", details.Subnets.DNSServer)
	d.Set("allocation_pools", flattenAllocationPools(details.Subnets.AllocationPools))

	return nil
}

func resourceDtcloudNetworkUpdate(ctx context.Context, d *schema.ResourceData, meta interface{}) diag.Diagnostics {
	client := meta.(*config.CombinedConfig).DTClient()

	if d.HasChange("name") {
		if _, _, err := client.Network.UpdateNetwork(ctx, d.Id(), d.Get("name").(string), nil); err != nil {
			return diag.Errorf("Error renaming network %q: %s", d.Id(), err)
		}
	}

	if d.HasChanges("gateway_ip", "no_gateway", "enable_dhcp", "dns_nameservers", "allocation_pools") {
		if err := updateSubnet(ctx, client, d); err != nil {
			return diag.Errorf("Error updating the subnet of network %q: %s", d.Id(), err)
		}
	}

	return resourceDtcloudNetworkRead(ctx, d, meta)
}

// noPoolsWritten reports whether the config says `allocation_pools = []`.
func noPoolsWritten(raw cty.Value) bool {
	if !raw.IsKnown() || raw.IsNull() {
		return false
	}
	pools := raw.GetAttr("allocation_pools")
	return pools.IsKnown() && !pools.IsNull() && pools.LengthInt() == 0
}

// updateSubnet sends the subnet's settings from d. The whole set goes every
// time: the endpoint requires all of them, and the two arrays must be arrays
// rather than null.
func updateSubnet(ctx context.Context, client *dtgo.Client, d *schema.ResourceData) error {
	subnetID := d.Get("subnet_id").(string)
	if subnetID == "" {
		// Unreachable through the schema, but a clear error beats a nil
		// dereference if that ever changes.
		return fmt.Errorf("the network has no subnet; subnet settings need ipam_enabled = true")
	}

	params := dtgo.UpdateSubnetParams{
		EnableDHCP:      d.Get("enable_dhcp").(bool),
		GatewayIP:       d.Get("gateway_ip").(string),
		NoGateway:       d.Get("no_gateway").(bool),
		DNSNameservers:  expandStringList(d.Get("dns_nameservers").([]interface{})),
		AllocationPools: expandAllocationPools(d.Get("allocation_pools").([]interface{})),
	}
	// An omitted gateway keeps the current one, which is none after no_gateway.
	// Put back the address the platform picks on create.
	if !params.NoGateway && params.GatewayIP == "" {
		gw, err := firstUsableAddress(d.Get("cidr").(string))
		if err != nil {
			return err
		}
		params.GatewayIP = gw
	}

	if _, _, err := client.Network.UpdateSubnet(ctx, d.Id(), subnetID, params, nil); err != nil {
		return fmt.Errorf("subnet %q: %w", subnetID, err)
	}
	return nil
}

func resourceDtcloudNetworkDelete(ctx context.Context, d *schema.ResourceData, meta interface{}) diag.Diagnostics {
	client := meta.(*config.CombinedConfig).DTClient()

	if _, err := client.Network.DeleteNetwork(ctx, d.Id(), nil); err != nil {
		if !dterr.IsNotFound(err) {
			return diag.Errorf("Error deleting network %q: %s", d.Id(), err)
		}
	}

	if err := waitForNetworkGone(ctx, client, d.Id(), d.Timeout(schema.TimeoutDelete)); err != nil {
		return diag.Errorf("Error waiting for network %q to be deleted: %s", d.Id(), err)
	}

	d.SetId("")
	return nil
}
