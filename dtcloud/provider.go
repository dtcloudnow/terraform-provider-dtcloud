package dtcloud

import (
	"context"
	"os"

	"github.com/dtcloudnow/terraform-provider-dtcloud/dtcloud/config"
	"github.com/dtcloudnow/terraform-provider-dtcloud/dtcloud/elasticip"
	"github.com/dtcloudnow/terraform-provider-dtcloud/dtcloud/flavor"
	"github.com/dtcloudnow/terraform-provider-dtcloud/dtcloud/image"
	"github.com/dtcloudnow/terraform-provider-dtcloud/dtcloud/kubernetes"
	"github.com/dtcloudnow/terraform-provider-dtcloud/dtcloud/limit"
	"github.com/dtcloudnow/terraform-provider-dtcloud/dtcloud/loadbalancer"
	"github.com/dtcloudnow/terraform-provider-dtcloud/dtcloud/network"
	"github.com/dtcloudnow/terraform-provider-dtcloud/dtcloud/objectstorage"
	"github.com/dtcloudnow/terraform-provider-dtcloud/dtcloud/project"
	"github.com/dtcloudnow/terraform-provider-dtcloud/dtcloud/region"
	"github.com/dtcloudnow/terraform-provider-dtcloud/dtcloud/router"
	"github.com/dtcloudnow/terraform-provider-dtcloud/dtcloud/securitygroup"
	"github.com/dtcloudnow/terraform-provider-dtcloud/dtcloud/snapshot"
	"github.com/dtcloudnow/terraform-provider-dtcloud/dtcloud/sshkey"
	"github.com/dtcloudnow/terraform-provider-dtcloud/dtcloud/vm"
	"github.com/dtcloudnow/terraform-provider-dtcloud/dtcloud/volume"
	"github.com/dtcloudnow/terraform-provider-dtcloud/dtcloud/vpn"
	"github.com/hashicorp/terraform-plugin-sdk/v2/diag"
	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/schema"
)

