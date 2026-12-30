package inbox

import (
	"cmp"
	"context"
	"errors"
	"net"
	"strconv"
	"strings"
	"sync"

	"nettoolbox/internal/discovery"
	"nettoolbox/internal/driver"
	"nettoolbox/internal/inventory"
	"nettoolbox/internal/model"
)

// Thing is a device on the network, as much as it tells anybody.
type Thing struct {
	Name     string `json:"name,omitempty"`
	Vendor   string `json:"vendor,omitempty"`
	Model    string `json:"model,omitempty"`
	Version  string `json:"version,omitempty"`
	MAC      string `json:"mac,omitempty"`
	Address  string `json:"address,omitempty"`
	Port     int    `json:"port,omitempty"` // SNMP: when it is not the usual one
	Software string `json:"software,omitempty"`
	SSID     string `json:"ssid,omitempty"`
	Family   string `json:"family,omitempty"` // of Ubiquiti: airos, unifi, console, edge
	Driver   string `json:"driver,omitempty"` // what to add it with; empty: not by itself
	Factory  bool   `json:"factory,omitempty"`
	Uptime   int64  `json:"uptime,omitempty"`
}

type scan func(context.Context, discovery.Options) ([]discovery.Device, error)

var searches = []struct {
	vendor string
	scan   scan
}{{"MikroTik", discovery.Scan}, {"Ubiquiti", discovery.ScanUbiquiti}, {"SNMP", discovery.ScanSNMP}}

// look asks the networks. failed says which way of asking did not work, and why.
func look(ctx context.Context, opt discovery.Options, snmp bool) (out []Thing, failed []string) {
	lists, errs := make([][]discovery.Device, len(searches)), make([]error, len(searches))
	var wg sync.WaitGroup
	for i, x := range searches {
		if x.vendor == "SNMP" && !snmp {
			continue
		}
		wg.Go(func() { lists[i], errs[i] = x.scan(ctx, opt) })
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil && !errors.Is(err, context.Canceled) {
			failed = append(failed, searches[i].vendor+": "+err.Error())
		}
	}
	seen := map[string]bool{} // told more by its own protocol
	for i, l := range lists {
		for _, d := range l {
			t := Thing{Name: d.Identity, Vendor: searches[i].vendor, Version: version(d.Version), MAC: strings.ToUpper(d.MAC), Address: cmp.Or(d.IPv4, d.From),
				Port: d.Port, Software: d.SoftwareID, SSID: d.SSID, Factory: d.New, Uptime: d.UptimeSec, Model: cmp.Or(d.Board, d.Platform)}
			switch t.Vendor {
			case "SNMP":
				if d.Port == 0 && seen[t.Address] {
					continue
				}
				t.Vendor, t.Model, t.Driver = d.Platform, d.Board, driverOf(d.Platform)
			case "MikroTik":
				t.Driver, t.Model = "routeros", d.Board
			default:
				t.Family = d.Family()
				t.Driver = map[string]string{"airos": "airos", "console": "unifi"}[t.Family]
			}
			if searches[i].vendor != "SNMP" {
				seen[d.IPv4], seen[d.From] = true, true
			}
			out = append(out, t)
		}
	}
	return out, failed
}

// version: "7.24.5 (stable) 2026-09-29 14:21:27", the time it was built says nothing here.
func version(s string) string {
	for i := range s {
		if i > 0 && s[i-1] == ' ' && len(s) >= i+10 && s[i+4] == '-' && s[i+7] == '-' {
			return strings.TrimSpace(s[:i])
		}
	}
	return s
}

// driverOf: a device with a driver of its own is better added with that.
func driverOf(vendor string) string {
	return cmp.Or(map[string]string{"MikroTik": "routeros", "Teltonika": "rutos"}[vendor], "snmp")
}

func hostOf(addr string) (host, port string) {
	h := strings.TrimPrefix(strings.TrimPrefix(addr, "https://"), "http://")
	if hh, p, err := net.SplitHostPort(h); err == nil {
		return hh, p
	}
	return h, ""
}

// known tells for each thing which device of the list it is, "" for none: by the address the device was
// added with, or by what the map knows about it (all its addresses and MACs).
func (s *Service) known(things []Thing) []string {
	list := s.Store.List()
	ask := make([]model.Neighbor, len(things))
	for i, t := range things {
		if t.Port == 0 { // behind a port of its own there may be another device
			ask[i] = model.Neighbor{Identity: t.Name, MAC: t.MAC, Address: t.Address}
		}
	}
	out := make([]string, len(things))
	if s.Map != nil {
		out = s.Map.Known(ask)
	}
	byID, byHost := map[string]inventory.Device{}, map[string][]inventory.Device{}
	for _, d := range list {
		byID[d.ID] = d
		h, _ := hostOf(d.Host)
		byHost[h] = append(byHost[h], d)
	}
	// An address alone may be of another device: the same one behind two routers, or used again.
	fits := func(d inventory.Device, t Thing) bool {
		drv, ok := driver.Get(d.Driver)
		return ok && (d.Driver == "snmp" || t.Driver == "snmp" || t.Vendor == "" || drv.Info().Vendor == t.Vendor)
	}
	for i, t := range things {
		if out[i] != "" && !fits(byID[out[i]], t) {
			out[i] = ""
		}
		for _, d := range byHost[t.Address] {
			if out[i] != "" || t.Address == "" {
				break
			}
			if d.Parent != "" && t.Port != 0 {
				continue
			}
			_, port := hostOf(d.Host)
			n, _ := strconv.Atoi(port)
			switch {
			case d.Driver == "snmp" && (n == t.Port || n == 161 && t.Port == 0):
				out[i] = d.ID
			case d.Driver != "snmp" && t.Port == 0 && fits(d, t):
				out[i] = d.ID
			}
		}
	}
	return out
}
