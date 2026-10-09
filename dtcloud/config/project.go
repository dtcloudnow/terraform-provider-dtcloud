package config

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	dtgo "github.com/dtcloudnow/dt-go/v26"
	"github.com/dtcloudnow/terraform-provider-dtcloud/dtcloud/internal/dterr"
)

// The API does not take a project with a request. It works in the project the
// key's user last selected -- in the console or through the change endpoint --
// one value per user, shared by every region and every session of that user. In
// a region the selection does not belong to, the API falls back to the region's
// first project.
//
// So the provider settles the project once, when it is configured: it switches
// to `project_id`, which is required as soon as the key reaches more than one
// project in the region; with a single project it works in that one. Then it
// pins that selection. projectGuard checks it before
// the requests of the run, because a switch made elsewhere in the meantime would
// otherwise send them, silently, to another project.

// Project is the project a configured provider works in.
type Project struct {
	ID   string
	Name string
}

// projectSelection is the outcome of settling the project at configure time.
type projectSelection struct {
	project Project
	// pin is the user's selection as the API reports it, which projectGuard
	// expects to stay put. It can differ from project.ID when the selection
	// belongs to another region and the API falls back.
	pin      string
	warnings []string
	// others are the key's other projects in the region, where a resource not
	// found in this one may still live.
	others []Project
}

// effectiveProject is the project the API uses in this region: the user's
// selection when it is one of the region's projects, the region's first one
// otherwise.
func effectiveProject(resp dtgo.ListProjectsResponse) (Project, bool) {
	for _, p := range resp.Projects {
		if p.ID == resp.LastProjectID {
			return Project{ID: p.ID, Name: p.Name}, true
		}
	}
	if len(resp.Projects) > 0 {
		return Project{ID: resp.Projects[0].ID, Name: resp.Projects[0].Name}, true
	}
	return Project{}, false
}

func describeProjects(projects []dtgo.Project) string {
	parts := make([]string, 0, len(projects))
	for _, p := range projects {
		parts = append(parts, fmt.Sprintf("%s (%s)", p.Name, p.ID))
	}
	return strings.Join(parts, ", ")
}

// selectProject settles the project for the run. wanted is project_id, empty
// when not set.
func selectProject(ctx context.Context, client *dtgo.Client, wanted string) (projectSelection, error) {
	resp, _, err := client.Project.ListProjects(ctx, nil)
	if err != nil {
		if wanted == "" {
			// The list refuses a user who has never selected a project, while the
			// other endpoints fall back to the first one. Nothing to pin then.
			return projectSelection{warnings: []string{fmt.Sprintf(
				"Could not read which project this API key works in (%s). Set project_id to choose one.", err)}}, nil
		}
		return projectSelection{}, fmt.Errorf("could not list the projects to select %q: %w", wanted, err)
	}

	if wanted == "" {
		current, ok := effectiveProject(resp)
		if !ok {
			return projectSelection{}, fmt.Errorf("this API key has no active project in region %s", client.ServerId)
		}
		if len(resp.Projects) > 1 {
			// Left to the selection, the configuration would follow whatever was last
			// picked in the console -- which can be another project on the next run.
			return projectSelection{}, fmt.Errorf(
				"this API key reaches %d projects in region %s, so project_id is required: set it to the one this "+
					"configuration manages. The projects are: %s. Selected now, in the console too: %s (%s)",
				len(resp.Projects), client.ServerId, describeProjects(resp.Projects), current.Name, current.ID)
		}
		return projectSelection{project: current, pin: resp.LastProjectID}, nil
	}

	var target *dtgo.Project
	for i := range resp.Projects {
		if resp.Projects[i].ID == wanted {
			target = &resp.Projects[i]
		}
	}
	if target == nil {
		return projectSelection{}, fmt.Errorf(
			"project_id %q is not one of the projects this API key reaches in region %s. Those are: %s",
			wanted, client.ServerId, describeProjects(resp.Projects))
	}

	sel := projectSelection{project: Project{ID: target.ID, Name: target.Name}, pin: wanted}
	for _, p := range resp.Projects {
		if p.ID != wanted {
			sel.others = append(sel.others, Project{ID: p.ID, Name: p.Name})
		}
	}
	if resp.LastProjectID == wanted {
		return sel, nil
	}

	if _, err := client.Project.ChangeProject(ctx, wanted, nil); err != nil {
		return projectSelection{}, fmt.Errorf("could not switch to project %s (%s): %w", target.Name, wanted, err)
	}
	after, _, err := client.Project.ListProjects(ctx, nil)
	if err != nil {
		return projectSelection{}, fmt.Errorf("switched to project %s (%s) but could not confirm it: %w", target.Name, wanted, err)
	}
	if after.LastProjectID != wanted {
		return projectSelection{}, fmt.Errorf("asked to switch to project %s (%s), but the API reports %s (%s) as selected",
			target.Name, wanted, after.LastProject, after.LastProjectID)
	}
	previous := resp.LastProject
	if previous == "" {
		previous = resp.LastProjectID
	}
	sel.warnings = append(sel.warnings, fmt.Sprintf(
		"Switched this API key's user from project %s to %s (%s). The selection is kept by the API for the "+
			"user, not for this run: the console now shows %s as well, and it stays selected after Terraform exits.",
		previous, target.Name, wanted, target.Name))
	return sel, nil
}