// Provider returns the schema.Provider for dtcloud.
func Provider() *schema.Provider {
	p := &schema.Provider{
		Schema: map[string]*schema.Schema{
			"access_key": {
				Type:        schema.TypeString,
				Optional:    true,
				DefaultFunc: schema.EnvDefaultFunc("DTCLOUD_ACCESS_KEY", nil),
				Description: "API access key, sent as the x-api-access-key header.",
			},
			"secret_key": {
				Type:        schema.TypeString,
				Optional:    true,
				Sensitive:   true,
				DefaultFunc: schema.EnvDefaultFunc("DTCLOUD_SECRET_KEY", nil),
				Description: "API secret key, sent as the x-api-secret-key header.",
			},
			"api_endpoint": {
				Type:        schema.TypeString,
				Optional:    true,
				DefaultFunc: schema.EnvDefaultFunc("DTCLOUD_API_URL", nil),
				Description: "Base URL of the DT Cloud API, ending in /api/v1. Defaults to production, `https://console.dt.net.tr/api/v1`; set it to work in another environment. Can come from DTCLOUD_API_URL or the configuration file instead.",
			},
			"region_id": {
				Type:        schema.TypeString,
				Optional:    true,
				DefaultFunc: schema.EnvDefaultFunc("DTCLOUD_REGION_ID", nil),
				Description: "Region / server id, sent as the serverId query parameter on every request.",
			},
			"project_id": {
				Type:        schema.TypeString,
				Optional:    true,
				DefaultFunc: schema.EnvDefaultFunc("DTCLOUD_PROJECT_ID", nil),
				Description: "Project to work in. Required when the key reaches more than one project in the region: the " +
					"provider then refuses to start without it, and its error lists the projects with their ids. " +
					"The API keeps one selected project per user, the same one the console shows, so the provider switches that " +
					"selection to this project when it is configured. With a single project it can be left out. " +
					"Read from here or `DTCLOUD_PROJECT_ID`, never from the configuration file: the project belongs to " +
					"the configuration, so that each configuration on a machine can work in its own.",
			},

			// Anything the four settings above leave empty is taken from a
			// configuration file, so that credentials need not live in a .tf
			// file or in the environment. See dtcloud/config/file.go.
			"config_file": {
				Type:        schema.TypeString,
				Optional:    true,
				DefaultFunc: schema.EnvDefaultFunc("DTCLOUD_CONFIG_FILE", nil),
				Description: "Path to the configuration file. Defaults to config.yaml in this machine's " +
					"configuration directory, under terraform-provider-dtcloud.",
			},
			"profile": {
				Type:        schema.TypeString,
				Optional:    true,
				DefaultFunc: schema.EnvDefaultFunc("DTCLOUD_PROFILE", nil),
				Description: "Which account in the configuration file to use. Defaults to the file's " +
					"`default_profile`, then to `default`.",
			},

			// Object storage speaks the S3 protocol to its own endpoint with its
			// own keys, so it has settings of its own. See dtcloud/config/s3.go.
			"s3": {
				Type:     schema.TypeList,
				Optional: true,
				MaxItems: 1,
				Description: "Object storage (S3) settings, needed only by the `dtcloud_s3_*` resources. " +
					"Each value can come from its environment variable instead, and a configuration without " +
					"S3 resources needs none of them.",
				Elem: &schema.Resource{
					Schema: map[string]*schema.Schema{
						"endpoint": {
							Type:     schema.TypeString,
							Optional: true,
							Description: "Address of the object storage service: Endpoint under API Information on the S3 " +
								"product's Authentication Info tab. Falls back to `DTCLOUD_S3_ENDPOINT`.",
						},
						"access_key": {
							Type:        schema.TypeString,
							Optional:    true,
							Description: "S3 access key, from Generate Access Key on the S3 product's Authentication Info tab. Falls back to `DTCLOUD_S3_ACCESS_KEY`.",
						},
						"secret_key": {
							Type:        schema.TypeString,
							Optional:    true,
							Sensitive:   true,
							Description: "S3 secret key, shown once when the key is created. Falls back to `DTCLOUD_S3_SECRET_KEY`.",
						},
						"region": {
							Type:     schema.TypeString,
							Optional: true,
							Description: "Region name the requests are signed with. The service accepts any, so it rarely " +
								"needs setting. Falls back to `DTCLOUD_S3_REGION`, then to `" + config.DefaultS3Region + "`.",
						},
					},
				},
			},
		},
		DataSourcesMap: map[string]*schema.Resource{
			"dtcloud_ssh_key":  sshkey.DataSourceDtcloudSSHKey(),
			"dtcloud_ssh_keys": sshkey.DataSourceDtcloudSSHKeys(),

			"dtcloud_vm":               vm.DataSourceDtcloudVM(),
			"dtcloud_vms":              vm.DataSourceDtcloudVMs(),
			"dtcloud_vm_history":       vm.DataSourceDtcloudVMHistory(),
			"dtcloud_vm_history_entry": vm.DataSourceDtcloudVMHistoryEntry(),

			"dtcloud_network":  network.DataSourceDtcloudNetwork(),
			"dtcloud_networks": network.DataSourceDtcloudNetworks(),

			"dtcloud_security_group":  securitygroup.DataSourceDtcloudSecurityGroup(),
			"dtcloud_security_groups": securitygroup.DataSourceDtcloudSecurityGroups(),
			"dtcloud_my_ip":           securitygroup.DataSourceDtcloudMyIP(),

			"dtcloud_elastic_ip":  elasticip.DataSourceDtcloudElasticIP(),
			"dtcloud_elastic_ips": elasticip.DataSourceDtcloudElasticIPs(),

			"dtcloud_volume":           volume.DataSourceDtcloudVolume(),
			"dtcloud_volumes":          volume.DataSourceDtcloudVolumes(),
			"dtcloud_volume_snapshots": volume.DataSourceDtcloudVolumeSnapshots(),
			"dtcloud_storage_policies": volume.DataSourceDtcloudStoragePolicies(),

			"dtcloud_snapshot":  snapshot.DataSourceDtcloudSnapshot(),
			"dtcloud_snapshots": snapshot.DataSourceDtcloudSnapshots(),

			"dtcloud_router":               router.DataSourceDtcloudRouter(),
			"dtcloud_routers":              router.DataSourceDtcloudRouters(),
			"dtcloud_router_interfaces":    router.DataSourceDtcloudRouterInterfaces(),
			"dtcloud_router_static_routes": router.DataSourceDtcloudRouterStaticRoutes(),

			"dtcloud_vpn":  vpn.DataSourceDtcloudVPN(),
			"dtcloud_vpns": vpn.DataSourceDtcloudVPNs(),

			"dtcloud_lb":         loadbalancer.DataSourceDtcloudLB(),
			"dtcloud_lbs":        loadbalancer.DataSourceDtcloudLBs(),
			"dtcloud_lb_vms":     loadbalancer.DataSourceDtcloudLBVms(),
			"dtcloud_lb_flavors": flavor.DataSourceDtcloudLBFlavors(),

			"dtcloud_image":          image.DataSourceDtcloudImage(),
			"dtcloud_images":         image.DataSourceDtcloudImages(),
			"dtcloud_image_versions": image.DataSourceDtcloudImageVersions(),

			"dtcloud_kubernetes_versions":   kubernetes.DataSourceDtcloudKubernetesVersions(),
			"dtcloud_kubernetes_cluster":    kubernetes.DataSourceDtcloudKubernetesCluster(),
			"dtcloud_kubernetes_clusters":   kubernetes.DataSourceDtcloudKubernetesClusters(),
			"dtcloud_kubernetes_kubeconfig": kubernetes.DataSourceDtcloudKubernetesKubeconfig(),

			"dtcloud_flavors":        flavor.DataSourceDtcloudFlavors(),
			"dtcloud_regions":        region.DataSourceDtcloudRegions(),
			"dtcloud_projects":       project.DataSourceDtcloudProjects(),
			"dtcloud_project_quotas": project.DataSourceDtcloudProjectQuotas(),
			"dtcloud_project_limits": limit.DataSourceDtcloudProjectLimits(),
		},
		ResourcesMap: map[string]*schema.Resource{
			"dtcloud_ssh_key":              sshkey.ResourceDtcloudSSHKey(),
			"dtcloud_vm":                   vm.ResourceDtcloudVM(),
			"dtcloud_vm_volume_attachment": vm.ResourceDtcloudVMVolumeAttachment(),
			"dtcloud_vm_network_interface": vm.ResourceDtcloudVMNetworkInterface(),

			"dtcloud_network": network.ResourceDtcloudNetwork(),

			"dtcloud_security_group":      securitygroup.ResourceDtcloudSecurityGroup(),
			"dtcloud_security_group_rule": securitygroup.ResourceDtcloudSecurityGroupRule(),

			"dtcloud_elastic_ip": elasticip.ResourceDtcloudElasticIP(),

			"dtcloud_volume": volume.ResourceDtcloudVolume(),

			"dtcloud_snapshot": snapshot.ResourceDtcloudSnapshot(),

			"dtcloud_router":              router.ResourceDtcloudRouter(),
			"dtcloud_router_interface":    router.ResourceDtcloudRouterInterface(),
			"dtcloud_router_static_route": router.ResourceDtcloudRouterStaticRoute(),

			"dtcloud_vpn": vpn.ResourceDtcloudVPN(),

			"dtcloud_lb":                loadbalancer.ResourceDtcloudLB(),
			"dtcloud_lb_listener":       loadbalancer.ResourceDtcloudLBListener(),
			"dtcloud_lb_pool":           loadbalancer.ResourceDtcloudLBPool(),
			"dtcloud_lb_member":         loadbalancer.ResourceDtcloudLBMember(),
			"dtcloud_lb_health_monitor": loadbalancer.ResourceDtcloudLBHealthMonitor(),
			"dtcloud_lb_balancing_pool": loadbalancer.ResourceDtcloudLBBalancingPool(),

			"dtcloud_image": image.ResourceDtcloudImage(),

			"dtcloud_kubernetes_cluster":    kubernetes.ResourceDtcloudKubernetesCluster(),
			"dtcloud_kubernetes_node_group": kubernetes.ResourceDtcloudKubernetesNodeGroup(),

			"dtcloud_s3_bucket":        objectstorage.ResourceDtcloudS3Bucket(),
			"dtcloud_s3_bucket_policy": objectstorage.ResourceDtcloudS3BucketPolicy(),
			"dtcloud_s3_access_key":    objectstorage.ResourceDtcloudS3AccessKey(),
		},
	}

	p.ConfigureContextFunc = func(ctx context.Context, d *schema.ResourceData) (interface{}, diag.Diagnostics) {
		return providerConfigure(d)
	}

	// Every resource records its project; see project_scope.go.
	scopeToProject(p)

	// The docs are generated from this schema; see schema_docs.go.
	annotateForceNew(p)

	return p
}

