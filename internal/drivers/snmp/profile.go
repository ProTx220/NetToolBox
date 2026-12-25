package snmp

import (
	"context"
	"math"
	"regexp"
	"slices"
	"strings"

	"nettoolbox/internal/model"
	proto "nettoolbox/internal/snmp"
)

// profile is what a device turned out to have. It is found once and looked at again now and then.
type profile struct {
	enterprise int
	system     map[string]proto.Value

	cpu      []string // of processors, %
	cpus     int
	memPct   []string
	memTotal string // with memUnit
	memUsed  string
	memFree  string
	memUnit  float64
	memNot   []string // used by the system, but free for programs, in the same unit
	temps    []sensor
	ucd      bool // the tables of net-snmp

	lldp, cdp, bridge, vbridge, arp bool
}

type sensor struct {
	oid    string
	factor float64
}

const (
	hrLoad      = "1.3.6.1.2.1.25.3.3.1.2"
	hrStorage   = "1.3.6.1.2.1.25.2.3.1" // 2 type, 3 name, 4 unit, 5 size, 6 used
	hrRAM       = "1.3.6.1.2.1.25.2.1.2"
	entSensor   = "1.3.6.1.2.1.99.1.1.1" // 1 type, 2 scale, 3 precision, 4 value, 5 status
	entPhysical = "1.3.6.1.2.1.47.1.1.1.1"
	celsius     = 8
)

// extra are the tables of a vendor for what the common ones do not tell. %, degrees and bytes unless said.
type extra struct {
	cpu, memPct, memTotal, memUsed, memFree, temp string
	unit                                          float64
	tempFactor                                    float64
	serial, version, model                        string // single objects
}

const ent = "1.3.6.1.4.1."

var extras = map[int]extra{
	9:     {cpu: ent + "9.9.109.1.1.1.1.7", memUsed: ent + "9.9.48.1.1.1.5", memFree: ent + "9.9.48.1.1.1.6", temp: ent + "9.9.13.1.3.1.3"},
	11:    {cpu: ent + "11.2.14.11.5.1.9.6.1", memTotal: ent + "11.2.14.11.5.1.1.2.1.1.1.5", memFree: ent + "11.2.14.11.5.1.1.2.1.1.1.6"},
	2011:  {cpu: ent + "2011.5.25.31.1.1.1.1.5", memPct: ent + "2011.5.25.31.1.1.1.1.7", temp: ent + "2011.5.25.31.1.1.1.1.11"},
	2636:  {cpu: ent + "2636.3.1.13.1.8", memPct: ent + "2636.3.1.13.1.11", temp: ent + "2636.3.1.13.1.7", serial: ent + "2636.3.1.3.0"},
	6574:  {temp: ent + "6574.1.2", model: ent + "6574.1.5.1.0", serial: ent + "6574.1.5.2.0", version: ent + "6574.1.5.3.0"},
	11863: {cpu: ent + "11863.6.4.1.1.1.1.3", memPct: ent + "11863.6.4.1.2.1.1.2"},
	12356: {cpu: ent + "12356.101.4.1.3", memPct: ent + "12356.101.4.1.4", memTotal: ent + "12356.101.4.1.5", unit: 1024, serial: ent + "12356.100.1.1.1.0", version: ent + "12356.101.4.1.1.0"},
	14988: {temp: ent + "14988.1.1.3.10", tempFactor: 0.1, serial: ent + "14988.1.1.7.3.0", version: ent + "14988.1.1.4.4.0"},
	25506: {cpu: ent + "25506.2.6.1.1.1.1.6", memPct: ent + "25506.2.6.1.1.1.1.8", temp: ent + "25506.2.6.1.1.1.1.12"},
}

func (s *session) profile(ctx context.Context) (*profile, error) {
	return s.known.Get(ctx, knownFor, s.learn)
}

func (s *session) learn(ctx context.Context) (*profile, error) {
	p := &profile{memUnit: 1}
	var err error
	if p.system, err = s.get(ctx, sysDescr, sysObjectID, sysContact, sysName, sysLocation, ucdIdle, ucdTotal, extras[6574].model); err != nil {
		return nil, err
	}
	p.enterprise = proto.Enterprise(p.system[sysObjectID].OID)
	if p.system[extras[6574].model].Exists() { // Synology names net-snmp as itself
		p.enterprise = 6574
	}
	p.ucd = p.system[ucdIdle].Exists() || p.system[ucdTotal].Exists()

	var tables = []struct {
		root string
		has  *bool
	}{{lldpRemote, &p.lldp}, {cdpCache, &p.cdp}, {bridgePort, &p.bridge}, {vlanPort, &p.vbridge}, {arpMAC, &p.arp}}
	for _, t := range tables {
		if *t.has, err = s.has(ctx, t.root); err != nil {
			return nil, err
		}
	}
	if !p.lldp { // nobody next door now, but it listens
		if p.lldp, err = s.has(ctx, lldpLocalPort); err != nil {
			return nil, err
		}
	}
	for _, step := range []func(context.Context, *profile) error{s.learnVendor, s.learnHost, s.learnSensors} {
		if err := step(ctx, p); err != nil {
			return nil, err
		}
	}
	return p, nil
}

