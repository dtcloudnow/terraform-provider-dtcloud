package vpn_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/dtcloudnow/terraform-provider-dtcloud/dtcloud/internal/acctest"
)

// settleReads is how many details reads a new or updated VPN stays pending for.
// Above three, so a waiter that does not wait cannot pass by accident.
const settleReads = 4

// fakeExternalIP is the address of every router's VPN service.
const fakeExternalIP = "203.0.113.10"

type fakeConn struct {
	ID          string
	Name        string
	PeerAddress string
	PeerID      string
	LocalID     string
	Psk         string
	Initiator   string
	DpdAction   string
	DpdInterval int
	DpdTimeout  int
	Status      string

	ServiceID    string
	IkeID        string
	IpsecID      string
	LocalGroupID string
	PeerGroupID  string

	// The status a pending change ends in, and the reads it takes to get there.
	pendingStatus string
	statusDelay   int
}

func (c *fakeConn) tick() {
	if c.statusDelay > 0 {
		c.statusDelay--
		if c.statusDelay == 0 {
			c.Status = c.pendingStatus
		}
	}
}

type fakeGroup struct {
	ID        string
	Name      string
	Type      string
	Endpoints []string
}

type fakePolicy struct {
	ID       string
	Name     string
	Auth     string
	Enc      string
	Pfs      string
	Version  string
	Lifetime int
}

type fakeService struct {
	ID       string
	Name     string
	RouterID string
}

type fakeRouter struct {
	Name    string
	Gateway bool
	// Subnets attached to the router by an interface.
	Subnets []string
}

type fakeSubnet struct {
	Network string
	Cidr    string
}

// fakeVPNAPI stands in for the platform's VPN endpoints, and for the router
// details endpoint the resource checks the gateway on.
type fakeVPNAPI struct {
	mu sync.Mutex

	conns    map[string]*fakeConn
	groups   map[string]*fakeGroup
	ikes     map[string]*fakePolicy
	ipsecs   map[string]*fakePolicy
	services map[string]*fakeService
	routers  map[string]fakeRouter
	subnets  map[string]fakeSubnet
	seq      int

	creates int
	updates int
	deletes int
	// Bodies of the update requests, for checks on what was sent.
	updateBodies []map[string]any

	// raceWindow, when set, opens the gaps the platform's requests have between
	// their steps: a create between building its parts and its connection, an
	// update and a delete before their clean-up. Other requests run in them.
	// The clean-up gap is a third of the create's, so whichever of two requests
	// sent together arrives first, the clean-up lands inside the create's gap.
	raceWindow time.Duration
}

// pause opens a gap of the given share of the race window, with the lock
// released.
func (f *fakeVPNAPI) pause(divisor time.Duration) {
	if f.raceWindow > 0 {
		f.mu.Unlock()
		time.Sleep(f.raceWindow / divisor)
		f.mu.Lock()
	}
}

func newFakeVPNAPI() *fakeVPNAPI {
	return &fakeVPNAPI{
		conns:    map[string]*fakeConn{},
		groups:   map[string]*fakeGroup{},
		ikes:     map[string]*fakePolicy{},
		ipsecs:   map[string]*fakePolicy{},
		services: map[string]*fakeService{},
		routers: map[string]fakeRouter{
			"router-1":    {Name: "edge", Gateway: true, Subnets: []string{"subnet-a", "subnet-b"}},
			"router-2":    {Name: "edge-2", Gateway: true, Subnets: []string{"subnet-c"}},
			"router-nogw": {Name: "isolated", Gateway: false, Subnets: []string{"subnet-a"}},
		},
		subnets: map[string]fakeSubnet{
			"subnet-a": {Network: "app", Cidr: "10.0.1.0/24"},
			"subnet-b": {Network: "db", Cidr: "10.0.2.0/24"},
			"subnet-c": {Network: "web", Cidr: "10.0.3.0/24"},
		},
	}
}

func (f *fakeVPNAPI) nextID(prefix string) string {
	f.seq++
	return fmt.Sprintf("%s-%04d", prefix, f.seq)
}

