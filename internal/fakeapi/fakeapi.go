// Package fakeapi is an in-memory stand-in for the PirateTM customer cloud
// API, used by the provider's tests. It follows the shapes of the real API
// (lists as {"items": […]}, errors as {"error": {"code", "message"}},
// infrastructure answers passed through the /cloud/proxy/ prefix) and makes
// asynchronous work — servers starting, networks being made — finish after a
// few reads, the way the platform does.
package fakeapi

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Token is the API token the fake accepts.
const Token = "tvp_testtoken000000000000000000000000000000"

// DefaultProject is the id of the account's default project.
const DefaultProject = "11111111-1111-4111-8111-111111111111"

// Steps is how many reads an asynchronous change takes to finish.
const Steps = 2

// Server is a running fake API.
type Server struct {
	*httptest.Server

	mu       sync.Mutex
	seq      int
	projects map[string]*project
	// Requests counts the calls per "METHOD path-pattern" (tests assert on it).
	Requests map[string]int
}

type project struct {
	ID          string
	Name        string
	Description string
	Status      string
	pending     int
	networks    map[string]*network
	keys        map[string]map[string]any
	servers     map[string]*vps
	ips         []map[string]any
	ext         *extState
}

type network struct {
	view    map[string]any
	pending int
	gone    bool
}

type vps struct {
	data    map[string]any
	pending int
	target  string
	tariff  string
	image   string
	share   int
	disks   []map[string]any
	backups map[string]any
}

// New starts a fake API with one ready default project.
func New() *Server {
	s := &Server{projects: map[string]*project{}, Requests: map[string]int{}}
	s.projects[DefaultProject] = newProject(DefaultProject, "", "ready")
	s.Server = httptest.NewServer(http.HandlerFunc(s.handle))
	return s
}

func newProject(id, name, status string) *project {
	p := &project{ID: id, Name: name, Status: status, networks: map[string]*network{}, keys: map[string]map[string]any{},
		servers: map[string]*vps{}, ext: newExtState()}
	p.networks["default:c1"] = &network{view: map[string]any{"id": "default:c1", "title": "Project network", "default": true,
		"locations": []any{location("fr-gra")}, "cidr": "10.64.0.0/22", "status": "ready", "servers": 0}}
	return p
}

func location(id string) map[string]any {
	return map[string]any{"id": id, "country": "FR", "city": "Gravelines"}
}

