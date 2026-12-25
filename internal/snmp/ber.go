// Package snmp reads devices over SNMP v1, v2c and v3 (RFC 1157, 3416, 3414, 3826, 7860). It never writes.
package snmp

import (
	"cmp"
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Types of a value.
const (
	Integer   = 0x02
	Octets    = 0x04
	Null      = 0x05
	ObjectID  = 0x06
	sequence  = 0x30
	IPAddress = 0x40
	Counter32 = 0x41
	Gauge32   = 0x42
	TimeTicks = 0x43
	Opaque    = 0x44
	Counter64 = 0x46

	NoSuchObject   = 0x80
	NoSuchInstance = 0x81
	EndOfMib       = 0x82
)

// Kinds of a PDU.
const (
	Get      = 0xa0
	GetNext  = 0xa1
	Response = 0xa2
	GetBulk  = 0xa5
	Report   = 0xa8
)

var errShort = errors.New("a broken SNMP message")

// Value is what a device answers for one object.
type Value struct {
	Type  byte
	Int   int64  // Integer
	Uint  uint64 // counters, gauges, ticks
	Bytes []byte // Octets, IPAddress, Opaque
	OID   string // ObjectID
}

// Exists: the device has this object.
func (v Value) Exists() bool {
	return v.Type != 0 && v.Type != Null && v.Type != NoSuchObject && v.Type != NoSuchInstance && v.Type != EndOfMib
}

// Number of a counter, a gauge or an integer; net-snmp also writes numbers as text and as "opaque" floats.
func (v Value) Number() (float64, bool) {
	switch v.Type {
	case Integer:
		return float64(v.Int), true
	case Counter32, Gauge32, TimeTicks, Counter64:
		return float64(v.Uint), true
	case Octets:
		n, err := strconv.ParseFloat(strings.TrimSpace(string(v.Bytes)), 64)
		return n, err == nil && !math.IsNaN(n) && !math.IsInf(n, 0)
	case Opaque:
		if b := v.Bytes; len(b) == 7 && b[0] == 0x9f && b[1] == 0x78 && b[2] == 4 {
			f := float64(math.Float32frombits(binary.BigEndian.Uint32(b[3:])))
			return f, !math.IsNaN(f) && !math.IsInf(f, 0)
		}
	}
	return 0, false
}

// Text of an octet string without what cannot be shown; old devices end it with zeros.
func (v Value) Text() string {
	if v.Type != Octets {
		return ""
	}
	b := v.Bytes
	if !utf8.Valid(b) { // Latin-1
		r := make([]rune, len(b))
		for i, c := range b {
			r[i] = rune(c)
		}
		b = []byte(string(r))
	}
	return strings.Join(strings.Fields(strings.Map(func(r rune) rune {
		if r == '\n' || r == '\r' || r == '\t' {
			return ' '
		}
		if !unicode.IsPrint(r) {
			return -1
		}
		return r
	}, string(b))), " ")
}

type Bind struct {
	OID   string
	Value Value
}

type PDU struct {
	Kind        byte
	RequestID   int32
	ErrorStatus int // GetBulk: non-repeaters
	ErrorIndex  int // GetBulk: max-repetitions
	Binds       []Bind
	V1          *V1Trap // of a trap of v1, instead of the numbers above
}

// --- writing ---

func tlv(tag byte, parts ...[]byte) []byte {
	n := 0
	for _, p := range parts {
		n += len(p)
	}
	out := make([]byte, 0, n+6)
	out = append(out, tag)
	switch {
	case n < 0x80:
		out = append(out, byte(n))
	case n < 0x100:
		out = append(out, 0x81, byte(n))
	default:
		out = append(out, 0x82, byte(n>>8), byte(n))
	}
	for _, p := range parts {
		out = append(out, p...)
	}
	return out
}

func putInt(v int64) []byte {
	b := binary.BigEndian.AppendUint64(nil, uint64(v))
	for len(b) > 1 && (b[0] == 0 && b[1] < 0x80 || b[0] == 0xff && b[1] >= 0x80) {
		b = b[1:]
	}
	return tlv(Integer, b)
}

func putUint(tag byte, v uint64) []byte {
	b := binary.BigEndian.AppendUint64([]byte{0}, v)
	for len(b) > 1 && b[0] == 0 && b[1] < 0x80 {
		b = b[1:]
	}
	return tlv(tag, b)
}

// ParseOID gives the numbers of "1.3.6.1".
func ParseOID(s string) ([]uint32, error) {
	parts := strings.Split(strings.TrimPrefix(s, "."), ".")
	out := make([]uint32, len(parts))
	for i, p := range parts {
		n, err := strconv.ParseUint(p, 10, 32)
		if err != nil {
			return nil, fmt.Errorf("%q is no object id", s)
		}
		out[i] = uint32(n)
	}
	if len(out) < 2 || out[0] > 2 || out[0] < 2 && out[1] > 39 {
		return nil, fmt.Errorf("%q is no object id", s)
	}
	return out, nil
}

func putOID(s string) ([]byte, error) {
	o, err := ParseOID(s)
	if err != nil {
		return nil, err
	}
	var b []byte
	put := func(v uint64) {
		var t [10]byte
		i := len(t) - 1
		t[i] = byte(v & 0x7f)
		for v >>= 7; v > 0; v >>= 7 {
			i--
			t[i] = byte(v&0x7f) | 0x80
		}
		b = append(b, t[i:]...)
	}
	put(uint64(o[0])*40 + uint64(o[1]))
	for _, v := range o[2:] {
		put(uint64(v))
	}
	return tlv(ObjectID, b), nil
}

func (v Value) encode() ([]byte, error) {
	switch v.Type {
	case Integer:
		return putInt(v.Int), nil
	case Counter32, Gauge32, TimeTicks, Counter64:
		return putUint(v.Type, v.Uint), nil
	case Octets, IPAddress, Opaque:
		return tlv(v.Type, v.Bytes), nil
	case ObjectID:
		return putOID(v.OID)
	case NoSuchObject, NoSuchInstance, EndOfMib:
		return tlv(v.Type), nil
	}
	return tlv(Null), nil
}

func (p PDU) encode() ([]byte, error) {
	var list []byte
	for _, b := range p.Binds {
		o, err := putOID(b.OID)
		if err != nil {
			return nil, err
		}
		v, err := b.Value.encode()
		if err != nil {
			return nil, err
		}
		list = append(list, tlv(sequence, o, v)...)
	}
	if p.Kind == TrapV1 {
		if p.V1 == nil {
			return nil, errors.New("a trap of v1 needs its head")
		}
		o, err := putOID(p.V1.Enterprise)
		if err != nil {
			return nil, err
		}
		return tlv(p.Kind, o, tlv(IPAddress, p.V1.Agent), putInt(int64(p.V1.Generic)), putInt(int64(p.V1.Specific)), putUint(TimeTicks, p.V1.Uptime), tlv(sequence, list)), nil
	}
	return tlv(p.Kind, putInt(int64(p.RequestID)), putInt(int64(p.ErrorStatus)), putInt(int64(p.ErrorIndex)), tlv(sequence, list)), nil
}

// --- reading ---

// reader takes one element after another. After the first error it gives nothing more.
type reader struct {
	b   []byte
	err error
}

func (r *reader) next() (tag byte, v []byte) {
	b := r.b
	if r.err != nil || len(b) < 2 || b[0]&0x1f == 0x1f {
		r.err = errShort
		return 0, nil
	}
	n, head := int(b[1]), 2
	if n >= 0x80 {
		size := n & 0x7f
		if size == 0 || size > 4 || len(b) < 2+size {
			r.err = errShort
			return 0, nil
		}
		n = 0
		for _, c := range b[2 : 2+size] {
			n = n<<8 | int(c)
		}
		head += size
	}
	if n < 0 || n > len(b)-head {
		r.err = errShort
		return 0, nil
	}
	r.b = b[head+n:]
	return b[0], b[head : head+n]
}

func (r *reader) want(tag byte) []byte {
	t, v := r.next()
	if r.err == nil && t != tag {
		r.err = errShort
	}
	if r.err != nil {
		return nil
	}
	return v
}

func (r *reader) int() int64 {
	v := r.want(Integer)
	if r.err == nil && (len(v) == 0 || len(v) > 8) {
		r.err = errShort
	}
	return signed(v)
}

func signed(b []byte) int64 {
	var n int64
	for i, c := range b {
		if i == 0 && c >= 0x80 {
			n = -1
		}
		n = n<<8 | int64(c)
	}
	return n
}

// unsigned also reads what some devices write: 4 bytes with the top bit set and no zero before them.
func unsigned(b []byte) uint64 {
	var n uint64
	for _, c := range b {
		n = n<<8 | uint64(c)
	}
	return n
}

func oidText(b []byte) (string, error) {
	var s []byte
	var n uint64
	first := true
	for i, c := range b {
		if n > math.MaxUint32 {
			return "", errShort
		}
		n = n<<7 | uint64(c&0x7f)
		if c >= 0x80 {
			if i == len(b)-1 {
				return "", errShort
			}
			continue
		}
		if n > math.MaxUint32 && !first {
			return "", errShort
		}
		if first {
			top := min(n/40, 2)
			s = strconv.AppendUint(s, top, 10)
			n -= top * 40
			first = false
		}
		s = append(s, '.')
		s = strconv.AppendUint(s, n, 10)
		n = 0
	}
	if first {
		return "0.0", nil
	}
	return string(s), nil
}

func readValue(tag byte, b []byte) (Value, error) {
	v := Value{Type: tag}
	switch tag {
	case Integer:
		if len(b) > 8 {
			return v, errShort
		}
		v.Int = signed(b)
	case Counter32, Gauge32, TimeTicks:
		if len(b) > 5 {
			return v, errShort
		}
		v.Uint = unsigned(b) & math.MaxUint32
	case Counter64:
		if len(b) > 9 {
			return v, errShort
		}
		v.Uint = unsigned(b)
	case Octets, IPAddress, Opaque:
		v.Bytes = slices.Clone(b)
	case ObjectID:
		s, err := oidText(b)
		if err != nil {
			return v, err
		}
		v.OID = s
	}
	return v, nil
}

func readPDU(r *reader) (PDU, error) {
	kind, body := r.next()
	if r.err != nil {
		return PDU{}, r.err
	}
	in := &reader{b: body}
	p := PDU{Kind: kind}
	if kind == TrapV1 {
		from, err := oidText(in.want(ObjectID))
		if in.err != nil || err != nil {
			return p, errShort
		}
		p.V1 = &V1Trap{Enterprise: from, Agent: slices.Clone(in.want(IPAddress)), Generic: int(in.int()), Specific: int(in.int()), Uptime: unsigned(in.want(TimeTicks))}
	} else {
		p.RequestID, p.ErrorStatus, p.ErrorIndex = int32(in.int()), int(in.int()), int(in.int())
	}
	list := &reader{b: in.want(sequence)}
	if in.err != nil {
		return p, in.err
	}
	for len(list.b) > 0 {
		one := &reader{b: list.want(sequence)}
		if list.err != nil {
			return p, list.err
		}
		o := one.want(ObjectID)
		tag, raw := one.next()
		if one.err != nil {
			return p, one.err
		}
		name, err := oidText(o)
		if err != nil {
			return p, err
		}
		v, err := readValue(tag, raw)
		if err != nil {
			return p, err
		}
		p.Binds = append(p.Binds, Bind{name, v})
	}
	return p, nil
}

// Compare says which object comes first, number by number.
func Compare(a, b string) int {
	for a != "" && b != "" {
		var x, y string
		x, a, _ = strings.Cut(a, ".")
		y, b, _ = strings.Cut(b, ".")
		if c := cmp.Or(cmp.Compare(len(x), len(y)), strings.Compare(x, y)); c != 0 { // no leading zeros
			return c
		}
	}
	return cmp.Compare(len(a), len(b))
}