// networkError is the envelope the platform passes the network layer's errors
// through in, with no numeric code in it.
func networkError(w http.ResponseWriter, status int, kind, message string) {
	acctest.WriteJSON(w, status, map[string]any{
		"error": map[string]any{
			"NeutronError": map[string]any{"type": kind, "message": message, "detail": ""},
		},
		"code": "SERVER_ERROR",
	})
}

// validationError reproduces the rejection body, leading space and trailing
// comma included.
func validationError(w http.ResponseWriter, message string) {
	acctest.WriteJSON(w, http.StatusNotAcceptable, map[string]any{
		"error": " " + message + ",",
		"code":  "VALIDATE_ERROR",
	})
}

// serverError is what an exception thrown inside a route comes back as.
func serverError(w http.ResponseWriter, message string) {
	acctest.WriteJSON(w, http.StatusInternalServerError, map[string]any{
		"error": map[string]any{"message": message},
		"code":  "SERVER_ERROR",
	})
}

func connNotFound(w http.ResponseWriter, id string) {
	networkError(w, http.StatusNotFound, "IPsecSiteConnectionNotFound",
		fmt.Sprintf("IPsec site connection %s could not be found", id))
}

func (f *fakeVPNAPI) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if !acctest.RequireAuth(w, r) {
		return
	}

	f.mu.Lock()
	defer f.mu.Unlock()

	if rest, ok := strings.CutPrefix(r.URL.Path, "/openstack/routers/"); ok && r.Method == http.MethodGet {
		f.routerDetails(w, strings.TrimSuffix(rest, "/details"))
		return
	}

	path := strings.TrimPrefix(r.URL.Path, "/openstack/vpn")
	seg := []string{}
	for _, s := range strings.Split(strings.Trim(path, "/"), "/") {
		if s != "" {
			seg = append(seg, s)
		}
	}

	switch {
	case r.Method == http.MethodGet && len(seg) == 0:
		f.list(w, r)
	case r.Method == http.MethodPost && len(seg) == 0:
		f.create(w, r)
	case r.Method == http.MethodGet && len(seg) == 2 && seg[1] == "details":
		f.details(w, seg[0])
	case r.Method == http.MethodGet && len(seg) == 2 && seg[1] == "endpoints":
		f.endpoints(w, seg[0])
	case r.Method == http.MethodGet && len(seg) == 2 && seg[1] == "policies":
		f.policies(w, seg[0])
	case r.Method == http.MethodGet && len(seg) == 4 && seg[1] == "endpoint" && seg[3] == "details":
		// The VPN id in this path is ignored by the platform.
		f.groupDetails(w, seg[2])
	case r.Method == http.MethodPut && len(seg) == 1:
		f.update(w, r, seg[0])
	case r.Method == http.MethodDelete && len(seg) == 1:
		f.delete(w, seg[0])
	default:
		networkError(w, http.StatusNotFound, "HTTPNotFound", "The resource could not be found.")
	}
}

func (f *fakeVPNAPI) routerDetails(w http.ResponseWriter, id string) {
	rt, ok := f.routers[id]
	if !ok {
		networkError(w, http.StatusNotFound, "RouterNotFound", fmt.Sprintf("Router %s could not be found", id))
		return
	}
	out := map[string]any{
		"id":                    id,
		"name":                  rt.Name,
		"status":                "ACTIVE",
		"admin_state_up":        true,
		"external_gateway_info": nil,
		"routes":                []any{},
		"created_at":            acctest.FakeCreatedAt,
		"project_id":            "project-0001",
	}
	if rt.Gateway {
		out["external_gateway_info"] = map[string]any{
			"network_id":         "net-external",
			"external_fixed_ips": []any{map[string]any{"subnet_id": "subnet-external", "ip_address": fakeExternalIP}},
			"enable_snat":        true,
		}
	}
	acctest.WriteJSON(w, http.StatusOK, out)
}

// ---------------------------------------------------------------------------
// Create

