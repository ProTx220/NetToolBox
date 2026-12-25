package snmp

import (
	"cmp"
	"context"
	"slices"
	"strings"

	"nettoolbox/internal/model"
	proto "nettoolbox/internal/snmp"
)

func (s *session) Facts(ctx context.Context) (model.Facts, error) {
	p, err := s.profile(ctx)
	if err != nil {
		return model.Facts{}, err
	}
	descr := p.system[sysDescr].Text()
	x := extras[p.enterprise]
	f := model.Facts{Hostname: p.system[sysName].Text(), CPUCount: p.cpus, Extra: map[string]string{}}
	for k, o := range map[string]string{"Location": sysLocation, "Contact": sysContact} {
		if v := p.system[o].Text(); v != "" && !strings.EqualFold(v, "unknown") {
			f.Extra[k] = v
		}
	}

	about := proto.Describe(descr, p.enterprise)
	f.Vendor, f.Kernel, f.Firmware = about.Vendor, about.Kernel, about.Version
	if about.Sure {
		f.Model = about.Model
	}

	var ask []string
	for _, o := range []string{x.model, x.serial, x.version} {
		if o != "" {
			ask = append(ask, o)
		}
	}
	v, err := s.get(ctx, append(ask, bridgeAddress, lldpLocal+".1.0", lldpLocal+".2.0", routeNext+".0.0.0.0")...)
	if err != nil {
		return f, err
	}
	f.Model = cmp.Or(v[x.model].Text(), f.Model)
	f.Serial = v[x.serial].Text()
	f.Firmware = cmp.Or(v[x.version].Text(), f.Firmware)

	if err := s.chassis(ctx, &f); err != nil {
		return f, err
	}
	if f.Vendor == "" {
		f.Vendor = "Unknown vendor"
	}
	if f.Model == "" {
		f.Model = about.Model
	}
	if descr != "" && f.Model != descr {
		f.Extra["Description"] = descr
	}

	f.MAC = mac(v[bridgeAddress].Bytes)
	if v[lldpLocal+".1.0"].Int == 4 {
		f.MAC = cmp.Or(f.MAC, mac(v[lldpLocal+".2.0"].Bytes))
	}
	if f.MAC == "" {
		if ports, err := s.portList(ctx); err == nil {
			for _, i := range sorted(ports) {
				if ports[i].kind == "ether" && ports[i].mac != "" {
					f.MAC = ports[i].mac
					break
				}
			}
		}
	}
	if f.Gateway, err = s.gateway(ctx, v[routeNext+".0.0.0.0"]); err != nil {
		return f, err
	}
	return f, nil
}

// chassis reads what ENTITY-MIB tells of the box itself, or of the first box of a stack.
func (s *session) chassis(ctx context.Context, f *model.Facts) error {
	class, err := s.column(ctx, entPhysical+".5", 2000)
	if err != nil {
		return err
	}
	const chassis, stack = 3, 11
	var boxes []string
	for _, want := range []int64{chassis, stack} {
		for _, i := range sorted(class) {
			if class[i].Int == want && len(boxes) < 4 {
				boxes = append(boxes, i)
			}
		}
	}
	if len(boxes) == 0 {
		return nil
	}
	const firmware, software, serial, maker, name = ".9.", ".10.", ".11.", ".12.", ".13."
	var ask []string
	for _, b := range boxes {
		for _, c := range []string{firmware, software, serial, maker, name} {
			ask = append(ask, entPhysical+c+b)
		}
	}
	v, err := s.get(ctx, ask...)
	if err != nil {
		return err
	}
	for _, b := range boxes {
		text := func(c string) string { return meaning(v[entPhysical+c+b].Text()) }
		if f.Model == "" {
			f.Model = text(name)
		}
		f.Serial = cmp.Or(f.Serial, text(serial))
		f.Firmware = cmp.Or(f.Firmware, text(software), text(firmware))
		f.Vendor = cmp.Or(f.Vendor, text(maker))
	}
	return nil
}

func meaning(s string) string {
	if slices.Contains([]string{"n/a", "none", "unknown", "unspecified", "not available", "0", "-"}, strings.ToLower(s)) {
		return ""
	}
	return s
}

const (
	bridgeAddress = "1.3.6.1.2.1.17.1.1.0"
	routeNext     = "1.3.6.1.2.1.4.21.1.7"                 // the oldest table of routes
	cidrDefault   = "1.3.6.1.2.1.4.24.4.1.4.0.0.0.0"       // the next one
	inetDefault   = "1.3.6.1.2.1.4.24.7.1.7.1.4.0.0.0.0.0" // the newest, by IPv4
)

func (s *session) gateway(ctx context.Context, old proto.Value) (string, error) {
	if a := ip4(old.Bytes); a != "" {
		return a, nil
	}
	rows, err := s.c.Walk(ctx, cidrDefault, 1)
	if err != nil {
		return "", wrap(err)
	}
	if len(rows) > 0 {
		if a := ip4(rows[0].Value.Bytes); a != "" {
			return a, nil
		}
	}
	if rows, err = s.c.Walk(ctx, inetDefault, 1); err != nil || len(rows) == 0 {
		return "", wrap(err)
	}
	parts := strings.Split(rows[0].Index, ".") // ... 1.4.a.b.c.d
	if n := len(parts); n >= 6 && parts[n-6] == "1" && parts[n-5] == "4" {
		if a := strings.Join(parts[n-4:], "."); a != "0.0.0.0" {
			return a, nil
		}
	}
	return "", nil
}
