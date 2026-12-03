package kubernetes_test

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"sync"

	"github.com/dtcloudnow/terraform-provider-dtcloud/dtcloud/internal/acctest"
)

// fakeNode is one machine of a node group.
type fakeNode struct {
	ID, Name, Status string
}

type fakeGroup struct {
	UUID      string
	Name      string
	Role      string
	Flavor    string
	NodeCount int
	// MinCount and MaxCount are the autoscaling bounds; MaxCount 0 stands for the
	// null the platform reports for a group that does not autoscale.
	MinCount, MaxCount int
	IsDefault          bool
	nodes              []fakeNode
	// pendingDelete removes the group when the running operation finishes.
	pendingDelete bool
}

type fakeCluster struct {
	ID, Name     string
	Version      string
	KeyName      string
	NetworkID    string
	Status       string
	HA           bool
	Autoscaling  bool
	MinionFIPOff bool
	FloatingIP   bool
	Volume       int
	Policy       string
	groups       []*fakeGroup
	// busy is how many more detail reads report the running operation. When it
	// runs out, the operation finishes.
	busy int
	// finish is what the running operation ends in.
	finish  string
	deleted bool
	// failNext makes the running operation end in failure.
	failNext bool
	// shown is reported instead of Status for shownReads more detail reads.
	shown      string
	shownReads int
}

type fakeVersion struct {
	Version string
}

// fakeKubernetesAPI stands in for the cluster routes and the two network routes
// the provider reads. It reproduces the create validation and error texts,
// asynchronous changes (*_IN_PROGRESS for a few reads), the 404 for a missing
// cluster, and that the platform accepts a change during another one --
// recorded in changesWhileBusy, which tests assert stays empty.
type fakeKubernetesAPI struct {
	mu       sync.Mutex
	clusters map[string]*fakeCluster
	versions []fakeVersion
	networks []map[string]any
	seq      int

	// buildReads is how many reads an operation stays in progress for.
	buildReads int
	// failCreates makes every new cluster end in CREATE_FAILED.
	failCreates bool
	// staleReads is how many detail reads still show the previous status after a
	// request, as the platform does for a few seconds.
	staleReads int

	creates          int
	kubeconfigs      int
	changesWhileBusy []string
	lastCreate       map[string]any
	lastGroupUpdate  map[string]any
}

func newFakeKubernetesAPI() *fakeKubernetesAPI {
	return &fakeKubernetesAPI{
		clusters:   map[string]*fakeCluster{},
		buildReads: 2,
		versions: []fakeVersion{
			{Version: "v1.34.6"},
			{Version: "v1.33.10"},
		},
		networks: []map[string]any{
			{"id": fakeNetworkID, "name": "k8s-net", "subnetId": fakeSubnetID, "cidr": "10.95.0.0/24", "type": "Virtual"},
			{"id": fakeExternalID, "name": "public", "subnetId": "", "cidr": "203.0.113.0/27", "type": "Physical"},
		},
	}
}

const (
	fakeNetworkID  = "11111111-1111-4111-8111-111111111111"
	fakeSubnetID   = "22222222-2222-4222-8222-222222222222"
	fakeExternalID = "33333333-3333-4333-8333-333333333333"
)

func (f *fakeKubernetesAPI) nextID() string {
	f.seq++
	return fmt.Sprintf("%08d-0000-4000-8000-%012d", f.seq, f.seq)
}

func (f *fakeKubernetesAPI) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if !acctest.RequireAuth(w, r) {
		return
	}
	f.mu.Lock()
	defer f.mu.Unlock()

	if strings.HasPrefix(r.URL.Path, "/openstack/networks") {
		f.serveNetworks(w, r)
		return
	}

	seg := strings.Split(strings.Trim(strings.TrimPrefix(r.URL.Path, "/openstack/kubernetes"), "/"), "/")
	if len(seg) == 1 && seg[0] == "" {
		seg = nil
	}
	switch {
	case r.Method == http.MethodGet && len(seg) == 0:
		f.list(w)
	case r.Method == http.MethodPost && len(seg) == 0:
		f.create(w, r)
	case r.Method == http.MethodGet && len(seg) == 2 && seg[0] == "available" && seg[1] == "versions":
		f.listVersions(w)
	case r.Method == http.MethodGet && len(seg) == 1:
		f.details(w, seg[0])
	case r.Method == http.MethodDelete && len(seg) == 1:
		f.deleteCluster(w, seg[0])
	case r.Method == http.MethodGet && len(seg) == 2 && seg[1] == "nodegroups":
		f.nodeGroups(w, seg[0])
	case r.Method == http.MethodPost && len(seg) == 2 && seg[1] == "nodegroups":
		f.addGroup(w, r, seg[0])
	case r.Method == http.MethodPut && len(seg) == 3 && seg[1] == "nodegroups":
		f.updateGroup(w, r, seg[0], seg[2])
	case r.Method == http.MethodDelete && len(seg) == 3 && seg[1] == "nodegroups":
		f.deleteGroup(w, seg[0], seg[2])
	case r.Method == http.MethodPost && len(seg) == 2 && seg[1] == "config":
		f.config(w, seg[0])
	default:
		acctest.NotFound(w, "no such route")
	}
}