func (f *fakeVPNAPI) create(w http.ResponseWriter, r *http.Request) {
	var body map[string]any
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		validationError(w, "'vpn' is required")
		return
	}

	// An id sent here makes the platform use that object instead of creating one
	// -- and delete it with the VPN. The provider must never send one.
	for _, key := range []string{"ikePolicyId", "ipsecPolicyId", "localEndPointId", "remoteEndPointId"} {
		if _, ok := body[key]; ok {
			panic(fmt.Sprintf("the provider sent %s to POST /vpn; it must always create its own", key))
		}
	}

	if msg := validateCreate(body); msg != "" {
		validationError(w, msg)
		return
	}

	routerID := body["routerId"].(string)
	vpn := body["vpn"].(map[string]any)
	ike, _ := body["ikePolicy"].(map[string]any)
	ipsec, _ := body["ipsecPolicy"].(map[string]any)
	local, _ := body["localEndPoint"].(map[string]any)
	remote, _ := body["remoteEndPoint"].(map[string]any)

	// The platform builds the parts one by one and, on a failure, deletes what it
	// built. The fake checks first and builds after, to the same effect.
	if ike == nil || ipsec == nil || local == nil || remote == nil {
		networkError(w, http.StatusBadRequest, "HTTPBadRequest",
			"Invalid input for operation: the connection needs both policies and both endpoint groups.")
		return
	}
	rt, ok := f.routers[routerID]
	if !ok || !rt.Gateway {
		// The platform swallows the service error and fails on the connection.
		networkError(w, http.StatusBadRequest, "HTTPBadRequest",
			"Invalid input for vpnservice_id. Reason: '' is not a valid UUID.")
		return
	}
	localSubnets := toStrings(local["subnets"])
	for _, subnet := range localSubnets {
		if !contains(rt.Subnets, subnet) {
			networkError(w, http.StatusBadRequest, "SubnetIsNotConnectedToRouter",
				fmt.Sprintf("Subnet %s is not connected to Router %s", subnet, routerID))
			return
		}
	}
	peerCidrs := toStrings(remote["subnets"])
	if hasDuplicates(peerCidrs) {
		serverError(w, "Subnets cannot be duplicated")
		return
	}

	f.creates++
	ikeID := f.nextID("ike")
	f.ikes[ikeID] = policyFrom(ikeID, ike)
	ipsecID := f.nextID("ipsec")
	f.ipsecs[ipsecID] = policyFrom(ipsecID, ipsec)

	// The router's VPN service is reused when it has one.
	serviceID := ""
	for id, svc := range f.services {
		if svc.RouterID == routerID {
			serviceID = id
		}
	}
	if serviceID == "" {
		serviceID = f.nextID("svc")
		f.services[serviceID] = &fakeService{ID: serviceID, Name: str(vpn["name"]) + " - " + routerID, RouterID: routerID}
	}

	localID := f.nextID("ep")
	f.groups[localID] = &fakeGroup{ID: localID, Name: str(local["name"]), Type: "subnet", Endpoints: localSubnets}
	peerID := f.nextID("ep")
	f.groups[peerID] = &fakeGroup{ID: peerID, Name: str(remote["name"]), Type: "cidr", Endpoints: peerCidrs}

	// Everything above is in place before the connection is created. A part
	// another request deleted in the meantime fails the connection, and the
	// platform deletes the rest of what it built.
	f.pause(1)
	missing := ""
	if _, ok := f.services[serviceID]; !ok {
		missing = fmt.Sprintf("VPNService %s could not be found", serviceID)
	}
	for _, gid := range []string{localID, peerID} {
		if _, ok := f.groups[gid]; !ok {
			missing = fmt.Sprintf("Endpoint group %s could not be found", gid)
		}
	}
	if missing != "" {
		delete(f.ikes, ikeID)
		delete(f.ipsecs, ipsecID)
		delete(f.groups, localID)
		delete(f.groups, peerID)
		networkError(w, http.StatusBadRequest, "HTTPBadRequest", missing)
		return
	}

	conn := &fakeConn{
		ID:           f.nextID("vpn"),
		Name:         str(vpn["name"]),
		PeerAddress:  str(vpn["peer_address"]),
		Psk:          str(vpn["psk"]),
		Initiator:    "bi-directional",
		DpdAction:    "hold",
		DpdInterval:  30,
		DpdTimeout:   120,
		ServiceID:    serviceID,
		IkeID:        ikeID,
		IpsecID:      ipsecID,
		LocalGroupID: localID,
		PeerGroupID:  peerID,
		// Provisioning takes a while, and with no peer to answer it ends in DOWN.
		Status:        "PENDING_CREATE",
		pendingStatus: "DOWN",
		statusDelay:   settleReads,
	}
	// `peer_id: vpn.peer_id ?? vpn.peer_address`, after '' was turned into
	// undefined by the validation.
	conn.PeerID = conn.PeerAddress
	if v := str(vpn["peer_id"]); v != "" {
		conn.PeerID = v
	}
	conn.LocalID = str(vpn["local_id"])
	if v := str(vpn["initiator"]); v != "" {
		conn.Initiator = v
	}
	if dpd, ok := vpn["dpd"].(map[string]any); ok {
		conn.DpdAction = str(dpd["action"])
		if v, ok := dpd["interval"].(float64); ok {
			conn.DpdInterval = int(v)
		}
		if v, ok := dpd["timeout"].(float64); ok {
			conn.DpdTimeout = int(v)
		}
	}
	f.conns[conn.ID] = conn

	acctest.WriteJSON(w, http.StatusOK, f.renderRaw(conn))
}

