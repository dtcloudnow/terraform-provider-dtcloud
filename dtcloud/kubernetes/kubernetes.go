// Package kubernetes implements the dtcloud_kubernetes_* resources and data
// sources: managed Kubernetes clusters, their worker node groups, and the
// versions a cluster can run.
//
// A cluster is built by the platform's Magnum service, so every change is
// asynchronous and slow: creating one takes tens of minutes, and the API
// answers at once with only an id. Three things shape the code here.
//
//   - Progress is read from the cluster's status. A change of any part of the
//     cluster -- a node group added, resized or removed -- moves the whole
//     cluster through UPDATE_IN_PROGRESS, and the platform takes one change at a
//     time. Every write therefore holds a per-cluster lock and starts only once
//     the cluster has settled.
//   - The status flips asynchronously: right after a request the cluster can
//     still report the previous COMPLETE status. A waiter never trusts the status
//     alone; it also checks that the thing asked for is visible.
//   - The details endpoint is shaped for the console. Several create arguments
//     are never reported back, and a few come back as display text ("10 GB,
//     default"), which is parsed here.
package kubernetes

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"

	dtgo "github.com/dtcloudnow/dt-go/v26"
	"github.com/dtcloudnow/terraform-provider-dtcloud/dtcloud/config"
	"github.com/dtcloudnow/terraform-provider-dtcloud/dtcloud/internal/dterr"
	"github.com/dtcloudnow/terraform-provider-dtcloud/dtcloud/internal/wait"
	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/retry"
	"gopkg.in/yaml.v3"
)

// Magnum's cluster and node group name rule. The template the API builds is
// named after the cluster too, so a name the rule refuses fails half-way.
var nameRule = regexp.MustCompile(`^[a-zA-Z][a-zA-Z0-9_.-]*$`)

const nameRuleMessage = "must start with a letter and contain only letters, digits, '_', '.' and '-'"

// versionRule is the shape the version list uses, leading "v" included.
var versionRule = regexp.MustCompile(`^v\d+\.\d+\.\d+$`)

// statusCreateComplete is the status a finished create reports.
const statusCreateComplete = "CREATE_COMPLETE"

// settled reports whether the cluster is between operations. Anything ending in
// _IN_PROGRESS is a change still running; a _FAILED status is final.
func settled(status string) bool {
	return status != "" && !strings.HasSuffix(status, "_IN_PROGRESS")
}

// failed reports whether the cluster's last operation failed.
func failed(status string) bool {
	return strings.HasSuffix(status, "_FAILED")
}

// hashIDs gives a list data source an id that changes only when the list does.
func hashIDs(ids []string) string {
	sum := sha256.Sum256([]byte(strings.Join(ids, ",")))
	return fmt.Sprintf("%x", sum[:8])
}

// lockCluster serialises the writes to one cluster: the platform refuses a
// change while another is in progress, and node groups of one cluster are
// separate resources Terraform would otherwise change in parallel.
func lockCluster(meta interface{}, clusterID string) func() {
	conf := meta.(*config.CombinedConfig)
	key := "kubernetes:" + clusterID
	conf.Lock(key)
	return func() { conf.Unlock(key) }
}

// faultText renders the platform's fault map, which explains a _FAILED status.
func faultText(details dtgo.GetKubernetesDetails) string {
	fault := details.Overview.Details.Fault
	if len(fault) == 0 {
		return ""
	}
	parts := make([]string, 0, len(fault))
	for k, v := range fault {
		parts = append(parts, fmt.Sprintf("%s: %v", k, v))
	}
	return strings.Join(parts, "; ")
}

// errClusterFailed builds the error for a cluster that ended in a _FAILED status.
func errClusterFailed(id string, details dtgo.GetKubernetesDetails) error {
	status := details.Overview.Details.Status
	if reason := faultText(details); reason != "" {
		return fmt.Errorf("cluster %s is %s: %s", id, status, reason)
	}
	return fmt.Errorf("cluster %s is %s", id, status)
}

// clusterView is one read of the cluster and its node groups, which is what
// every waiter decides on.
type clusterView struct {
	details dtgo.GetKubernetesDetails
	groups  dtgo.GetKubernetesNodeGroups
	gone    bool
}

func (v clusterView) status() string { return v.details.Overview.Details.Status }

