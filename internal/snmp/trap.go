package snmp

import (
	"bytes"
	"strconv"
	"strings"
)

// Kinds of a PDU a device sends by itself.
const (
	TrapV1 = 0xa4
	Inform = 0xa6 // a trap that wants an answer
	TrapV2 = 0xa7
)

// Of the traps every device knows (SNMPv2-MIB, IF-MIB).
const (
	stdTraps    = "1.3.6.1.6.3.1.1.5."
	ColdStart   = stdTraps + "1"
	WarmStart   = stdTraps + "2"
	LinkDown    = stdTraps + "3"
	LinkUp      = stdTraps + "4"
	AuthFailure = stdTraps + "5"
)

const (
	sysUpTime     = "1.3.6.1.2.1.1.3.0"
	trapOID       = "1.3.6.1.6.3.1.1.4.1.0"
	trapInfo      = "1.3.6.1.6.3.1.1.4.3.0"
	trapAddress   = "1.3.6.1.6.3.18.1.3.0"
	trapCommunity = "1.3.6.1.6.3.18.1.4.0"
)

// V1Trap is what stands in front of the objects in a trap of v1.
type V1Trap struct {
	Enterprise        string
	Agent             []byte // its IPv4 address
	Generic, Specific int
	Uptime            uint64
}

// Trap is what a device tells by itself, the same for all versions.
type Trap struct {
	OID   string
	Agent string // the address of the device, when somebody passes its trap on; may be empty
	Binds []Bind // without those that belong to the trap itself
}

// Trap reads the message as a trap or an inform; false: it is something else. Of v3 it has to be opened before.
func (m *Message) Trap() (t Trap, ok bool) {
	switch m.PDU.Kind {
	case TrapV1:
		v := m.PDU.V1
		if m.Version != V1 || v == nil {
			return t, false
		}
		if v.Generic >= 0 && v.Generic < 6 { // RFC 3584, 3.1
			t.OID = stdTraps + strconv.Itoa(v.Generic+1)
		} else {
			t.OID = v.Enterprise + ".0." + strconv.Itoa(v.Specific)
		}
		t.Agent = address(v.Agent)
	case TrapV2, Inform:
		if m.Version == V1 {
			return t, false
		}
	default:
		return t, false
	}
	for _, b := range m.PDU.Binds {
		switch b.OID {
		case trapOID:
			t.OID = b.Value.OID
		case trapAddress:
			t.Agent = address(b.Value.Bytes)
		case sysUpTime, trapInfo, trapCommunity: // the community is a secret: it goes no further
		default:
			t.Binds = append(t.Binds, b)
		}
	}
	return t, t.OID != ""
}

func address(b []byte) string {
	if len(b) != 4 || b[0] == 0 {
		return ""
	}
	return strconv.Itoa(int(b[0])) + "." + strconv.Itoa(int(b[1])) + "." + strconv.Itoa(int(b[2])) + "." + strconv.Itoa(int(b[3]))
}

// Received is the answer to an inform of v2c.
func (m *Message) Received() ([]byte, error) {
	return (&Message{Version: m.Version, Community: m.Community, PDU: PDU{Kind: Response, RequestID: m.PDU.RequestID, Binds: m.PDU.Binds}}).Encode(nil)
}

// NewTrap makes the PDU of a trap, or of an inform, for v2c and v3.
func NewTrap(kind byte, id int32, oid string, uptime uint64, binds ...Bind) PDU {
	return PDU{Kind: kind, RequestID: id, Binds: append([]Bind{{sysUpTime, Value{Type: TimeTicks, Uint: uptime}}, {trapOID, Value{Type: ObjectID, OID: oid}}}, binds...)}
}

// Show is a value for people; empty: there is nothing to read in it.
func (v Value) Show() string {
	switch v.Type {
	case IPAddress:
		return address(v.Bytes)
	case ObjectID:
		return v.OID
	case Octets:
		text, odd := v.Text(), 0
		for _, c := range v.Bytes {
			if c < 32 && !strings.ContainsRune("\t\r\n", rune(c)) && c != 0 {
				odd++
			}
		}
		if odd == 0 && (len(v.Bytes) != 6 || isASCII(bytes.TrimRight(v.Bytes, "\x00"))) {
			return text
		}
		if len(v.Bytes) == 6 {
			const hex = "0123456789ABCDEF"
			out := make([]byte, 0, 17)
			for i, c := range v.Bytes {
				if i > 0 {
					out = append(out, ':')
				}
				out = append(out, hex[c>>4], hex[c&15])
			}
			return string(out)
		}
		return ""
	}
	if n, ok := v.Number(); ok {
		return strconv.FormatFloat(n, 'f', -1, 64)
	}
	return ""
}

func isASCII(b []byte) bool {
	for _, c := range b {
		if c < 32 || c > 126 {
			return false
		}
	}
	return true
}
