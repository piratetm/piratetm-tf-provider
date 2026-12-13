package fakeapi

import (
	"fmt"
	"net"
	"net/http"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// extState is the state of the services beyond servers and networks.
type extState struct {
	groups    map[string]map[string]any
	ops       []map[string]any
	opPending map[string]int
	lists     map[string]map[string]any
	entries   map[string][]map[string]any
	zones     map[string]map[string]any
	records   map[string]map[string]any
	dbs       map[string]*managed
	k8s       map[string]*managed
	pools     map[string]map[string]any
	upstreams map[string]map[string]any
	routes    map[string]map[string]any
	// queueFirst makes the first group create answer 202 (an operation),
	// stall makes the next group create answer 502 while it goes on.
	queueFirst bool
	stall      bool
}

// managed is a managed cluster that settles after a few reads.
type managed struct {
	data    map[string]any
	nodes   []map[string]any
	pending int
	target  string
	opID    string
	share   int
}

func newExtState() *extState {
	return &extState{groups: map[string]map[string]any{}, opPending: map[string]int{}, lists: map[string]map[string]any{},
		entries: map[string][]map[string]any{}, zones: map[string]map[string]any{}, records: map[string]map[string]any{},
		dbs: map[string]*managed{}, k8s: map[string]*managed{}, pools: map[string]map[string]any{},
		upstreams: map[string]map[string]any{}, routes: map[string]map[string]any{}, queueFirst: true}
}

// StallNextGroupCreate makes the next firewall group create answer 502
// cloud_unavailable while the group is made anyway (tests).
func (s *Server) StallNextGroupCreate() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.projects[DefaultProject].ext.stall = true
}

// Groups is how many firewall groups the default project has.
func (s *Server) Groups() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.projects[DefaultProject].ext.groups)
}

var (
	reGroup     = regexp.MustCompile(`^/api/v1/cloud/proxy/network-security/firewalls/groups/([0-9]+)(/.*)?$`)
	reRule      = regexp.MustCompile(`^/api/v1/cloud/proxy/network-security/firewalls/rules/([0-9]+)(/enabled)?$`)
	reList      = regexp.MustCompile(`^/api/v1/cloud/proxy/whitelists/lists/([^/]+)(/entries)?$`)
	reEntry     = regexp.MustCompile(`^/api/v1/cloud/proxy/whitelists/entries/([^/]+)$`)
	reZoneNew   = regexp.MustCompile(`^/api/v1/cloud/proxy/dns/accounts/([0-9]+)/zones$`)
	reZone      = regexp.MustCompile(`^/api/v1/cloud/proxy/dns/zones/([0-9]+)(/records|/pdns)?$`)
	reRecord    = regexp.MustCompile(`^/api/v1/cloud/proxy/dns/records/([0-9]+)$`)
	reDB        = regexp.MustCompile(`^/api/v1/cloud/proxy/database-clusters/clusters/([^/]+)(/.*)?$`)
	reDBNodes   = regexp.MustCompile(`^/api/v1/cloud/databases/clusters/([^/]+)/(nodes|tariff)(/[^/]+)?$`)
	reShare     = regexp.MustCompile(`^/api/v1/cloud/managed/([a-z]+)/([^/]+)/cpu-share$`)
	reK8s       = regexp.MustCompile(`^/api/v1/cloud/proxy/kubernetes-clusters/clusters/([^/]+)(/kubeconfig|/upgrade)?$`)
	reK8sPools  = regexp.MustCompile(`^/api/v1/cloud/kubernetes/clusters/([^/]+)(/pools(/[^/]+)?(/scale)?)?$`)
	rePool      = regexp.MustCompile(`^/api/v1/cloud/balancers/pools/([^/]+)(/nodes(/[^/]+)?)?$`)
	reIngress   = regexp.MustCompile(`^/api/v1/cloud/proxy/ingresses/(upstreams|routes)(/[^/]+)?$`)
	reOperation = regexp.MustCompile(`^/api/v1/cloud/proxy/network-security/operations$`)
)

