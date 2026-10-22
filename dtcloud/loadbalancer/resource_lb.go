package loadbalancer

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	dtgo "github.com/dtcloudnow/dt-go/v26"
	"github.com/dtcloudnow/terraform-provider-dtcloud/dtcloud/config"
	"github.com/dtcloudnow/terraform-provider-dtcloud/dtcloud/internal/dterr"
	"github.com/hashicorp/terraform-plugin-sdk/v2/diag"
	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/schema"
	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/validation"
)

// ResourceDtcloudLB manages a load balancer. The nested create form is not
// exposed, since Terraform would own objects without ids; use the granular
// resources or dtcloud_lb_balancing_pool. Only name, description and enabled
// update, and enabled is not reported back.
func ResourceDtcloudLB() *schema.Resource {
	return &schema.Resource{
		Description: "Manages a load balancer -- the front door that accepts connections and the object every listener, pool and member hangs off.",

		CreateContext: resourceDtcloudLBCreate,
		ReadContext:   resourceDtcloudLBRead,
		UpdateContext: resourceDtcloudLBUpdate,
		DeleteContext: resourceDtcloudLBDelete,
		Importer: &schema.ResourceImporter{
			StateContext: schema.ImportStatePassthroughContext,
		},

		Schema: map[string]*schema.Schema{
			"name": {
				Type:         schema.TypeString,
				Required:     true,
				ValidateFunc: validation.NoZeroValues,
				Description:  "Name of the load balancer. Can be changed in place.",
			},
			"flavor_id": {
				Type:         schema.TypeString,
				Required:     true,
				ForceNew:     true,
				ValidateFunc: validation.NoZeroValues,
				Description:  "ID of the load balancer flavor (sizing).",
			},
			"network_type": {
				Type:         schema.TypeString,
				Optional:     true,
				ForceNew:     true,
				Default:      "Virtual",
				ValidateFunc: validation.StringInSlice([]string{"Virtual"}, false),
				Description:  "Network type. The API currently accepts only `Virtual`.",
			},
			"description": {
				Type:        schema.TypeString,
				Optional:    true,
				Description: "Free-text description. Can be changed in place.",
			},
			"enabled": {
				Type:        schema.TypeBool,
				Optional:    true,
				Default:     true,
				Description: "Whether the load balancer is administratively enabled.",
			},

			// Exactly one of these three decides where the VIP lives. Declaring the
			// rule here turns a server-side rejection into a plan-time error.
			"vip_network_id": {
				Type:         schema.TypeString,
				Optional:     true,
				ForceNew:     true,
				ExactlyOneOf: []string{"vip_network_id", "vip_subnet_id", "vip_port_id"},
				Description:  "Network to place the VIP on.",
			},
			"vip_subnet_id": {
				Type:         schema.TypeString,
				Optional:     true,
				ForceNew:     true,
				ExactlyOneOf: []string{"vip_network_id", "vip_subnet_id", "vip_port_id"},
				Description:  "Subnet to place the VIP on.",
			},
			"vip_port_id": {
				Type:         schema.TypeString,
				Optional:     true,
				Computed:     true,
				ForceNew:     true,
				ExactlyOneOf: []string{"vip_network_id", "vip_subnet_id", "vip_port_id"},
				Description:  "Existing port to use for the VIP. Reported for every load balancer, however the VIP was placed: it is the port an elastic IP attaches to.",
			},
			"vip_address": {
				Type:        schema.TypeString,
				Optional:    true,
				Computed:    true,
				ForceNew:    true,
				Description: "Specific VIP address to request. Allocated by the platform when omitted.",
			},
			"floating_ip": {
				Type:     schema.TypeString,
				Optional: true,
				Computed: true,
				ForceNew: true,
				ValidateFunc: validation.Any(
					validation.StringInSlice([]string{newFloatingIP}, false),
					validation.IsIPv4Address,
				),
				// "NEW" is an instruction, and what comes back is the address it produced.
				DiffSuppressFunc: func(_, old, new string, _ *schema.ResourceData) bool {
					return new == newFloatingIP && old != ""
				},
				Description: "Public address for the load balancer, attached to its VIP. " +
					"`NEW` allocates one on `external_network_id` and releases it when the load balancer is destroyed. " +
					"The address of an existing, unassigned elastic IP that Terraform does not manage attaches that one, " +
					"which outlives the load balancer; for a `dtcloud_elastic_ip` in the same configuration, set its " +
					"`port_id` to `vip_port_id` instead. Reported back as the address either way.",
			},
			"floating_ip_allocated": {
				Type:        schema.TypeBool,
				Computed:    true,
				Description: "Whether `floating_ip` was allocated for this load balancer (`NEW`), and so is released with it.",
			},
			"external_network_id": {
				Type:        schema.TypeString,
				Optional:    true,
				ForceNew:    true,
				Description: "Public network to allocate the address on when `floating_ip` is `NEW`.",
			},

			"status": {
				Type:        schema.TypeString,
				Computed:    true,
				Description: "Provisioning status, e.g. ACTIVE or ERROR.",
			},
			"flavor_name": {
				Type:        schema.TypeString,
				Computed:    true,
				Description: "Human-readable name of the flavor.",
			},
			"high_availability": {
				Type:     schema.TypeString,
				Computed: true,
				Description: "High-availability mode, reported as Enabled or Disabled. " +
					"It is not settable here: HA is chosen by picking a flavor whose `ha` " +
					"flag is true, so this reports back the flavor's setting.",
			},
			"balancing_pools": {
				Type:        schema.TypeInt,
				Computed:    true,
				Description: "Number of balancing pools configured on the load balancer.",
			},
			"members_total": {
				Type:        schema.TypeInt,
				Computed:    true,
				Description: "Total number of members across all pools.",
			},
			"members_state": {
				Type:        schema.TypeList,
				Computed:    true,
				Elem:        &schema.Schema{Type: schema.TypeString},
				Description: "Operating state of each member.",
			},
			"created_on": {
				Type:        schema.TypeString,
				Computed:    true,
				Description: "When the load balancer was created, as reported by the API.",
			},
			"network": lbNetworkSchema(),
		},

		// The API does not refuse either mistake: without a network "NEW" is looked up
		// as an address, and a missing address fails only after the load balancer
		// exists, leaving it behind.
		CustomizeDiff: func(ctx context.Context, d *schema.ResourceDiff, meta interface{}) error {
			if d.Id() != "" || d.Get("floating_ip").(string) != newFloatingIP {
				return nil
			}
			if d.Get("external_network_id").(string) == "" {
				return fmt.Errorf("floating_ip = %q needs external_network_id: the network to allocate the address on", newFloatingIP)
			}
			// "NEW" is an instruction, not the value: planned as unknown, anything
			// referencing floating_ip waits for the address instead of reading "NEW".
			return d.SetNewComputed("floating_ip")
		},

		Timeouts: &schema.ResourceTimeout{
			Create: schema.DefaultTimeout(30 * time.Minute),
			Update: schema.DefaultTimeout(15 * time.Minute),
			Delete: schema.DefaultTimeout(20 * time.Minute),
		},
	}
}