func (f *fakeKubernetesAPI) serveNetworks(w http.ResponseWriter, r *http.Request) {
	rest := strings.Trim(strings.TrimPrefix(r.URL.Path, "/openstack/networks"), "/")
	if rest == "" {
		acctest.WriteJSON(w, http.StatusOK, f.networks)
		return
	}
	id := strings.TrimSuffix(rest, "/details")
	for _, n := range f.networks {
		if n["id"] != id {
			continue
		}
		out := map[string]any{"networkConfiguration": map[string]any{"name": n["name"], "type": n["type"], "id": id}}
		if n["subnetId"] != "" {
			out["subnets"] = map[string]any{"id": n["subnetId"], "cidr": n["cidr"], "subnetIpVersion": 4}
		}
		acctest.WriteJSON(w, http.StatusOK, out)
		return
	}
	acctest.NotFound(w, "network not found")
}

// cluster returns a cluster or writes Magnum's 404, which the API passes through.
func (f *fakeKubernetesAPI) cluster(w http.ResponseWriter, id string) *fakeCluster {
	c, ok := f.clusters[id]
	if !ok || c.deleted {
		acctest.WriteJSON(w, http.StatusNotFound, map[string]any{"errors": []any{map[string]any{
			"request_id": "", "code": "client", "status": 404,
			"title": fmt.Sprintf("Cluster %s could not be found.", id), "detail": "", "links": []any{},
		}}})
		return nil
	}
	return c
}

// mutating records a change sent while another one is still running. The
// platform takes it; a provider that respects the cluster lock never sends one.
func (f *fakeKubernetesAPI) mutating(c *fakeCluster, what string) {
	if strings.HasSuffix(c.Status, "_IN_PROGRESS") {
		f.changesWhileBusy = append(f.changesWhileBusy, fmt.Sprintf("%s during %s", what, c.Status))
	}
}

// begin starts an operation on a cluster.
func (f *fakeKubernetesAPI) begin(c *fakeCluster, status, finish string) {
	if f.staleReads > 0 {
		c.shown, c.shownReads = c.Status, f.staleReads
	}
	c.Status = status
	c.finish = finish
	c.busy = f.buildReads
}

// tick advances a running operation by one read and finishes it when its reads
// are used up.
func (f *fakeKubernetesAPI) tick(c *fakeCluster) {
	if !strings.HasSuffix(c.Status, "_IN_PROGRESS") {
		return
	}
	if c.busy > 0 {
		c.busy--
		return
	}
	if c.failNext {
		c.failNext = false
		c.Status = strings.Replace(c.Status, "_IN_PROGRESS", "_FAILED", 1)
		return
	}
	if c.finish == "DELETED" {
		c.deleted = true
		return
	}
	kept := c.groups[:0]
	for _, g := range c.groups {
		if g.pendingDelete {
			continue
		}
		g.nodes = g.nodes[:0]
		for i := 0; i < g.NodeCount; i++ {
			g.nodes = append(g.nodes, fakeNode{ID: fmt.Sprintf("vm-%s-%d", g.UUID[:8], i), Name: fmt.Sprintf("%s-%s-%d", c.Name, g.Name, i), Status: "ACTIVE"})
		}
		kept = append(kept, g)
	}
	c.groups = kept
	c.Status = c.finish
}

func boolLabel(b bool) string {
	if b {
		return "True"
	}
	return "False"
}

