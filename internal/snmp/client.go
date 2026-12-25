package snmp

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"net"
	"strings"
	"syscall"
	"time"

	"nettoolbox/internal/drivers/netx"
)

var (
	// ErrTimeout: nothing came back. A device is also silent when the community is wrong.
	ErrTimeout = errors.New("no answer over SNMP")
	// ErrRefused: the computer is there, but nothing listens on the port.
	ErrRefused = errors.New("nothing answers SNMP there")
	// ErrAuth: the device says that the user or a password of SNMP v3 is wrong.
	ErrAuth = errors.New("refused by the device")
)

type Options struct {
	Address   string // host:port
	Version   int    // V1, V2c, V3
	Community string
	Security  Security
	Wait      time.Duration // for the first answer; the next tries wait longer. 0: a second
	Tries     int           // 0: three
}

// Client asks one device, one question at a time: small devices lose the second one.
type Client struct {
	opt  Options
	busy chan struct{}

	conn net.Conn
	id   int32
	rows int // to ask for at once

	heard time.Time // the last answer

	engine      []byte
	keys        *Keys
	boots, time int32
	at          time.Time // when the device said so
}

const (
	bulkRows   = 25
	perRequest = 24 // objects
)

func New(o Options) (*Client, error) {
	if o.Version == V3 {
		if err := o.Security.Check(); err != nil {
			return nil, err
		}
	}
	if o.Wait <= 0 {
		o.Wait = time.Second
	}
	if o.Tries <= 0 {
		o.Tries = 3
	}
	return &Client{opt: o, busy: make(chan struct{}, 1), id: rand.Int32N(1 << 30), rows: bulkRows}, nil
}

