package kubernetes

import (
	"context"
	"fmt"

	"github.com/dtcloudnow/terraform-provider-dtcloud/dtcloud/config"
	"github.com/hashicorp/terraform-plugin-sdk/v2/diag"
	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/schema"
	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/validation"
)

// DataSourceDtcloudKubernetesKubeconfig issues credentials for a cluster.
func DataSourceDtcloudKubernetesKubeconfig() *schema.Resource {
	return &schema.Resource{
		Description: "Issues administrator credentials for a Kubernetes cluster, for clusters not managed in the same configuration.",
		ReadContext: dataSourceDtcloudKubernetesKubeconfigRead,
		Schema: map[string]*schema.Schema{
			"cluster_id": {
				Type:         schema.TypeString,
				Required:     true,
				ValidateFunc: validation.IsUUID,
				Description:  "ID of the cluster.",
			},
			"raw_config":             {Type: schema.TypeString, Computed: true, Sensitive: true, Description: "A whole kubeconfig file."},
			"host":                   {Type: schema.TypeString, Computed: true, Description: "Address of the Kubernetes API."},
			"cluster_ca_certificate": {Type: schema.TypeString, Computed: true, Description: "PEM certificate of the cluster's certificate authority."},
			"client_certificate":     {Type: schema.TypeString, Computed: true, Sensitive: true, Description: "PEM client certificate, in the `system:masters` group."},
			"client_key":             {Type: schema.TypeString, Computed: true, Sensitive: true, Description: "PEM private key of the client certificate."},
		},
	}
}

func dataSourceDtcloudKubernetesKubeconfigRead(ctx context.Context, d *schema.ResourceData, meta interface{}) diag.Diagnostics {
	client := meta.(*config.CombinedConfig).DTClient()
	id := d.Get("cluster_id").(string)

	k, err := fetchKubeconfig(ctx, client, id)
	if err != nil {
		return diag.FromErr(fmt.Errorf("Error issuing a kubeconfig for Kubernetes cluster %q: %w", id, err))
	}
	d.SetId(id)
	d.Set("raw_config", k.Raw)
	d.Set("host", k.Host)
	d.Set("cluster_ca_certificate", k.CACertificate)
	d.Set("client_certificate", k.ClientCertificate)
	d.Set("client_key", k.ClientKey)
	return nil
}