func (f *fakeKubernetesAPI) list(w http.ResponseWriter) {
	out := []map[string]any{}
	ids := make([]string, 0, len(f.clusters))
	for id := range f.clusters {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		c := f.clusters[id]
		if c.deleted {
			continue
		}
		// Magnum's node_count: every worker group together.
		workers := 0
		for _, g := range c.groups {
			if g.Role == "worker" {
				workers += g.NodeCount
			}
		}
		out = append(out, map[string]any{
			"id": c.ID, "name": c.Name, "status": c.Status, "version": f.reportedVersion(c),
			"worker": workers, "network": f.networkText(c),
		})
	}
	acctest.WriteJSON(w, http.StatusOK, out)
}

// reportedVersion is null until a create finishes, as coe_version is.
func (f *fakeKubernetesAPI) reportedVersion(c *fakeCluster) any {
	if c.Status == "CREATE_IN_PROGRESS" {
		return nil
	}
	return c.Version
}

func (f *fakeKubernetesAPI) networkText(c *fakeCluster) string {
	for _, n := range f.networks {
		if n["id"] == c.NetworkID {
			return fmt.Sprintf("%s: %s", n["name"], n["cidr"])
		}
	}
	return "undefined: "
}

func (f *fakeKubernetesAPI) listVersions(w http.ResponseWriter) {
	out := []map[string]any{}
	for i, v := range f.versions {
		out = append(out, map[string]any{
			"id": 200 + i, "name": "Kubernetes " + v.Version, "version": v.Version, "upgradeableFrom": nil,
			"isDeprecated": false, "serverId": 1, "createdAt": acctest.FakeCreatedAt, "updatedAt": acctest.FakeCreatedAt,
		})
	}
	acctest.WriteJSON(w, http.StatusOK, out)
}

func (f *fakeKubernetesAPI) versionKnown(v string) bool {
	for _, known := range f.versions {
		if known.Version == v {
			return true
		}
	}
	return false
}

// validMasterFlavors is the API's list; "small" is the notable absence.
var validMasterFlavors = map[string]bool{"medium": true, "large": true, "xlarge": true, "2xlarge": true, "m.medium": true, "c.medium": true}

var validWorkerFlavors = map[string]bool{"small": true, "medium": true, "large": true, "xlarge": true, "2xlarge": true, "m.small": true, "m.medium": true}

func (f *fakeKubernetesAPI) create(w http.ResponseWriter, r *http.Request) {
	var body map[string]any
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		acctest.WriteJSON(w, http.StatusBadRequest, map[string]any{"errorMessage": "malformed body"})
		return
	}
	f.lastCreate = body

	// The API validates the whole body and reports every problem in one message.
	var problems []string
	for _, k := range []string{"kubernetesVersion", "clusterName", "sshKey", "networkId", "networkSubnetId", "externalNetworkId", "masterFlavor", "workerFlavor", "storagePolicy"} {
		if s, _ := body[k].(string); s == "" {
			problems = append(problems, fmt.Sprintf("'%s' is required", k))
		}
	}
	for _, k := range []string{"highAvailability", "floatingIpEnabled", "monitoring", "autoScaling"} {
		if _, ok := body[k].(bool); !ok {
			problems = append(problems, fmt.Sprintf("'%s' is required", k))
		}
	}
	if v, _ := body["kubernetesVersion"].(string); v != "" && !f.versionKnown(v) {
		problems = append(problems, "'kubernetesVersion' contains an invalid value")
	}
	if m, _ := body["masterFlavor"].(string); m != "" && !validMasterFlavors[m] {
		problems = append(problems, "'masterFlavor' must be one of [medium, large, ...]")
	}
	if m, _ := body["workerFlavor"].(string); m != "" && !validWorkerFlavors[m] {
		problems = append(problems, "'workerFlavor' must be one of [small, medium, ...]")
	}
	disk, _ := body["diskSize"].(float64)
	if disk < 3 || disk > 8192 {
		problems = append(problems, "'diskSize' must be between 3 and 8192")
	}
	workers, _ := body["numberOfWorker"].(float64)
	if workers < 1 {
		problems = append(problems, "'numberOfWorker' must be greater than or equal to 1")
	}
	if body["networkId"] == body["externalNetworkId"] {
		problems = append(problems, "Kubernetes clusters cannot be created directly on physical networks. Please select a virtual network.")
	}
	if len(problems) > 0 {
		acctest.WriteJSON(w, http.StatusNotAcceptable, map[string]any{"errorMessage": " " + strings.Join(problems, ", ") + ","})
		return
	}
	autoscaling := body["autoScaling"].(bool)
	maxCount, _ := body["maxNodeCount"].(float64)
	if autoscaling && maxCount == 0 {
		acctest.WriteJSON(w, http.StatusInternalServerError, map[string]any{"errorMessage": "maxNodeCount is required"})
		return
	}

	ha := body["highAvailability"].(bool)
	masters := 1
	if ha {
		masters = 3
	}
	c := &fakeCluster{
		ID: f.nextID(), Name: body["clusterName"].(string), Version: body["kubernetesVersion"].(string),
		KeyName: body["sshKey"].(string), NetworkID: body["networkId"].(string), HA: ha,
		Autoscaling: autoscaling, Volume: int(disk), Policy: body["storagePolicy"].(string),
	}
	c.MinionFIPOff, _ = body["minionFloatingIpDisabled"].(bool)
	c.FloatingIP = body["floatingIpEnabled"].(bool)
	c.failNext = f.failCreates
	worker := &fakeGroup{UUID: f.nextID(), Name: "default-worker", Role: "worker", Flavor: body["workerFlavor"].(string), NodeCount: int(workers), IsDefault: true}
	if autoscaling {
		worker.MinCount, worker.MaxCount = int(workers), int(maxCount)
	}
	c.groups = []*fakeGroup{
		{UUID: f.nextID(), Name: "default-master", Role: "master", Flavor: body["masterFlavor"].(string), NodeCount: masters, IsDefault: true},
		worker,
	}
	f.begin(c, "CREATE_IN_PROGRESS", "CREATE_COMPLETE")
	f.clusters[c.ID] = c
	f.creates++
	acctest.WriteJSON(w, http.StatusOK, map[string]any{"uuid": c.ID})
}