func resourceDtcloudLBCreate(ctx context.Context, d *schema.ResourceData, meta interface{}) diag.Diagnostics {
	client := meta.(*config.CombinedConfig).DTClient()

	opts := dtgo.CreateLoadBalancerParams{
		Name:              d.Get("name").(string),
		Description:       d.Get("description").(string),
		FlavorID:          d.Get("flavor_id").(string),
		NetworkType:       d.Get("network_type").(string),
		VipAddress:        d.Get("vip_address").(string),
		VipNetworkID:      d.Get("vip_network_id").(string),
		VipSubnetID:       d.Get("vip_subnet_id").(string),
		VipPortID:         d.Get("vip_port_id").(string),
		FloatingIP:        configuredFloatingIP(d),
		ExternalNetworkID: d.Get("external_network_id").(string),
	}

	if opts.FloatingIP != "" && opts.FloatingIP != newFloatingIP {
		if err := checkFloatingIPFree(ctx, client, opts.FloatingIP); err != nil {
			return diag.FromErr(err)
		}
	}

	body, err := client.LoadBalancer.CreateLoadBalancer(ctx, opts, nil)
	if err != nil {
		return diag.Errorf("Error creating load balancer: %s", err)
	}

	var created createLBResponse
	if err := json.Unmarshal([]byte(body), &created); err != nil || created.LoadBalancer.ID == "" {
		return diag.Errorf("Error reading the created load balancer's id from the API response (body: %s)", body)
	}
	d.SetId(created.LoadBalancer.ID)
	d.Set("floating_ip_allocated", opts.FloatingIP == newFloatingIP)

	if err := waitForLBActive(ctx, client, d.Id(), d.Timeout(schema.TimeoutCreate)); err != nil {
		return diag.Errorf("Error waiting for load balancer %q to become ACTIVE: %s", d.Id(), err)
	}
	if opts.FloatingIP != "" {
		if err := waitForLBFloatingIP(ctx, client, d.Id(), floatingIPAttachTimeout); err != nil {
			return diag.Errorf("Load balancer %q is ACTIVE, but the platform did not report its floating IP: %s", d.Id(), err)
		}
	}

	// `enabled` is not part of create; apply it if the user asked for false.
	if !d.Get("enabled").(bool) {
		if _, err := client.LoadBalancer.UpdateLoadBalancer(ctx, d.Id(), dtgo.UpdateLoadBalancerParams{
			Enabled: boolPtr(false),
		}, nil); err != nil {
			return diag.Errorf("Error disabling load balancer %q: %s", d.Id(), err)
		}
	}

	return resourceDtcloudLBRead(ctx, d, meta)
}

