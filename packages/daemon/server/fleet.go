//go:build !js

package server

import (
	"context"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"path"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// fleetFiles is the page: index.html at protocol.FleetPath and the files it loads below it.
//
//go:embed fleetui/index.html fleetui/*.css fleetui/*.js
var fleetFiles embed.FS

// fleetTypes are the files the page may load. They do not come from the system's MIME table, which can be wrong on Windows.
var fleetTypes = map[string]string{".css": "text/css; charset=utf-8", ".js": "text/javascript; charset=utf-8"}

const (
	// fleetMaxAge is how long an answer serves everyone who asks, so that open pages do not add up to load on the hosts.
	fleetMaxAge = 2 * time.Second
	// fleetTimeout bounds what one host may take to answer.
	fleetTimeout = 4 * time.Second
)

// fleetState keeps the last FleetStatus.
type fleetState struct {
	mu   sync.Mutex
	last protocol.FleetStatus
}

// fleetHostStatus is daemon.status with the part a balancer adds.
type fleetHostStatus struct {
	protocol.DaemonStatus
	Cluster *protocol.ClusterStatus `json:"cluster"`
}

// fleetStatus lists this daemon and every connected host.
func (d *Daemon) fleetStatus() protocol.FleetStatus {
	d.fleet.mu.Lock()
	defer d.fleet.mu.Unlock()
	if time.Since(d.fleet.last.CollectedAt) < fleetMaxAge {
		return d.fleet.last
	}
	known := map[string]protocol.ConnectedHost{}
	if hosts, err := d.listHosts(); err == nil {
		for _, h := range hosts {
			known[h.ID] = h
		}
	}
	// The answer is for everyone who waits, so it does not end with the request that asked first. The placer bounds its own questions.
	placed := d.conn.placer.Status(context.Background()).Hosts
	ctx, cancel := context.WithTimeout(context.Background(), fleetTimeout)
	defer cancel()
	st := protocol.FleetStatus{Nodes: make([]protocol.FleetNode, len(placed))}
	var wg sync.WaitGroup
	for i, p := range placed {
		wg.Go(func() {
			h := known[p.ID]
			n := protocol.FleetNode{ID: p.ID, ServerID: p.ServerID, Name: p.Name, Version: h.Version, Load: p.Load, Reason: p.Reason, Next: p.Next}
			var s fleetHostStatus
			var err error
			switch {
			case p.ID == "":
				s = d.ownFleetStatus()
			case p.Reason == protocol.PlacementOffline:
				n.State, n.Error, n.Load = protocol.FleetOffline, h.Error, nil
			default:
				err = d.conn.links.Call(ctx, p.ID, protocol.MsgDaemonStatusReq, nil, &s)
			}
			switch {
			case n.State == protocol.FleetOffline:
			case err != nil:
				n.State, n.Error, n.Load = protocol.FleetFailed, err.Error(), nil
			default:
				n.Status, n.Version, n.State = &s.DaemonStatus, s.Version, protocol.FleetActive
				if s.Cluster != nil && s.Cluster.BalancerPID != 0 {
					n.Cluster = s.Cluster
				}
				if s.Draining {
					n.State = protocol.FleetDraining
				}
				if n.Cluster != nil && n.Cluster.Rollout != nil && n.Cluster.Rollout.State == protocol.RolloutRunning {
					n.State = protocol.FleetUpdating
				}
			}
			st.Nodes[i] = n
		})
	}
	wg.Wait()
	st.CollectedAt = time.Now().UTC()
	d.fleet.last = st
	return st
}

func (d *Daemon) ownFleetStatus() fleetHostStatus {
	s := fleetHostStatus{DaemonStatus: protocol.DaemonStatus{
		ServerID: d.cfgMgr.ServerID(), Version: Version, UptimeSec: int64(time.Since(d.startedAt).Seconds()), StartedAt: d.startedAt,
		Sessions: len(d.sessions.List("", false)), RunningSessions: d.runningSessionCount(), Terminals: len(d.terminals.List("")), Draining: d.restartHeld(),
	}}
	if d.agentWorkers != nil {
		workers := d.agentWorkers.Count()
		s.Workers = &workers
	}
	if d.opts.ClusterStatus != nil {
		cluster := d.clusterStatus()
		s.Cluster = &cluster
	}
	return s
}

// handleFleetPage serves the page, which holds no data and so needs no sign-in.
func (d *Daemon) handleFleetPage(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'self'; script-src 'self'; connect-src 'self'; img-src data:; frame-ancestors 'none'; base-uri 'none'; form-action 'none'")
	serveFleetFile(w, r, "index.html", "text/html; charset=utf-8")
}

// handleFleetFile serves a style sheet or script of the page.
func (d *Daemon) handleFleetFile(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("file")
	contentType, ok := fleetTypes[path.Ext(name)]
	if !ok {
		http.NotFound(w, r)
		return
	}
	serveFleetFile(w, r, name, contentType)
}

func serveFleetFile(w http.ResponseWriter, r *http.Request, name, contentType string) {
	body, err := fleetFiles.ReadFile("fleetui/" + name)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	sum := sha256.Sum256(body)
	h := w.Header()
	h.Set("Content-Type", contentType)
	// The daemon behind the address may be replaced at any time, so a browser asks each time whether its copy is still the right one.
	h.Set("Cache-Control", "no-cache")
	h.Set("ETag", `"`+hex.EncodeToString(sum[:8])+`"`)
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("X-Content-Type-Options", "nosniff")
	if r.Header.Get("If-None-Match") == h.Get("ETag") {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	_, _ = w.Write(body)
}

func (d *Daemon) handleFleetData(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if err := d.admitFleetReader(r); err != nil {
		http.Error(w, err.Error(), http.StatusUnauthorized)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(d.fleetStatus())
}

// admitFleetReader applies the rules of a client's hello: being on the tailnet is no credential, and a device sees what its grants allow.
func (d *Daemon) admitFleetReader(r *http.Request) error {
	token, _ := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	token = strings.TrimSpace(token)
	device := strings.HasPrefix(token, deviceTokenPrefix)
	// Reading a page must not use up an invitation.
	if strings.HasPrefix(token, invitationTokenPrefix) || connMetaFor(r.RemoteAddr).needsPairing() && !device {
		return errUnknownDevice
	}
	adm, err := d.admit(token, protocol.ClientBrowser)
	if err != nil {
		return err
	}
	if !slices.Contains(adm.permissions, protocol.PermDaemonRead) {
		return errUnknownDevice
	}
	return nil
}
