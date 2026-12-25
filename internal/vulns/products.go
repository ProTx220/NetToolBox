package vulns

import (
	"regexp"
	"strings"

	"nettoolbox/internal/model"
)

// Vendors NVD is asked about, and how.
type source struct {
	name  string
	cpe   []string       // products NVD has gone through
	words []string       // and what it has not: found by a word in the text
	maker *regexp.Regexp // who has to be named as the maker
	about *regexp.Regexp // a text about our kind of software, when no maker is named
}

var sources = map[string]source{
	"mikrotik": {name: "MikroTik", cpe: []string{"cpe:2.3:o:mikrotik:routeros"}, words: []string{"MikroTik"},
		maker: regexp.MustCompile(`(?i)^mikrotik`), about: regexp.MustCompile(`(?i)routeros|mikrotik firmware`)},
	"teltonika": {name: "Teltonika", cpe: []string{"cpe:2.3:o:teltonika", "cpe:2.3:o:teltonika-networks"}, words: []string{"Teltonika"},
		maker: regexp.MustCompile(`(?i)^teltonika`), about: regexp.MustCompile(`(?i)rutos|\b(rut|trb)\w?\d`)},
	"ubiquiti": {name: "Ubiquiti", cpe: []string{"cpe:2.3:o:ui", "cpe:2.3:a:ui", "cpe:2.3:o:ubnt"}, words: []string{"Ubiquiti", "UniFi"},
		maker: regexp.MustCompile(`(?i)^(ubiquiti|ui$|ubnt)`), about: regexp.MustCompile(`(?i)ubiquiti.*(firmware|airos|unifi|edgeos|\bU\d)|\bairos\b`)},
}

// plain makes one word of a product's name, so that "UniFi Access Points", "unifi_uap_firmware" and
// "UDM-Pro" can be looked up.
func plain(s string) string {
	s = strings.ToLower(strings.ReplaceAll(s, "+", "plus"))
	s = strings.TrimSuffix(strings.TrimSpace(s), "firmware")
	return strings.Map(func(r rune) rune {
		if r >= 'a' && r <= 'z' || r >= '0' && r <= '9' {
			return r
		}
		return -1
	}, s)
}

// Consoles by the name of their model. What each is called differs from record to record.
var consoles = map[string][]string{
	"UDM":            {"unifidreammachine", "dreammachines"},
	"UDM-Pro":        {"unifidreammachinepro", "dreammachines"},
	"UDM-SE":         {"unifidreammachinespecialedition", "dreammachines"},
	"UDM-Pro-Max":    {"unifidreammachinepromax", "dreammachines"},
	"UDM-Beast":      {"unifidreammachinebeast", "dreammachines"},
	"UDR":            {"unifidreamrouter", "dreamrouters"},
	"UDR7":           {"unifidreamrouter7", "dreamrouters"},
	"UDR-5G-Max":     {"unifidreamrouter5gmax", "udr5g", "dreamrouters"},
	"UDW":            {"unifidreamwall", "dreamwall"},
	"UCG-Ultra":      {"unificloudgatewayultra", "cloudgateways"},
	"UCG-Max":        {"unificloudgatewaymax", "cloudgateways"},
	"UCG-Fiber":      {"unificloudgatewayfiber", "cloudgateways"},
	"UCG-Industrial": {"unificloudgatewayindustrial", "cloudgateways"},
	"UX":             {"unifiexpress", "express"},
	"UX7":            {"unifiexpress7", "express7"},
	"EFG":            {"enterprisefortressgateway", "enterprisefirewalls"},
	"EF-Core":        {"enterprisefirewallcore", "enterprisefirewalls"},
	"UCK-G2":         {"unificloudkey", "uck", "cloudkeys"},
	"UCK-G2-Plus":    {"unificloudkeyplus", "uckp", "cloudkeys"},
	"CK-Enterprise":  {"unificloudkeyenterprise", "uckenterprise", "cloudkeys"},
}

var family = regexp.MustCompile(`^[A-Z]+`)

