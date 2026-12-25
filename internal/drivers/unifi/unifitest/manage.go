package unifitest

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"
)

const (
	NewFirmware = "6.7.35.15648"
	backupPath  = "/dl/backup/9.4.19.unf"
)

// devPort is a port of a switch, and since when something is so with it.
type devPort struct {
	mac string
	idx int
}

func (s *Server) initManage() {
	s.overrides = map[string][]obj{Core: {
		// Set by hand on the controller, with fields nobody else knows of.
		{"port_idx": 7, "name": "Camera yard", "portconf_id": "conf-cams", "poe_mode": "auto", "stp_port_mode": false, "stormctrl_bcast_rate": 100},
	}}
	s.dark, s.cycled = map[devPort]time.Time{}, map[devPort]time.Time{}
	s.locating, s.upgrades, s.blocked = map[string]bool{}, map[string]time.Time{}, map[string]obj{}
}

func (s *Server) poeMode(mac string, idx int) string {
	for _, o := range s.overrides[mac] {
		if fmt.Sprint(o["port_idx"]) == fmt.Sprint(idx) && o["poe_mode"] != nil {
			return fmt.Sprint(o["poe_mode"])
		}
	}
	return "auto"
}

func (s *Server) put(w http.ResponseWriter, r *http.Request, site, id string) {
	var b struct {
		Overrides []obj `json:"port_overrides"`
	}
	mac := strings.TrimPrefix(id, "id-")
	if json.NewDecoder(r.Body).Decode(&b) != nil || b.Overrides == nil || !s.has(site, mac) {
		bad(w, 400, "api.err.InvalidPayload")
		return
	}
	before := map[int]string{}
	for i := 1; i <= 48; i++ {
		before[i] = s.poeMode(mac, i)
	}
	s.overrides[mac] = b.Overrides
	for i, was := range before {
		switch is := s.poeMode(mac, i); {
		case is == was:
		case is == "off":
			s.dark[devPort{mac, i}] = time.Now()
		default:
			delete(s.dark, devPort{mac, i})
			s.cycled[devPort{mac, i}] = time.Now()
		}
	}
	s.Commands = append(s.Commands, "ports "+mac)
	ok(w, []any{})
}

// Overrides are the port settings as they stand.
func (s *Server) Overrides(mac string) []map[string]any {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.overrides[mac]
}

func (s *Server) has(site, mac string) bool {
	for _, d := range s.devices(site) {
		if d["mac"] == mac {
			return true
		}
	}
	return false
}

func (s *Server) devmgr(w http.ResponseWriter, r *http.Request, site string) {
	var b struct {
		Cmd, MAC string
		Port     int `json:"port_idx"`
	}
	_ = json.NewDecoder(r.Body).Decode(&b)
	if !s.has(site, b.MAC) {
		bad(w, 400, "api.err.UnknownDevice")
		return
	}
	switch b.Cmd {
	case "restart":
		s.restarts[b.MAC] = time.Now()
	case "set-locate", "unset-locate":
		s.locating[b.MAC] = b.Cmd == "set-locate"
	case "power-cycle":
		s.cycled[devPort{b.MAC, b.Port}] = time.Now()
	case "upgrade":
		s.upgrades[b.MAC] = time.Now()
	default:
		bad(w, 400, "api.err.InvalidCommand")
		return
	}
	s.Commands = append(s.Commands, b.Cmd+" "+b.MAC)
	ok(w, []any{})
}

func (s *Server) stamgr(w http.ResponseWriter, r *http.Request, site string) {
	var b struct{ Cmd, MAC string }
	_ = json.NewDecoder(r.Body).Decode(&b)
	var who obj
	for _, c := range s.stations(site) {
		if c["mac"] == b.MAC {
			who = c
		}
	}
	switch b.Cmd {
	case "block-sta":
		if who == nil {
			bad(w, 400, "api.err.UnknownStation")
			return
		}
		s.blocked[b.MAC] = obj{"mac": b.MAC, "hostname": who["hostname"], "name": who["name"], "oui": who["oui"], "last_ip": who["ip"], "blocked": true, "site": site,
			"last_uplink_mac": or(who["ap_mac"], who["sw_mac"])}
	case "unblock-sta":
		delete(s.blocked, b.MAC)
	case "kick-sta":
		if who == nil {
			bad(w, 400, "api.err.UnknownStation")
			return
		}
	default:
		bad(w, 400, "api.err.InvalidCommand")
		return
	}
	s.Commands = append(s.Commands, b.Cmd+" "+b.MAC)
	ok(w, []any{})
}

func or(a, b any) any {
	if a != nil {
		return a
	}
	return b
}

func (s *Server) users(site string) []obj {
	out := []obj{{"mac": "a4:83:e7:99:00:01", "hostname": "long-gone", "oui": "Apple"}}
	for _, b := range s.blocked {
		if b["site"] == site {
			out = append(out, b)
		}
	}
	return out
}