func (f *fakeKubernetesAPI) details(w http.ResponseWriter, id string) {
	c := f.cluster(w, id)
	if c == nil {
		return
	}
	f.tick(c)
	if c.deleted {
		f.cluster(w, id)
		return
	}
	masters := 0
	for _, g := range c.groups {
		if g.Role == "master" {
			masters = g.NodeCount
		}
	}
	status := c.Status
	if c.shownReads > 0 {
		c.shownReads--
		status = c.shown
	}
	info := map[string]any{
		"id": c.ID, "name": c.Name, "kubernetesVersion": f.reportedVersion(c), "status": status,
		"sshKey": c.KeyName, "network": f.networkText(c),
		"containerVolume": fmt.Sprintf("%d GB, %s", c.Volume, c.Policy),
		"autoScaling":     boolLabel(c.Autoscaling),
	}
	if c.MinionFIPOff {
		info["minion_floating_ip_disabled"] = "true"
	}
	if strings.HasSuffix(c.Status, "_FAILED") {
		info["fault"] = map[string]any{"default-worker": "Resource CREATE failed: quota exceeded"}
	}
	acctest.WriteJSON(w, http.StatusOK, map[string]any{"overview": map[string]any{
		"details": info,
		"masterNodeProperties": map[string]any{
			"numberOfNodes": masters, "flavor": "2 vCPUs, 8 GB RAM", "systemVolume": fmt.Sprintf("20 GB, %s", c.Policy),
		},
	}})
}

func (f *fakeKubernetesAPI) nodeGroups(w http.ResponseWriter, id string) {
	c := f.cluster(w, id)
	if c == nil {
		return
	}
	masters, workers := []any{}, []any{}
	for _, g := range c.groups {
		nodes := []any{}
		for _, n := range g.nodes {
			nodes = append(nodes, map[string]any{"name": n.Name, "id": n.ID, "status": n.Status})
		}
		row := map[string]any{
			"name": g.Name, "uuid": g.UUID, "nodes": nodes, "coe_version": c.Version, "role": g.Role,
			"flavor_id": g.Flavor, "node_count": g.NodeCount, "is_default": g.IsDefault,
		}
		if g.Role == "master" {
			masters = append(masters, row)
			continue
		}
		row["flavor"] = "1 vCPUs, 2 GB RAM"
		row["minNodeCount"] = g.MinCount
		if g.MaxCount > 0 {
			row["maxNodeCount"] = g.MaxCount
		} else {
			row["maxNodeCount"] = nil
		}
		workers = append(workers, row)
	}
	acctest.WriteJSON(w, http.StatusOK, map[string]any{"groups": map[string]any{"masters": masters, "workers": workers}})
}

func (f *fakeKubernetesAPI) group(c *fakeCluster, id string) *fakeGroup {
	for _, g := range c.groups {
		if g.UUID == id && !g.pendingDelete {
			return g
		}
	}
	return nil
}