// configuredFloatingIP is floating_ip as written. "NEW" is planned as unknown
// so that references wait for the address, which makes it read back empty.
func configuredFloatingIP(d *schema.ResourceData) string {
	if v := d.Get("floating_ip").(string); v != "" {
		return v
	}
	raw := d.GetRawConfig().GetAttr("floating_ip")
	if raw.IsKnown() && !raw.IsNull() {
		return raw.AsString()
	}
	return ""
}

func resourceDtcloudLBRead(ctx context.Context, d *schema.ResourceData, meta interface{}) diag.Diagnostics {
	client := meta.(*config.CombinedConfig).DTClient()

	details, _, err := client.LoadBalancer.GetLoadBalancerDetails(ctx, d.Id(), nil)
	if err != nil {
		if dterr.IsNotFound(err) {
			d.SetId("")
			return nil
		}
		return diag.Errorf("Error retrieving load balancer %q: %s", d.Id(), err)
	}
	if details.ID == "" {
		d.SetId("")
		return nil
	}

	d.Set("name", details.Name)
	d.Set("description", details.Description)
	d.Set("status", details.Status)
	d.Set("floating_ip", details.FloatingIP)
	// Known only to the create that asked for "NEW". An import records false, so
	// an address it finds is never released with the load balancer.
	d.Set("floating_ip_allocated", d.Get("floating_ip_allocated").(bool))
	d.Set("flavor_name", details.FlavorName)
	d.Set("high_availability", details.HighAvailability)
	d.Set("balancing_pools", details.BalancingPools)
	d.Set("members_total", details.MembersTotal)
	d.Set("members_state", details.MembersState)
	d.Set("created_on", details.CreatedOn)
	d.Set("network", flattenLBNetwork(details.Network))

	// Only the flavor name and HA setting are reported; resolve them so that
	// flavor_id survives an import.
	if id := resolveFlavorID(ctx, client, details.FlavorName, details.HighAvailability == "Enabled"); id != "" {
		d.Set("flavor_id", id)
	}
	// The VIP is reported through the network block, not a top-level field.
	if details.Network.IP != "" {
		d.Set("vip_address", details.Network.IP)
	}

	// Fields nothing reports back, filled in for import only; they are ForceNew,
	// so leaving them empty would plan a rebuild. The VIP anchor is guessed only
	// when state holds none.
	if d.Get("vip_network_id").(string) == "" && d.Get("vip_subnet_id").(string) == "" && d.Get("vip_port_id").(string) == "" {
		d.Set("vip_network_id", details.Network.ID)
	}
	// network_type is write-only and takes one value, so there is nothing to guess.
	if d.Get("network_type").(string) == "" {
		d.Set("network_type", "Virtual")
	}

	// Only the list reports the VIP port, and the port never changes, so the list
	// is read only while the port is unknown: after a create or an import. It is
	// set after the anchor guess above, which has to see an import's empty state.
	if d.Get("vip_port_id").(string) == "" {
		portID, err := lbPortID(ctx, client, d.Id())
		if err != nil {
			return diag.Errorf("Error retrieving the VIP port of load balancer %q: %s", d.Id(), err)
		}
		if portID != "" {
			d.Set("vip_port_id", portID)
		}
	}

	return nil
}

func lbPortID(ctx context.Context, client *dtgo.Client, id string) (string, error) {
	lbs, _, err := client.LoadBalancer.ListLoadBalancers(ctx, nil)
	if err != nil {
		return "", err
	}
	for _, lb := range lbs {
		if lb.ID == id {
			return lb.PortID, nil
		}
	}
	return "", nil
}

func resourceDtcloudLBUpdate(ctx context.Context, d *schema.ResourceData, meta interface{}) diag.Diagnostics {
	client := meta.(*config.CombinedConfig).DTClient()

	if !d.HasChanges("name", "description", "enabled") {
		return resourceDtcloudLBRead(ctx, d, meta)
	}

	opts := dtgo.UpdateLoadBalancerParams{
		Name:        d.Get("name").(string),
		Description: d.Get("description").(string),
		Enabled:     boolPtr(d.Get("enabled").(bool)),
	}
	if err := mutateChild(ctx, client, d.Id(), d.Timeout(schema.TimeoutUpdate), func() error {
		_, err := client.LoadBalancer.UpdateLoadBalancer(ctx, d.Id(), opts, nil)
		return err
	}); err != nil {
		return diag.Errorf("Error updating load balancer %q: %s", d.Id(), err)
	}

	if err := waitForLBActive(ctx, client, d.Id(), d.Timeout(schema.TimeoutUpdate)); err != nil {
		return diag.Errorf("Error waiting for load balancer %q after update: %s", d.Id(), err)
	}

	return resourceDtcloudLBRead(ctx, d, meta)
}

