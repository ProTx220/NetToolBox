package airos

import (
	"net"
	"strings"

	"nettoolbox/internal/drivers/nms"
)

type (
	num           = nms.Num
	flag          = nms.Flag
	text          = nms.Text
	list[T any]   = nms.List[T]
	object[T any] = nms.Object[T]
)

// What NetToolBox reads of /status.cgi, by recordings of airOS 8.7 and 6.3 in open-source projects.
type status struct {
	Host object[struct {
		Hostname text `json:"hostname"`
		Uptime   num  `json:"uptime"`
		Version  text `json:"fwversion"`
		Prefix   text `json:"fwprefix"` // airOS 6: XM, XW, TI
		Model    text `json:"devmodel"`
		Role     text `json:"netrole"`
		Total    num  `json:"totalram"` // bytes
		Free     num  `json:"freeram"`
		Temp     num  `json:"temperature"`
		CPU      num  `json:"cpuload"` // %
	}] `json:"host"`
	Wireless   object[wireless] `json:"wireless"`
	Interfaces list[iface]      `json:"interfaces"`
	GPS        object[struct {
		Lat num `json:"lat"`
		Lon num `json:"lon"`
		Fix num `json:"fix"`
	}] `json:"gps"`
}

type wireless struct {
	SSID      text `json:"essid"`
	Mode      text `json:"mode"` // ap, sta; airOS 8: ap-ptp, ap-ptmp, sta-ptp, sta-ptmp
	APMAC     text `json:"apmac"`
	Security  text `json:"security"`
	Frequency num  `json:"frequency"` // MHz
	Width     num  `json:"chanbw"`
	Power     num  `json:"txpower"`
	Distance  num  `json:"distance"` // m
	Count     num  `json:"count"`
	// airOS 6 tells these of its only link here
	Signal num `json:"signal"`
	CCQ    num `json:"ccq"`    // tenths of a percent
	TxRate num `json:"txrate"` // Mbit/s
	RxRate num `json:"rxrate"`

	Polling object[struct {
		Down num `json:"dl_capacity"` // kbit/s
		Up   num `json:"ul_capacity"`
	}] `json:"polling"`
	Stations list[station] `json:"sta"`
}

type station struct {
	MAC      text `json:"mac"`
	Name     text `json:"name"` // airOS 6
	IP       text `json:"lastip"`
	Signal   num  `json:"signal"`
	Distance num  `json:"distance"`
	Uptime   num  `json:"uptime"`
	Remote   object[struct {
		Hostname text `json:"hostname"`
		Platform text `json:"platform"`
		Version  text `json:"version"` // WA.ar934x.v8.7.17.48152.250620.2132
		Uptime   num  `json:"uptime"`
	}] `json:"remote"`
}

type iface struct {
	Name    text  `json:"ifname"`
	MAC     text  `json:"hwaddr"`
	Enabled *flag `json:"enabled"`
	Status  object[struct {
		Plugged flag `json:"plugged"`
		Speed   num  `json:"speed"`
		IP      text `json:"ipaddr"`
		Rx      num  `json:"rx_bytes"`
		Tx      num  `json:"tx_bytes"`
	}] `json:"status"`
	Stats object[struct { // /iflist.cgi of airOS 6
		Rx num `json:"rx_bytes"`
		Tx num `json:"tx_bytes"`
	}] `json:"stats"`
}

func (w wireless) station() bool { return strings.HasPrefix(string(w.Mode), "sta") }

// single: the other end is one radio, not the customers of an access point.
func (w wireless) single() bool { return w.station() || strings.HasSuffix(string(w.Mode), "-ptp") }

func (w wireless) modeText() string {
	kind, shape, _ := strings.Cut(string(w.Mode), "-")
	out := map[string]string{"ap": "Access point", "sta": "Station"}[kind]
	if out == "" {
		return string(w.Mode)
	}
	return out + map[string]string{"ptp": ", point to point", "ptmp": ", point to multipoint"}[shape]
}

func mac(t text) string {
	m, err := net.ParseMAC(string(t))
	if err != nil || strings.Trim(string(t), "0:") == "" {
		return ""
	}
	return m.String()
}

func band(mhz float64) string {
	switch {
	case mhz >= 800 && mhz < 1000:
		return "900 MHz"
	case mhz >= 2300 && mhz < 2700:
		return "2.4 GHz"
	case mhz >= 3300 && mhz < 3900:
		return "3 GHz"
	case mhz >= 4900 && mhz < 5925:
		return "5 GHz"
	case mhz >= 5925 && mhz < 7200:
		return "6 GHz"
	case mhz >= 10000 && mhz < 12000:
		return "11 GHz"
	}
	return ""
}
