package region_test

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/dtcloudnow/terraform-provider-dtcloud/dtcloud/internal/acctest"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
)

// The metadata block is the point of this fake: dt-go's typed response drops
// it, so the raw body is parsed, and one region has none.
func fakeRegionAPI() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !acctest.RequireAuth(w, r) {
			return
		}
		if r.URL.Path != "/openstack/regions" {
			acctest.NotFound(w, "no such route")
			return
		}
		acctest.WriteJSON(w, http.StatusOK, map[string]any{
			"regions": []map[string]any{
				{
					"id": 1, "name": "Istanbul-Europe-1b (EU-SE-1b)",
					"metadata": map[string]any{
						"serviceAvailability": map[string]bool{
							"vm": true, "networks": true, "loadBalancers": true,
							"kubernetes": false,
						},
					},
				},
				{"id": 2, "name": "Ankara-1a"},
			},
		})
	})
}

func TestOfflineDtcloudRegions(t *testing.T) {
	server := httptest.NewServer(fakeRegionAPI())
	defer server.Close()

	resource.UnitTest(t, resource.TestCase{
		ProviderFactories: acctest.ProviderFactories(),
		Steps: []resource.TestStep{
			{
				Config: acctest.ProviderConfig(server.URL) + `
data "dtcloud_regions" "all" {}
`,
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("data.dtcloud_regions.all", "regions.#", "2"),
					resource.TestCheckResourceAttr("data.dtcloud_regions.all", "regions.0.id", "1"),
					resource.TestCheckResourceAttr("data.dtcloud_regions.all", "regions.0.name", "Istanbul-Europe-1b (EU-SE-1b)"),
					resource.TestCheckResourceAttr("data.dtcloud_regions.all", "ids.0", "1"),

					// Only the services reported as available, sorted, and
					// kubernetes:false left out.
					resource.TestCheckResourceAttr("data.dtcloud_regions.all", "regions.0.available_services.#", "3"),
					resource.TestCheckResourceAttr("data.dtcloud_regions.all", "regions.0.available_services.0", "loadBalancers"),
					resource.TestCheckResourceAttr("data.dtcloud_regions.all", "regions.0.available_services.1", "networks"),
					resource.TestCheckResourceAttr("data.dtcloud_regions.all", "regions.0.available_services.2", "vm"),

					// A region with no metadata must still appear, just without
					// a service list.
					resource.TestCheckResourceAttr("data.dtcloud_regions.all", "regions.1.name", "Ankara-1a"),
					resource.TestCheckResourceAttr("data.dtcloud_regions.all", "regions.1.available_services.#", "0"),
				),
			},
		},
	})
}

// TestOfflineDtcloudRegions_regionUnchanged: listing the regions must not move
// the provider to one of them. The account's first region here is not the
// configured one, and every request, the second read included, has to stay in
// region 1.
func TestOfflineDtcloudRegions_regionUnchanged(t *testing.T) {
	var mu sync.Mutex
	var seen []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !acctest.RequireAuth(w, r) {
			return
		}
		if r.URL.Path != "/openstack/regions" {
			acctest.NotFound(w, "no such route")
			return
		}
		mu.Lock()
		seen = append(seen, r.URL.Query().Get("serverId"))
		mu.Unlock()
		acctest.WriteJSON(w, http.StatusOK, map[string]any{
			"regions": []map[string]any{{"id": 2, "name": "Ankara-1a"}, {"id": 1, "name": "Istanbul-1b"}},
		})
	}))
	defer server.Close()

	resource.UnitTest(t, resource.TestCase{
		ProviderFactories: acctest.ProviderFactories(),
		Steps: []resource.TestStep{
			{
				Config: acctest.ProviderConfig(server.URL) + `
data "dtcloud_regions" "first" {}

data "dtcloud_regions" "second" {
  depends_on = [data.dtcloud_regions.first]
}
`,
				Check: func(*terraform.State) error {
					mu.Lock()
					defer mu.Unlock()
					for _, region := range seen {
						if region != "1" {
							return fmt.Errorf("a request went to region %q after the regions were listed: %v", region, seen)
						}
					}
					return nil
				},
			},
		},
	})
}