func (s *Server) extra(w http.ResponseWriter, r *http.Request, p *project, body map[string]any) bool {
	path, method := r.URL.Path, r.Method
	e := p.ext
	switch {
	case path == "/api/v1/cloud/proxy/network-security/firewalls/groups":
		s.fwGroups(w, method, e, body)
	case reGroup.MatchString(path):
		m := reGroup.FindStringSubmatch(path)
		s.fwGroup(w, method, p, m[1], m[2], body)
	case reRule.MatchString(path):
		m := reRule.FindStringSubmatch(path)
		s.fwRule(w, method, e, m[1], m[2] != "", body)
	case reOperation.MatchString(path) && method == http.MethodGet:
		for _, op := range e.ops {
			id := strconv.Itoa(num(op["id"]))
			if e.opPending[id] > 0 {
				e.opPending[id]--
				if e.opPending[id] == 0 {
					op["status"] = "done"
				}
			}
		}
		writeJSON(w, 200, map[string]any{"operations": e.ops})
	case path == "/api/v1/cloud/proxy/whitelists/lists" && method == http.MethodPost:
		id := fmt.Sprintf("wl-%016d", s.next())
		kind := str(body["kind"])
		if kind == "" {
			kind = "allow"
		}
		l := map[string]any{"id": id, "name": body["name"], "kind": kind, "description": body["description"], "labels": body["labels"],
			"revision": 0, "used_by": 0}
		e.lists[id] = l
		writeJSON(w, 201, l)
	case reList.MatchString(path):
		m := reList.FindStringSubmatch(path)
		s.accessList(w, method, e, m[1], m[2] != "", body)
	case reEntry.MatchString(path):
		id := reEntry.FindStringSubmatch(path)[1]
		for list, entries := range e.entries {
			for i, en := range entries {
				if en["id"] != id {
					continue
				}
				switch method {
				case http.MethodPut:
					if c, ok := body["comment"]; ok {
						en["comment"] = c
					}
					writeJSON(w, 200, en)
				case http.MethodDelete:
					e.entries[list] = append(entries[:i], entries[i+1:]...)
					writeJSON(w, 200, map[string]any{"status": "deleted"})
				}
				return true
			}
		}
		writeJSON(w, 404, map[string]any{"error": map[string]any{"code": "resource_not_found", "message": "not found"}})
	case path == "/api/v1/cloud/proxy/cloud-accounts" && method == http.MethodGet:
		writeJSON(w, 200, map[string]any{"accounts": []any{map[string]any{"id": 60, "name": "Platform DNS", "provider": "pdns"},
			map[string]any{"id": 55, "name": "Cloud", "provider": "proxmox"}}})
	case path == "/api/v1/cloud/proxy/dns/zones" && method == http.MethodGet:
		var out []any
		for _, z := range e.zones {
			out = append(out, z)
		}
		writeJSON(w, 200, map[string]any{"zones": out})
	case reZoneNew.MatchString(path) && method == http.MethodPost:
		id := strconv.Itoa(s.next())
		z := map[string]any{"id": num(id), "provider": "pdns", "name": strings.TrimSuffix(str(body["name"]), "."),
			"dnssec": body["dnssec"] == true, "provider_zone_id": str(body["name"]) + "."}
		e.zones[id] = z
		writeJSON(w, 201, map[string]any{"zone": z})
	case reZone.MatchString(path):
		m := reZone.FindStringSubmatch(path)
		s.dnsZone(w, method, e, m[1], m[2], body)
	case reRecord.MatchString(path):
		id := reRecord.FindStringSubmatch(path)[1]
		rec, ok := e.records[id]
		if !ok {
			writeJSON(w, 404, map[string]any{"error": "not found"})
			return true
		}
		switch method {
		case http.MethodPut:
			rec["values"], rec["ttl"], rec["proxied"] = body["values"], body["ttl"], body["proxied"]
			writeJSON(w, 200, map[string]any{"record": rec})
		case http.MethodDelete:
			delete(e.records, id)
			writeJSON(w, 200, map[string]any{"message": "deleted"})
		}
	case path == "/api/v1/cloud/managed/databases" && method == http.MethodPost:
		s.orderDB(w, e, body)
	case reDB.MatchString(path):
		m := reDB.FindStringSubmatch(path)
		s.dbCluster(w, method, e, m[1], m[2], body)
	case reDBNodes.MatchString(path):
		m := reDBNodes.FindStringSubmatch(path)
		s.dbNodes(w, method, e, m[1], m[2], strings.TrimPrefix(m[3], "/"), body)
	case reShare.MatchString(path):
		m := reShare.FindStringSubmatch(path)
		var c *managed
		switch m[1] {
		case "databases":
			c = e.dbs[m[2]]
		case "kubernetes":
			c = e.k8s[m[2]]
		}
		if c == nil {
			if method == http.MethodGet {
				writeJSON(w, 200, map[string]any{"cpu_share": 100, "cpu_share_min": 10})
				return true
			}
			apiError(w, 404, "resource_not_found", "no such resource")
			return true
		}
		if method == http.MethodPost {
			c.share = num(body["cpu_share"])
			c.startOp("resize_nodes")
			writeJSON(w, 202, map[string]any{"cpu_share": c.share, "state": "resizing"})
			return true
		}
		writeJSON(w, 200, map[string]any{"cpu_share": c.share, "cpu_share_min": 10})
	case path == "/api/v1/cloud/managed/kubernetes" && method == http.MethodPost:
		s.orderK8s(w, e, body)
	case reK8s.MatchString(path):
		m := reK8s.FindStringSubmatch(path)
		s.k8sCluster(w, method, e, m[1], m[2], body)
	case reK8sPools.MatchString(path):
		m := reK8sPools.FindStringSubmatch(path)
		s.k8sPools(w, method, e, m[1], strings.TrimPrefix(m[3], "/"), m[4] != "", m[2] != "", body)
	case path == "/api/v1/cloud/managed/balancers" && method == http.MethodPost:
		id := fmt.Sprintf("pool-%024d", s.next())
		nodes := max(num(body["nodes"]), 1)
		pool := map[string]any{"id": id, "name": body["name"], "engine": body["engine"], "http_mode": body["http_mode"],
			"dns_failover": "remove", "status": "ready", "tariff": map[string]any{"id": body["tariff_id"], "name": "LB"},
			"location": map[string]any{"id": "fr-gra"}}
		var list []any
		for i := range nodes {
			list = append(list, map[string]any{"id": fmt.Sprintf("node-%d-%d", s.next(), i), "state": "online", "online": true,
				"public_ips": []any{fmt.Sprintf("192.0.2.%d", s.next())}, "created_at": fmt.Sprintf("2026-12-01T10:00:%02dZ", i)})
		}
		pool["nodes"] = list
		e.pools[id] = pool
		writeJSON(w, 201, map[string]any{"pool": pool})
	case rePool.MatchString(path):
		m := rePool.FindStringSubmatch(path)
		s.lbPool(w, method, e, m[1], m[2] != "", strings.TrimPrefix(m[3], "/"), body)
	case reIngress.MatchString(path):
		m := reIngress.FindStringSubmatch(path)
		s.ingress(w, method, e, m[1], strings.TrimPrefix(m[2], "/"), body)
	default:
		return false
	}
	return true
}

