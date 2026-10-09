package project_test

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/dtcloudnow/terraform-provider-dtcloud/dtcloud/internal/acctest"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
)

// fakeSelection reproduces how the API picks a project: one selection per
// user, changed by POST /openstack/projects/{id} -- or by the console, which
// the test plays by setting selected directly.
type fakeSelection struct {
	mu       sync.Mutex
	selected string
	names    map[string]string
	// region lists the projects of the provider's region, sorted by id as the
	// API sorts them.
	region   []string
	switches []string
	// onRegions runs when the region list is served, standing in for something
	// done elsewhere while Terraform runs.
	onRegions func(f *fakeSelection)
}

func newFakeSelection(selected string) *fakeSelection {
	return &fakeSelection{
		selected: selected,
		names:    map[string]string{"proj-1": "low-quota", "proj-2": "main", "proj-other-region": "elsewhere"},
		region:   []string{"proj-1", "proj-2"},
	}
}

func (f *fakeSelection) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if !acctest.RequireAuth(w, r) {
		return
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	switch {
	case r.Method == http.MethodGet && r.URL.Path == "/openstack/projects":
		projects := []map[string]any{}
		for _, id := range f.region {
			projects = append(projects, map[string]any{"id": id, "name": f.names[id], "domainId": "dom-1"})
		}
		acctest.WriteJSON(w, http.StatusOK, map[string]any{
			"lastServerId": 1, "lastProjectId": f.selected, "lastProject": f.names[f.selected], "projects": projects,
		})
	case r.Method == http.MethodPost && strings.HasPrefix(r.URL.Path, "/openstack/projects/"):
		id := strings.TrimPrefix(r.URL.Path, "/openstack/projects/")
		f.selected = id
		f.switches = append(f.switches, id)
		acctest.WriteJSON(w, http.StatusOK, map[string]any{"success": true})
	case r.Method == http.MethodGet && r.URL.Path == "/openstack/regions":
		if f.onRegions != nil {
			f.onRegions(f)
		}
		acctest.WriteJSON(w, http.StatusOK, map[string]any{"regions": []map[string]any{{"id": 1, "name": "test-region"}}})
	default:
		acctest.NotFound(w, "no such route: "+r.URL.Path)
	}
}

func selectionConfig(endpoint, projectID string) string {
	config := acctest.ProviderConfig(endpoint)
	if projectID != "" {
		config = strings.Replace(config, `region_id    = "1"`, fmt.Sprintf("region_id    = \"1\"\n  project_id   = %q", projectID), 1)
	}
	return config + `
data "dtcloud_projects" "all" {}
`
}

// TestOfflineDtcloudProvider_projectIDSwitchesTheSelection: the key's user has
// proj-2 selected; the configuration asks for proj-1, and gets it.
func TestOfflineDtcloudProvider_projectIDSwitchesTheSelection(t *testing.T) {
	api := newFakeSelection("proj-2")
	server := httptest.NewServer(api)
	defer server.Close()

	resource.UnitTest(t, resource.TestCase{
		ProviderFactories: acctest.ProviderFactories(),
		Steps: []resource.TestStep{
			{
				Config: selectionConfig(server.URL, "proj-1"),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("data.dtcloud_projects.all", "active_project_id", "proj-1"),
					resource.TestCheckResourceAttr("data.dtcloud_projects.all", "active_project_name", "low-quota"),
					func(*terraform.State) error {
						api.mu.Lock()
						defer api.mu.Unlock()
						if api.selected != "proj-1" || len(api.switches) == 0 {
							return fmt.Errorf("want the selection switched to proj-1, have %s after %v", api.selected, api.switches)
						}
						return nil
					},
				),
			},
		},
	})
}

// TestOfflineDtcloudProvider_projectIDAlreadySelected: nothing to switch, so
// nothing is sent -- the console's selection is not touched needlessly.
func TestOfflineDtcloudProvider_projectIDAlreadySelected(t *testing.T) {
	api := newFakeSelection("proj-2")
	server := httptest.NewServer(api)
	defer server.Close()

	resource.UnitTest(t, resource.TestCase{
		ProviderFactories: acctest.ProviderFactories(),
		Steps: []resource.TestStep{
			{
				Config: selectionConfig(server.URL, "proj-2"),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("data.dtcloud_projects.all", "active_project_id", "proj-2"),
					func(*terraform.State) error {
						api.mu.Lock()
						defer api.mu.Unlock()
						if len(api.switches) != 0 {
							return fmt.Errorf("switched although proj-2 was already selected: %v", api.switches)
						}
						return nil
					},
				),
			},
		},
	})
}

