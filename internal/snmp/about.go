package snmp

import (
	"regexp"
	"strconv"
	"strings"
)

// Enterprise is the number of the maker in an object id (sysObjectID); 0: none.
func Enterprise(oid string) int {
	rest, ok := strings.CutPrefix(oid, "1.3.6.1.4.1.")
	if !ok {
		return 0
	}
	first, _, _ := strings.Cut(rest, ".")
	n, _ := strconv.Atoi(first)
	return n
}

// Vendor names the makers behind the numbers that IANA gave them. Empty: not known.
func Vendor(enterprise int) string { return vendors[enterprise] }

var vendors = map[int]string{
	9: "Cisco", 11: "HP", 171: "D-Link", 207: "Allied Telesis", 236: "Samsung", 253: "Xerox", 259: "Accton", 311: "Microsoft", 318: "APC",
	367: "Ricoh", 368: "Axis", 534: "Eaton", 641: "Lexmark", 674: "Dell", 890: "Zyxel", 1248: "Epson", 1347: "Kyocera", 1588: "Brocade",
	1602: "Canon", 1916: "Extreme Networks", 1991: "Brocade", 2011: "Huawei", 2435: "Brother", 2606: "Rittal", 2620: "Check Point",
	2636: "Juniper", 3097: "WatchGuard", 3320: "BDCOM", 3955: "Linksys", 4413: "Broadcom", 4526: "Netgear", 4881: "Ruijie",
	5624: "Enterasys", 6027: "Dell", 6486: "Alcatel-Lucent", 6574: "Synology", 6876: "VMware", 7367: "DrayTek", 8691: "Moxa",
	8741: "SonicWall", 10002: "Ubiquiti", 10456: "Planet", 10876: "Supermicro", 11863: "TP-Link", 12356: "Fortinet", 13742: "Raritan",
	14823: "Aruba", 14988: "MikroTik", 17713: "Cambium", 21839: "Alaxala", 24681: "QNAP", 25053: "Ruckus", 25461: "Palo Alto Networks",
	25506: "H3C", 27514: "Qtech", 30065: "Arista", 33049: "Mellanox", 35265: "Eltex", 39165: "Hikvision", 40310: "Cumulus",
	41112: "Ubiquiti", 42397: "Grandstream", 46242: "Netonix", 47196: "HPE Aruba", 48690: "Teltonika",
}

var (
	unixes   = regexp.MustCompile(`^(Linux|FreeBSD|OpenBSD|NetBSD|Darwin|SunOS) \S+ (\S+)`)
	arch     = regexp.MustCompile(`\b(x86_64|amd64|i[3-6]86|aarch64|arm64|armv\w+|mips\w*|ppc\w*|riscv64)\b`)
	winnt    = regexp.MustCompile(`Windows.*Version ([\d.]+) \(Build (\d+)`)
	junos    = regexp.MustCompile(`^Juniper Networks, Inc\.? (\S+)`)
	ios      = regexp.MustCompile(`, (\S+) Software \(`)
	versions = []*regexp.Regexp{ // the first that finds something
		regexp.MustCompile(`(?i)\bversion[: ]+v?(\d[\w.()/\-]*)`),
		regexp.MustCompile(`(?i)\b(?:revision|firmware|release|software|ver|sw)\b[.: ]+(?:ver[. ]+)?v?(\d[\w.()\-]*|[a-z]{1,3}\.\d[\w.]*)`),
		regexp.MustCompile(`\bJUNOS (\d[\w.\-]*)`),
		regexp.MustCompile(`\b[vV](\d+\.\d[\w.()\-]*)`),
	}
)

// About is what a device says about itself in one line.
type About struct {
	Vendor, Model, Version, Kernel string
	Sure                           bool // the model is meant, not only the beginning of the line
}

func Describe(descr string, enterprise int) About {
	a := About{Vendor: Vendor(enterprise)}
	if m := unixes.FindStringSubmatch(descr); m != nil {
		a.Kernel = m[2]
		if a.Vendor == "" {
			a.Vendor, a.Model, a.Sure = m[1], "host", true
			if x := arch.FindAllString(descr, -1); len(x) > 0 { // the last word, after the name of the kernel
				a.Model = x[len(x)-1]
			}
			return a
		}
	} else if m := winnt.FindStringSubmatch(descr); m != nil {
		a.Model, a.Version, a.Sure = "Windows", m[1]+" build "+m[2], true
		return a
	} else {
		a.Version = VersionIn(descr)
	}
	a.Model = ModelIn(descr, a.Vendor)
	return a
}

// VersionIn looks for the version of the software in what a device says about itself (sysDescr).
func VersionIn(descr string) string {
	for _, re := range versions {
		if m := re.FindStringSubmatch(descr); m != nil {
			v := strings.TrimRight(m[1], ".-/")
			if !strings.Contains(v, "(") {
				v = strings.TrimRight(v, ")")
			}
			return v
		}
	}
	return ""
}

// ModelIn looks for the model there, or gives its beginning.
func ModelIn(descr, vendor string) string {
	for _, re := range []*regexp.Regexp{ios, junos} {
		if m := re.FindStringSubmatch(descr); m != nil {
			return m[1]
		}
	}
	m, _, _ := strings.Cut(descr, ",")
	m, _, _ = strings.Cut(m, ";")
	for _, cut := range []string{vendor + " ", "RouterOS "} {
		if len(m) > len(cut) && strings.EqualFold(m[:len(cut)], cut) {
			m = m[len(cut):]
		}
	}
	if r := []rune(m); len(r) > 48 {
		m = strings.TrimSpace(string(r[:47])) + "…"
	}
	return m
}