// learnVendor finds the rows of a vendor's tables that hold something: most parts of a switch have no processor.
func (s *session) learnVendor(ctx context.Context, p *profile) error {
	x := extras[p.enterprise]
	pick := func(root string, good func(float64) bool) ([]string, error) {
		if root == "" {
			return nil, nil
		}
		m, err := s.column(ctx, root, 1000)
		if err != nil {
			return nil, err
		}
		var out []string
		for _, i := range sorted(m) {
			if n := number(m[i]); n != nil && good(*n) && len(out) < 16 {
				out = append(out, root+"."+i)
			}
		}
		return out, nil
	}
	pct := func(n float64) bool { return n >= 0 && n <= 100 }
	some := func(n float64) bool { return n > 0 }
	var err error
	if p.cpu, err = pick(x.cpu, func(n float64) bool { return n > 0 && n <= 100 }); err != nil {
		return err
	}
	if len(p.cpu) == 0 { // or it has nothing to do
		if p.cpu, err = pick(x.cpu, pct); err != nil {
			return err
		}
		p.cpu = p.cpu[:min(1, len(p.cpu))]
	}
	if p.memPct, err = pick(x.memPct, func(n float64) bool { return n > 0 && n <= 100 }); err != nil {
		return err
	}
	for _, m := range []struct {
		root string
		to   *string
	}{{x.memTotal, &p.memTotal}, {x.memUsed, &p.memUsed}, {x.memFree, &p.memFree}} {
		rows, err := pick(m.root, some)
		if err != nil {
			return err
		}
		if len(rows) > 0 { // the first one is that of the processor
			*m.to = rows[0]
		}
	}
	if x.unit > 0 {
		p.memUnit = x.unit
	}
	factor := x.tempFactor
	if factor == 0 {
		factor = 1
	}
	temps, err := pick(x.temp, func(n float64) bool { return warm(n * factor) })
	for _, t := range temps {
		p.temps = append(p.temps, sensor{t, factor})
	}
	return err
}

func warm(t float64) bool { return t > -50 && t != 0 && t < 150 }

// learnHost reads HOST-RESOURCES: servers have it, and some network devices.
func (s *session) learnHost(ctx context.Context, p *profile) error {
	load, err := s.column(ctx, hrLoad, 512)
	if err != nil {
		return err
	}
	p.cpus = len(load)
	if len(p.cpu) == 0 {
		for _, i := range sorted(load)[:min(len(load), 64)] {
			p.cpu = append(p.cpu, hrLoad+"."+i)
		}
	}
	if len(p.memPct) > 0 || p.memUsed != "" || p.memTotal != "" {
		return nil
	}
	if p.ucd && p.system[ucdTotal].Exists() {
		p.memTotal, p.memFree, p.memUnit, p.memNot = ucdTotal, ucdFree, 1024, []string{ucdBuffer, ucdCached}
		return nil
	}
	kind, err := s.column(ctx, hrStorage+".2", 500)
	if err != nil || len(kind) == 0 {
		return err
	}
	cols := map[string]map[string]proto.Value{}
	for _, c := range []string{".3", ".4", ".5"} {
		if cols[c], err = s.column(ctx, hrStorage+c, 500); err != nil {
			return err
		}
	}
	best, unit, size := "", 0.0, 0.0
	var not []string
	for _, i := range sorted(kind) {
		name := strings.ToLower(cols[".3"][i].Text())
		u, n := number(cols[".4"][i]), number(cols[".5"][i])
		if u == nil || n == nil {
			continue
		}
		if strings.Contains(name, "cached mem") || strings.Contains(name, "memory buffers") {
			not = append(not, i)
			continue
		}
		if kind[i].OID != hrRAM || regexp.MustCompile(`virtual|swap|shared|available|cache|buffer`).MatchString(name) {
			continue
		}
		if *u**n > size {
			best, unit, size = i, *u, *u**n
		}
	}
	if best == "" {
		return nil
	}
	p.memTotal, p.memUsed, p.memUnit = hrStorage+".5."+best, hrStorage+".6."+best, unit
	for _, i := range not {
		if u := number(cols[".4"][i]); *u == unit {
			p.memNot = append(p.memNot, hrStorage+".6."+i)
		}
	}
	return nil
}