func (c *Client) lock(ctx context.Context) error {
	select {
	case c.busy <- struct{}{}:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (c *Client) unlock() { <-c.busy }

func (c *Client) Close() {
	c.busy <- struct{}{}
	c.hangUp()
	c.unlock()
}

func (c *Client) hangUp() {
	if c.conn != nil {
		c.conn.Close()
		c.conn = nil
	}
}

// Engine is the id a device has in SNMP v3, once it answered.
func (c *Client) Engine(ctx context.Context) []byte {
	if c.lock(ctx) != nil {
		return nil
	}
	defer c.unlock()
	return c.engine
}

// Get reads single objects. Those the device does not have are not in the answer.
func (c *Client) Get(ctx context.Context, oids ...string) (map[string]Value, error) {
	out := map[string]Value{}
	for len(oids) > 0 {
		n := min(len(oids), perRequest)
		if err := c.get(ctx, oids[:n], out); err != nil {
			return nil, err
		}
		oids = oids[n:]
	}
	return out, nil
}

func (c *Client) get(ctx context.Context, oids []string, out map[string]Value) error {
	for len(oids) > 0 {
		r, err := c.ask(ctx, PDU{Kind: Get, Binds: binds(oids)})
		if err != nil {
			return err
		}
		switch {
		case r.ErrorStatus == 0:
			for _, b := range r.Binds {
				if b.Value.Exists() {
					out[b.OID] = b.Value
				}
			}
			return nil
		case r.ErrorStatus == statusTooBig && len(oids) > 1:
			if err := c.get(ctx, oids[:len(oids)/2], out); err != nil {
				return err
			}
			oids = oids[len(oids)/2:]
		case r.ErrorIndex >= 1 && r.ErrorIndex <= len(oids): // v1 names the first it does not have and answers nothing else
			i := r.ErrorIndex - 1
			oids = append(append([]string{}, oids[:i]...), oids[i+1:]...)
		case len(oids) > 1: // it does not say which
			if err := c.get(ctx, oids[:len(oids)/2], out); err != nil {
				return err
			}
			oids = oids[len(oids)/2:]
		case r.ErrorStatus == statusNoAccess || r.ErrorStatus == statusRefused:
			return fmt.Errorf("%w: this user or community may not read", ErrAuth)
		default:
			return nil
		}
	}
	return nil
}

const (
	statusTooBig   = 1
	statusNoAccess = 6
	statusRefused  = 16
)

// Row is one object of a table: Index is what follows the root.
type Row struct {
	Index string
	Value Value
}

// Next gives the first object after this one, wherever it is.
func (c *Client) Next(ctx context.Context, oid string) (Bind, bool, error) {
	r, err := c.ask(ctx, PDU{Kind: GetNext, Binds: binds([]string{oid})})
	if err != nil || r.ErrorStatus != 0 || len(r.Binds) == 0 || !r.Binds[0].Value.Exists() {
		return Bind{}, false, err
	}
	return r.Binds[0], true, nil
}

// Walk reads everything under a root, at most limit rows.
func (c *Client) Walk(ctx context.Context, root string, limit int) ([]Row, error) {
	var out []Row
	at, shrunk := root, false
	for {
		p := PDU{Kind: GetNext, Binds: binds([]string{at})}
		rows := 1
		if c.opt.Version != V1 {
			if err := c.lock(ctx); err != nil {
				return out, err
			}
			rows = c.rows
			c.unlock()
			p.Kind, p.ErrorIndex = GetBulk, rows
		}
		r, err := c.ask(ctx, p)
		if errors.Is(err, ErrTimeout) && rows > 1 && !shrunk && c.spoke(ctx) {
			// It answered a moment ago: perhaps this answer is too long for the way here.
			shrunk = true
			if err := c.setRows(ctx, rows/3); err != nil {
				return out, err
			}
			continue
		}
		if err != nil {
			if shrunk {
				_ = c.setRows(ctx, bulkRows) // it was not that
			}
			return out, err
		}
		shrunk = false
		if r.ErrorStatus == statusTooBig && rows > 1 {
			if err := c.setRows(ctx, rows/3); err != nil {
				return out, err
			}
			continue
		}
		if r.ErrorStatus != 0 || len(r.Binds) == 0 { // the end, as v1 says it
			return out, nil
		}
		for _, b := range r.Binds {
			index, under := strings.CutPrefix(b.OID, root+".")
			// Some devices go round in circles: what does not come after the last one ends it too.
			if !under || !b.Value.Exists() || Compare(b.OID, at) <= 0 || len(out) >= limit {
				return out, nil
			}
			out = append(out, Row{index, b.Value})
			at = b.OID
		}
	}
}

// setRows changes how many rows are asked for at once.
func (c *Client) setRows(ctx context.Context, n int) error {
	if err := c.lock(ctx); err != nil {
		return err
	}
	c.rows = max(1, n)
	c.unlock()
	return nil
}

func (c *Client) spoke(ctx context.Context) bool {
	if c.lock(ctx) != nil {
		return false
	}
	defer c.unlock()
	return time.Since(c.heard) < time.Minute
}

func binds(oids []string) []Bind {
	out := make([]Bind, len(oids))
	for i, o := range oids {
		out[i].OID = o
	}
	return out
}

// ask sends a question until it is answered or the tries are over.
func (c *Client) ask(ctx context.Context, p PDU) (*PDU, error) {
	if err := c.lock(ctx); err != nil {
		return nil, err
	}
	defer c.unlock()
	if c.opt.Version == V3 && c.engine == nil {
		if err := c.meet(ctx); err != nil {
			return nil, err
		}
	}
	for again := 0; ; again++ {
		m := &Message{Version: c.opt.Version, Community: c.opt.Community, PDU: p}
		if m.Version == V3 {
			m.Flags, m.User, m.EngineID, m.ContextEngine = c.opt.Security.flags()|FlagReportable, c.opt.Security.User, c.engine, c.engine
		}
		r, err := c.exchange(ctx, m)
		if err != nil || r.PDU.Kind != Report {
			if err != nil {
				return nil, err
			}
			return &r.PDU, nil
		}
		what := ""
		if len(r.PDU.Binds) > 0 {
			what = strings.TrimPrefix(r.PDU.Binds[0].OID, "1.3.6.1.6.3.15.1.1.")
		}
		switch {
		case what == "2.0" && again < 2: // our idea of its clock is wrong
			c.clock(r)
		case what == "4.0" && again < 2: // another device, or it has a new id
			c.engine = nil
			if err := c.meet(ctx); err != nil {
				return nil, err
			}
		case what == "1.0":
			return nil, fmt.Errorf("%w: this user does not sign or encrypt like that", ErrAuth)
		case what == "3.0":
			return nil, fmt.Errorf("%w: no such user", ErrAuth)
		case what == "5.0":
			return nil, fmt.Errorf("%w: wrong signature password or method", ErrAuth)
		case what == "6.0":
			return nil, fmt.Errorf("%w: wrong encryption password or method", ErrAuth)
		default:
			return nil, fmt.Errorf("the device answers with an SNMP v3 report (%s)", what)
		}
	}
}

func (c *Client) clock(m *Message) { c.boots, c.time, c.at = m.Boots, m.Time, time.Now() }

// meet asks for the id and the clock of the device, which every v3 message to it names.
func (c *Client) meet(ctx context.Context) error {
	r, err := c.exchange(ctx, &Message{Version: V3, Flags: FlagReportable, PDU: PDU{Kind: Get}})
	if err != nil {
		return err
	}
	if len(r.EngineID) < 5 || len(r.EngineID) > 32 {
		return errors.New("the device does not tell its SNMP v3 id")
	}
	c.engine, c.keys = r.EngineID, c.opt.Security.Keys(r.EngineID)
	c.clock(r)
	return nil
}

func (c *Client) exchange(ctx context.Context, m *Message) (*Message, error) {
	var last error
	wait := c.opt.Wait
	ids := map[int32]bool{} // a late answer to an earlier try is as good
	for try := range c.opt.Tries {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if c.conn == nil {
			conn, err := netx.Dialer().DialContext(ctx, "udp", c.opt.Address)
			if err != nil {
				return nil, fmt.Errorf("%w: %s", ErrTimeout, netx.Short(err))
			}
			hearRefusal(conn)
			c.conn = conn
		}
		c.id = (c.id + 1) & 0x7fffffff
		m.ID, m.PDU.RequestID = c.id, c.id
		ids[c.id] = true
		if m.EngineID != nil {
			m.Boots, m.Time = c.boots, c.time+int32(time.Since(c.at)/time.Second)
		}
		b, err := m.Encode(c.keys)
		if err != nil {
			return nil, err
		}
		until := time.Now().Add(wait)
		if d, ok := ctx.Deadline(); ok && d.Before(until) {
			until = d
		}
		c.conn.SetDeadline(until)
		stop := context.AfterFunc(ctx, func() { c.conn.SetDeadline(time.Unix(1, 0)) })
		_, err = c.conn.Write(b)
		var r *Message
		if err == nil {
			r, err = c.listen(m, ids)
		}
		if !stop() && ctx.Err() != nil {
			c.hangUp()
			return nil, ctx.Err()
		}
		if err == nil {
			c.heard = time.Now()
			return r, nil
		}
		last = err
		if errors.Is(err, ErrAuth) {
			return nil, err
		}
		c.hangUp() // the name may lead to another address by now
		if refused(err) {
			if try > 0 {
				return nil, ErrRefused
			}
			select {
			case <-time.After(200 * time.Millisecond):
			case <-ctx.Done():
				return nil, ctx.Err()
			}
			continue
		}
		wait += c.opt.Wait
	}
	var ne net.Error
	if errors.As(last, &ne) && !ne.Timeout() {
		return nil, fmt.Errorf("%w: %s", ErrTimeout, netx.Short(last))
	}
	if refused(last) {
		return nil, ErrRefused
	}
	return nil, ErrTimeout
}

func refused(err error) bool {
	return netx.IsErrno(err, syscall.ECONNREFUSED, 10061) || netx.IsErrno(err, syscall.ECONNRESET, 10054) // Windows says it so
}

// listen waits for the answer to m and passes over everything else.
func (c *Client) listen(m *Message, ids map[int32]bool) (*Message, error) {
	buf := make([]byte, maxSize)
	for {
		n, err := c.conn.Read(buf)
		if err != nil {
			return nil, err
		}
		r, err := Decode(buf[:n])
		if err != nil || r.Version != m.Version {
			continue
		}
		if r.Version != V3 {
			if r.PDU.Kind == Response && ids[r.PDU.RequestID] {
				return r, nil
			}
			continue
		}
		if !ids[r.ID] {
			continue
		}
		if err := r.Open(c.keys); err != nil {
			continue
		}
		if r.PDU.Kind == Report {
			return r, nil // what is wrong with our message; it may come without a signature
		}
		// An answer is as well protected as the question, or it is not from the device.
		if want := m.Flags & (FlagAuth | FlagPriv); r.PDU.Kind != Response || r.Flags&want != want || !ids[r.PDU.RequestID] ||
			r.User != m.User || string(r.EngineID) != string(m.EngineID) {
			continue
		}
		if m.Flags&FlagAuth != 0 {
			now := int64(c.time) + int64(time.Since(c.at)/time.Second)
			if r.Boots < c.boots || r.Boots == c.boots && int64(r.Time) < now-150 { // an old one, sent again
				continue
			}
			c.clock(r)
		}
		return r, nil
	}
}
