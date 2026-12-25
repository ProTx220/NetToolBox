package discovery

import (
	"net"

	"nettoolbox/internal/snmp"
)

// Two questions: who are you, with the community that devices come with (v1 for the old ones), and what is
// your SNMP v3 id, which is told without any login.
var snmpd = protocol{port: 161, probes: snmpProbes(), targets: "NTB_SNMP_TARGETS", each: "NTB_SNMP_SCAN", decode: decodeSNMP}

const (
	sysDescr    = "1.3.6.1.2.1.1.1.0"
	sysObjectID = "1.3.6.1.2.1.1.2.0"
	sysUpTime   = "1.3.6.1.2.1.1.3.0"
	sysName     = "1.3.6.1.2.1.1.5.0"
)

func snmpProbes() (out [][]byte) {
	who := snmp.PDU{Kind: snmp.Get, RequestID: 1, Binds: []snmp.Bind{{OID: sysDescr}, {OID: sysObjectID}, {OID: sysUpTime}, {OID: sysName}}}
	for _, m := range []*snmp.Message{
		{Version: snmp.V2c, Community: "public", PDU: who},
		{Version: snmp.V1, Community: "public", PDU: who},
		{Version: snmp.V3, ID: 1, Flags: snmp.FlagReportable, PDU: snmp.PDU{Kind: snmp.Get, RequestID: 1}},
	} {
		if b, err := m.Encode(nil); err == nil {
			out = append(out, b)
		}
	}
	return out
}

// decodeSNMP: Platform is the maker, Board the model.
func decodeSNMP(b []byte) (Device, bool) {
	m, err := snmp.Decode(b)
	if err != nil {
		return Device{}, false
	}
	if m.Version == snmp.V3 {
		return byEngine(m.EngineID), len(m.EngineID) >= 5
	}
	if m.PDU.Kind != snmp.Response {
		return Device{}, false
	}
	var d Device
	var descr string
	maker := 0
	for _, x := range m.PDU.Binds {
		switch x.OID {
		case sysDescr:
			descr = x.Value.Text()
		case sysObjectID:
			maker = snmp.Enterprise(x.Value.OID)
		case sysUpTime:
			d.UptimeSec = int64(x.Value.Uint / 100)
		case sysName:
			d.Identity = x.Value.Text()
		}
	}
	a := snmp.Describe(descr, maker)
	d.Platform, d.Board, d.Version = a.Vendor, a.Model, a.Version
	return d, true
}

// byEngine reads the id: the number of the maker, and often a MAC address (RFC 3411).
func byEngine(id []byte) (d Device) {
	if len(id) < 5 {
		return d
	}
	d.Platform = snmp.Vendor(int(id[0]&0x7f)<<24 | int(id[1])<<16 | int(id[2])<<8 | int(id[3]))
	if id[0]&0x80 != 0 && id[4] == 3 && len(id) == 11 {
		d.MAC = net.HardwareAddr(id[5:]).String()
	}
	return d
}
