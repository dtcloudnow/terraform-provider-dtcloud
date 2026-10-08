package kubernetes

import (
	"context"
	"fmt"
	"time"

	dtgo "github.com/dtcloudnow/dt-go/v26"
)

// groupSpec is the size a worker group should have: a fixed node count, or
// autoscaler bounds.
type groupSpec struct {
	count      int
	min, max   int
	autoscaled bool
}

// matches reports whether a group already has the size asked for. The node
// count of an autoscaled group belongs to the autoscaler and is not compared.
func (s groupSpec) matches(g workerGroup) bool {
	if s.autoscaled {
		return g.autoscaled() && g.MinCount == s.min && g.MaxCount == s.max
	}
	return !g.autoscaled() && g.NodeCount == s.count
}

// done reports whether a change to spec has finished on the platform. An
// autoscaled group starts at its minimum, and the autoscaler takes it from
// there, so only the bounds are waited for.
func (s groupSpec) done(v clusterView, g workerGroup) bool {
	if s.autoscaled {
		return settled(v.status()) && s.matches(g) && g.activeNodes() >= s.min
	}
	return groupReady(v, g, s.count) && !g.autoscaled()
}

// updateParams builds the node group update body. The API asks a cluster with
// the autoscaler for an explicit autoScaling flag and refuses one from a
// cluster without it.
func (s groupSpec) updateParams(clusterAutoscaling bool) dtgo.UpdateNodeGroupKubernetesParams {
	var p dtgo.UpdateNodeGroupKubernetesParams
	if clusterAutoscaling {
		p.AutoScaling = dtgo.PtrTo(s.autoscaled)
	}
	if s.autoscaled {
		p.MinNodeCount = dtgo.PtrTo(s.min)
		p.MaxNodeCount = dtgo.PtrTo(s.max)
	} else {
		p.NodeCount = dtgo.PtrTo(s.count)
	}
	return p
}

// updateWorkerGroup resizes a worker group, or changes its autoscaling, and
// waits until the platform shows the result. The caller holds the cluster lock.
func updateWorkerGroup(ctx context.Context, client *dtgo.Client, clusterID, groupID string, want groupSpec, clusterAutoscaling bool, timeout time.Duration) error {
	if want.autoscaled && !clusterAutoscaling {
		return fmt.Errorf("the cluster was created without autoscaling_enabled, so none of its node groups can autoscale")
	}
	if _, err := client.Kubernetes.UpdateNodeGroup(ctx, clusterID, groupID, want.updateParams(clusterAutoscaling), nil); err != nil {
		return err
	}
	return waitForGroup(ctx, client, clusterID, groupID, want, timeout)
}

// waitForGroup waits until a worker group has the size asked for and the
// cluster has settled.
func waitForGroup(ctx context.Context, client *dtgo.Client, clusterID, groupID string, want groupSpec, timeout time.Duration) error {
	return waitFor(ctx, client, clusterID, timeout, true, func(v clusterView) (bool, error) {
		if v.gone {
			return false, fmt.Errorf("the cluster disappeared")
		}
		g, ok := findWorkerGroup(v.groups, groupID)
		if !ok {
			// Right after a create the group may not be listed yet.
			return false, nil
		}
		return want.done(v, g), nil
	})
}