func intField(body map[string]any, key string) (int, bool) {
	v, ok := body[key].(float64)
	return int(v), ok
}

func (f *fakeKubernetesAPI) addGroup(w http.ResponseWriter, r *http.Request, id string) {
	c := f.cluster(w, id)
	if c == nil {
		return
	}
	var body map[string]any
	_ = json.NewDecoder(r.Body).Decode(&body)
	name, _ := body["name"].(string)
	flavor, _ := body["flavor_id"].(string)
	if name == "" || !validWorkerFlavors[flavor] {
		acctest.WriteJSON(w, http.StatusNotAcceptable, map[string]any{"errorMessage": " 'name' is required, 'flavor_id' must be one of [small, ...],"})
		return
	}
	f.mutating(c, "add node group "+name)

	autoscaling, autoscalingSet := body["autoScaling"].(bool)
	minCount, minSet := intField(body, "minNodeCount")
	maxCount, maxSet := intField(body, "maxNodeCount")
	count, countSet := intField(body, "node_count")
	g := &fakeGroup{UUID: f.nextID(), Name: name, Role: "worker", Flavor: flavor}

	// The API's own branches, error texts included.
	switch {
	case !c.Autoscaling && (autoscalingSet || minSet || maxSet):
		acctest.WriteJSON(w, http.StatusInternalServerError, map[string]any{"errorMessage": "Cluster's autoscaling feature is not active"})
		return
	case c.Autoscaling && autoscaling && (!minSet || !maxSet):
		acctest.WriteJSON(w, http.StatusInternalServerError, map[string]any{"errorMessage": "Min node count and max node count are required if autoscaling active"})
		return
	case c.Autoscaling && !autoscalingSet:
		acctest.WriteJSON(w, http.StatusInternalServerError, map[string]any{"errorMessage": "Cluster's autoscaling feature active but autoscaling is undefined"})
		return
	case autoscaling:
		g.NodeCount, g.MinCount, g.MaxCount = minCount, minCount, maxCount
	case countSet:
		g.NodeCount = count
	default:
		acctest.WriteJSON(w, http.StatusInternalServerError, map[string]any{"errorMessage": "node_count is undefined"})
		return
	}
	for _, other := range c.groups {
		if other.Name == name {
			acctest.WriteJSON(w, http.StatusConflict, map[string]any{"errors": []any{map[string]any{"status": 409, "title": fmt.Sprintf("A node group with name %s already exists in the cluster %s.", name, c.ID)}}})
			return
		}
	}
	c.groups = append(c.groups, g)
	f.begin(c, "UPDATE_IN_PROGRESS", "UPDATE_COMPLETE")
	maxOut := any(nil)
	if g.MaxCount > 0 {
		maxOut = g.MaxCount
	}
	acctest.WriteJSON(w, http.StatusOK, map[string]any{
		"uuid": g.UUID, "name": g.Name, "cluster_id": c.ID, "flavor_id": g.Flavor, "node_count": g.NodeCount,
		"role": "worker", "min_node_count": g.MinCount, "max_node_count": maxOut, "labels": map[string]any{},
	})
}

