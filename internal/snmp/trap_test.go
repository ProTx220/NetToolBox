package snmp

import "testing"

func TestTrap(t *testing.T) {
	port := []Bind{{"1.3.6.1.2.1.2.2.1.1.7", Value{Type: Integer, Int: 7}}}
	for _, x := range []struct {
		pdu        PDU
		v          int
		oid, agent string
	}{
		{PDU{Kind: TrapV1, V1: &V1Trap{"1.3.6.1.4.1.9.1.1", []byte{10, 0, 0, 1}, 2, 0, 500}, Binds: port}, V1, LinkDown, "10.0.0.1"},
		{PDU{Kind: TrapV1, V1: &V1Trap{"1.3.6.1.4.1.318", []byte{0, 0, 0, 0}, 6, 5, 500}, Binds: port}, V1, "1.3.6.1.4.1.318.0.5", ""},
		{NewTrap(TrapV2, 5, LinkUp, 500, append(port, Bind{trapAddress, Value{Type: IPAddress, Bytes: []byte{10, 0, 0, 2}}}, Bind{trapCommunity, Value{Type: Octets, Bytes: []byte("s3cret")}})...), V2c, LinkUp, "10.0.0.2"},
		{NewTrap(Inform, 5, LinkUp, 500, port...), V2c, LinkUp, ""},
	} {
		b, err := (&Message{Version: x.v, Community: "c", PDU: x.pdu}).Encode(nil)
		if err != nil {
			t.Fatal(err)
		}
		m, err := Decode(b)
		if err != nil {
			t.Fatal(err)
		}
		got, ok := m.Trap()
		if !ok || got.OID != x.oid || got.Agent != x.agent || len(got.Binds) != 1 || got.Binds[0].Value.Int != 7 {
			t.Errorf("%+v", got)
		}
		for i := range b { // cut short anywhere it is refused or harmless
			if m, err := Decode(b[:i]); err == nil {
				m.Trap()
			}
		}
	}
	// From RFC 1157 by hand: community public, enterprise 1.3.6.1.4.1.8072.3.2.10, 127.0.0.1, link down, 1 s, nothing else.
	m, err := Decode([]byte("\x30\x2a\x02\x01\x00\x04\x06public\xa4\x1d\x06\x0a\x2b\x06\x01\x04\x01\xbf\x08\x03\x02\x0a\x40\x04\x7f\x00\x00\x01\x02\x01\x02\x02\x01\x00\x43\x01\x64\x30\x00"))
	if err != nil {
		t.Fatal(err)
	}
	if got, ok := m.Trap(); !ok || got.OID != LinkDown || got.Agent != "127.0.0.1" || m.PDU.V1.Enterprise != "1.3.6.1.4.1.8072.3.2.10" {
		t.Errorf("%+v", got)
	}
	if _, ok := (&Message{Version: V2c, PDU: PDU{Kind: Get}}).Trap(); ok {
		t.Error("a question is no trap")
	}
}

func TestShow(t *testing.T) {
	for want, v := range map[string]Value{
		"10.0.0.1":          {Type: IPAddress, Bytes: []byte{10, 0, 0, 1}},
		"AA:BB:CC:00:01:02": {Type: Octets, Bytes: []byte{0xaa, 0xbb, 0xcc, 0, 1, 2}},
		"Lobby":             {Type: Octets, Bytes: []byte("Lobby\x00")},
		"uplink":            {Type: Octets, Bytes: []byte("uplink")},
		"42":                {Type: Gauge32, Uint: 42},
		"":                  {Type: Octets, Bytes: []byte{7, 0xea, 12, 24, 10, 0, 0, 0}}, // a date
	} {
		if got := v.Show(); got != want {
			t.Errorf("%q, want %q", got, want)
		}
	}
}