func (s *Server) newOp(e *extState, kind string, fields map[string]any) map[string]any {
	id := strconv.Itoa(s.next())
	op := map[string]any{"id": num(id), "kind": kind, "status": "running"}
	for k, v := range fields {
		op[k] = v
	}
	e.ops = append([]map[string]any{op}, e.ops...)
	e.opPending[id] = Steps
	return op
}

func (s *Server) fwGroups(w http.ResponseWriter, method string, e *extState, body map[string]any) {
	switch method {
	case http.MethodGet:
		ids := make([]string, 0, len(e.groups))
		for id := range e.groups {
			ids = append(ids, id)
		}
		sort.Strings(ids)
		var out []any
		for _, id := range ids {
			out = append(out, e.groups[id])
		}
		writeJSON(w, 200, map[string]any{"groups": out})
	case http.MethodPost:
		id := strconv.Itoa(s.next())
		desc := str(body["description"])
		if desc == "" {
			desc = str(body["name"])
		}
		g := map[string]any{"id": num(id), "name": body["name"], "description": desc, "placement": map[string]any{},
			"can_deny": true, "rules": []any{}, "attachments": []any{}, "locations": []any{location(str(body["location"]))}}
		e.groups[id] = g
		switch {
		case e.stall:
			e.stall = false
			apiError(w, 502, "cloud_unavailable", "the platform did not answer in time")
		case e.queueFirst:
			e.queueFirst = false
			writeJSON(w, 202, map[string]any{"queued": true, "operation": s.newOp(e, "firewall.group.create", map[string]any{"group_id": num(id)})})
		default:
			writeJSON(w, 201, map[string]any{"group": g})
		}
	}
}