// readCluster fetches the cluster and, unless it is gone, its node groups.
func readCluster(ctx context.Context, client *dtgo.Client, id string) (clusterView, error) {
	details, _, err := client.Kubernetes.GetDetails(ctx, id, nil)
	if err != nil {
		if dterr.IsNotFound(err) {
			return clusterView{gone: true}, nil
		}
		return clusterView{}, err
	}
	if details.Overview.Details.ID == "" {
		return clusterView{gone: true}, nil
	}
	groups, _, err := client.Kubernetes.GetNodeGroups(ctx, id, nil)
	if err != nil {
		if dterr.IsNotFound(err) {
			return clusterView{gone: true}, nil
		}
		return clusterView{}, err
	}
	return clusterView{details: details, groups: groups}, nil
}

// waitFor polls the cluster until done says so. done sees every read; it
// returns an error to stop the wait for good. A _FAILED status stops it too.
//
// A wait here runs for tens of minutes, long enough to meet the odd gateway
// error from the API, so a few failed reads in a row are tolerated.
func waitFor(ctx context.Context, client *dtgo.Client, id string, timeout time.Duration, failOnFailed bool, done func(clusterView) (bool, error)) error {
	misses := 0
	stateConf := &retry.StateChangeConf{
		Pending: []string{"pending"},
		Target:  []string{"done"},
		Refresh: func() (interface{}, string, error) {
			view, err := readCluster(ctx, client, id)
			if err != nil {
				if dterr.IsTransient(err) && misses < maxTransientMisses {
					misses++
					return "transient", "pending", nil
				}
				return nil, "", err
			}
			misses = 0
			if failOnFailed && !view.gone && failed(view.status()) {
				return view, "", errClusterFailed(id, view.details)
			}
			ok, err := done(view)
			if err != nil {
				return view, "", err
			}
			if ok {
				return view, "done", nil
			}
			return view, "pending", nil
		},
		Timeout:                   timeout,
		Delay:                     wait.Pace(10 * time.Second),
		PollInterval:              wait.Pace(20 * time.Second),
		ContinuousTargetOccurence: 2,
	}
	_, err := stateConf.WaitForStateContext(ctx)
	return err
}

// maxTransientMisses is how many failed reads in a row a waiter tolerates.
const maxTransientMisses = 5

// waitSettled waits until no operation is running on the cluster. A failed
// earlier operation counts as settled: the next one may well be what repairs it.
func waitSettled(ctx context.Context, client *dtgo.Client, id string, timeout time.Duration) error {
	return waitFor(ctx, client, id, timeout, false, func(v clusterView) (bool, error) {
		return v.gone || settled(v.status()), nil
	})
}

// workerGroup is a worker node group as the provider reasons about it.
type workerGroup struct {
	ID        string
	Name      string
	Flavor    string
	NodeCount int
	MinCount  int
	MaxCount  int
	IsDefault bool
	Nodes     []groupNode
}

type groupNode struct {
	ID     string
	Name   string
	Status string
}

// autoscaled reports whether the autoscaler owns the group's size: the platform
// marks that by giving the group a maximum.
func (g workerGroup) autoscaled() bool { return g.MaxCount > 0 }

// activeNodes counts the group's machines that are up.
func (g workerGroup) activeNodes() int {
	n := 0
	for _, node := range g.Nodes {
		if node.Status == "ACTIVE" {
			n++
		}
	}
	return n
}

func workerGroups(groups dtgo.GetKubernetesNodeGroups) []workerGroup {
	out := make([]workerGroup, 0, len(groups.Groups.Workers))
	for _, w := range groups.Groups.Workers {
		g := workerGroup{
			ID: w.UUID, Name: w.Name, Flavor: w.FlavorID, NodeCount: w.NodeCount,
			MinCount: w.MinNodeCount, MaxCount: w.MaxNodeCount, IsDefault: w.IsDefault,
		}
		for _, n := range w.Nodes {
			g.Nodes = append(g.Nodes, groupNode{ID: n.ID, Name: n.Name, Status: n.Status})
		}
		out = append(out, g)
	}
	return out
}