func (s *Server) dl(w http.ResponseWriter, path string) {
	if path != backupPath {
		http.Error(w, "<html>Not found</html>", http.StatusNotFound)
		return
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	_, _ = w.Write([]byte("UNF\x00\x01pretend backup of UniFi Network"))
}

type happened struct {
	ago                           time.Duration
	category, severity, raw, part string
	params                        obj
	old                           string // as "events" write it
	key                           string
}

func (s *Server) history(site string) []happened {
	if site != "default" {
		return []happened{{ago: 3 * time.Hour, category: "UNIFI_DEVICES", severity: "MEDIUM", raw: "{DEVICE} uses a wireless uplink", part: "wlan", key: "EVT_AP_Mesh",
			params: obj{"DEVICE": obj{"id": "74:ac:b9:00:12:02", "name": "Ramp AP"}}, old: "AP[74:ac:b9:00:12:02] uses a wireless uplink"}}
	}
	hall := obj{"id": HallAP, "name": "Hall AP", "model": "U6-Pro"}
	out := []happened{
		{ago: 4 * time.Minute, category: "CLIENT_DEVICES", severity: "LOW", raw: "{CLIENT} connected to {WLAN} on {DEVICE}", part: "wlan", key: "EVT_WU_Connected",
			params: obj{"CLIENT": obj{"id": "a4:83:e7:10:00:00", "name": "Anna's phone"}, "WLAN": obj{"id": "w1", "name": "Office"}, "DEVICE": hall},
			old:    "User[a4:83:e7:10:00:00] has connected to AP[" + HallAP + "] with SSID \"Office\""},
		{ago: 50 * time.Minute, category: "UNIFI_DEVICES", severity: "HIGH", raw: "{DEVICE} is offline", part: "wlan", key: "EVT_AP_Lost_Contact",
			params: obj{"DEVICE": hall}, old: "AP[" + HallAP + "] was disconnected"},
		{ago: 26 * time.Hour, category: "INTERNET_AND_WAN", severity: "MEDIUM", raw: "Internet was down for {DURATION}", part: "wan", key: "EVT_GW_WANTransition",
			params: obj{"DEVICE": obj{"id": Gateway, "name": "Office gateway"}, "DURATION": obj{"name": "42 s"}}, old: "Gateway[" + Gateway + "] WAN went down"},
		{ago: 30 * time.Hour, category: "AUDIT", severity: "LOW", raw: "{ADMIN} changed {SOMETHING}", part: "www", key: "EVT_AD_Settings",
			params: obj{"ADMIN": obj{"id": "adm", "name": "anna"}}, old: "Admin[anna] changed settings"},
	}
	for i := range 600 {
		p := 1 + i%24
		out = append(out, happened{ago: 31*time.Hour + time.Duration(i)*time.Minute, category: "UNIFI_ETHERNET_PORTS", severity: "LOW", part: "lan", key: "EVT_SW_Port",
			raw: fmt.Sprintf("Port %d of {DEVICE} changed its speed", p), params: obj{"DEVICE": obj{"id": Core, "name": "Core switch"}},
			old: fmt.Sprintf("SW[%s] port %d changed its speed", Core, p)})
	}
	return out
}

func (s *Server) systemLog(w http.ResponseWriter, r *http.Request, site string) {
	var b struct {
		Page     int   `json:"pageNumber"`
		Size     int   `json:"pageSize"`
		From, To int64 `json:"-"`
	}
	_ = json.NewDecoder(r.Body).Decode(&b)
	b.Size = min(max(b.Size, 1), 150) // fewer than asked for
	s.LogCalls++
	all := s.history(site)
	out := []obj{}
	for i := b.Page * b.Size; i < min(len(all), (b.Page+1)*b.Size); i++ {
		h := all[i]
		out = append(out, obj{"id": fmt.Sprintf("log-%d", i), "category": h.category, "severity": h.severity, "key": h.key, "message_raw": h.raw, "title_raw": "",
			"parameters": h.params, "timestamp": s.begun.Add(-h.ago).UnixMilli()})
	}
	reply(w, 200, obj{"data": out, "page_number": b.Page, "total_element_count": len(all), "total_page_count": (len(all) + b.Size - 1) / b.Size})
}

func (s *Server) events(w http.ResponseWriter, r *http.Request, site string) {
	var b struct {
		Limit int `json:"_limit"`
	}
	_ = json.NewDecoder(r.Body).Decode(&b)
	out := []obj{}
	for i, h := range s.history(site) {
		if i < b.Limit {
			out = append(out, obj{"_id": fmt.Sprintf("ev-%d", i), "key": h.key, "msg": h.old, "subsystem": h.part, "time": s.begun.Add(-h.ago).UnixMilli()})
		}
	}
	ok(w, out)
}
