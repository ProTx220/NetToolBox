package unifitest

import (
	"fmt"
	"math"
	"time"
)

type obj = map[string]any

func (s *Server) common(mac, name, model, typ, ip, version string, up time.Duration) obj {
	now := time.Now()
	seen := s.begun.Add(now.Sub(s.begun).Truncate(s.Report)) // the last report
	state := 1
	uptime := up + seen.Sub(s.begun)
	if at, ok := s.restarts[mac]; ok {
		if now.Sub(at) < s.Away {
			state, seen = 0, at
		} else {
			uptime = seen.Sub(at)
		}
	}
	if at, ok := s.lost[mac]; ok {
		state, seen = 0, at
	}
	if at, ok := s.upgrades[mac]; ok { // twice as long as a restart: first it downloads
		if away := now.Sub(at); away < s.Away {
			state = 4
		} else if away < 2*s.Away {
			state, seen = 0, at.Add(s.Away)
		} else {
			version = NewFirmware
			uptime = seen.Sub(at.Add(s.Away))
		}
	}
	sec := int(max(0, uptime.Seconds()))
	return obj{
		"_id": "id-" + mac, "device_id": "id-" + mac, "mac": mac, "name": name, "model": model, "type": typ, "ip": ip,
		"serial": "SN" + mac[12:14] + mac[15:], "version": version, "adopted": true, "state": state,
		"uptime": sec, "last_seen": seen.Unix(), "upgradable": false, "kernel_version": "4.4.153",
		"locating": s.locating[mac], "port_overrides": s.portOverrides(mac),
		"system-stats": obj{"cpu": fmt.Sprintf("%.1f", 12+8*math.Sin(float64(sec)/30)), "mem": "41.3", "uptime": fmt.Sprint(sec)}, // text, as UniFi sends it
		"sys_stats":    obj{"loadavg_1": "0.34", "mem_total": 262144000, "mem_used": 108000000},
	}
}

// moved: a counter that grows by rate bytes a second, as of the last report.
func (s *Server) moved(d obj, rate float64) int64 {
	return int64(rate * (3600 + float64(d["last_seen"].(int64)-s.begun.Unix())))
}

func (s *Server) port(d obj, idx int, name string, up bool, speed int, rate float64, more obj) obj {
	if name == "" {
		name = fmt.Sprintf("Port %d", idx)
	}
	p := obj{"port_idx": idx, "name": name, "media": "GE", "enable": true, "up": up, "speed": 0, "full_duplex": up, "is_uplink": false, "port_poe": false}
	if up {
		p["speed"], p["rx_bytes"], p["tx_bytes"], p["rx_bytes-r"], p["tx_bytes-r"] = speed, s.moved(d, rate), s.moved(d, rate*6), rate, rate*6
	}
	for k, v := range more {
		p[k] = v
	}
	return p
}

func (s *Server) ap(mac, name, model, ip, sw string, swPort, n int) obj {
	d := s.common(mac, name, model, "uap", ip, "6.7.31.15618", time.Duration(20+n)*26*time.Hour)
	if n%2 == 0 && d["version"] != NewFirmware {
		d["upgradable"], d["upgrade_to_firmware"] = true, NewFirmware
	}
	on := devPort{sw, swPort} // it lives on the power of that port
	if at, ok := s.dark[on]; ok {
		d["state"], d["last_seen"] = 0, at.Unix()
	} else if at, ok := s.cycled[on]; ok {
		if up := time.Since(at); up < s.Away {
			d["state"], d["last_seen"] = 0, at.Unix()
		} else {
			d["uptime"] = int(up.Seconds())
		}
	}
	d["uplink"] = obj{"name": "eth0", "type": "wire", "up": true, "speed": 1000, "uplink_mac": sw, "uplink_remote_port": swPort,
		"rx_bytes": s.moved(d, 90000), "tx_bytes": s.moved(d, 21000), "rx_bytes-r": 90000.5, "tx_bytes-r": 21000}
	d["port_table"] = []any{}
	d["radio_table"] = []any{
		obj{"name": "wifi0", "radio": "ng", "channel": "auto", "ht": "20"},
		obj{"name": "wifi1", "radio": "na", "channel": 36, "ht": 80},
	}
	d["radio_table_stats"] = []any{
		obj{"name": "wifi0", "radio": "ng", "channel": []int{1, 6, 11}[n%3], "tx_power": "17", "cu_total": 38 + n, "num_sta": 1, "satisfaction": 91},
		obj{"name": "wifi1", "radio": "na", "channel": 36 + 4*(n%4), "tx_power": 23, "cu_total": 11, "num_sta": 2, "satisfaction": 98},
	}
	d["vap_table"] = []any{
		obj{"name": "ath0", "essid": "Office", "radio": "ng", "up": true, "rx_bytes": s.moved(d, 3000), "tx_bytes": s.moved(d, 9000)},
		obj{"name": "ath1", "essid": "Office", "radio": "na", "up": true, "rx_bytes": s.moved(d, 17000), "tx_bytes": s.moved(d, 80000)},
		obj{"name": "ath2", "essid": "", "radio": "na", "up": true},
	}
	d["lldp_table"] = []any{obj{"chassis_id": sw, "chassis_id_subtype": "mac", "is_wired": true, "local_port_idx": nil, "local_port_name": "eth0", "port_id": fmt.Sprintf("Port %d", swPort)}}
	d["num_sta"], d["satisfaction"] = 3, 96
	return d
}