// findWorkerGroup looks a worker group up by id, or the default one when id is
// empty.
func findWorkerGroup(groups dtgo.GetKubernetesNodeGroups, id string) (workerGroup, bool) {
	for _, g := range workerGroups(groups) {
		if (id == "" && g.IsDefault) || (id != "" && g.ID == id) {
			return g, true
		}
	}
	return workerGroup{}, false
}

// masterFlavor reports the flavor of the master group. The details endpoint
// renders it as "2 vCPUs, 8 GB RAM"; the node group list has the name.
func masterFlavor(groups dtgo.GetKubernetesNodeGroups) string {
	for _, m := range groups.Groups.Masters {
		if m.IsDefault || len(groups.Groups.Masters) == 1 {
			return m.FlavorID
		}
	}
	return ""
}

// groupReady is what a finished node group change looks like: the group at the
// size asked for, every machine of it up, and the cluster settled.
func groupReady(v clusterView, g workerGroup, want int) bool {
	return settled(v.status()) && g.NodeCount == want && len(g.Nodes) == want && g.activeNodes() == want
}

// parseVolume splits the details endpoint's "10 GB, default" into the size and
// the storage policy. A policy name may itself contain ", ", so only the first
// separator counts.
func parseVolume(text string) (int, string, bool) {
	size, policy, ok := strings.Cut(text, ", ")
	if !ok {
		return 0, "", false
	}
	n, err := strconv.Atoi(strings.TrimSuffix(strings.TrimSpace(size), " GB"))
	if err != nil {
		return 0, "", false
	}
	return n, policy, true
}

// labelTrue reads one of the platform's string labels as a boolean. Magnum
// stores booleans as "True"/"False", the API writes some as "true".
func labelTrue(v *string) bool {
	return v != nil && strings.EqualFold(*v, "true")
}

// kubeconfig is the API's generated kubeconfig, split into the parts a
// Kubernetes or Helm provider block takes.
type kubeconfig struct {
	Raw               string
	Host              string
	CACertificate     string
	ClientCertificate string
	ClientKey         string
}

func (k kubeconfig) asMap() map[string]interface{} {
	return map[string]interface{}{
		"raw_config":             k.Raw,
		"host":                   k.Host,
		"cluster_ca_certificate": k.CACertificate,
		"client_certificate":     k.ClientCertificate,
		"client_key":             k.ClientKey,
	}
}

// fetchKubeconfig asks the API for a kubeconfig. Every call signs a new client
// certificate, so it is not something to do on every read.
func fetchKubeconfig(ctx context.Context, client *dtgo.Client, id string) (kubeconfig, error) {
	raw, err := client.Kubernetes.GenerateConfigYaml(ctx, id, nil)
	if err != nil {
		return kubeconfig{}, err
	}
	return parseKubeconfig(raw)
}

func parseKubeconfig(raw string) (kubeconfig, error) {
	var doc struct {
		Clusters []struct {
			Cluster struct {
				CAData string `yaml:"certificate-authority-data"`
				Server string `yaml:"server"`
			} `yaml:"cluster"`
		} `yaml:"clusters"`
		Users []struct {
			User struct {
				CertData string `yaml:"client-certificate-data"`
				KeyData  string `yaml:"client-key-data"`
			} `yaml:"user"`
		} `yaml:"users"`
	}
	if err := yaml.Unmarshal([]byte(raw), &doc); err != nil {
		return kubeconfig{}, fmt.Errorf("the kubeconfig the API returned is not YAML: %w", err)
	}
	if len(doc.Clusters) == 0 || len(doc.Users) == 0 {
		return kubeconfig{}, fmt.Errorf("the kubeconfig the API returned has no cluster or no user")
	}
	k := kubeconfig{Raw: raw, Host: doc.Clusters[0].Cluster.Server}
	for _, part := range []struct {
		in  string
		out *string
		key string
	}{
		{doc.Clusters[0].Cluster.CAData, &k.CACertificate, "certificate-authority-data"},
		{doc.Users[0].User.CertData, &k.ClientCertificate, "client-certificate-data"},
		{doc.Users[0].User.KeyData, &k.ClientKey, "client-key-data"},
	} {
		pem, err := base64.StdEncoding.DecodeString(strings.TrimSpace(part.in))
		if err != nil {
			return kubeconfig{}, fmt.Errorf("the kubeconfig's %s is not base64: %w", part.key, err)
		}
		*part.out = string(pem)
	}
	return k, nil
}