func (s *Server) next() int {
	s.seq++
	return s.seq
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func apiError(w http.ResponseWriter, status int, code, message string) {
	writeJSON(w, status, map[string]any{"error": map[string]any{"code": code, "message": message}})
}

func items(list []any) map[string]any {
	if list == nil {
		list = []any{}
	}
	return map[string]any{"items": list, "total": len(list)}
}

var (
	reVPS       = regexp.MustCompile(`^/api/v1/cloud/proxy/vps/servers/([0-9]+)(/.*)?$`)
	reVPSExtra  = regexp.MustCompile(`^/api/v1/cloud/vps/([0-9]+)(/.*)?$`)
	reNetwork   = regexp.MustCompile(`^/api/v1/cloud/networks/([^/]+)$`)
	reKey       = regexp.MustCompile(`^/api/v1/cloud/proxy/ssh-keys/([^/]+)$`)
	reProject   = regexp.MustCompile(`^/api/v1/cloud/projects/([^/]+)$`)
	reIDs       = regexp.MustCompile(`[0-9a-f-]{36}`)
	reNumbers   = regexp.MustCompile(`/[0-9]+(/|$)`)
	reAddresses = regexp.MustCompile(`/[0-9]+\.[0-9]+\.[0-9]+\.[0-9]+`)
)

func (s *Server) count(r *http.Request) {
	key := r.URL.Path
	key = reIDs.ReplaceAllString(key, "{id}")
	key = reAddresses.ReplaceAllString(key, "/{address}")
	key = reNumbers.ReplaceAllString(key, "/{n}$1")
	s.Requests[r.Method+" "+key]++
}

// Count is how many times a call was made ("METHOD pattern").
func (s *Server) Count(key string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.Requests[key]
}

func (s *Server) handle(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.count(r)
	if r.Header.Get("Authorization") != "Bearer "+Token {
		apiError(w, http.StatusUnauthorized, "invalid_token", "the API token is invalid or revoked")
		return
	}
	var body map[string]any
	if r.Body != nil && r.ContentLength != 0 {
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil && err.Error() != "EOF" {
			apiError(w, http.StatusBadRequest, "invalid_json", err.Error())
			return
		}
	}
	path := r.URL.Path
	// Calls without a project.
	switch {
	case path == "/api/v1/public/cloud/locations" && r.Method == http.MethodGet:
		writeJSON(w, 200, items([]any{
			map[string]any{"id": "fr-gra", "country": "FR", "city": "Gravelines", "media": []any{"nvme"},
				"cpus": []any{map[string]any{"model": "Intel Xeon E5-1650 v4", "arch": "x86_64"}}},
			map[string]any{"id": "de-fra", "country": "DE", "city": "Frankfurt", "media": []any{"nvme", "hdd"}},
		}))
		return
	case path == "/api/v1/cloud/projects" && r.Method == http.MethodGet:
		s.listProjects(w)
		return
	case path == "/api/v1/cloud/projects" && r.Method == http.MethodPost:
		id := fmt.Sprintf("22222222-2222-4222-8222-%012d", s.next())
		p := newProject(id, str(body["name"]), "bootstrapping")
		p.Description, p.pending = str(body["description"]), Steps
		s.projects[id] = p
		writeJSON(w, http.StatusAccepted, s.projectView(p))
		return
	}
	if m := reProject.FindStringSubmatch(path); m != nil {
		p, ok := s.projects[m[1]]
		if !ok || p.Status == "deleted" {
			apiError(w, 404, "cloud_project_not_found", "no such project")
			return
		}
		switch r.Method {
		case http.MethodPatch:
			if v, ok := body["name"]; ok {
				p.Name = str(v)
			}
			if v, ok := body["description"]; ok {
				p.Description = str(v)
			}
			writeJSON(w, 200, s.projectView(p))
		case http.MethodDelete:
			if len(p.servers) > 0 {
				writeJSON(w, 409, map[string]any{"error": map[string]any{"code": "project_not_empty",
					"message": "the project still has resources", "fields": map[string]any{"vps": strconv.Itoa(len(p.servers))}}})
				return
			}
			p.Status, p.pending = "deleting", Steps
			writeJSON(w, http.StatusAccepted, s.projectView(p))
		default:
			apiError(w, 405, "method_not_allowed", "no such method")
		}
		return
	}
	pid := r.Header.Get("X-Cloud-Project")
	if pid == "" {
		pid = DefaultProject
	}
	p, ok := s.projects[pid]
	if !ok || p.Status == "deleted" {
		apiError(w, 404, "cloud_project_not_found", "no such project")
		return
	}
	s.handleProject(w, r, p, body)
}

func (s *Server) projectView(p *project) map[string]any {
	return map[string]any{"project_id": p.ID, "name": p.Name, "description": p.Description, "own": true,
		"default": p.ID == DefaultProject, "role": "owner", "status": p.Status, "currency": "EUR",
		"created_at": "2026-12-01T10:00:00Z"}
}

func (s *Server) listProjects(w http.ResponseWriter) {
	ids := make([]string, 0, len(s.projects))
	for id := range s.projects {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	var out []any
	for _, id := range ids {
		p := s.projects[id]
		if p.pending > 0 {
			p.pending--
			if p.pending == 0 {
				switch p.Status {
				case "bootstrapping":
					p.Status = "ready"
				case "deleting":
					p.Status = "deleted"
				}
			}
		}
		if p.Status == "deleted" {
			continue
		}
		out = append(out, s.projectView(p))
	}
	writeJSON(w, 200, items(out))
}

func str(v any) string {
	s, _ := v.(string)
	return s
}

func num(v any) int {
	switch n := v.(type) {
	case float64:
		return int(n)
	case int:
		return n
	case string:
		i, _ := strconv.Atoi(n)
		return i
	}
	return 0
}

func (s *Server) handleProject(w http.ResponseWriter, r *http.Request, p *project, body map[string]any) {
	path, method := r.URL.Path, r.Method
	switch {
	case path == "/api/v1/cloud/project" && method == http.MethodGet:
		writeJSON(w, 200, map[string]any{"id": p.ID, "name": p.Name, "status": p.Status, "currency": "EUR"})
	case path == "/api/v1/cloud/tariffs" && method == http.MethodGet:
		service := r.URL.Query().Get("service")
		loc := []any{map[string]any{"id": "fr-gra", "country": "FR", "city": "Gravelines", "available": true, "currency": "EUR", "monthly_minor": 499}}
		writeJSON(w, 200, items([]any{
			map[string]any{"id": "t-large", "service": service, "name": "Large", "cpu": 4, "ram_mb": 8192, "ram_gb": 8, "disk_gb": 80,
				"nodes_min": 1, "nodes_max": 5, "nodes_default": 3, "cpu_share_min": 10, "currency": "EUR", "monthly_minor": 2999, "locations": loc},
			map[string]any{"id": "t-start", "service": service, "name": "Start", "cpu": 1, "ram_mb": 1024, "ram_gb": 1, "disk_gb": 20,
				"nodes_min": 1, "nodes_max": 3, "nodes_default": 1, "cpu_share_min": 10, "currency": "EUR", "monthly_minor": 499, "locations": loc},
		}))
	case path == "/api/v1/cloud/images" && method == http.MethodGet:
		writeJSON(w, 200, items([]any{
			map[string]any{"id": "debian-12", "name": "Debian 12", "family": "debian", "version": "12"},
			map[string]any{"id": "debian-13", "name": "Debian 13", "family": "debian", "version": "13"},
			map[string]any{"id": "ubuntu-24.04", "name": "Ubuntu 24.04", "family": "ubuntu", "version": "24.04"},
			map[string]any{"id": "win-2025", "name": "Windows Server 2025", "family": "windows", "version": "Server 2025", "min_ram_mb": 4096},
		}))
	case path == "/api/v1/cloud/public-ips/countries" && method == http.MethodGet:
		writeJSON(w, 200, items([]any{
			map[string]any{"country": "DE", "currency": "EUR", "monthly_minor": 239, "available": true},
			map[string]any{"country": "NL", "currency": "EUR", "monthly_minor": 239, "available": false, "waitable": true, "reason": "no_free"},
		}))
	case path == "/api/v1/cloud/networks":
		s.networks(w, method, p, body)
	case reNetwork.MatchString(path) && method == http.MethodDelete:
		id := reNetwork.FindStringSubmatch(path)[1]
		n, ok := p.networks[id]
		if !ok || n.gone || n.view["default"] == true {
			apiError(w, 404, "network_not_found", "no such network in your project")
			return
		}
		for _, v := range p.servers {
			if str(v.data["network"]) == id {
				apiError(w, 409, "network_in_use", "servers sit on this network: move or delete them first")
				return
			}
		}
		n.view["status"], n.pending = "deleting", Steps
		w.WriteHeader(http.StatusNoContent)
	case path == "/api/v1/cloud/proxy/ssh-keys" && method == http.MethodGet:
		var out []any
		for _, k := range p.keys {
			out = append(out, k)
		}
		writeJSON(w, 200, map[string]any{"ssh_keys": out})
	case path == "/api/v1/cloud/proxy/ssh-keys" && method == http.MethodPost:
		id := strconv.Itoa(s.next())
		k := map[string]any{"id": num(id), "project_id": "tv-test", "name": str(body["name"]), "public_key": str(body["public_key"]),
			"fingerprint": "SHA256:fake" + id, "created_at": "2026-12-01T10:00:00Z"}
		p.keys[id] = k
		writeJSON(w, 201, k)
	case reKey.MatchString(path) && method == http.MethodDelete:
		id := reKey.FindStringSubmatch(path)[1]
		if _, ok := p.keys[id]; !ok {
			writeJSON(w, 404, map[string]any{"error": "ssh key not found"})
			return
		}
		delete(p.keys, id)
		writeJSON(w, 200, map[string]any{"message": "deleted"})
	case path == "/api/v1/cloud/vps" && method == http.MethodPost:
		s.orderVPS(w, p, body)
	case path == "/api/v1/cloud/proxy/vps/servers" && method == http.MethodGet:
		var out []any
		for _, v := range p.servers {
			out = append(out, v.data)
		}
		writeJSON(w, 200, map[string]any{"servers": out})
	case path == "/api/v1/cloud/proxy/networks/public-ips/vps" && method == http.MethodGet:
		writeJSON(w, 200, map[string]any{"addresses": p.ips})
	case reVPS.MatchString(path):
		m := reVPS.FindStringSubmatch(path)
		s.vpsProxy(w, method, p, m[1], m[2], body)
	case reVPSExtra.MatchString(path):
		m := reVPSExtra.FindStringSubmatch(path)
		s.vpsExtra(w, method, p, m[1], m[2], body)
	default:
		if s.extra(w, r, p, body) {
			return
		}
		apiError(w, 404, "route_not_found", "no such endpoint: "+method+" "+path)
	}
}

func (s *Server) networks(w http.ResponseWriter, method string, p *project, body map[string]any) {
	switch method {
	case http.MethodGet:
		ids := make([]string, 0, len(p.networks))
		for id := range p.networks {
			ids = append(ids, id)
		}
		sort.Strings(ids)
		var out []any
		for _, id := range ids {
			n := p.networks[id]
			if n.pending > 0 {
				n.pending--
				if n.pending == 0 {
					if n.view["status"] == "deleting" {
						n.gone = true
					} else {
						n.view["status"] = "ready"
					}
				}
			}
			if n.gone {
				continue
			}
			out = append(out, n.view)
		}
		writeJSON(w, 200, items(out))
	case http.MethodPost:
		title := str(body["title"])
		for _, n := range p.networks {
			if !n.gone && strings.EqualFold(str(n.view["title"]), title) {
				apiError(w, 409, "network_title_taken", "you already have a network with this name")
				return
			}
		}
		id := fmt.Sprintf("net-%d", s.next())
		n := &network{view: map[string]any{"id": id, "title": title, "default": false,
			"locations": []any{location(str(body["location"]))}, "cidr": "10.70.0.0/24", "status": "pending", "servers": 0,
			"created_at": time.Now().UTC().Format(time.RFC3339)}, pending: Steps}
		p.networks[id] = n
		writeJSON(w, 201, n.view)
	default:
		apiError(w, 405, "method_not_allowed", "no such method")
	}
}

func (s *Server) orderVPS(w http.ResponseWriter, p *project, body map[string]any) {
	if str(body["tariff_id"]) == "" || str(body["image"]) == "" || str(body["location"]) == "" || str(body["name"]) == "" {
		writeJSON(w, 422, map[string]any{"error": map[string]any{"code": "validation_failed", "message": "check the fields",
			"fields": map[string]any{"name": "required"}}})
		return
	}
	n := s.next()
	id := strconv.Itoa(1000 + n)
	serverID := fmt.Sprintf("vps-%d", n)
	v := &vps{pending: Steps, target: "running", tariff: str(body["tariff_id"]), image: str(body["image"]), share: 100}
	if share := num(body["cpu_share"]); share > 0 {
		v.share = share
	}
	v.data = map[string]any{"id": num(id), "server_id": serverID, "name": str(body["name"]), "status": "creating",
		"ip": "", "private_ip": fmt.Sprintf("10.64.0.%d", 10+n), "os": str(body["image"]), "os_name": "Debian GNU/Linux",
		"cpu": 1, "ram": 1024, "storage": 20, "project_id": "tv-test", "tags": []any{}, "network": str(body["network_id"]),
		"created_at": "2026-12-01T10:00:00Z", "updated_at": "2026-12-01T10:00:00Z", "locked": false}
	p.servers[id] = v
	if country := str(body["public_ip_country"]); country != "" {
		count := max(num(body["public_ip_count"]), 1)
		for i := range count {
			p.ips = append(p.ips, map[string]any{"assignment_id": s.next(), "address": fmt.Sprintf("203.0.113.%d", 10*n+i),
				"vps_server_id": num(id), "status": "applied", "country": strings.ToUpper(country), "family": 4})
		}
	}
	answer := map[string]any{"server": map[string]any{"id": 0, "server_id": serverID, "name": str(body["name"]), "status": "creating"}}
	if strings.HasPrefix(str(body["image"]), "win") {
		pass := str(body["password"])
		if pass == "" {
			pass = "Generated-Passw0rd!"
		}
		answer["access"] = map[string]any{"username": "Administrator", "password": pass, "pending": true}
	}
	writeJSON(w, 201, answer)
}

// advance moves a server one step toward the status it is going to.
func (v *vps) advance() {
	if v.pending > 0 {
		v.pending--
		if v.pending == 0 {
			v.data["status"] = v.target
		}
	}
}

func (s *Server) vpsProxy(w http.ResponseWriter, method string, p *project, id, suffix string, body map[string]any) {
	v, ok := p.servers[id]
	if !ok {
		writeJSON(w, 404, map[string]any{"error": "Server not found"})
		return
	}
	// Time passes with every read of the server.
	if method == http.MethodGet {
		v.advance()
	}
	switch {
	case suffix == "" && method == http.MethodGet:
		if v.data["status"] == "deleted" {
			delete(p.servers, id)
			writeJSON(w, 404, map[string]any{"error": "Server not found"})
			return
		}
		writeJSON(w, 200, v.data)
	case suffix == "" && method == http.MethodDelete:
		v.data["status"], v.target, v.pending = "deleting", "deleted", Steps
		var kept []map[string]any
		for _, a := range p.ips {
			if strconv.Itoa(num(a["vps_server_id"])) != id {
				kept = append(kept, a)
			}
		}
		p.ips = kept
		writeJSON(w, 200, map[string]any{"message": "deleting"})
	case suffix == "/name" && method == http.MethodPut:
		v.data["name"] = str(body["name"])
		writeJSON(w, 200, v.data)
	case (suffix == "/start" || suffix == "/stop" || suffix == "/restart") && method == http.MethodPost:
		v.target, v.pending = "running", Steps
		if suffix == "/stop" {
			v.target = "stopped"
		}
		writeJSON(w, 200, map[string]any{"message": "ok"})
	case suffix == "/reinstall" && method == http.MethodGet:
		state := "done"
		if v.data["status"] == "reinstalling" {
			state = "running"
		}
		writeJSON(w, 200, map[string]any{"state": state, "image": v.image})
	case suffix == "/resize" && method == http.MethodGet:
		writeJSON(w, 200, map[string]any{"state": "done"})
	case suffix == "/disks" && method == http.MethodGet:
		writeJSON(w, 200, map[string]any{"disks": append([]map[string]any{{"key": "scsi0", "size_gb": 20, "boot": true, "media": "nvme"}}, v.disks...)})
	default:
		apiError(w, 404, "route_not_found", "no such endpoint")
	}
}

func (s *Server) vpsExtra(w http.ResponseWriter, method string, p *project, id, suffix string, body map[string]any) {
	v, ok := p.servers[id]
	if !ok {
		apiError(w, 404, "vps_not_found", "no such server in your project")
		return
	}
	switch {
	case suffix == "/tariff" && method == http.MethodPost:
		v.tariff = str(body["tariff_id"])
		writeJSON(w, 202, map[string]any{"tariff_id": v.tariff, "state": "running", "restarts": true})
	case suffix == "/cpu-share" && method == http.MethodGet:
		writeJSON(w, 200, map[string]any{"cpu_share": v.share, "cpu_share_min": 10, "available_at": nil})
	case suffix == "/cpu-share" && method == http.MethodPost:
		v.share = num(body["cpu_share"])
		writeJSON(w, 202, map[string]any{"cpu_share": v.share, "state": "running"})
	case suffix == "/reinstall" && method == http.MethodPost:
		v.image = str(body["image"])
		v.data["status"], v.target, v.pending = "reinstalling", "running", Steps
		writeJSON(w, 202, map[string]any{"message": "reinstalling"})
	case suffix == "/password" && method == http.MethodPost:
		writeJSON(w, 200, map[string]any{"username": "root", "password": str(body["password"])})
	case suffix == "/public-ips" && method == http.MethodPost:
		country := strings.ToUpper(str(body["country"]))
		if country == "NL" && body["wait"] != true {
			apiError(w, 409, "ip_country_unavailable", "no address of this country is free now")
			return
		}
		addr := fmt.Sprintf("198.51.100.%d", s.next())
		p.ips = append(p.ips, map[string]any{"assignment_id": s.next(), "address": addr, "vps_server_id": num(id),
			"status": "applied", "country": country, "family": 4})
		writeJSON(w, 201, map[string]any{"address": addr, "country": country, "status": "planned"})
	case strings.HasPrefix(suffix, "/public-ips/") && method == http.MethodDelete:
		addr := strings.TrimPrefix(suffix, "/public-ips/")
		for i, a := range p.ips {
			if str(a["address"]) == addr && strconv.Itoa(num(a["vps_server_id"])) == id {
				p.ips = append(p.ips[:i], p.ips[i+1:]...)
				w.WriteHeader(204)
				return
			}
		}
		apiError(w, 404, "ip_not_found", "the server has no such address")
	case suffix == "/disks" && method == http.MethodPost:
		d := map[string]any{"key": fmt.Sprintf("scsi%d", len(v.disks)+1), "size_gb": num(body["size_gb"]), "media": "nvme"}
		v.disks = append(v.disks, d)
		writeJSON(w, 201, d)
	case strings.HasSuffix(suffix, "/resize") && strings.HasPrefix(suffix, "/disks/") && method == http.MethodPost:
		key := strings.TrimSuffix(strings.TrimPrefix(suffix, "/disks/"), "/resize")
		for _, d := range v.disks {
			if d["key"] == key {
				d["size_gb"] = num(body["size_gb"])
				writeJSON(w, 200, d)
				return
			}
		}
		apiError(w, 404, "disk_not_found", "no such disk")
	case strings.HasPrefix(suffix, "/disks/") && method == http.MethodDelete:
		key := strings.TrimPrefix(suffix, "/disks/")
		for i, d := range v.disks {
			if d["key"] == key {
				v.disks = append(v.disks[:i], v.disks[i+1:]...)
				w.WriteHeader(204)
				return
			}
		}
		apiError(w, 404, "disk_not_found", "no such disk")
	case suffix == "/backups" && method == http.MethodGet:
		writeJSON(w, 200, map[string]any{"policy": v.backups, "backups": []any{}, "restores": []any{}, "max_keep": 14})
	case suffix == "/backups/policy" && method == http.MethodPut:
		enabled := true
		if b, ok := body["enabled"].(bool); ok {
			enabled = b
		}
		tz := str(body["timezone"])
		if tz == "" {
			tz = "UTC"
		}
		v.backups = map[string]any{"id": "bkp-" + id, "method": "archive", "every": body["every"], "at": body["at"],
			"weekdays": body["weekdays"], "timezone": tz, "keep": body["keep"], "enabled": enabled,
			"next_run_at": "2026-12-15T03:00:00Z"}
		writeJSON(w, 200, v.backups)
	case suffix == "/backups/policy" && method == http.MethodDelete:
		v.backups = nil
		w.WriteHeader(204)
	default:
		apiError(w, 404, "route_not_found", "no such endpoint")
	}
}

// AddServer makes a running server in the default project, as if it was
// created outside Terraform, and returns its id.
func (s *Server) AddServer(name, image string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := s.next()
	id := strconv.Itoa(1000 + n)
	s.projects[DefaultProject].servers[id] = &vps{target: "running", tariff: "t-start", image: image, share: 100,
		data: map[string]any{"id": num(id), "server_id": fmt.Sprintf("vps-%d", n), "name": name, "status": "running",
			"private_ip": fmt.Sprintf("10.64.0.%d", 10+n), "os": image, "cpu": 1, "ram": 1024, "storage": 20, "project_id": "tv-test",
			"created_at": "2026-11-01T10:00:00Z"}}
	return id
}

// VPSField reads a field of a server of the default project (tests).
func (s *Server) VPSField(id, field string) any {
	s.mu.Lock()
	defer s.mu.Unlock()
	v, ok := s.projects[DefaultProject].servers[id]
	if !ok {
		return nil
	}
	switch field {
	case "tariff":
		return v.tariff
	case "image":
		return v.image
	case "share":
		return v.share
	}
	return v.data[field]
}

// Servers is how many servers the default project has.
func (s *Server) Servers() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.projects[DefaultProject].servers)
}