// validateCreate mirrors the create route's validation schema.
func validateCreate(body map[string]any) string {
	var problems []string
	if s, _ := body["routerId"].(string); s == "" {
		problems = append(problems, "'routerId' is required")
	}
	vpn, ok := body["vpn"].(map[string]any)
	if !ok {
		problems = append(problems, "'vpn' is required")
	} else {
		for _, key := range []string{"name", "psk", "peer_address"} {
			if s, _ := vpn[key].(string); s == "" {
				problems = append(problems, fmt.Sprintf("'vpn.%s' is required", key))
			}
		}
		if dpd, ok := vpn["dpd"].(map[string]any); ok {
			if s, _ := dpd["action"].(string); s == "" {
				problems = append(problems, "'vpn.dpd.action' is required")
			}
		}
	}
	for _, block := range []string{"ikePolicy", "ipsecPolicy"} {
		p, ok := body[block].(map[string]any)
		if !ok {
			continue
		}
		keys := []string{"name", "auth_algorithm", "encryption_algorithm", "pfs"}
		if block == "ikePolicy" {
			keys = append(keys, "ike_version")
		}
		for _, key := range keys {
			if s, _ := p[key].(string); s == "" {
				problems = append(problems, fmt.Sprintf("'%s.%s' is required", block, key))
			}
		}
		if _, ok := p["lifetime"].(float64); !ok {
			problems = append(problems, fmt.Sprintf("'%s.lifetime' must be a number", block))
		}
	}
	for _, block := range []string{"localEndPoint", "remoteEndPoint"} {
		ep, ok := body[block].(map[string]any)
		if !ok {
			continue
		}
		if s, _ := ep["name"].(string); s == "" {
			problems = append(problems, fmt.Sprintf("'%s.name' is required", block))
		}
		if _, ok := ep["subnets"].([]any); !ok {
			problems = append(problems, fmt.Sprintf("'%s.subnets' is required", block))
		}
	}
	return strings.Join(problems, ", ")
}

func policyFrom(id string, p map[string]any) *fakePolicy {
	lifetime, _ := p["lifetime"].(float64)
	return &fakePolicy{
		ID:       id,
		Name:     str(p["name"]),
		Auth:     str(p["auth_algorithm"]),
		Enc:      str(p["encryption_algorithm"]),
		Pfs:      str(p["pfs"]),
		Version:  str(p["ike_version"]),
		Lifetime: int(lifetime),
	}
}

// ---------------------------------------------------------------------------
// Reads

func (f *fakeVPNAPI) get(w http.ResponseWriter, id string) *fakeConn {
	conn, ok := f.conns[id]
	if !ok {
		connNotFound(w, id)
		return nil
	}
	return conn
}

