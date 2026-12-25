package unifi

import (
	"encoding/json"
	"strings"
)

// What the driver reads of the controller's answers (api/self/sites, stat/device, stat/sta, stat/sysinfo).

type site struct {
	Name text `json:"name"` // in addresses: "default"
	Desc text `json:"desc"` // as people call it
}

func (s site) title() string {
	if s.Desc != "" {
		return string(s.Desc)
	}
	return string(s.Name)
}

type sysinfo struct {
	Name     text `json:"name"`
	Hostname text `json:"hostname"`
	Version  text `json:"version"` // of UniFi Network
	Build    text `json:"build"`
	Uptime   num  `json:"uptime"`
	Hardware text `json:"ubnt_device_type"`        // a console's model code
	Console  text `json:"console_display_version"` // of UniFi OS
	Timezone text `json:"timezone"`
}

type device struct {
	ID       text  `json:"device_id"`
	ID2      text  `json:"_id"`
	MAC      text  `json:"mac"`
	Name     text  `json:"name"`
	Model    text  `json:"model"` // a code: U7PG2
	Type     text  `json:"type"`  // uap, usw, ugw, udm ...
	Serial   text  `json:"serial"`
	Version  text  `json:"version"`
	Kernel   text  `json:"kernel_version"`
	IP       text  `json:"ip"`
	LanIP    text  `json:"lan_ip"` // consoles; their ip is the one on the internet
	Adopted  flag  `json:"adopted"`
	State    num   `json:"state"`
	Uptime   num   `json:"uptime"`
	LastSeen num   `json:"last_seen"` // unix time of its last report; all counters are from then
	NewFW    text  `json:"upgrade_to_firmware"`
	CanNew   flag  `json:"upgradable"`
	NumSta   num   `json:"num_sta"`
	Locating *flag `json:"locating"`

	// Overrides are what is set for single ports. A change sends all of them back, so they are kept as they
	// came, with the fields NetToolBox knows nothing of.
	Overrides json.RawMessage `json:"port_overrides"`

	Stats object[struct {
		CPU    num `json:"cpu"`
		Mem    num `json:"mem"`
		Uptime num `json:"uptime"`
	}] `json:"system-stats"`
	Sys object[struct {
		MemTotal num `json:"mem_total"`
		MemUsed  num `json:"mem_used"`
	}] `json:"sys_stats"`
	HasTemp flag `json:"has_temperature"`
	Temp    num  `json:"general_temperature"`
	Temps   list[struct {
		Name  text `json:"name"`
		Value num  `json:"value"`
	}] `json:"temperatures"`

	Ports  list[port]                                 `json:"port_table"`
	Radios list[radio]                                `json:"radio_table"`
	Air    list[airtime]                              `json:"radio_table_stats"`
	SSIDs  list[ssid]                                 `json:"vap_table"`
	Uplink object[uplink]                             `json:"uplink"`
	LLDP   list[lldp]                                 `json:"lldp_table"`
	WAN1   object[struct{ IP, Ifname, Gateway text }] `json:"wan1"`
	WAN2   object[struct{ IP, Ifname, Gateway text }] `json:"wan2"`
}

type port struct {
	Idx    num  `json:"port_idx"` // a USG names its ports by ifname only
	Name   text `json:"name"`
	Ifname text `json:"ifname"`
	Media  text `json:"media"` // GE, SFP+ ...
	IP     text `json:"ip"`
	Up     flag `json:"up"`
	Speed  num  `json:"speed"`
	Uplink flag `json:"is_uplink"`
	HasPoE flag `json:"port_poe"`
	PoE    num  `json:"poe_power"`
	PoEOn  flag `json:"poe_enable"`
	Mode   text `json:"poe_mode"`
	Conf   text `json:"portconf_id"`
	Rx     num  `json:"rx_bytes"`
	Tx     num  `json:"tx_bytes"`
	RxRate num  `json:"rx_bytes-r"` // bytes/s
	TxRate num  `json:"tx_bytes-r"`
}

type radio struct {
	Name    text `json:"name"`  // wifi0
	Band    text `json:"radio"` // ng, na, 6e
	Channel num  `json:"channel"`
	Width   num  `json:"ht"`
}

type airtime struct {
	Name    text `json:"name"`
	Band    text `json:"radio"`
	Channel num  `json:"channel"`
	Power   num  `json:"tx_power"`
	Busy    num  `json:"cu_total"`
	NumSta  num  `json:"num_sta"`
	Score   num  `json:"satisfaction"` // -1: nobody is connected
}

type ssid struct {
	Name  text `json:"name"` // ath0
	ESSID text `json:"essid"`
	Band  text `json:"radio"`
	Up    flag `json:"up"`
	Rx    num  `json:"rx_bytes"`
	Tx    num  `json:"tx_bytes"`
}

type uplink struct {
	Name       text `json:"name"`
	Type       text `json:"type"` // wire, wireless
	Up         flag `json:"up"`
	Speed      num  `json:"speed"`
	MAC        text `json:"uplink_mac"` // the device on the other end
	RemotePort num  `json:"uplink_remote_port"`
	PortIdx    num  `json:"port_idx"`
	Rx         num  `json:"rx_bytes"`
	Tx         num  `json:"tx_bytes"`
	RxRate     num  `json:"rx_bytes-r"`
	TxRate     num  `json:"tx_bytes-r"`
}

type lldp struct {
	Chassis   text `json:"chassis_id"`
	Subtype   text `json:"chassis_id_subtype"`
	LocalIdx  num  `json:"local_port_idx"`
	LocalName text `json:"local_port_name"`
	Port      text `json:"port_id"`
}

type station struct {
	MAC      text `json:"mac"`
	IP       text `json:"ip"`
	Name     text `json:"name"` // given by a person
	Hostname text `json:"hostname"`
	OUI      text `json:"oui"`
	Wired    flag `json:"is_wired"`
	AP       text `json:"ap_mac"`
	Switch   text `json:"sw_mac"`
	Port     num  `json:"sw_port"`
	ESSID    text `json:"essid"`
	Band     text `json:"radio"`
	Signal   num  `json:"signal"`
	Network  text `json:"network"`
	Blocked  flag `json:"blocked"`
	LastIP   text `json:"last_ip"`
	LastOn   text `json:"last_uplink_mac"` // versions of today; the device it was on last
}

func bandText(b text) string {
	switch b {
	case "ng":
		return "2.4 GHz"
	case "na":
		return "5 GHz"
	case "6e":
		return "6 GHz"
	case "ad":
		return "60 GHz"
	}
	return string(b)
}

func mac(t text) string { return strings.ToLower(string(t)) }

func kind(t text) string {
	switch t {
	case "uap":
		return "Access point"
	case "usw":
		return "Switch"
	case "ugw", "uxg", "udm", "ucg":
		return "Gateway"
	case "ubb":
		return "Bridge"
	case "usp":
		return "Power"
	case "uph":
		return "Phone"
	case "uck":
		return "Cloud Key"
	}
	return "Device"
}
