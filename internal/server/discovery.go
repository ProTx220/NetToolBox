package server

import (
	"cmp"
	"context"
	"errors"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"nettoolbox/internal/discovery"
	"nettoolbox/internal/driver"
	"nettoolbox/internal/inventory"
)

type found struct {
	discovery.Device
	Vendor string `json:"vendor"`
	Family string `json:"family,omitempty"` // of Ubiquiti: airos, unifi, console, edge
	Driver string `json:"driver,omitempty"` // what to add it with; empty: not by itself
	Known  string `json:"known,omitempty"`  // id of the device in the list at this address
}

// One search at a time: two would share UDP 5678.
var searchBusy sync.Mutex

var searches = []struct {
	vendor string
	scan   func(context.Context, discovery.Options) ([]discovery.Device, error)
}{{"MikroTik", discovery.Scan}, {"Ubiquiti", discovery.ScanUbiquiti}, {"SNMP", discovery.ScanSNMP}}

// handleDiscovery: GET /api/v1/discovery?wait=3 — the MikroTik and Ubiquiti devices, and those with SNMP,
// that answer on the networks of the computer NetToolBox runs on.
func (s *Server) handleDiscovery(w http.ResponseWriter, r *http.Request) {
	wait := 3 * time.Second
	if v, err := strconv.Atoi(r.URL.Query().Get("wait")); err == nil && v >= 1 && v <= 10 {
		wait = time.Duration(v) * time.Second
	}
	if !searchBusy.TryLock() {
		writeError(w, http.StatusConflict, "A search is already running")
		return
	}
	defer searchBusy.Unlock()
	ctx, cancel := context.WithTimeout(r.Context(), wait+2*time.Second)
	defer cancel()

	lists, errs := make([][]discovery.Device, len(searches)), make([]error, len(searches))
	var wg sync.WaitGroup
	for i, x := range searches {
		wg.Go(func() { lists[i], errs[i] = x.scan(ctx, discovery.Options{Wait: wait}) })
	}
	wg.Wait()
	var failed []string
	for i, err := range errs {
		if err != nil && !errors.Is(err, context.Canceled) {
			failed = append(failed, searches[i].vendor+": "+err.Error())
		}
	}
	if len(failed) == len(searches) {
		writeError(w, http.StatusBadGateway, "Search failed: "+strings.Join(failed, "; "))
		return
	}
	list := s.opt.Store.List()
	known := knownHosts(list)
	out := []found{}
	seen := map[string]bool{} // told more by its own protocol
	for i, l := range lists {
		for _, d := range l {
			f := found{Device: d, Vendor: searches[i].vendor}
			if f.Vendor == "SNMP" {
				if d.Port != 0 || !seen[d.IPv4] {
					out = append(out, overSNMP(d, list))
				}
				continue
			}
			seen[d.IPv4], seen[d.From] = true, true
			if f.Vendor == "MikroTik" {
				f.Driver = "routeros"
			} else {
				f.Family = d.Family()
				f.Driver = map[string]string{"airos": "airos", "console": "unifi"}[f.Family]
			}
			if f.Known = known[f.Vendor+" "+d.IPv4]; f.Known == "" {
				f.Known = known[f.Vendor+" "+d.From]
			}
			out = append(out, f)
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"devices": out, "failed": failed})
}

// overSNMP: a device with a driver of its own is better added with that.
func overSNMP(d discovery.Device, list []inventory.Device) found {
	f := found{Device: d, Vendor: cmp.Or(d.Platform, "Device with SNMP"), Driver: "snmp"}
	f.Platform = ""
	if own := map[string]string{"MikroTik": "routeros", "Teltonika": "rutos"}[f.Vendor]; own != "" {
		f.Driver = own
	}
	for _, x := range list {
		h, port := hostOf(x.Host)
		if h != d.IPv4 || x.Parent != "" {
			continue
		}
		// Behind a port of its own there may be another device (port forwarding).
		if n, _ := strconv.Atoi(port); x.Driver == "snmp" && (n == d.Port || n == 161 && d.Port == 0) || x.Driver != "snmp" && d.Port == 0 {
			f.Known = x.ID
			break
		}
	}
	return f
}

func hostOf(addr string) (host, port string) {
	h := strings.TrimPrefix(strings.TrimPrefix(addr, "https://"), "http://")
	if hh, p, err := net.SplitHostPort(h); err == nil {
		return hh, p
	}
	return h, ""
}

// knownHosts: vendor and address -> id. An address alone may belong to a pretend or another device.
func knownHosts(list []inventory.Device) map[string]string {
	out := map[string]string{}
	for _, d := range list {
		drv, ok := driver.Get(d.Driver)
		if !ok {
			continue
		}
		h, _ := hostOf(d.Host)
		k := drv.Info().Vendor + " " + h
		if out[k] == "" || d.Parent == "" { // a console and the gateway in it: the console
			out[k] = d.ID
		}
	}
	return out
}