// renderRaw is the connection as the network layer stores it, which is what
// the create endpoint answers with.
func (f *fakeVPNAPI) renderRaw(c *fakeConn) map[string]any {
	return map[string]any{
		"id":                c.ID,
		"name":              c.Name,
		"description":       "",
		"peer_address":      c.PeerAddress,
		"peer_id":           c.PeerID,
		"local_id":          c.LocalID,
		"route_mode":        "static",
		"mtu":               1500,
		"auth_mode":         "psk",
		"psk":               c.Psk,
		"initiator":         c.Initiator,
		"dpd":               map[string]any{"action": c.DpdAction, "interval": c.DpdInterval, "timeout": c.DpdTimeout},
		"admin_state_up":    true,
		"status":            c.Status,
		"vpnservice_id":     c.ServiceID,
		"ikepolicy_id":      c.IkeID,
		"ipsecpolicy_id":    c.IpsecID,
		"peer_cidrs":        []any{},
		"local_ep_group_id": c.LocalGroupID,
		"peer_ep_group_id":  c.PeerGroupID,
		"project_id":        "project-0001",
	}
}

// details reproduces the details route, misspelt keys included.
func (f *fakeVPNAPI) details(w http.ResponseWriter, id string) {
	c := f.get(w, id)
	if c == nil {
		return
	}
	var external any
	if _, ok := f.services[c.ServiceID]; ok {
		external = fakeExternalIP
	}
	out := map[string]any{
		"details": map[string]any{"id": c.ID, "name": c.Name, "status": c.Status},
		"vpnParameters": map[string]any{
			"rotingMode":        "static",
			"externalIpAddress": external,
			"pubicIpv4Address":  c.PeerAddress,
			"localId":           c.LocalID,
			"peerId":            c.PeerID,
			"psk":               c.Psk,
			"mtu":               1500,
			"initiator":         c.Initiator,
			"dpdPolicy":         c.DpdAction,
			"dpdInterval":       c.DpdInterval,
			"dpdTimeout":        c.DpdTimeout,
		},
	}
	c.tick()
	acctest.WriteJSON(w, http.StatusOK, out)
}

// endpoints reproduces the endpoints route: the local subnets by network name
// and CIDR, never by id, and the peer side as plain CIDRs.
func (f *fakeVPNAPI) endpoints(w http.ResponseWriter, id string) {
	c := f.get(w, id)
	if c == nil {
		return
	}
	local := map[string]any{"id": nil, "name": nil, "router": nil, "routerId": nil, "subnets": []any{}}
	if g, ok := f.groups[c.LocalGroupID]; ok {
		subnets := []any{}
		for _, s := range g.Endpoints {
			subnets = append(subnets, map[string]any{"name": f.subnets[s].Network, "cidr": f.subnets[s].Cidr})
		}
		svc := f.services[c.ServiceID]
		local = map[string]any{
			"id":       g.ID,
			"name":     g.Name,
			"router":   f.routers[svc.RouterID].Name,
			"routerId": svc.RouterID,
			"subnets":  subnets,
		}
	}
	var remote any
	if g, ok := f.groups[c.PeerGroupID]; ok {
		remote = map[string]any{"id": g.ID, "name": g.Name, "subnets": g.Endpoints}
	}
	acctest.WriteJSON(w, http.StatusOK, map[string]any{"localEndPoint": local, "remoteEndPoint": remote})
}

func (f *fakeVPNAPI) policies(w http.ResponseWriter, id string) {
	c := f.get(w, id)
	if c == nil {
		return
	}
	var ike, ipsec any
	if p, ok := f.ikes[c.IkeID]; ok {
		ike = map[string]any{
			"id": p.ID, "name": p.Name, "lifetime": p.Lifetime, "authAlgorithm": p.Auth,
			"encryptionAlgorithm": p.Enc, "dhGroup": p.Pfs, "version": p.Version, "matchMode": "main",
		}
	}
	if p, ok := f.ipsecs[c.IpsecID]; ok {
		ipsec = map[string]any{
			"id": p.ID, "name": p.Name, "lifetime": p.Lifetime, "authAlgorithm": p.Auth,
			"encryptionAlgorithm": p.Enc, "dhGroup": p.Pfs, "encapsulationMode": "tunnel", "transformProtocol": "esp",
		}
	}
	acctest.WriteJSON(w, http.StatusOK, map[string]any{"ikePolicy": ike, "ipsecPolicy": ipsec})
}