func (s *Server) sw(mac, name, model, ip string, n int, up string, upPort int, poe map[int]string) obj {
	d := s.common(mac, name, model, "usw", ip, "7.1.26.15869", 41*24*time.Hour)
	d["has_temperature"], d["general_temperature"] = true, 52
	var ports []any
	for i := 1; i <= n; i++ {
		more := obj{"port_poe": len(poe) > 0, "poe_enable": poe[i] != "", "poe_power": "0.00", "poe_mode": s.poeMode(mac, i), "portconf_id": "conf-all"}
		title := ""
		if w := poe[i]; w != "" {
			more["poe_power"] = w
		}
		on := poe[i] != "" || i%3 == 0
		if _, dark := s.dark[devPort{mac, i}]; dark && poe[i] != "" {
			on, more["poe_enable"], more["poe_power"] = false, false, "0.00"
		}
		if i == 7 {
			title = "Camera yard"
		}
		if i == n {
			on, title = true, "Uplink"
			more["is_uplink"], more["media"] = true, "SFP+"
		}
		ports = append(ports, s.port(d, i, title, on, map[bool]int{true: 10000, false: 1000}[i == n], float64(2000*i), more))
	}
	d["port_table"] = ports
	d["uplink"] = obj{"name": "eth0", "type": "wire", "up": true, "speed": 10000, "port_idx": n, "uplink_mac": up, "uplink_remote_port": upPort}
	d["num_sta"] = map[string]int{Core: 3}[mac]
	return d
}

func apMAC(i int) string { return fmt.Sprintf("74:ac:b9:00:02:%02x", i+1) }

