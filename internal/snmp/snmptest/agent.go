// Package snmptest is a pretend SNMP device: it answers from a list of objects, for tests and for snmp-mock.
package snmptest

import (
	"errors"
	"net"
	"slices"
	"sort"
	"sync"
	"time"

	"nettoolbox/internal/snmp"
)

type Agent struct {
	Community string // of v1 and v2c; empty: only v3
	Users     []snmp.Security
	EngineID  []byte
	NoBulk    bool // only v1
	MaxSize   int  // a longer answer is "too big"; 0: no limit
	Fragile   int  // longer answers are lost without a word; 0: none

	// Objects gives the objects at this moment.
	Objects func() map[string]snmp.Value

	mu     sync.Mutex
	silent bool
	boots  int32
	start  time.Time
	keys   map[string]*snmp.Keys
	asked  int
}

func Text(s string) snmp.Value    { return snmp.Value{Type: snmp.Octets, Bytes: []byte(s)} }
func Raw(b ...byte) snmp.Value    { return snmp.Value{Type: snmp.Octets, Bytes: b} }
func Int(n int) snmp.Value        { return snmp.Value{Type: snmp.Integer, Int: int64(n)} }
func OID(s string) snmp.Value     { return snmp.Value{Type: snmp.ObjectID, OID: s} }
func Gauge(n uint64) snmp.Value   { return snmp.Value{Type: snmp.Gauge32, Uint: n} }
func Count32(n uint64) snmp.Value { return snmp.Value{Type: snmp.Counter32, Uint: n & 0xffffffff} }
func Count64(n uint64) snmp.Value { return snmp.Value{Type: snmp.Counter64, Uint: n} }
func Ticks(d time.Duration) snmp.Value {
	return snmp.Value{Type: snmp.TimeTicks, Uint: uint64(d/(10*time.Millisecond)) & 0xffffffff}
}
func IP(a string) snmp.Value { return snmp.Value{Type: snmp.IPAddress, Bytes: net.ParseIP(a).To4()} }

// Silence: the device is away.
func (a *Agent) Silence(on bool) { a.mu.Lock(); a.silent = on; a.mu.Unlock() }

// Restart starts its clock anew.
func (a *Agent) Restart() { a.mu.Lock(); a.boots++; a.start = time.Now(); a.mu.Unlock() }

// Asked is how many messages came.
func (a *Agent) Asked() int { a.mu.Lock(); defer a.mu.Unlock(); return a.asked }

// Serve answers until the connection is closed.
func (a *Agent) Serve(pc net.PacketConn) {
	a.mu.Lock()
	a.start, a.boots, a.keys = time.Now(), 3, map[string]*snmp.Keys{}
	if a.EngineID == nil {
		a.EngineID = []byte{0x80, 0, 0x1f, 0x88, 3, 2, 0, 0, 0, 0, 1} // net-snmp, a MAC
	}
	for _, u := range a.Users {
		a.keys[u.User] = u.Keys(a.EngineID)
	}
	a.mu.Unlock()
	buf := make([]byte, 65535)
	for {
		n, from, err := pc.ReadFrom(buf)
		if err != nil {
			if errors.Is(err, net.ErrClosed) {
				return
			}
			continue // Windows tells here that somebody did not wait for an answer
		}
		m, err := snmp.Decode(buf[:n])
		if err != nil {
			continue
		}
		a.mu.Lock()
		a.asked++
		b := a.answer(m)
		a.mu.Unlock()
		if b != nil && (a.Fragile == 0 || len(b) <= a.Fragile) {
			pc.WriteTo(b, from)
		}
	}
}

