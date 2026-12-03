package dtcloud

import (
	"context"
	"fmt"
	"strings"

	"github.com/dtcloudnow/terraform-provider-dtcloud/dtcloud/config"
	"github.com/hashicorp/terraform-plugin-sdk/v2/diag"
	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/schema"
)

// Every resource records the project it was created or imported in. The API
// answers in one project at a time, so a resource read in another one looks
// deleted and would be built again. Operations from another project are refused
// instead. Routers and snapshots report their project themselves.
//
// A resource with no recorded project that is missing is reported, not dropped,
// when the key reaches other projects it may live in.

const projectIDDescription = "ID of the project the resource belongs to, recorded when it is created or imported. " +
	"A run configured for another project refuses to touch it, rather than find it missing and build it again."

// projectless are the resources the rule does not apply to: object storage
// belongs to the S3 service and is reached with S3 keys, not through a project.
var projectless = map[string]bool{
	"dtcloud_s3_bucket":        true,
	"dtcloud_s3_bucket_policy": true,
	"dtcloud_s3_access_key":    true,
}

// scopeToProject applies the rule above to every resource of the provider.
func scopeToProject(p *schema.Provider) {
	for name, r := range p.ResourcesMap {
		if !projectless[name] {
			scopeResource(name, r)
		}
	}
}

func scopeResource(name string, r *schema.Resource) {
	_, reported := r.Schema["project_id"]
	if !reported {
		r.Schema["project_id"] = &schema.Schema{
			Type:        schema.TypeString,
			Computed:    true,
			Description: projectIDDescription,
		}
	}

	record := func(d *schema.ResourceData, meta interface{}) {
		if reported || d.Id() == "" || d.Get("project_id").(string) != "" {
			return
		}
		if current := meta.(*config.CombinedConfig).Project(); current.ID != "" {
			d.Set("project_id", current.ID)
		}
	}

	if create := r.CreateContext; create != nil {
		r.CreateContext = func(ctx context.Context, d *schema.ResourceData, meta interface{}) diag.Diagnostics {
			diags := create(ctx, d, meta)
			record(d, meta)
			return diags
		}
	}
	if read := r.ReadContext; read != nil {
		r.ReadContext = func(ctx context.Context, d *schema.ResourceData, meta interface{}) diag.Diagnostics {
			if diags := checkProject(name, d, meta); diags != nil {
				return diags
			}
			unrecorded, id := d.Get("project_id").(string) == "", d.Id()
			diags := read(ctx, d, meta)
			if unrecorded && d.Id() == "" && !diags.HasError() {
				if missing := missingUnrecorded(name, id, meta); missing != nil {
					d.SetId(id)
					return missing
				}
			}
			// An import, or a resource created before projects were recorded.
			record(d, meta)
			return diags
		}
	}
	if update := r.UpdateContext; update != nil {
		r.UpdateContext = func(ctx context.Context, d *schema.ResourceData, meta interface{}) diag.Diagnostics {
			if diags := checkProject(name, d, meta); diags != nil {
				return diags
			}
			return update(ctx, d, meta)
		}
	}
	if del := r.DeleteContext; del != nil {
		r.DeleteContext = func(ctx context.Context, d *schema.ResourceData, meta interface{}) diag.Diagnostics {
			if diags := checkProject(name, d, meta); diags != nil {
				return diags
			}
			return del(ctx, d, meta)
		}
	}
}

// missingUnrecorded explains a resource with no recorded project that is not
// found, when the key reaches other projects it may live in. With no other
// project it was deleted, and nil lets it drop out of state as usual.
func missingUnrecorded(name, id string, meta interface{}) diag.Diagnostics {
	cfg := meta.(*config.CombinedConfig)
	others := cfg.OtherProjects()
	if len(others) == 0 {
		return nil
	}
	names := make([]string, 0, len(others))
	for _, p := range others {
		names = append(names, fmt.Sprintf("%s (%s)", p.Name, p.ID))
	}
	current := cfg.Project()
	return diag.Diagnostics{{
		Severity: diag.Error,
		Summary:  fmt.Sprintf("%s %q is not in project %s", name, id, current.Name),
		Detail: fmt.Sprintf("No project is recorded for it -- it is being imported, or was created before this provider "+
			"recorded projects -- so it may not exist, or it may live in another project this key reaches: %s. "+
			"Dropping it from the state here would make Terraform build it again in %s (%s).\n\nIf it lives in "+
			"another project, set project_id to that one. If it was deleted, run `terraform state rm` on it.",
			strings.Join(names, ", "), current.Name, current.ID),
	}}
}

// checkProject refuses a resource recorded in another project than the one the
// run works in. Nothing is refused while either side is unknown.
func checkProject(name string, d *schema.ResourceData, meta interface{}) diag.Diagnostics {
	recorded := d.Get("project_id").(string)
	current := meta.(*config.CombinedConfig).Project()
	if recorded == "" || current.ID == "" || recorded == current.ID {
		return nil
	}
	return diag.Diagnostics{{
		Severity: diag.Error,
		Summary:  fmt.Sprintf("%s %q belongs to another project", name, d.Id()),
		Detail: fmt.Sprintf("It was created in project %s, but this run works in %s (%s). Looked up there it would "+
			"not be found, and Terraform would plan to build it again while the original stays behind.\n\n"+
			"Set project_id = %q in the provider block to manage it, or run `terraform state rm` on it if it is "+
			"meant to stay in that project without this configuration.",
			recorded, current.Name, current.ID, recorded),
	}}
}