// TestOfflineDtcloudProvider_unknownProjectID lists what the key does reach.
func TestOfflineDtcloudProvider_unknownProjectID(t *testing.T) {
	api := newFakeSelection("proj-2")
	server := httptest.NewServer(api)
	defer server.Close()

	resource.UnitTest(t, resource.TestCase{
		ProviderFactories: acctest.ProviderFactories(),
		Steps: []resource.TestStep{
			{
				Config:      selectionConfig(server.URL, "proj-9"),
				ExpectError: regexp.MustCompile(`project_id "proj-9" is not one of the projects this API key reaches in region 1. Those are: low-quota \(proj-1\), main \(proj-2\)`),
			},
		},
	})
	if len(api.switches) != 0 {
		t.Fatalf("switched to %v for a project the key does not reach", api.switches)
	}
}

// TestOfflineDtcloudProvider_selectionMovedMidRun: the console switches the user
// to another project while Terraform runs. The next request must not go out.
func TestOfflineDtcloudProvider_selectionMovedMidRun(t *testing.T) {
	api := newFakeSelection("proj-1")
	// The guard rereads the selection only once its recheck interval has passed;
	// the pause makes sure it has before the next request.
	api.onRegions = func(f *fakeSelection) {
		f.selected = "proj-2"
		time.Sleep(50 * time.Millisecond)
	}
	server := httptest.NewServer(api)
	defer server.Close()

	config := selectionConfig(server.URL, "proj-1") + `
data "dtcloud_regions" "first" {}

data "dtcloud_regions" "second" {
  depends_on = [data.dtcloud_regions.first]
}
`
	resource.UnitTest(t, resource.TestCase{
		ProviderFactories: acctest.ProviderFactories(),
		Steps: []resource.TestStep{
			{
				Config:      config,
				ExpectError: regexp.MustCompile(`changed during the run, from proj-1 to main \(proj-2\)`),
			},
		},
	})
}

// TestOfflineDtcloudProvider_projectIDRequiredForSeveralProjects: the key reaches
// two projects and no project_id is set. Working in whichever is selected
// would let the console decide, so the provider refuses, listing the choices.
func TestOfflineDtcloudProvider_projectIDRequiredForSeveralProjects(t *testing.T) {
	api := newFakeSelection("proj-2")
	server := httptest.NewServer(api)
	defer server.Close()

	resource.UnitTest(t, resource.TestCase{
		ProviderFactories: acctest.ProviderFactories(),
		Steps: []resource.TestStep{
			{
				Config: selectionConfig(server.URL, ""),
				ExpectError: regexp.MustCompile(`(?s)reaches 2 projects in region 1, so project_id is required.*` +
					`low-quota \(proj-1\), main \(proj-2\).*Selected now, in the console too: main \(proj-2\)`),
			},
		},
	})
	if len(api.switches) != 0 {
		t.Fatalf("switched to %v without a project_id", api.switches)
	}
}

// TestOfflineDtcloudProvider_singleProjectNeedsNoProjectID: with one project in
// the region there is nothing to choose, and project_id can be left out. The
// user's selection belongs to another region, so the API works in the
// region's only project -- and that is what is reported.
func TestOfflineDtcloudProvider_singleProjectNeedsNoProjectID(t *testing.T) {
	api := newFakeSelection("proj-other-region")
	api.region = []string{"proj-1"}
	server := httptest.NewServer(api)
	defer server.Close()

	resource.UnitTest(t, resource.TestCase{
		ProviderFactories: acctest.ProviderFactories(),
		Steps: []resource.TestStep{
			{
				Config: selectionConfig(server.URL, ""),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("data.dtcloud_projects.all", "active_project_id", "proj-1"),
					resource.TestCheckResourceAttr("data.dtcloud_projects.all", "active_project_name", "low-quota"),
				),
			},
		},
	})
}
