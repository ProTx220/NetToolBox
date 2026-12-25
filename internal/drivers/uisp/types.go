package uisp

import (
	"math"
	"net"
	"regexp"
	"strconv"
	"strings"
	"time"

	"nettoolbox/internal/drivers/nms"
)

type (
	num           = nms.Num
	flag          = nms.Flag
	text          = nms.Text
	list[T any]   = nms.List[T]
	object[T any] = nms.Object[T]
)

// What NetToolBox reads of UISP's answers. Ubiquiti documents them only on each server
// (/nms/api-docs/); the names come from open-source clients that use them.

type named struct {
	ID   text `json:"id"`
	Name text `json:"name"`
}

type siteRef struct {
	Name   text          `json:"name"`
	Type   text          `json:"type"` // site; endpoint: a customer's place
	Parent object[named] `json:"parent"`
}

type identity struct {
	ID         text            `json:"id"`
	Name       text            `json:"name"`
	Display    text            `json:"displayName"`
	Hostname   text            `json:"hostname"`
	MAC        text            `json:"mac"`
	Serial     text            `json:"serialNumber"`
	Model      text            `json:"model"`
	ModelName  text            `json:"modelName"`
	Type       text            `json:"type"`
	Role       text            `json:"role"`
	Firmware   text            `json:"firmwareVersion"`
	Status     text            `json:"status"`
	Authorized *flag           `json:"authorized"`
	WAN        text            `json:"wanInterfaceId"`
	Site       object[siteRef] `json:"site"`
}

type overview struct {
	Status   text `json:"status"`
	LastSeen text `json:"lastSeen"`
	Uptime   num  `json:"uptime"` // s
	CPU      num  `json:"cpu"`    // %
	RAM      num  `json:"ram"`    // %
	Temp     num  `json:"temperature"`
	Voltage  num  `json:"voltage"`
	Battery  num  `json:"batteryCapacity"`
	OnBatt   flag `json:"runningOnBattery"`

	Frequency num `json:"frequency"`    // MHz
	Width     num `json:"channelWidth"` // MHz
	Power     num `json:"transmitPower"`
	Signal    num `json:"signal"`
	Distance  num `json:"distance"` // m
	Stations  num `json:"stationsCount"`
	Down      num `json:"downlinkCapacity"` // bit/s
	Up        num `json:"uplinkCapacity"`
}

type firmware struct {
	Current text `json:"current"`
	Latest  text `json:"latest"`
}

type attributes struct {
	SSID text          `json:"ssid"`
	AP   object[named] `json:"apDevice"`
}

type meta struct {
	Alias       text `json:"alias"`
	Maintenance flag `json:"maintenance"`
}

type device struct {
	Ident      object[identity]   `json:"identification"`
	IP         text               `json:"ipAddress"`
	Overview   object[overview]   `json:"overview"`
	Firmware   object[firmware]   `json:"firmware"`
	Attributes object[attributes] `json:"attributes"`
	Meta       object[meta]       `json:"meta"`
	Interfaces list[iface]        `json:"interfaces"`

	counted time.Time // when its counters were last seen to move
}

type iface struct {
	Ident object[struct {
		Name     text `json:"name"`
		Display  text `json:"displayName"`
		About    text `json:"description"`
		Type     text `json:"type"`
		Position num  `json:"position"`
	}] `json:"identification"`
	Enabled *flag `json:"enabled"`
	Status  object[struct {
		Status  text `json:"status"`
		Plugged flag `json:"plugged"`
		Speed   text `json:"currentSpeed"` // 1000-full
	}] `json:"status"`
	Stats object[struct {
		Rx  num `json:"rxbytes"`
		Tx  num `json:"txbytes"`
		PoE num `json:"poePower"`
	}] `json:"statistics"`
	Addrs list[struct {
		CIDR text `json:"cidr"`
	}] `json:"addresses"`
	Stations list[station] `json:"stations"`
}