func resourceDtcloudLBDelete(ctx context.Context, d *schema.ResourceData, meta interface{}) diag.Diagnostics {
	client := meta.(*config.CombinedConfig).DTClient()

	timeout := d.Timeout(schema.TimeoutDelete)
	gone, err := lbMissing(ctx, client, d.Id())
	if err != nil {
		return diag.Errorf("Error reading load balancer %q before deleting it: %s", d.Id(), err)
	}
	if !gone {
		err := waitForLBSettled(ctx, client, d.Id(), timeout)
		gone = lbGone(err)
		if err != nil && !gone {
			return diag.Errorf("Error waiting for load balancer %q before deleting it: %s", d.Id(), err)
		}
	}

	// Already gone when deleted outside Terraform: skip straight to the floating
	// IP, which deleting the load balancer would not have released either.
	if !gone {
		if err := retryBusy(ctx, timeout, func() error {
			_, err := client.LoadBalancer.DeleteLoadBalancer(ctx, d.Id(), nil)
			if dterr.IsNotFound(err) {
				return nil
			}
			return err
		}); err != nil {
			if !dterr.IsNotFound(err) {
				return diag.Errorf("Error deleting load balancer %q: %s", d.Id(), err)
			}
		}

		if err := waitForLBGone(ctx, client, d.Id(), d.Timeout(schema.TimeoutDelete)); err != nil {
			return diag.Errorf("Error waiting for load balancer %q to be deleted: %s", d.Id(), err)
		}
	}

	// Deleting the load balancer only detaches its floating IP. One allocated for
	// it would otherwise stay behind, counted against the public IP quota.
	var diags diag.Diagnostics
	if address := d.Get("floating_ip").(string); d.Get("floating_ip_allocated").(bool) && address != "" {
		diags = releaseFloatingIP(ctx, client, address)
	}

	d.SetId("")
	return diags
}

// newFloatingIP is the value that asks the API to allocate a floating IP.
const newFloatingIP = "NEW"

// checkFloatingIPFree refuses an address the create would fail on. The API
// finds the floating IP only after it has created the load balancer, so the
// failure would leave a load balancer Terraform has no id for.
func checkFloatingIPFree(ctx context.Context, client *dtgo.Client, address string) error {
	rows, _, err := client.FloatingIps.List(ctx, nil)
	if err != nil {
		return fmt.Errorf("Error listing elastic IPs to check %s: %s", address, err)
	}
	for _, row := range rows {
		if row.IPAddress != address {
			continue
		}
		if row.AssignedID != "" {
			return fmt.Errorf("elastic IP %s is already assigned to %s %q", address, row.VMOrLB, row.AssignedTo)
		}
		return nil
	}
	return fmt.Errorf("no elastic IP with the address %s in this project and region", address)
}

// releaseFloatingIP deletes the floating IP with the given address, unless it
// has since been attached to something else. Failing to release it is a
// warning: the load balancer itself is gone.
func releaseFloatingIP(ctx context.Context, client *dtgo.Client, address string) diag.Diagnostics {
	rows, _, err := client.FloatingIps.List(ctx, nil)
	if err != nil {
		return diag.Diagnostics{{Severity: diag.Warning,
			Summary: fmt.Sprintf("Floating IP %s was not released", address),
			Detail:  fmt.Sprintf("Listing elastic IPs failed: %s. Delete it from the elastic IPs page.", err)}}
	}
	for _, row := range rows {
		if row.IPAddress != address {
			continue
		}
		if row.AssignedID != "" {
			return diag.Diagnostics{{Severity: diag.Warning,
				Summary: fmt.Sprintf("Floating IP %s was not released", address),
				Detail:  fmt.Sprintf("It is now assigned to %s %q, so it was left in place.", row.VMOrLB, row.AssignedTo)}}
		}
		if _, err := client.FloatingIps.Delete(ctx, row.ID, nil); err != nil && !dterr.IsNotFound(err) {
			return diag.Diagnostics{{Severity: diag.Warning,
				Summary: fmt.Sprintf("Floating IP %s was not released", address),
				Detail:  fmt.Sprintf("Deleting it failed: %s. Delete it from the elastic IPs page.", err)}}
		}
	}
	return nil
}