func (f *fakeVPNAPI) groupDetails(w http.ResponseWriter, id string) {
	g, ok := f.groups[id]
	if !ok {
		networkError(w, http.StatusNotFound, "VPNEndpointGroupNotFound",
			fmt.Sprintf("Endpoint group %s could not be found", id))
		return
	}
	acctest.WriteJSON(w, http.StatusOK, map[string]any{
		"id": g.ID, "name": g.Name, "description": "", "type": g.Type,
		"endpoints": g.Endpoints, "project_id": "project-0001",
	})
}

func (f *fakeVPNAPI) list(w http.ResponseWriter, r *http.Request) {
	status := r.URL.Query().Get("status")
	ids := make([]string, 0, len(f.conns))
	for id := range f.conns {
		ids = append(ids, id)
	}
	sort.Strings(ids)

	out := []any{}
	for _, id := range ids {
		c := f.conns[id]
		// The network layer matches the filter exactly.
		if status != "" && c.Status != status {
			continue
		}
		name := func(g *fakeGroup) any {
			if g == nil {
				return nil
			}
			return g.Name
		}
		out = append(out, map[string]any{
			"id":               c.ID,
			"name":             c.Name,
			"status":           c.Status,
			"peerIp":           c.PeerAddress,
			"localEndpointId":  c.LocalGroupID,
			"localEndpoint":    name(f.groups[c.LocalGroupID]),
			"remoteEndpointId": c.PeerGroupID,
			"remoteEndpoint":   name(f.groups[c.PeerGroupID]),
			"ikePolicyId":      c.IkeID,
			"ikePolicy":        f.ikes[c.IkeID].Name,
			"vpnIpsecPolicyId": c.IpsecID,
			"vpnIpsecPolicy":   f.ipsecs[c.IpsecID].Name,
		})
	}
	acctest.WriteJSON(w, http.StatusOK, out)
}

// ---------------------------------------------------------------------------
// Update