func (s *Server) devices(site string) []obj {
	var all []obj
	if site == "default" {
		g := s.common(Gateway, "Office gateway", "UDMPRO", "udm", "198.51.100.20", "4.3.6.18342", 6*24*time.Hour)
		g["temperatures"] = []any{obj{"name": "Local", "type": "board", "value": 39.5}, obj{"name": "CPU", "type": "cpu", "value": 58.2}}
		g["lan_ip"] = "10.10.0.1"
		g["wan1"] = obj{"ip": "198.51.100.20", "ifname": "eth8", "up": true, "gateway": "198.51.100.1"}
		g["port_table"] = []any{
			s.port(g, 1, "LAN 1", true, 1000, 30000, obj{"ifname": "eth0"}),
			s.port(g, 2, "LAN 2", false, 0, 0, obj{"ifname": "eth1"}),
			s.port(g, 9, "WAN", true, 1000, 1200000, obj{"ifname": "eth8", "is_uplink": true}),
			s.port(g, 11, "SFP+ LAN", true, 10000, 500000, obj{"ifname": "eth10", "media": "SFP+"}),
		}
		g["lldp_table"] = []any{obj{"chassis_id": Core, "chassis_id_subtype": "mac", "is_wired": true, "local_port_idx": 11, "local_port_name": "eth10", "port_id": "Port 25"}}
		g["num_sta"] = 3 + 3*s.APs
		core := s.sw(Core, "Core switch", "USL24P", "10.10.0.2", 25, Gateway, 11, map[int]string{1: "6.42", 2: "6.10", 3: "7.98", 4: "5.55", 7: "3.87"})
		core["lldp_table"] = []any{
			obj{"chassis_id": Gateway, "chassis_id_subtype": "mac", "is_wired": true, "local_port_idx": 25, "local_port_name": "Uplink", "port_id": "eth10"},
			obj{"chassis_id": HallAP, "chassis_id_subtype": "mac", "is_wired": true, "local_port_idx": 1, "local_port_name": "Port 1", "port_id": "eth0"},
			obj{"chassis_id": "printer-2", "chassis_id_subtype": "local", "is_wired": true, "local_port_idx": 9, "local_port_name": "Port 9", "port_id": "1"},
		}
		all = append(all, g, core)
		names := []string{"Hall", "Meeting room", "Kitchen", "Yard"}
		models := []string{"UAP6MP", "U7PG2", "UAL6", "UFLHD"}
		for i := range s.APs {
			name := fmt.Sprintf("AP %d", i+1)
			if i < len(names) {
				name = names[i] + " AP"
			}
			all = append(all, s.ap(apMAC(i), name, models[i%4], fmt.Sprintf("10.10.%d.%d", i/200, 20+i%200), Core, i+1, i))
		}
		all = append(all, obj{"mac": "74:ac:b9:00:09:01", "model": "U7LT", "type": "uap", "adopted": false, "state": 2, "ip": "10.10.0.99"})
	} else {
		sw := s.sw("74:ac:b9:00:11:01", "Warehouse switch", "USL8LP", "10.20.0.2", 8, "", 0, map[int]string{1: "4.80"})
		delete(sw, "uplink")
		a := s.ap("74:ac:b9:00:12:01", "Gate AP", "U7MSH", "10.20.0.11", "74:ac:b9:00:11:01", 1, 7)
		b := s.ap("74:ac:b9:00:12:02", "Ramp AP", "UNEW99", "10.20.0.12", "74:ac:b9:00:12:01", 0, 8) // a model nobody knows yet, on a wireless uplink
		b["uplink"] = obj{"name": "vwire2", "type": "wireless", "up": true, "speed": 0, "uplink_mac": "74:ac:b9:00:12:01"}
		b["lldp_table"] = obj{} // not a list
		all = append(all, sw, a, b)
	}
	out := []obj{}
	for _, d := range all {
		if !s.removed[d["mac"].(string)] {
			out = append(out, d)
		}
	}
	return out
}

func (s *Server) portOverrides(mac string) []obj {
	if l := s.overrides[mac]; l != nil {
		return l
	}
	return []obj{}
}

func (s *Server) stations(site string) []obj {
	all := s.everybody(site)
	out := []obj{}
	for _, c := range all {
		if s.blocked[c["mac"].(string)] == nil {
			out = append(out, c)
		}
	}
	return out
}

func (s *Server) everybody(site string) []obj {
	out := []obj{}
	if site != "default" {
		return append(out, obj{"mac": "a4:83:e7:20:00:01", "hostname": "scanner-1", "ip": "10.20.0.101", "is_wired": false, "ap_mac": "74:ac:b9:00:12:01",
			"essid": "Office", "radio": "ng", "signal": -71, "oui": "Zebra"})
	}
	for i := range s.APs {
		for j := range 3 {
			c := obj{"mac": fmt.Sprintf("a4:83:e7:10:%02x:%02x", i, j), "hostname": fmt.Sprintf("phone-%d-%d", i+1, j+1), "ip": fmt.Sprintf("10.10.1.%d", 10+i*3+j),
				"is_wired": false, "ap_mac": apMAC(i), "sw_mac": Core, "sw_port": i + 1, "essid": "Office", "radio": []string{"ng", "na", "na"}[j],
				"signal": -48 - 9*j, "oui": "Apple"}
			if i+j == 0 {
				c["name"] = "Anna's phone"
			}
			out = append(out, c)
		}
	}
	for p := 5; p <= 9; p += 2 {
		out = append(out, obj{"mac": fmt.Sprintf("00:11:32:00:00:%02x", p), "hostname": fmt.Sprintf("desk-%d", p), "ip": fmt.Sprintf("10.10.0.%d", 200+p),
			"is_wired": true, "sw_mac": Core, "sw_port": p, "oui": "Synology", "network": "Default"})
	}
	return out
}