func (s *Server) fwGroup(w http.ResponseWriter, method string, p *project, id, suffix string, body map[string]any) {
	e := p.ext
	g, ok := e.groups[id]
	if !ok {
		apiError(w, 404, "resource_not_found", "no such group")
		return
	}
	switch {
	case suffix == "" && method == http.MethodPut:
		g["name"] = body["name"]
		if d := str(body["description"]); d != "" {
			g["description"] = d
		} else {
			g["description"] = body["name"]
		}
		writeJSON(w, 200, map[string]any{"group": g})
	case suffix == "" && method == http.MethodDelete:
		delete(e.groups, id)
		writeJSON(w, 200, map[string]any{"message": "deleted"})
	case suffix == "/rules" && method == http.MethodPost:
		rid := strconv.Itoa(s.next())
		rule := map[string]any{"id": num(rid), "group_id": num(id), "enabled": true, "provider_rule_id": "stolops:r" + rid}
		for k, v := range body {
			rule[k] = v
		}
		rules := g["rules"].([]any)
		rule["position"] = len(rules) + 1
		g["rules"] = append(rules, rule)
		writeJSON(w, 201, map[string]any{"rule": rule})
	case suffix == "/attach" || suffix == "/detach":
		att := g["attachments"].([]any)
		sid := str(body["resource_id"])
		var kept []any
		for _, a := range att {
			if str(a.(map[string]any)["resource_id"]) != sid {
				kept = append(kept, a)
			}
		}
		if suffix == "/attach" {
			kept = append(kept, map[string]any{"id": s.next(), "resource_type": "vps", "resource_id": sid, "source": "manual"})
		}
		if kept == nil {
			kept = []any{}
		}
		g["attachments"] = kept
		writeJSON(w, 200, map[string]any{"message": strings.TrimPrefix(suffix, "/") + "ed"})
	case suffix == "/placement" && method == http.MethodPut:
		g["placement"] = body
		writeJSON(w, 200, map[string]any{"placement": body, "result": map[string]any{"matched": 0}})
	default:
		apiError(w, 404, "route_not_found", "no such endpoint")
	}
}