func (f *fakeKubernetesAPI) updateGroup(w http.ResponseWriter, r *http.Request, id, groupID string) {
	c := f.cluster(w, id)
	if c == nil {
		return
	}
	g := f.group(c, groupID)
	if g == nil {
		acctest.WriteJSON(w, http.StatusNotFound, map[string]any{"errors": []any{map[string]any{"status": 404, "title": fmt.Sprintf("Nodegroup %s could not be found.", groupID)}}})
		return
	}
	var body map[string]any
	_ = json.NewDecoder(r.Body).Decode(&body)
	f.lastGroupUpdate = body
	f.mutating(c, "update node group "+g.Name)

	autoscaling, autoscalingSet := body["autoScaling"].(bool)
	minCount, minSet := intField(body, "minNodeCount")
	maxCount, maxSet := intField(body, "maxNodeCount")
	count, countSet := intField(body, "nodeCount")

	resize := func(n int) {
		g.NodeCount = n
		f.begin(c, "UPDATE_IN_PROGRESS", "UPDATE_COMPLETE")
		acctest.WriteJSON(w, http.StatusOK, map[string]any{"uuid": c.ID})
	}
	switch {
	case !c.Autoscaling && (autoscalingSet || minSet || maxSet):
		acctest.WriteJSON(w, http.StatusInternalServerError, map[string]any{"errorMessage": "Cluster's autoscaling feature is not active"})
	case c.Autoscaling && autoscaling && (!minSet || !maxSet):
		acctest.WriteJSON(w, http.StatusInternalServerError, map[string]any{"errorMessage": "Min node count and max node count are required if autoscaling active"})
	case c.Autoscaling && !autoscalingSet:
		acctest.WriteJSON(w, http.StatusInternalServerError, map[string]any{"errorMessage": "Cluster's autoscaling feature active but autoscaling is undefined"})
	case c.Autoscaling && !autoscaling && countSet:
		// min goes to 1 and max is removed, then a resize.
		g.MinCount, g.MaxCount = 1, 0
		resize(count)
	case c.Autoscaling && autoscaling:
		// A patch of the bounds alone. It still moves the cluster through an
		// update, and the new bounds show at once.
		g.MinCount, g.MaxCount = minCount, maxCount
		f.begin(c, "UPDATE_IN_PROGRESS", "UPDATE_COMPLETE")
		acctest.WriteJSON(w, http.StatusOK, map[string]any{"uuid": g.UUID, "min_node_count": minCount, "max_node_count": maxCount})
	case !c.Autoscaling && countSet:
		resize(count)
	default:
		acctest.WriteJSON(w, http.StatusInternalServerError, map[string]any{"errorMessage": "Bad request"})
	}
}

func (f *fakeKubernetesAPI) deleteGroup(w http.ResponseWriter, id, groupID string) {
	c := f.cluster(w, id)
	if c == nil {
		return
	}
	g := f.group(c, groupID)
	if g == nil {
		acctest.WriteJSON(w, http.StatusNotFound, map[string]any{"errors": []any{map[string]any{"status": 404, "title": fmt.Sprintf("Nodegroup %s could not be found.", groupID)}}})
		return
	}
	if g.IsDefault {
		acctest.WriteJSON(w, http.StatusBadRequest, map[string]any{"errors": []any{map[string]any{"status": 400, "title": "Deleting a default nodegroup is not supported."}}})
		return
	}
	f.mutating(c, "delete node group "+g.Name)
	g.pendingDelete = true
	f.begin(c, "UPDATE_IN_PROGRESS", "UPDATE_COMPLETE")
	w.WriteHeader(http.StatusNoContent)
}

// config answers with YAML laid out the way the API's generator leaves it: the
// folded-scalar marker stripped, so each value sits after a run of spaces.
func (f *fakeKubernetesAPI) config(w http.ResponseWriter, id string) {
	c := f.cluster(w, id)
	if c == nil {
		return
	}
	f.kubeconfigs++
	b64 := func(s string) string { return base64.StdEncoding.EncodeToString([]byte(s)) }
	// The API address: the control plane node's, which is public only when it
	// has a floating IP and no load balancer stands in front of it.
	server := "https://10.95.0.124:6443"
	if c.FloatingIP && !c.HA {
		server = "https://203.0.113.14:6443"
	}
	w.Header().Set("Content-Type", "application/yaml")
	fmt.Fprintf(w, `apiVersion: v1
clusters:
  - cluster:
      certificate-authority-data:         %s
      server: %s
    name: %s
contexts:
  - context:
      cluster: %s
      user: admin
    name: default
current-context: default
kind: Config
preferences: {}
users:
  - name: admin
    user:
      client-certificate-data:         %s
      client-key-data:         %s
`, b64(fakeCA), server, c.Name, c.Name, b64(fmt.Sprintf(fakeClientCertFmt, f.kubeconfigs)), b64(fakeClientKey))
}

const (
	fakeCA            = "-----BEGIN CERTIFICATE-----\nCA\n-----END CERTIFICATE-----\n"
	fakeClientCertFmt = "-----BEGIN CERTIFICATE-----\nclient %d\n-----END CERTIFICATE-----\n"
	fakeClientKey     = "-----BEGIN RSA PRIVATE KEY-----\nkey\n-----END RSA PRIVATE KEY-----\n"
)

func (f *fakeKubernetesAPI) deleteCluster(w http.ResponseWriter, id string) {
	c := f.cluster(w, id)
	if c == nil {
		return
	}
	f.mutating(c, "delete")
	f.begin(c, "DELETE_IN_PROGRESS", "DELETED")
	w.WriteHeader(http.StatusNoContent)
}