func (f *fakeVPNAPI) update(w http.ResponseWriter, r *http.Request, id string) {
	c := f.get(w, id)
	if c == nil {
		return
	}

	var body map[string]any
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		validationError(w, "'vpn' must be an object")
		return
	}
	f.updateBodies = append(f.updateBodies, body)

	// The route destructures vpn without checking it is there.
	vpn, ok := body["vpn"].(map[string]any)
	if !ok {
		serverError(w, "Cannot destructure property 'name' of 'params.vpn' as it is undefined.")
		return
	}
	// The network layer refuses to touch a connection that is still settling.
	if strings.HasPrefix(c.Status, "PENDING") {
		networkError(w, http.StatusBadRequest, "VPNStateInvalidToUpdate",
			fmt.Sprintf("Invalid state %s of vpnaas resource %s for updating", c.Status, id))
		return
	}

	if remote, ok := body["remoteEndPoint"].(map[string]any); ok {
		if hasDuplicates(toStrings(remote["subnets"])) {
			serverError(w, "Subnets cannot be duplicated")
			return
		}
	}
	if local, ok := body["localEndPoint"].(map[string]any); ok {
		routerID := f.services[c.ServiceID].RouterID
		for _, subnet := range toStrings(local["subnets"]) {
			if !contains(f.routers[routerID].Subnets, subnet) {
				networkError(w, http.StatusBadRequest, "SubnetIsNotConnectedToRouter",
					fmt.Sprintf("Subnet %s is not connected to Router %s", subnet, routerID))
				return
			}
		}
	}

	f.updates++
	// A new group is made for a side that is sent; the old one is left to the
	// clean-up below.
	if local, ok := body["localEndPoint"].(map[string]any); ok {
		gid := f.nextID("ep")
		f.groups[gid] = &fakeGroup{ID: gid, Name: str(local["name"]), Type: "subnet", Endpoints: toStrings(local["subnets"])}
		c.LocalGroupID = gid
	}
	if remote, ok := body["remoteEndPoint"].(map[string]any); ok {
		gid := f.nextID("ep")
		f.groups[gid] = &fakeGroup{ID: gid, Name: str(remote["name"]), Type: "cidr", Endpoints: toStrings(remote["subnets"])}
		c.PeerGroupID = gid
	}

	// An empty string is read as "not given", so nothing can be cleared.
	set := func(dst *string, key string) {
		if v := str(vpn[key]); v != "" {
			*dst = v
		}
	}
	set(&c.Name, "name")
	set(&c.Psk, "psk")
	set(&c.PeerAddress, "peer_address")
	set(&c.PeerID, "peer_id")
	set(&c.LocalID, "local_id")
	set(&c.Initiator, "initiator")
	if dpd, ok := vpn["dpd"].(map[string]any); ok {
		if v := str(dpd["action"]); v != "" {
			c.DpdAction = v
		}
		if v, ok := dpd["interval"].(float64); ok {
			c.DpdInterval = int(v)
		}
		if v, ok := dpd["timeout"].(float64); ok {
			c.DpdTimeout = int(v)
		}
	}
	c.Status = "PENDING_UPDATE"
	c.pendingStatus = "DOWN"
	c.statusDelay = settleReads

	// Every endpoint group no VPN uses is deleted, whoever made it.
	f.pause(3)
	f.deleteUnusedGroups()

	// The route returns nothing.
	w.WriteHeader(http.StatusOK)
}

func (f *fakeVPNAPI) deleteUnusedGroups() {
	for id := range f.groups {
		used := false
		for _, c := range f.conns {
			if c.LocalGroupID == id || c.PeerGroupID == id {
				used = true
			}
		}
		if !used {
			delete(f.groups, id)
		}
	}
}

// ---------------------------------------------------------------------------
// Delete

// delete removes the connection and then everything it used that no other
// connection uses: both policies, both endpoint groups and the VPN service.
func (f *fakeVPNAPI) delete(w http.ResponseWriter, id string) {
	c := f.get(w, id)
	if c == nil {
		return
	}
	f.deletes++
	delete(f.conns, id)
	f.pause(3)

	usedBy := func(match func(*fakeConn) bool) bool {
		for _, other := range f.conns {
			if match(other) {
				return true
			}
		}
		return false
	}
	if !usedBy(func(o *fakeConn) bool { return o.IkeID == c.IkeID }) {
		delete(f.ikes, c.IkeID)
	}
	if !usedBy(func(o *fakeConn) bool { return o.IpsecID == c.IpsecID }) {
		delete(f.ipsecs, c.IpsecID)
	}
	if !usedBy(func(o *fakeConn) bool { return o.PeerGroupID == c.PeerGroupID }) {
		delete(f.groups, c.PeerGroupID)
	}
	if !usedBy(func(o *fakeConn) bool { return o.LocalGroupID == c.LocalGroupID }) {
		delete(f.groups, c.LocalGroupID)
	}
	if !usedBy(func(o *fakeConn) bool { return o.ServiceID == c.ServiceID }) {
		delete(f.services, c.ServiceID)
	}
	w.WriteHeader(http.StatusNoContent)
}

// ---------------------------------------------------------------------------

func str(v any) string {
	s, _ := v.(string)
	return s
}

func toStrings(v any) []string {
	items, _ := v.([]any)
	out := make([]string, 0, len(items))
	for _, item := range items {
		out = append(out, str(item))
	}
	return out
}

func contains(list []string, s string) bool {
	for _, item := range list {
		if item == s {
			return true
		}
	}
	return false
}

func hasDuplicates(list []string) bool {
	seen := map[string]bool{}
	for _, s := range list {
		if seen[s] {
			return true
		}
		seen[s] = true
	}
	return false
}