func (s *Server) fwRule(w http.ResponseWriter, method string, e *extState, id string, enabled bool, body map[string]any) {
	for _, g := range e.groups {
		rules := g["rules"].([]any)
		for i, it := range rules {
			rule := it.(map[string]any)
			if strconv.Itoa(num(rule["id"])) != id {
				continue
			}
			switch {
			case enabled:
				rule["enabled"] = body["enabled"]
				if body["enabled"] == false {
					rule["provider_rule_id"] = ""
				} else {
					rule["provider_rule_id"] = "stolops:r" + id
				}
			case method == http.MethodPut:
				for _, k := range []string{"name", "description", "direction", "protocol", "action", "port_from", "port_to", "targets"} {
					rule[k] = body[k]
				}
			case method == http.MethodDelete:
				g["rules"] = append(rules[:i], rules[i+1:]...)
				writeJSON(w, 200, map[string]any{"message": "deleted"})
				return
			}
			writeJSON(w, 200, map[string]any{"rule": rule})
			return
		}
	}
	apiError(w, 404, "resource_not_found", "no such rule")
}

func (s *Server) accessList(w http.ResponseWriter, method string, e *extState, id string, entries bool, body map[string]any) {
	l, ok := e.lists[id]
	if !ok {
		apiError(w, 404, "resource_not_found", "no such list")
		return
	}
	switch {
	case entries && method == http.MethodPost:
		value := str(body["value"])
		if body["kind"] == "cidr" {
			if _, n, err := net.ParseCIDR(value); err == nil {
				value = n.String()
			}
		}
		en := map[string]any{"id": fmt.Sprintf("wle-%016d", s.next()), "kind": body["kind"], "value": value, "comment": body["comment"],
			"enabled": true, "addresses": []any{value}}
		e.entries[id] = append(e.entries[id], en)
		l["revision"] = num(l["revision"]) + 1
		writeJSON(w, 201, en)
	case method == http.MethodGet:
		out := map[string]any{}
		for k, v := range l {
			out[k] = v
		}
		list := []any{}
		for _, en := range e.entries[id] {
			list = append(list, en)
		}
		out["entries"] = list
		writeJSON(w, 200, out)
	case method == http.MethodPut:
		if n := str(body["name"]); n != "" {
			l["name"] = n
		}
		l["description"] = body["description"]
		if body["labels"] != nil {
			l["labels"] = body["labels"]
		}
		writeJSON(w, 200, l)
	case method == http.MethodDelete:
		delete(e.lists, id)
		delete(e.entries, id)
		writeJSON(w, 200, map[string]any{"status": "deleted"})
	}
}

func (s *Server) dnsZone(w http.ResponseWriter, method string, e *extState, id, suffix string, body map[string]any) {
	z, ok := e.zones[id]
	if !ok {
		apiError(w, 404, "resource_not_found", "no such zone")
		return
	}
	switch {
	case suffix == "" && method == http.MethodDelete:
		delete(e.zones, id)
		writeJSON(w, 200, map[string]any{"message": "deleted"})
	case suffix == "/pdns" && method == http.MethodGet:
		writeJSON(w, 200, map[string]any{"zone_id": num(id), "zone": map[string]any{"kind": "Native", "dnssec": z["dnssec"],
			"nameservers": []any{"ns1.example.net.", "ns2.example.net."}}})
	case suffix == "/pdns" && method == http.MethodPatch:
		z["dnssec"] = body["dnssec"]
		writeJSON(w, 200, map[string]any{"zone_id": num(id)})
	case suffix == "/records" && method == http.MethodGet:
		var out []any
		for _, rec := range e.records {
			if strconv.Itoa(num(rec["zone_id"])) == id {
				out = append(out, rec)
			}
		}
		writeJSON(w, 200, map[string]any{"records": out})
	case suffix == "/records" && method == http.MethodPost:
		name := strings.ToLower(str(body["name"]))
		zone := str(z["name"])
		fqdn := zone
		if name != "@" && name != "" {
			fqdn = name + "." + zone
		}
		rid := strconv.Itoa(s.next())
		ttl := num(body["ttl"])
		if ttl <= 0 {
			ttl = 300
		}
		rec := map[string]any{"id": num(rid), "zone_id": num(id), "name": fqdn, "fqdn": fqdn, "type": body["type"], "ttl": ttl,
			"proxied": body["proxied"] == true, "values": body["values"]}
		e.records[rid] = rec
		writeJSON(w, 201, map[string]any{"record": rec})
	default:
		apiError(w, 404, "route_not_found", "no such endpoint")
	}
}

