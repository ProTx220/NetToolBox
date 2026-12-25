package rostest

import (
	"fmt"
	"slices"

	"nettoolbox/internal/drivers/routeros/api"
)

// The pretend router's packages. Changes are scheduled and made by a restart (apply-changes or a
// reboot). RouterOS 7 lists the extra packages of MikroTik's server once check-for-updates has run.

type mpkg struct {
	id, name, size      string
	available, disabled bool
	server              bool // from MikroTik's server: listed after a check, available again when removed
	scheduled           string
}

const v6Version = "6.49.17"

func (s *Server) initPackages() {
	if s.pk != nil {
		return
	}
	add := func(name, size string, server, disabled bool) {
		s.pk = append(s.pk, &mpkg{id: fmt.Sprintf("*%X", len(s.pk)+1), name: name, size: size, server: server,
			available: server, disabled: server || disabled})
	}
	if s.V6 {
		for _, n := range []string{"system", "wireless", "dhcp", "ppp", "hotspot", "security", "routing", "ipv6", "advanced-tools"} {
			add(n, "1.2MiB", false, false)
		}
		add("ntp", "256.0KiB", false, true)
		return
	}
	add("routeros", "11.9MiB", false, false)
	add("wifi-qcom", "2.1MiB", false, false)
	add("gps", "180.0KiB", false, true)
	add("container", "104.0KiB", true, false)
	add("iot", "1.0MiB", true, false)
	add("rose-storage", "2.8MiB", true, false)
	add("zerotier", "1.2MiB", true, false)
}

// Package lists the pretend router's package states, for tests: name -> "installed", "disabled",
// "available", with " (scheduled ...)" when a change waits.
func (s *Server) Packages() map[string]string {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.initPackages()
	out := map[string]string{}
	for _, p := range s.pk {
		st := "installed"
		switch {
		case p.available:
			st = "available"
		case p.disabled:
			st = "disabled"
		}
		if p.scheduled != "" {
			st += " (" + p.scheduled + ")"
		}
		out[p.name] = st
	}
	return out
}

func (s *Server) packageCommands(cmd string, args map[string]string) ([]map[string]string, *api.Error, bool) {
	switch cmd {
	case "/system/package/print", "/system/package/enable", "/system/package/disable",
		"/system/package/uninstall", "/system/package/unschedule":
	default:
		return nil, nil, false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.initPackages()
	if cmd == "/system/package/print" {
		var out []map[string]string
		for _, p := range s.pk {
			if p.available && !s.fs.checked {
				continue
			}
			v := s.installed()
			if s.V6 {
				v = v6Version
			}
			it := map[string]string{".id": p.id, "name": p.name, "version": v, "build-time": "2024-10-10 14:03:32",
				"size": p.size, "disabled": s.bool(p.disabled), "scheduled": p.scheduled}
			if !s.V6 {
				it["available"] = s.bool(p.available)
				if p.available { // as RouterOS 7.25 has it: no version until installed
					it["version"] = ""
					delete(it, "build-time")
				}
			}
			out = append(out, it)
		}
		return out, nil, true
	}
	i := slices.IndexFunc(s.pk, func(p *mpkg) bool {
		return (p.id == args["numbers"] || p.name == args["numbers"]) && (!p.available || s.fs.checked)
	})
	if i < 0 {
		return nil, &api.Error{Category: 1, Message: "no such item"}, true
	}
	p := s.pk[i]
	system := p.name == "routeros" || p.name == "system"
	switch cmd {
	case "/system/package/enable":
		switch {
		case p.available:
			p.scheduled = "Use apply-changes to proceed with install"
		case p.disabled:
			p.scheduled = "scheduled for enable"
		default:
			p.scheduled = ""
		}
	case "/system/package/disable":
		if system {
			return nil, &api.Error{Category: 1, Message: "can not disable system package"}, true
		}
		if !p.available {
			p.scheduled = "scheduled for disable"
		}
	case "/system/package/uninstall":
		if system {
			return nil, &api.Error{Category: 1, Message: "can not uninstall system package"}, true
		}
		if !p.available {
			p.scheduled = "scheduled for uninstall"
		}
	case "/system/package/unschedule":
		p.scheduled = ""
	}
	return nil, nil, true
}

// applyPackages: what a restart does with the scheduled changes. Called with s.mu held.
func (s *Server) applyPackages() {
	var keep []*mpkg
	for _, p := range s.pk {
		switch p.scheduled {
		case "Use apply-changes to proceed with install":
			p.available, p.disabled = false, false
		case "scheduled for enable":
			p.disabled = false
		case "scheduled for disable":
			p.disabled = true
		case "scheduled for uninstall":
			if !p.server {
				p.scheduled = ""
				continue
			}
			p.available, p.disabled = true, true
		}
		p.scheduled = ""
		keep = append(keep, p)
	}
	s.pk = keep
}