// station is a client of an access point.
type station struct {
	MAC       text  `json:"mac"`
	Name      text  `json:"name"`
	Model     text  `json:"model"`
	IP        text  `json:"ipAddress"`
	Signal    num   `json:"rxSignal"`
	Connected *flag `json:"connected"`
}

type withIdent struct {
	Ident object[named] `json:"identification"`
}

type linkEnd struct {
	Device object[withIdent] `json:"device"`
	Site   object[withIdent] `json:"site"`
	Port   object[withIdent] `json:"interface"`
}

type dataLink struct {
	From object[linkEnd] `json:"from"`
	To   object[linkEnd] `json:"to"`
}

type version struct {
	Version text `json:"version"`
}

func mac(t text) string {
	m, err := net.ParseMAC(string(t))
	if err != nil {
		return strings.ToLower(string(t))
	}
	return m.String()
}

// address drops the mask UISP writes with it.
func address(t text) string {
	a, _, _ := strings.Cut(string(t), "/")
	return a
}

func first(l ...text) string {
	for _, t := range l {
		if t != "" {
			return string(t)
		}
	}
	return ""
}

func (d *device) title() string {
	i := d.Ident.V
	if n := first(d.Meta.V.Alias, i.Name, i.Display, i.Hostname); n != "" {
		return n
	}
	return strings.TrimSpace(d.model() + " " + mac(i.MAC))
}

func (d *device) model() string { return first(d.Ident.V.ModelName, d.Ident.V.Model) }

func (d *device) customer() bool { return d.Ident.V.Site.V.Type == "endpoint" }

// site is where it stands. A customer's place belongs to the site it is served from: a provider has
// thousands of the former and some of the latter.
func (d *device) site() string {
	s := d.Ident.V.Site.V
	if d.customer() && s.Parent.V.Name != "" {
		return string(s.Parent.V.Name)
	}
	return string(s.Name)
}

var families = map[string]string{
	"airmax": "airMAX radio", "airfiber": "airFiber link", "aircube": "airCube", "wave": "Wave radio", "ltu": "LTU radio",
	"erouter": "Router", "uispr": "Router", "unmsr": "Router", "eswitch": "Switch", "uisps": "Switch", "unmss": "Switch",
	"toughswitch": "Switch", "onu": "ONU", "olt": "OLT", "epower": "Power supply", "uispp": "Power supply", "solarbeam": "Solar power",
	"uisplte": "LTE router", "blackbox": "Other device",
}

var roles = map[string]string{"router": "Router", "switch": "Switch", "ap": "Access point", "station": "Station", "gpon": "GPON",
	"ups": "Power supply", "server": "Server", "gateway": "Gateway", "convertor": "Converter", "wireless": "Radio"}

func (d *device) blackBox() bool { return strings.EqualFold(string(d.Ident.V.Type), "blackBox") }

func (d *device) kind() string {
	family, role := families[strings.ToLower(string(d.Ident.V.Type))], string(d.Ident.V.Role)
	if r := roles[role]; r != "" && (role == "ap" || role == "station" || d.blackBox() || family == "") {
		return r
	}
	if family != "" {
		return family
	}
	return "Device"
}

var speedText = regexp.MustCompile(`^(\d+)-`)

func (i iface) mbps() int {
	if m := speedText.FindStringSubmatch(string(i.Status.V.Speed)); m != nil {
		n, _ := strconv.Atoi(m[1])
		return n
	}
	return 0
}

// band of a frequency in MHz.
func band(mhz float64) string {
	switch {
	case mhz >= 2300 && mhz < 2700:
		return "2.4 GHz"
	case mhz >= 4900 && mhz < 5925:
		return "5 GHz"
	case mhz >= 5925 && mhz < 7200:
		return "6 GHz"
	case mhz >= 57000 && mhz < 72000:
		return "60 GHz"
	}
	return strconv.Itoa(int(math.Round(mhz/1000))) + " GHz"
}
