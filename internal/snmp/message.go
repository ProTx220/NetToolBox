package snmp

import (
	"errors"
	"slices"
)

// Versions as they are written in a message.
const (
	V1  = 0
	V2c = 1
	V3  = 3
)

// Flags of a v3 message.
const (
	FlagAuth       = 1
	FlagPriv       = 2
	FlagReportable = 4
)

const maxSize = 65507 // of a UDP datagram

// Message is a whole message. Of v3 the PDU is there after Open.
type Message struct {
	Version   int
	Community string

	ID            int32
	Flags         byte
	EngineID      []byte
	Boots, Time   int32
	User          string
	ContextEngine []byte
	Context       string

	PDU PDU

	raw, mac, salt, data []byte
	macAt                int
}

var (
	errDigest  = errors.New("the signature is wrong")
	errDecrypt = errors.New("it cannot be decrypted")
)

// Encode writes the message; keys are needed for a v3 message with FlagAuth or FlagPriv.
func (m *Message) Encode(k *Keys) ([]byte, error) {
	pdu, err := m.PDU.encode()
	if err != nil {
		return nil, err
	}
	if m.Version != V3 {
		return tlv(sequence, putInt(int64(m.Version)), tlv(Octets, []byte(m.Community)), pdu), nil
	}
	data := tlv(sequence, tlv(Octets, m.ContextEngine), tlv(Octets, []byte(m.Context)), pdu)
	var mac, salt []byte
	if m.Flags&FlagPriv != 0 {
		var sealed []byte
		if sealed, salt, err = k.encrypt(data, m.Boots, m.Time); err != nil {
			return nil, err
		}
		data = tlv(Octets, sealed)
	}
	if m.Flags&FlagAuth != 0 {
		mac = make([]byte, k.auth.size)
	}
	head := tlv(sequence, putInt(int64(m.ID)), putInt(maxSize), tlv(Octets, []byte{m.Flags}), putInt(3)) // 3: the user-based model
	params := tlv(sequence, tlv(Octets, m.EngineID), putInt(int64(m.Boots)), putInt(int64(m.Time)), tlv(Octets, []byte(m.User)),
		tlv(Octets, mac), tlv(Octets, salt))
	out := tlv(sequence, putInt(V3), head, tlv(Octets, params), data)
	if mac != nil {
		// The signature stands before the salt, and both before the data.
		at := len(out) - len(data) - len(tlv(Octets, salt)) - len(mac)
		copy(out[at:], k.sign(out))
	}
	return out, nil
}

// Decode reads a message. A v3 message has to be opened before its PDU can be read.
func Decode(b []byte) (*Message, error) {
	b = slices.Clip(slices.Clone(b))
	all := &reader{b: b}
	in := &reader{b: all.want(sequence)}
	m := &Message{Version: int(in.int()), raw: b}
	if all.err != nil || in.err != nil {
		return nil, errShort
	}
	if m.Version == V1 || m.Version == V2c {
		m.Community = string(in.want(Octets))
		var err error
		m.PDU, err = readPDU(in)
		return m, err
	}
	if m.Version != V3 {
		return nil, errShort
	}
	head := &reader{b: in.want(sequence)}
	m.ID = int32(head.int())
	head.int() // its largest message
	flags := head.want(Octets)
	model := head.int()
	sec := &reader{b: in.want(Octets)}
	p := &reader{b: sec.want(sequence)}
	m.EngineID = slices.Clone(p.want(Octets))
	m.Boots, m.Time = int32(p.int()), int32(p.int())
	m.User = string(p.want(Octets))
	m.mac = p.want(Octets)
	m.salt = p.want(Octets)
	if head.err != nil || sec.err != nil || p.err != nil || in.err != nil || len(flags) != 1 || model != 3 {
		return nil, errShort
	}
	m.Flags, m.data = flags[0], in.b
	// All parts are cut out of b and keep its end, so the capacity tells where one begins.
	m.macAt = cap(b) - cap(m.mac)
	return m, nil
}

// Open checks the signature, decrypts, and reads the PDU of a v3 message.
func (m *Message) Open(k *Keys) error {
	if m.Version != V3 {
		return nil
	}
	if m.Flags&FlagAuth != 0 {
		if k == nil || k.auth == nil || len(m.mac) != k.auth.size {
			return errDigest
		}
		b := slices.Clone(m.raw)
		clear(b[m.macAt : m.macAt+len(m.mac)])
		if !equalMAC(k.sign(b), m.mac) {
			return errDigest
		}
	}
	data := &reader{b: m.data}
	if m.Flags&FlagPriv != 0 {
		if m.Flags&FlagAuth == 0 || k.priv == nil {
			return errDecrypt
		}
		sealed := data.want(Octets)
		if data.err != nil {
			return errShort
		}
		plain, err := k.decrypt(sealed, m.salt, m.Boots, m.Time)
		if err != nil {
			return err
		}
		data = &reader{b: plain}
	}
	scoped := &reader{b: data.want(sequence)}
	m.ContextEngine = slices.Clone(scoped.want(Octets))
	m.Context = string(scoped.want(Octets))
	if data.err != nil || scoped.err != nil {
		if m.Flags&FlagPriv != 0 {
			return errDecrypt // with a wrong key anything comes out
		}
		return errShort
	}
	var err error
	m.PDU, err = readPDU(scoped)
	return err
}