func (c *managed) startOp(kind string) {
	c.opID = fmt.Sprintf("op-%s-%s", kind, c.data["id"])
	c.pending = Steps
}

func (c *managed) operation() map[string]any {
	status := "succeeded"
	if c.pending > 0 {
		status = "running"
	}
	return map[string]any{"id": c.opID, "kind": "op", "status": status}
}

func (c *managed) advance() {
	if c.pending > 0 {
		c.pending--
		if c.pending == 0 && c.target != "" {
			c.data["status"] = c.target
		}
	}
}

func (s *Server) orderDB(w http.ResponseWriter, e *extState, body map[string]any) {
	id := fmt.Sprintf("dbc-%024d", s.next())
	nodes := max(num(body["nodes"]), 1)
	version := str(body["version"])
	if version == "" {
		version = "17.6"
	}
	c := &managed{target: "ready", share: max(num(body["cpu_share"]), 100)}
	if share := num(body["cpu_share"]); share > 0 {
		c.share = share
	}
	c.data = map[string]any{"id": id, "name": body["name"], "full_name": "prod-" + str(body["name"]) + "-c1", "engine": body["engine"],
		"version": version, "status": "provisioning", "desired_nodes": nodes, "ca_cert": "-----BEGIN CERTIFICATE-----",
		"tariff": map[string]any{"id": body["tariff_id"], "name": "DB"}, "location": map[string]any{"id": "fr-gra"},
		"endpoints": []any{map[string]any{"kind": "primary", "hosts": []any{"10.64.0.10"}, "port": 5000, "uri": "postgresql://app@10.64.0.10:5000/app"}}}
	for i := range nodes {
		c.nodes = append(c.nodes, map[string]any{"id": fmt.Sprintf("node-%d", i+1), "name": fmt.Sprintf("n%d", i+1), "status": "online",
			"engine": map[string]any{"role": map[bool]string{true: "primary", false: "replica"}[i == 0]}})
	}
	c.startOp("bootstrap")
	e.dbs[id] = c
	writeJSON(w, 201, map[string]any{"cluster": c.data, "operation": c.operation()})
}

func (s *Server) dbCluster(w http.ResponseWriter, method string, e *extState, id, suffix string, body map[string]any) {
	c, ok := e.dbs[id]
	if !ok {
		apiError(w, 404, "resource_not_found", "no such cluster")
		return
	}
	switch {
	case suffix == "" && method == http.MethodGet:
		c.advance()
		if c.data["status"] == "gone" {
			delete(e.dbs, id)
			apiError(w, 404, "resource_not_found", "no such cluster")
			return
		}
		writeJSON(w, 200, map[string]any{"cluster": c.data, "nodes": c.nodes, "operation": c.operation()})
	case suffix == "" && method == http.MethodDelete:
		c.data["status"], c.target = "deleting", "gone"
		c.startOp("delete")
		writeJSON(w, 202, map[string]any{"operation": c.operation()})
	case suffix == "/upgrade":
		c.data["version"] = body["version"]
		c.startOp("upgrade")
		writeJSON(w, 202, map[string]any{"operation": c.operation()})
	case suffix == "/parameters":
		c.startOp("parameters")
		writeJSON(w, 202, map[string]any{"operation": c.operation()})
	case suffix == "/credentials":
		writeJSON(w, 200, map[string]any{"superuser": map[string]any{"username": "postgres", "password": "s3cret"},
			"owner": map[string]any{"username": "app", "password": "app-pass"}, "database": "app"})
	default:
		apiError(w, 404, "route_not_found", "no such endpoint")
	}
}