func providerConfigure(d *schema.ResourceData) (interface{}, diag.Diagnostics) {
	conf := config.Config{
		AccessKey:   d.Get("access_key").(string),
		SecretKey:   d.Get("secret_key").(string),
		APIEndpoint: d.Get("api_endpoint").(string),
		RegionID:    d.Get("region_id").(string),
		ProjectID:   d.Get("project_id").(string),
		ConfigFile:  d.Get("config_file").(string),
		Profile:     d.Get("profile").(string),
		S3:          s3Settings(d),
	}

	client, warnings, err := conf.Client()

	// Warnings are surfaced even when the configuration then fails, because
	// they are usually about the file the failure is also about.
	var diags diag.Diagnostics
	for _, w := range warnings {
		diags = append(diags, diag.Diagnostic{
			Severity: diag.Warning,
			Summary:  "dtcloud configuration file",
			Detail:   w,
		})
	}
	if err != nil {
		return nil, append(diags, diag.FromErr(err)...)
	}
	for _, w := range client.ProjectWarnings {
		diags = append(diags, diag.Diagnostic{
			Severity: diag.Warning,
			Summary:  "dtcloud project",
			Detail:   w,
		})
	}
	return client, diags
}

// s3Settings reads the s3 block. A nested block's attributes take no
// DefaultFunc, so the environment is consulted here for whatever it leaves out.
func s3Settings(d *schema.ResourceData) config.S3Settings {
	var block map[string]interface{}
	if l, ok := d.Get("s3").([]interface{}); ok && len(l) > 0 && l[0] != nil {
		block = l[0].(map[string]interface{})
	}
	value := func(key, env string) string {
		if v, _ := block[key].(string); v != "" {
			return v
		}
		return os.Getenv(env)
	}
	return config.S3Settings{
		Endpoint:  value("endpoint", "DTCLOUD_S3_ENDPOINT"),
		AccessKey: value("access_key", "DTCLOUD_S3_ACCESS_KEY"),
		SecretKey: value("secret_key", "DTCLOUD_S3_SECRET_KEY"),
		Region:    value("region", "DTCLOUD_S3_REGION"),
	}
}