// targetOf says what runs on a device. Without a version, or for what no record would name, there is none.
func targetOf(driver string, f model.Facts) (target, bool) {
	t := target{Version: strings.TrimSpace(f.Firmware)}
	if _, ok := parse(t.Version); !ok {
		return t, false
	}
	name, own := strings.TrimSpace(f.Model), plain(f.Model)
	add := func(n ...string) { t.Names = append(t.Names, n...) }
	switch driver {
	case "routeros":
		t.Vendor, t.Software, t.LongTerm = "mikrotik", "RouterOS", f.Extra["Channel"] == "long-term"
		add("routeros", "mikrotikrouteros")
		if strings.HasPrefix(name, "CHR") {
			add("cloudhostedrouter")
		}
	case "rutos":
		t.Vendor, t.Software = "teltonika", "RutOS"
		kind := family.FindString(strings.ToUpper(name))
		if kind == "TSW" || kind == "SWM" {
			t.Software = "TSWOS"
			add("tswos")
		} else {
			add("rutos", "rutosdevices")
		}
		if own != "" {
			add(own, "gateway"+own, strings.ToLower(kind))
		}
	case "unifi":
		t.Vendor, t.Builds = "ubiquiti", true
		if f.Extra["Kind"] == "" { // the controller: its version is of the application, also on a console
			t.Software = "UniFi Network"
			add("unifinetworkapplication", "unifinetworkserver", "unifinetworkcontroller", "unificontroller", "unifinetwork")
			break
		}
		t.Software = "UniFi " + name
		add(own, "unifi"+own)
		switch kind := f.Extra["Kind"]; {
		case consoles[name] != nil:
			add(consoles[name]...)
		case strings.HasPrefix(name, "UXG"):
			add("unifigateways")
		case strings.HasPrefix(name, "USG"):
			add("unifiusg")
		case kind == "Access point":
			add("unifiaccesspoints", "unifiuap", "unifi"+own+"accesspoint")
			if strings.HasPrefix(name, "UAP-AC") {
				add("unifiuapac")
			}
		case kind == "Switch":
			add("unifiswitches", "unifiswitch", "unifiusw")
		}
	case "airos":
		t.Vendor, t.Builds = "ubiquiti", true
		t.airmax(own)
	case "uisp":
		t.Vendor, t.Builds = "ubiquiti", true
		short := strings.ToUpper(name)
		switch {
		case name == "UISP":
			t.Software = "UISP"
			add("uisp", "uispapplication", "unms")
		case strings.Contains(short, "AIRFIBER") || strings.HasPrefix(short, "AF"):
			t.Software = name
			own = strings.TrimPrefix(strings.TrimPrefix(own, "airfiber"), "af")
			add("airfiber"+own, "airfiberaf"+own, "af"+own)
			if strings.HasPrefix(own, "60") {
				add("airfiber60", "airfiberaf60")
			}
		case strings.Contains(short, "GIGABEAM") || strings.HasPrefix(short, "GBE"):
			t.Software = name
			add("airfibergigabeam", own)
		case strings.HasPrefix(short, "EDGEROUTER") || strings.HasPrefix(short, "ER-"):
			t.Software = "EdgeOS"
			add("edgeos", "edgemax", "edgemaxedgerouter", own, strings.Replace(own, "edgerouter", "er", 1))
		case strings.HasPrefix(short, "EDGESWITCH") || strings.HasPrefix(short, "ES-"):
			t.Software = "EdgeSwitch"
			if strings.HasSuffix(short, "XP") {
				add("edgeswitchx", "edgeswitchxp")
			} else {
				add("edgeswitch")
			}
		case strings.HasPrefix(f.Extra["Kind"], "airMAX") || strings.Contains(short, "5AC") || f.Extra["Kind"] == "Access point" || f.Extra["Kind"] == "Station":
			t.airmax(own)
		default:
			t.Software = name
			add(own)
		}
	default:
		return t, false
	}
	return t, len(t.Names) > 0 && t.Names[0] != ""
}

// airmax: the ac radios have airOS 7 and 8, the older M ones end with 6.
func (t *target) airmax(own string) {
	t.Software = "airOS"
	t.Names = append(t.Names, "airos", "airmax", own)
	if v, _ := parse(t.Version); at(v.n, 0) >= 7 {
		t.Names = append(t.Names, "airmaxac")
	} else {
		t.Below = 7
		t.Names = append(t.Names, "airmaxm", "airmaxmxm", "airmaxmxw", "airmaxmti")
	}
}