// projectGuard sits in front of every API request and refuses to send one once
// the user's selected project is no longer the one pinned at configure time.
//
// Every request that changes something is preceded by a fresh read of the
// selection: a create sent into the wrong project leaves a resource Terraform
// does not know about. Reads, which the waiters send every few seconds, share
// one check per recheckAfter; a read in the wrong project finds nothing and
// fails or is caught on the next check.
//
// What the guard cannot prevent is a switch landing while a change is in
// flight: the API reads the selection when it starts on the request, a moment
// after the check, so the change may have been carried out in either project.
// A change is therefore followed by a second read. If the selection moved, the
// answer is still handed back -- most often the change did land in the pinned
// project, and recording what it built is what lets the next run find it there
// -- and every request after it fails, naming the change and what came back so
// that it can be found in the other project if that is where it went.
type projectGuard struct {
	base     http.RoundTripper
	listURL  string
	headers  http.Header
	recheck  time.Duration
	mu       sync.Mutex
	pin      string
	verified time.Time
	// tripped is set once a change went through during a switch; every request
	// after that fails with it.
	tripped error
}

const recheckAfter = 3 * time.Second

// errProjectMoved is what a request fails with when the project changed.
type errProjectMoved struct{ pinned, now, name string }

func (e errProjectMoved) Error() string {
	return fmt.Sprintf("the project this API key's user works in changed during the run, from %s to %s (%s) -- "+
		"most likely selected in the console. Nothing more is sent, so that nothing lands in the wrong project. "+
		"Run Terraform again: it selects the configured project_id again, or reports the one now selected",
		e.pinned, e.name, e.now)
}

func (g *projectGuard) RoundTrip(req *http.Request) (*http.Response, error) {
	if err := g.check(req); err != nil {
		return nil, err
	}
	resp, err := g.base.RoundTrip(req)
	if err != nil || req.Method == http.MethodGet || g.pin == "" || isProjectRoute(req) {
		return resp, err
	}
	if moved, ok := g.recheckAfterChange(req); ok {
		body, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		resp.Body = io.NopCloser(bytes.NewReader(body))
		excerpt := strings.TrimSpace(string(body))
		if len(excerpt) > 600 {
			excerpt = excerpt[:600] + "..."
		}
		g.mu.Lock()
		g.tripped = &dterr.ProjectSwitched{Message: errChangeDuringSwitch{moved: moved, method: req.Method, path: req.URL.Path, response: excerpt}.Error()}
		g.mu.Unlock()
	}
	return resp, nil
}

// errChangeDuringSwitch is a change the API carried out while the selection
// was switching: it may have been carried out in either project.
type errChangeDuringSwitch struct {
	moved        errProjectMoved
	method, path string
	response     string
}

func (e errChangeDuringSwitch) Error() string {
	return fmt.Sprintf("the project this API key's user works in changed from %s to %s (%s) while a change was being "+
		"carried out: %s %s. Nothing more is sent. The change may have been carried out in either project. Run "+
		"Terraform again: it selects %s again and picks up what the change built, if that is where it went; "+
		"otherwise it went to %s, and the API's answer below identifies it there. The API answered: %s",
		e.moved.pinned, e.moved.name, e.moved.now, e.method, e.path, e.moved.pinned, e.moved.name, e.response)
}

// recheckAfterChange reads the selection again once a change has gone through.
func (g *projectGuard) recheckAfterChange(req *http.Request) (errProjectMoved, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	current, ok := g.read(req)
	if !ok || current.LastProjectID == g.pin {
		return errProjectMoved{}, false
	}
	return errProjectMoved{pinned: g.pin, now: current.LastProjectID, name: current.LastProject}, true
}

// isProjectRoute is the project list and switch, which the guard itself and
// selectProject use.
func isProjectRoute(req *http.Request) bool {
	return strings.Contains(req.URL.Path, "/openstack/projects")
}

func (g *projectGuard) check(req *http.Request) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.tripped != nil {
		return g.tripped
	}
	if g.pin == "" || isProjectRoute(req) {
		return nil
	}
	if req.Method == http.MethodGet && time.Since(g.verified) < g.recheck {
		return nil
	}

	current, ok := g.read(req)
	if !ok {
		// The request itself would most likely fail the same way; let it, with
		// its own error.
		return nil
	}
	if current.LastProjectID != g.pin {
		return &dterr.ProjectSwitched{Message: errProjectMoved{pinned: g.pin, now: current.LastProjectID, name: current.LastProject}.Error()}
	}
	g.verified = time.Now()
	return nil
}

// read fetches the selection. ok is false when it could not be read.
func (g *projectGuard) read(req *http.Request) (dtgo.ListProjectsResponse, bool) {
	probe, err := http.NewRequestWithContext(req.Context(), http.MethodGet, g.listURL, nil)
	if err != nil {
		return dtgo.ListProjectsResponse{}, false
	}
	probe.Header = g.headers.Clone()
	resp, err := g.base.RoundTrip(probe)
	if err != nil {
		return dtgo.ListProjectsResponse{}, false
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK {
		return dtgo.ListProjectsResponse{}, false
	}
	var current dtgo.ListProjectsResponse
	if err := json.Unmarshal(body, &current); err != nil {
		return dtgo.ListProjectsResponse{}, false
	}
	return current, true
}