func (a *Agent) answer(m *snmp.Message) []byte {
	if a.silent {
		return nil
	}
	encode := func(r *snmp.Message, k *snmp.Keys) []byte {
		b, err := r.Encode(k)
		if err != nil {
			return nil
		}
		return b
	}
	if m.Version != snmp.V3 {
		if a.Community == "" || m.Community != a.Community || a.NoBulk && m.Version != snmp.V1 {
			return nil
		}
		r := &snmp.Message{Version: m.Version, Community: m.Community, PDU: a.look(m.PDU, m.Version == snmp.V1)}
		b := encode(r, nil)
		if a.MaxSize > 0 && len(b) > a.MaxSize {
			r.PDU = snmp.PDU{Kind: snmp.Response, RequestID: m.PDU.RequestID, ErrorStatus: 1}
			b = encode(r, nil)
		}
		return b
	}
	if a.Users == nil {
		return nil
	}
	r := &snmp.Message{Version: snmp.V3, ID: m.ID, EngineID: a.EngineID, Boots: a.boots, Time: int32(time.Since(a.start) / time.Second),
		User: m.User, ContextEngine: a.EngineID}
	report := func(n string, k *snmp.Keys) []byte {
		if k != nil {
			r.Flags = snmp.FlagAuth
		}
		r.PDU = snmp.PDU{Kind: snmp.Report, Binds: []snmp.Bind{{OID: "1.3.6.1.6.3.15.1.1." + n + ".0", Value: Count32(1)}}}
		return encode(r, k)
	}
	if string(m.EngineID) != string(a.EngineID) {
		return report("4", nil)
	}
	i := slices.IndexFunc(a.Users, func(u snmp.Security) bool { return u.User == m.User })
	if i < 0 {
		return report("3", nil)
	}
	var want byte
	if a.Users[i].Auth != "" {
		want |= snmp.FlagAuth
	}
	if a.Users[i].Priv != "" {
		want |= snmp.FlagPriv
	}
	if m.Flags&3 != want {
		return report("1", nil)
	}
	k := a.keys[m.User]
	if err := m.Open(k); err != nil {
		if err.Error() == "the signature is wrong" {
			return report("5", nil)
		}
		return report("6", nil)
	}
	if want&snmp.FlagAuth != 0 && (m.Boots != a.boots || max(m.Time-r.Time, r.Time-m.Time) > 150) {
		return report("2", k)
	}
	r.Flags, r.PDU = want, a.look(m.PDU, false)
	return encode(r, k)
}

func (a *Agent) look(p snmp.PDU, old bool) snmp.PDU {
	all := a.Objects()
	names := make([]string, 0, len(all))
	for k, v := range all {
		if !old || v.Type != snmp.Counter64 {
			names = append(names, k)
		}
	}
	slices.SortFunc(names, snmp.Compare)
	out := snmp.PDU{Kind: snmp.Response, RequestID: p.RequestID}
	missing := func(i int, kind byte) snmp.PDU {
		if old {
			return snmp.PDU{Kind: snmp.Response, RequestID: p.RequestID, ErrorStatus: 2, ErrorIndex: i + 1, Binds: p.Binds}
		}
		out.Binds = append(out.Binds, snmp.Bind{OID: p.Binds[i].OID, Value: snmp.Value{Type: kind}})
		return out
	}
	rows := 1
	if p.Kind == snmp.GetBulk {
		rows = p.ErrorIndex
	}
	for i, b := range p.Binds {
		if p.Kind == snmp.Get {
			v, ok := all[b.OID]
			if ok && old && v.Type == snmp.Counter64 {
				ok = false
			}
			if !ok {
				if x := missing(i, snmp.NoSuchObject); old {
					return x
				}
				continue
			}
			out.Binds = append(out.Binds, snmp.Bind{OID: b.OID, Value: v})
			continue
		}
		from := sort.Search(len(names), func(j int) bool { return snmp.Compare(names[j], b.OID) > 0 })
		for n := range rows {
			if from+n >= len(names) {
				if x := missing(i, snmp.EndOfMib); old {
					return x
				}
				break
			}
			out.Binds = append(out.Binds, snmp.Bind{OID: names[from+n], Value: all[names[from+n]]})
		}
	}
	return out
}