func (s *Server) dbNodes(w http.ResponseWriter, method string, e *extState, id, what, node string, body map[string]any) {
	c, ok := e.dbs[id]
	if !ok {
		apiError(w, 404, "resource_not_found", "no such cluster")
		return
	}
	switch {
	case what == "tariff":
		c.data["tariff"] = map[string]any{"id": body["tariff_id"], "name": "DB"}
	case method == http.MethodPost:
		for range num(body["count"]) {
			n := len(c.nodes) + 1
			c.nodes = append(c.nodes, map[string]any{"id": fmt.Sprintf("node-%d", n), "name": fmt.Sprintf("n%d", n), "status": "online",
				"engine": map[string]any{"role": "replica"}})
		}
	case method == http.MethodDelete:
		for i, n := range c.nodes {
			if n["id"] == node {
				if n["engine"].(map[string]any)["role"] == "primary" {
					apiError(w, 409, "node_is_primary", "switch over first")
					return
				}
				c.nodes = append(c.nodes[:i], c.nodes[i+1:]...)
			}
		}
	}
	c.data["desired_nodes"] = len(c.nodes)
	c.startOp("scale")
	writeJSON(w, 202, map[string]any{"operation": c.operation()})
}

func (s *Server) orderK8s(w http.ResponseWriter, e *extState, body map[string]any) {
	id := fmt.Sprintf("kc-%024d", s.next())
	cp := body["control_plane"].(map[string]any)
	pools := []any{map[string]any{"name": "cp", "role": "server", "count": cp["count"], "tariff": map[string]any{"id": cp["tariff_id"]}}}
	for _, it := range body["pools"].([]any) {
		p := it.(map[string]any)
		pool := map[string]any{"name": p["name"], "role": "agent", "count": p["count"], "tariff": map[string]any{"id": p["tariff_id"]}}
		if l, ok := p["labels"].(map[string]any); ok && len(l) > 0 {
			pool["labels"] = l
		}
		if t, ok := p["taints"].([]any); ok && len(t) > 0 {
			pool["taints"] = t
		}
		pools = append(pools, pool)
	}
	c := &managed{target: "ready", share: 100}
	c.data = map[string]any{"id": id, "name": body["name"], "full_name": "prod-" + str(body["name"]) + "-c1", "version": "v1.35.4+rke2r1",
		"status": "provisioning", "initialized": true, "api_url": "https://192.0.2.50:6443", "ca_cert": "-----BEGIN CERTIFICATE-----",
		"network_id": "default:c1", "location": map[string]any{"id": "fr-gra"}, "api": map[string]any{"mode": "ip", "status": "published"},
		"spec": map[string]any{"pools": pools}}
	c.startOp("bootstrap")
	e.k8s[id] = c
	writeJSON(w, 201, map[string]any{"cluster": c.data, "operation": c.operation()})
}

func (s *Server) k8sCluster(w http.ResponseWriter, method string, e *extState, id, suffix string, body map[string]any) {
	c, ok := e.k8s[id]
	if !ok {
		apiError(w, 404, "resource_not_found", "no such cluster")
		return
	}
	switch {
	case suffix == "" && method == http.MethodGet:
		c.advance()
		if c.data["status"] == "gone" {
			delete(e.k8s, id)
			apiError(w, 404, "resource_not_found", "no such cluster")
			return
		}
		writeJSON(w, 200, map[string]any{"cluster": c.data, "operation": c.operation()})
	case suffix == "/kubeconfig":
		writeJSON(w, 200, map[string]any{"kind": "admin", "api_url": c.data["api_url"], "kubeconfig": "apiVersion: v1\nkind: Config\n"})
	case suffix == "/upgrade":
		c.data["version"] = body["version"]
		c.startOp("upgrade")
		writeJSON(w, 202, map[string]any{"operation": c.operation()})
	}
}

