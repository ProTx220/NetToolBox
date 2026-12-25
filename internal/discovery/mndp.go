// Package discovery finds devices on the local networks by the protocols their vendors' own tools use.
// Both work alike: a 4-byte probe to the broadcast address, and each device answers with its name,
// version, model, MAC and addresses. MikroTik: MNDP, UDP 5678. Ubiquiti: UDP 10001.
package discovery

import (
	"encoding/binary"
	"net"
	"net/netip"
	"strings"
)

const Port = 5678

// Device is one answer.
type Device struct {
	MAC        string `json:"mac,omitempty"`
	Identity   string `json:"identity,omitempty"`
	Version    string `json:"version,omitempty"`
	Platform   string `json:"platform,omitempty"`
	Board      string `json:"board,omitempty"`
	SoftwareID string `json:"softwareId,omitempty"`
	Interface  string `json:"interface,omitempty"` // the router's own interface the answer left by
	IPv4       string `json:"ipv4,omitempty"`
	IPv6       string `json:"ipv6,omitempty"`
	UptimeSec  int64  `json:"uptimeSec,omitempty"`
	SSID       string `json:"ssid,omitempty"`  // of a Ubiquiti radio
	Image      string `json:"image,omitempty"` // Ubiquiti: the full name of the firmware, "XW.v6.3.16..."
	New        bool   `json:"new,omitempty"`   // Ubiquiti: with factory settings, or not taken by a controller yet
	From       string `json:"from"`            // address the answer came from
	Port       int    `json:"port,omitempty"`  // SNMP: when it is not the usual one

	addrs string // all it named, with commas
}

// TLV types of an MNDP announcement.
const (
	tMAC        = 1
	tIdentity   = 5
	tVersion    = 7
	tPlatform   = 8
	tUptime     = 10
	tSoftwareID = 11
	tBoard      = 12
	tUnpack     = 14
	tIPv6       = 15
	tInterface  = 16
	tIPv4       = 17
)

// Decode reads an announcement: a 4-byte header, then type (2 bytes), length (2 bytes) and value,
// big-endian; the uptime is little-endian seconds. ok is false for a probe or for anything else.
func Decode(b []byte) (d Device, ok bool) {
	if len(b) < 8 {
		return d, false
	}
	b = b[4:]
	for len(b) >= 4 {
		t, n := binary.BigEndian.Uint16(b), int(binary.BigEndian.Uint16(b[2:]))
		if len(b) < 4+n {
			break
		}
		v := b[4 : 4+n]
		b = b[4+n:]
		switch t {
		case tMAC:
			if n == 6 {
				d.MAC = strings.ToUpper(net.HardwareAddr(v).String())
				ok = true
			}
		case tIdentity:
			d.Identity, ok = text(v), true
		case tVersion:
			d.Version = text(v)
		case tPlatform:
			d.Platform = text(v)
		case tUptime:
			if n == 4 {
				d.UptimeSec = int64(binary.LittleEndian.Uint32(v))
			}
		case tSoftwareID:
			d.SoftwareID = text(v)
		case tBoard:
			d.Board = text(v)
		case tIPv6:
			if a, good := netip.AddrFromSlice(v); good && n == 16 {
				d.IPv6 = a.String()
			}
		case tInterface:
			d.Interface = text(v)
		case tIPv4:
			if n == 4 {
				d.IPv4 = netip.AddrFrom4([4]byte(v)).String()
			}
		}
	}
	return d, ok
}

// text keeps printable characters only: the values go to a web page and a device list.
func text(v []byte) string {
	s := strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f || r == 0xfffd {
			return -1
		}
		return r
	}, strings.ToValidUTF8(string(v), ""))
	if len(s) > 128 {
		s = s[:128]
	}
	return strings.TrimSpace(s)
}

// Encode writes an announcement, as a router sends it (for the pretend router and for tests).
func Encode(d Device, seq uint16) []byte {
	out := []byte{0, 0, byte(seq >> 8), byte(seq)}
	put := func(t uint16, v []byte) {
		out = binary.BigEndian.AppendUint16(out, t)
		out = binary.BigEndian.AppendUint16(out, uint16(len(v)))
		out = append(out, v...)
	}
	if mac, err := net.ParseMAC(d.MAC); err == nil && len(mac) == 6 {
		put(tMAC, mac)
	}
	put(tIdentity, []byte(d.Identity))
	put(tVersion, []byte(d.Version))
	put(tPlatform, []byte(d.Platform))
	put(tUptime, binary.LittleEndian.AppendUint32(nil, uint32(d.UptimeSec)))
	put(tSoftwareID, []byte(d.SoftwareID))
	put(tBoard, []byte(d.Board))
	put(tUnpack, []byte{1})
	if a, err := netip.ParseAddr(d.IPv6); err == nil && a.Is6() {
		b := a.As16()
		put(tIPv6, b[:])
	}
	put(tInterface, []byte(d.Interface))
	if a, err := netip.ParseAddr(d.IPv4); err == nil && a.Is4() {
		b := a.As4()
		put(tIPv4, b[:])
	}
	return out
}

// Respond answers every probe that reaches conn with d, the way a router does: for the pretend router.
func Respond(conn net.PacketConn, d func() Device) error {
	buf := make([]byte, 1500)
	var seq uint16
	for {
		n, from, err := conn.ReadFrom(buf)
		if err != nil {
			return err
		}
		if n != 4 {
			continue
		}
		seq++
		conn.WriteTo(Encode(d(), seq), from)
	}
}