var ofModule = regexp.MustCompile(`(?i)transceiver|optic|gbic|sfp|xfp|ethernet|\bport\b|laser`)

// learnSensors finds the thermometers. Those of plugged modules are left out: they are always warmer.
func (s *session) learnSensors(ctx context.Context, p *profile) error {
	if len(p.temps) > 0 {
		return nil
	}
	kind, err := s.column(ctx, entSensor+".1", 2000)
	if err != nil {
		return err
	}
	var ids []string
	for _, i := range sorted(kind) {
		if kind[i].Int == celsius && len(ids) < 64 {
			ids = append(ids, i)
		}
	}
	if len(ids) == 0 {
		return nil
	}
	var ask []string
	for _, i := range ids {
		ask = append(ask, entSensor+".2."+i, entSensor+".3."+i, entSensor+".4."+i, entPhysical+".2."+i, entPhysical+".7."+i)
	}
	v, err := s.get(ctx, ask...)
	if err != nil {
		return err
	}
	for _, i := range ids {
		scale, precision := v[entSensor+".2."+i].Int, v[entSensor+".3."+i].Int
		if scale == 0 {
			scale = 9
		}
		f := math.Pow10(int(max(-30, min(30, (scale-9)*3-precision))))
		n := number(v[entSensor+".4."+i])
		if n == nil || !warm(*n*f) || len(p.temps) >= 12 ||
			ofModule.MatchString(v[entPhysical+".2."+i].Text()+" "+v[entPhysical+".7."+i].Text()) {
			continue
		}
		p.temps = append(p.temps, sensor{entSensor + ".4." + i, f})
	}
	return nil
}

func (p *profile) health() []string {
	out := slices.Concat(p.cpu, p.memPct, p.memNot)
	for _, o := range []string{p.memTotal, p.memUsed, p.memFree} {
		if o != "" {
			out = append(out, o)
		}
	}
	for _, t := range p.temps {
		out = append(out, t.oid)
	}
	if p.ucd {
		out = append(out, ucdIdle, ucdLoad+".1", ucdLoad+".2", ucdLoad+".3")
	}
	return out
}

func (p *profile) measure(v map[string]proto.Value, h *model.Health) {
	// Of a host the average of its processors; of a stack of switches the busiest one.
	host := len(p.cpu) > 0 && strings.HasPrefix(p.cpu[0], hrLoad)
	sum, n, top := 0.0, 0.0, 0.0
	for _, o := range p.cpu {
		if x := percent(v[o]); x != nil {
			sum, n, top = sum+*x, n+1, max(top, *x)
		}
	}
	switch {
	case n > 0 && host:
		h.CPUPct = model.F(math.Round(sum / n))
	case n > 0:
		h.CPUPct = model.F(top)
	case p.ucd:
		if idle := percent(v[ucdIdle]); idle != nil {
			h.CPUPct = model.F(100 - *idle)
		}
	}
	if p.ucd {
		h.Load1, h.Load5, h.Load15 = number(v[ucdLoad+".1"]), number(v[ucdLoad+".2"]), number(v[ucdLoad+".3"])
	}

	for _, o := range p.memPct {
		if x := percent(v[o]); x != nil && (h.MemPct == nil || *x > *h.MemPct) {
			h.MemPct = x
		}
	}
	total, used, free := number(v[p.memTotal]), number(v[p.memUsed]), number(v[p.memFree])
	switch {
	case total != nil && *total > 0 && used == nil && free != nil:
		used = model.F(*total - *free)
	case total == nil && used != nil && free != nil:
		total = model.F(*used + *free)
	}
	if total != nil && *total > 0 {
		if used == nil && h.MemPct != nil {
			used = model.F(*total * *h.MemPct / 100)
		}
		if used != nil {
			for _, o := range p.memNot {
				if x := number(v[o]); x != nil && *x <= *used {
					*used -= *x
				}
			}
			if *used >= 0 && *used <= *total {
				h.MemTotalMB, h.MemUsedMB = model.F(*total*p.memUnit/mbyte), model.F(*used*p.memUnit/mbyte)
				if h.MemPct == nil {
					h.MemPct = model.F(*used * 100 / *total)
				}
			}
		}
	}

	for _, t := range p.temps { // the warmest
		if x := number(v[t.oid]); x != nil && warm(*x*t.factor) && (h.TempC == nil || *x*t.factor > *h.TempC) {
			h.TempC = model.F(math.Round(*x*t.factor*10) / 10)
		}
	}
}

func sorted[T any](m map[string]T) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	slices.SortFunc(out, proto.Compare)
	return out
}