func (s *Server) k8sPools(w http.ResponseWriter, method string, e *extState, id, pool string, scale, pools bool, body map[string]any) {
	c, ok := e.k8s[id]
	if !ok {
		apiError(w, 404, "resource_not_found", "no such cluster")
		return
	}
	spec := c.data["spec"].(map[string]any)
	list := spec["pools"].([]any)
	switch {
	case !pools && method == http.MethodDelete:
		c.data["status"], c.target = "deleting", "gone"
		c.startOp("delete")
		writeJSON(w, 202, map[string]any{})
		return
	case scale:
		for _, it := range list {
			if p := it.(map[string]any); p["name"] == pool {
				p["count"] = body["count"]
			}
		}
	case pool == "" && method == http.MethodPost:
		pool := map[string]any{"name": body["name"], "role": "agent", "count": body["count"],
			"tariff": map[string]any{"id": body["tariff_id"]}}
		if l, ok := body["labels"].(map[string]any); ok && len(l) > 0 {
			pool["labels"] = l
		}
		if t, ok := body["taints"].([]any); ok && len(t) > 0 {
			pool["taints"] = t
		}
		list = append(list, pool)
	case method == http.MethodDelete:
		for _, it := range list {
			if p := it.(map[string]any); p["name"] == pool {
				p["count"] = 0
			}
		}
	}
	spec["pools"] = list
	c.startOp("scale")
	writeJSON(w, 202, map[string]any{"operation": c.operation()})
}

func (s *Server) lbPool(w http.ResponseWriter, method string, e *extState, id string, nodes bool, node string, body map[string]any) {
	pool, ok := e.pools[id]
	if !ok {
		apiError(w, 404, "balancer_not_found", "no such load balancer")
		return
	}
	list := pool["nodes"].([]any)
	switch {
	case !nodes && method == http.MethodGet:
		writeJSON(w, 200, pool)
	case !nodes && method == http.MethodPut:
		for k, v := range body {
			pool[k] = v
		}
		writeJSON(w, 200, pool)
	case !nodes && method == http.MethodDelete:
		delete(e.pools, id)
		for rid, rt := range e.routes {
			if rt["pool_id"] == id {
				delete(e.routes, rid)
			}
		}
		w.WriteHeader(204)
	case nodes && method == http.MethodPost:
		for range num(body["count"]) {
			list = append(list, map[string]any{"id": fmt.Sprintf("node-%d", s.next()), "state": "online", "online": true,
				"public_ips": []any{fmt.Sprintf("192.0.2.%d", s.next())}, "created_at": "2026-12-02T10:00:00Z"})
		}
		pool["nodes"] = list
		writeJSON(w, 201, map[string]any{"pool": pool})
	case nodes && method == http.MethodDelete:
		var kept []any
		for _, n := range list {
			if n.(map[string]any)["id"] != node {
				kept = append(kept, n)
			}
		}
		pool["nodes"] = kept
		writeJSON(w, 200, map[string]any{"pool": pool})
	}
}

func (s *Server) ingress(w http.ResponseWriter, method string, e *extState, kind, id string, body map[string]any) {
	store := e.upstreams
	prefix := "upstream-"
	if kind == "routes" {
		store, prefix = e.routes, "route-"
	}
	switch {
	case id == "" && method == http.MethodPost:
		nid := fmt.Sprintf("%s%024d", prefix, s.next())
		body["id"] = nid
		store[nid] = body
		writeJSON(w, 200, body)
	case id != "":
		cur, ok := store[id]
		if !ok {
			apiError(w, 404, "resource_not_found", "not found")
			return
		}
		switch method {
		case http.MethodGet:
			writeJSON(w, 200, cur)
		case http.MethodPut:
			body["id"] = id
			store[id] = body
			writeJSON(w, 200, body)
		case http.MethodDelete:
			delete(store, id)
			w.WriteHeader(204)
		}
	}
}
