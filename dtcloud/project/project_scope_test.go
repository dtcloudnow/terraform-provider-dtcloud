package project_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"

	"github.com/dtcloudnow/terraform-provider-dtcloud/dtcloud/internal/acctest"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
)

// scopedAPI adds project-scoped security groups to fakeSelection: a group is
// visible only while its project is the selected one, as on the platform.
type scopedAPI struct {
	*fakeSelection
	groups  map[string]string // id -> project
	seq     int
	creates int
}

func (s *scopedAPI) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if !strings.HasPrefix(r.URL.Path, "/openstack/securitygroups") {
		s.fakeSelection.ServeHTTP(w, r)
		return
	}
	if !acctest.RequireAuth(w, r) {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	seg := strings.Split(strings.Trim(strings.TrimPrefix(r.URL.Path, "/openstack/securitygroups"), "/"), "/")
	visible := func(id string) bool { return s.groups[id] == s.selected }
	switch {
	case r.Method == http.MethodPost && seg[0] == "":
		var body struct{ Name, Description string }
		_ = json.NewDecoder(r.Body).Decode(&body)
		s.seq++
		id := fmt.Sprintf("sg-%d", s.seq)
		s.groups[id] = s.selected
		s.creates++
		acctest.WriteJSON(w, http.StatusOK, map[string]any{"security_group": map[string]any{"id": id, "name": body.Name, "tenant_id": s.selected}})
	case r.Method == http.MethodGet && len(seg) == 2 && seg[1] == "details" && visible(seg[0]):
		acctest.WriteJSON(w, http.StatusOK, map[string]any{"id": seg[0], "name": "web", "description": "", "inboundRules": []any{}, "outboundRules": []any{}})
	case r.Method == http.MethodDelete && len(seg) == 1 && visible(seg[0]):
		delete(s.groups, seg[0])
		w.WriteHeader(http.StatusNoContent)
	default:
		acctest.NotFound(w, "Security group not found")
	}
}

func scopedConfig(endpoint, projectID string) string {
	return strings.Replace(acctest.ProviderConfig(endpoint), `region_id    = "1"`,
		fmt.Sprintf("region_id    = \"1\"\n  project_id   = %q", projectID), 1) + `
resource "dtcloud_security_group" "web" {
  name = "web"
}
`
}

// TestOfflineDtcloudProvider_resourceStaysInItsProject: a group created in proj-1
// is not looked for in proj-2 -- where it would be missing and built again --
// but refused with a reason, and fine again back in proj-1.
func TestOfflineDtcloudProvider_resourceStaysInItsProject(t *testing.T) {
	api := &scopedAPI{fakeSelection: newFakeSelection("proj-1"), groups: map[string]string{}}
	server := httptest.NewServer(api)
	defer server.Close()

	resource.UnitTest(t, resource.TestCase{
		ProviderFactories: acctest.ProviderFactories(),
		Steps: []resource.TestStep{
			{
				Config: scopedConfig(server.URL, "proj-1"),
				Check:  resource.TestCheckResourceAttr("dtcloud_security_group.web", "project_id", "proj-1"),
			},
			{
				Config:      scopedConfig(server.URL, "proj-2"),
				PlanOnly:    true,
				ExpectError: regexp.MustCompile(`(?s)belongs to another project.*created in project proj-1, but this run works in main \(proj-2\)`),
			},
			{
				Config:   scopedConfig(server.URL, "proj-1"),
				PlanOnly: true,
				Check: func(*terraform.State) error {
					if api.creates != 1 {
						return fmt.Errorf("want the one group, %d were created", api.creates)
					}
					return nil
				},
			},
			{
				ResourceName:      "dtcloud_security_group.web",
				ImportState:       true,
				ImportStateVerify: true,
			},
		},
	})
}

// TestOfflineDtcloudProvider_unrecordedResourceNotDropped: a resource with no
// recorded project -- from a state written before projects were recorded, or
// being imported -- that is not found in the run's project may live in another
// one the key reaches. It is reported, not dropped and built again.
func TestOfflineDtcloudProvider_unrecordedResourceNotDropped(t *testing.T) {
	api := &scopedAPI{fakeSelection: newFakeSelection("proj-1"), groups: map[string]string{}}
	server := httptest.NewServer(api)
	defer server.Close()

	resource.UnitTest(t, resource.TestCase{
		ProviderFactories: acctest.ProviderFactories(),
		Steps: []resource.TestStep{
			{
				Config: scopedConfig(server.URL, "proj-1"),
			},
			{
				// Imported without a recorded project, from the wrong one.
				Config:        scopedConfig(server.URL, "proj-2"),
				ResourceName:  "dtcloud_security_group.web",
				ImportState:   true,
				ImportStateId: "sg-1",
				ExpectError: regexp.MustCompile(`(?s)is not in project main.*another\s+project\s+this\s+key\s+reaches:\s+` +
					`low-quota\s+\(proj-1\).*set\s+project_id\s+to\s+that\s+one`),
			},
		},
	})
	if api.creates != 1 {
		t.Fatalf("want the one group, %d were created", api.creates)
	}
}
