package discovery

import (
	"encoding/binary"
	"net"
	"net/netip"
	"regexp"
	"strings"
)

// Ubiquiti's discovery protocol. An answer is a version (1 or 2), a command, the length of the rest
// (2 bytes, big-endian), then fields: type (1 byte), length (2 bytes), value. By open-source tools that
// speak it; they do not agree on every field, and only those they agree on are read.

const UbiquitiPort = 10001

// Sources name two commands for version 2; a device ignores the one it does not know.
var ubntProbes = [][]byte{{1, 0, 0, 0}, {2, 8, 0, 0}, {2, 10, 0, 0}}

const (
	uMAC      = 0x01
	uAddress  = 0x02 // MAC and IPv4, once for every interface
	uFirmware = 0x03
	uUptime   = 0x0a
	uHostname = 0x0b
	uPlatform = 0x0c
	uSSID     = 0x0d
	uModel    = 0x14
	uModel2   = 0x15
	uVersion  = 0x16
	uDefault  = 0x17
)

var ubntVersion = regexp.MustCompile(`\.v?(\d+\.\d+\.\d+)`)

// DecodeUbiquiti reads an answer. ok is false for a probe or for anything else.
func DecodeUbiquiti(b []byte) (d Device, ok bool) {
	if len(b) < 8 || b[0] != 1 && b[0] != 2 || b[0] == 1 && b[1] != 0 {
		return d, false
	}
	v2 := b[0] == 2
	b = b[4:min(len(b), 4+int(binary.BigEndian.Uint16(b[2:])))]
	var addrs []string
	for len(b) >= 3 {
		t, n := b[0], int(binary.BigEndian.Uint16(b[1:]))
		if len(b) < 3+n {
			break
		}
		v := b[3 : 3+n]
		b = b[3+n:]
		switch t {
		case uMAC:
			if n == 6 {
				d.MAC = strings.ToUpper(net.HardwareAddr(v).String())
			}
		case uAddress:
			if n == 10 {
				if d.MAC == "" {
					d.MAC = strings.ToUpper(net.HardwareAddr(v[:6]).String())
				}
				if a := netip.AddrFrom4([4]byte(v[6:])); !a.IsUnspecified() {
					addrs = append(addrs, a.String())
				}
			}
		case uFirmware:
			d.Image = text(v)
		case uUptime:
			if n == 4 {
				d.UptimeSec = int64(binary.BigEndian.Uint32(v))
			}
		case uHostname:
			d.Identity = text(v)
		case uPlatform:
			d.Platform = text(v)
		case uSSID:
			d.SSID = text(v)
		case uModel, uModel2:
			d.Board = text(v)
		case uVersion:
			d.Version = text(v)
		case uDefault:
			d.New = v2 && n == 1 && v[0] == 1
		}
	}
	if len(addrs) > 0 {
		d.IPv4 = addrs[0]
	}
	d.addrs = strings.Join(addrs, ",")
	if d.Version == "" {
		if m := ubntVersion.FindStringSubmatch(d.Image); m != nil {
			d.Version = m[1]
		}
	}
	return d, d.MAC != ""
}

// EncodeUbiquiti writes an answer of version 1 (for the pretend radio and for tests).
func EncodeUbiquiti(d Device) []byte {
	var out []byte
	put := func(t byte, v []byte) {
		out = append(out, t)
		out = binary.BigEndian.AppendUint16(out, uint16(len(v)))
		out = append(out, v...)
	}
	if m, err := net.ParseMAC(d.MAC); err == nil && len(m) == 6 {
		put(uMAC, m)
		if a, err := netip.ParseAddr(d.IPv4); err == nil && a.Is4() {
			b := a.As4()
			put(uAddress, append(append([]byte{}, m...), b[:]...))
		}
	}
	put(uFirmware, []byte(d.Image))
	put(uUptime, binary.BigEndian.AppendUint32(nil, uint32(d.UptimeSec)))
	put(uHostname, []byte(d.Identity))
	put(uPlatform, []byte(d.Platform))
	put(uSSID, []byte(d.SSID))
	put(0x0e, []byte{3})
	put(uModel, []byte(d.Board))
	return append(binary.BigEndian.AppendUint16([]byte{1, 0}, uint16(len(out))), out...)
}

var airOS = regexp.MustCompile(`^(XM|XW|TI|XS\d|2XS\d?|XC|2XC|WA|2WA)\.`)

// Family tells what a Ubiquiti device is, by the name of its firmware: airos, unifi, console (it
// runs UniFi itself), edge, or nothing when that is not known.
func (d Device) Family() string {
	image, platform := strings.ToUpper(d.Image), strings.ToUpper(d.Platform)
	has := func(s string, l ...string) bool {
		for _, p := range l {
			if strings.HasPrefix(s, p) {
				return true
			}
		}
		return false
	}
	switch {
	case airOS.MatchString(image):
		return "airos"
	case has(image, "EDGE", "ER-", "ES-") || has(platform, "ER-", "ERLITE", "ERPRO", "ES-", "EP-"):
		return "edge"
	case has(platform, "UDM", "UDR", "UDW", "UCG", "UCK", "UNVR", "EFG"):
		return "console"
	case has(image, "BZ.", "US.", "USW", "UGW", "UXG", "UAP") || has(platform, "UAP", "U6", "U7", "US", "UGW", "UXG", "UBB"):
		return "unifi"
	}
	return ""
}

// RespondUbiquiti answers every probe that reaches conn, for all of these devices: for the pretend radio.
func RespondUbiquiti(conn net.PacketConn, devices func() []Device) error {
	buf := make([]byte, 1500)
	for {
		n, from, err := conn.ReadFrom(buf)
		if err != nil {
			return err
		}
		if n == 4 && buf[0] == 1 {
			for _, d := range devices() {
				conn.WriteTo(EncodeUbiquiti(d), from)
			}
		}
	}
}
