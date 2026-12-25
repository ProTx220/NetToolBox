package topology

import (
	"maps"
	"net"
	"slices"
	"time"

	"nettoolbox/internal/model"
)

// Tree says who goes down with whom: a switch that restarts takes along what it feeds and what is
// connected through it.
type Tree struct {
	// Up: the devices right above each one. There are no circles.
	Up map[string][]string
	// Beside: connected, but nobody knows which of the two is above.
	Beside map[string][]string

	down map[string][]string
}

func NewTree() *Tree {
	return &Tree{Up: map[string][]string{}, Beside: map[string][]string{}, down: map[string][]string{}}
}

func reach(from string, next map[string][]string) map[string]bool {
	out := map[string]bool{}
	todo := []string{from}
	for len(todo) > 0 {
		x := todo[len(todo)-1]
		todo = todo[:len(todo)-1]
		for _, y := range next[x] {
			if !out[y] && y != from {
				out[y] = true
				todo = append(todo, y)
			}
		}
	}
	return out
}

// Put notes that a is above b, unless that would close a circle.
func (t *Tree) Put(a, b string) bool {
	if a == b || slices.Contains(t.Up[b], a) || reach(b, t.down)[a] {
		return false
	}
	t.Up[b], t.down[a] = append(t.Up[b], a), append(t.down[a], b)
	return true
}

// Behind gives everything that is away while this device restarts.
func (t *Tree) Behind(id string) []string { return slices.Sorted(maps.Keys(reach(id, t.down))) }

// Related: devices that must not be worked on while this one restarts, or the other way round.
func (t *Tree) Related(id string) []string {
	all := reach(id, t.down)
	maps.Copy(all, reach(id, t.Up))
	for _, x := range t.Beside[id] {
		all[x] = true
	}
	return slices.Sorted(maps.Keys(all))
}

// Order sorts devices so that whoever is behind another comes before it, and otherwise keeps their
// order. after: the nearest ones of the list each has to wait for.
func (t *Tree) Order(ids []string) (order []string, after map[string][]string) {
	in, after := map[string]bool{}, map[string][]string{}
	for _, id := range ids {
		in[id] = true
	}
	var gather func(at, of string, seen map[string]bool)
	gather = func(at, of string, seen map[string]bool) {
		for _, b := range t.down[at] {
			switch {
			case seen[b]:
			case in[b]:
				seen[b] = true
				after[of] = append(after[of], b)
			default:
				seen[b] = true
				gather(b, of, seen)
			}
		}
	}
	for _, id := range ids {
		gather(id, id, map[string]bool{})
	}
	// The farthest first, so that the one to try things on has nobody behind it.
	height := map[string]int{}
	var high func(id string) int
	high = func(id string) int {
		h, ok := height[id]
		if !ok {
			for _, b := range after[id] {
				h = max(h, high(b)+1)
			}
			height[id] = h
		}
		return h
	}
	order = slices.Clone(ids)
	slices.SortStableFunc(order, func(a, b string) int { return high(a) - high(b) })
	return order, after
}

// treeOf finds out the directions of the links. What is known best comes first:
//   - the port that feeds the other end is above it, whatever the network looks like;
//   - a port marked as the uplink leads up;
//   - the rest follows from where the way out is: the devices whose gateway is not one of the others.
func treeOf(g Graph, hosts []Host) *Tree {
	t := NewTree()
	host := map[string]Host{}
	for _, h := range hosts {
		host[h.ID] = h
	}
	type edge struct{ a, b string }
	var plain []edge
	near := map[string][]string{}
	for _, l := range g.Links {
		if l.Kind == "tunnel" { // the other end is a place of its own
			plain = append(plain, edge{l.A, l.B})
			continue
		}
		near[l.A], near[l.B] = append(near[l.A], l.B), append(near[l.B], l.A)
		a, b := host[l.A], host[l.B]
		if a.ID == "" || b.ID == "" {
			continue
		}
		switch {
		case l.PortA != "" && slices.Contains(a.Feeds, l.PortA):
			t.Put(a.ID, b.ID)
		case l.PortB != "" && slices.Contains(b.Feeds, l.PortB):
			t.Put(b.ID, a.ID)
		default:
			plain = append(plain, edge{l.A, l.B})
		}
	}
	for _, l := range g.Links {
		if l.Kind == "tunnel" || host[l.A].ID == "" || host[l.B].ID == "" {
			continue
		}
		upA, upB := l.PortA != "" && slices.Contains(host[l.A].Uplinks, l.PortA), l.PortB != "" && slices.Contains(host[l.B].Uplinks, l.PortB)
		switch {
		case upA && !upB:
			t.Put(l.B, l.A)
		case upB && !upA:
			t.Put(l.A, l.B)
		}
	}

	level := levels(g, hosts, near)
	above := func(a, b string) bool {
		x, ok := level[a]
		y, ok2 := level[b]
		return ok && ok2 && x < y
	}
	// Up from every device, through what is not in the list.
	for _, h := range hosts {
		if _, ok := level[h.ID]; !ok {
			continue
		}
		seen := map[string]bool{h.ID: true}
		todo := []string{h.ID}
		for len(todo) > 0 {
			x := todo[0]
			todo = todo[1:]
			for _, y := range near[x] {
				if seen[y] || !above(y, x) {
					continue
				}
				seen[y] = true
				if host[y].ID != "" {
					t.Put(y, h.ID)
				} else {
					todo = append(todo, y)
				}
			}
		}
	}
	for _, e := range plain {
		if host[e.a].ID != "" && host[e.b].ID != "" && !slices.Contains(t.Up[e.a], e.b) && !slices.Contains(t.Up[e.b], e.a) && !slices.Contains(t.Beside[e.a], e.b) {
			t.Beside[e.a], t.Beside[e.b] = append(t.Beside[e.a], e.b), append(t.Beside[e.b], e.a)
		}
	}
	return t
}

// levels: how far everything is from the way out. Without one that is known, there is no level.
func levels(g Graph, hosts []Host, near map[string][]string) map[string]int {
	at := map[string][]string{} // address -> nodes; 192.168.88.1 may be many
	for _, h := range hosts {
		for _, a := range h.Addrs {
			at[a] = append(at[a], h.ID)
		}
	}
	for _, n := range g.Nodes {
		if n.Kind == "neighbor" && n.Address != "" {
			at[n.Address] = append(at[n.Address], n.ID)
		}
	}
	part := map[string]int{}
	n := 0
	for _, x := range g.Nodes {
		if part[x.ID] != 0 {
			continue
		}
		n++
		part[x.ID] = n
		for y := range reach(x.ID, near) {
			part[y] = n
		}
	}
	roots, own := map[string]bool{}, map[string]string{}
	type way struct {
		part int
		addr string
	}
	exits := map[way][]string{} // devices with the same gateway, which is not on the map
	for _, h := range hosts {
		own[h.ID] = h.Gateway
	}
	for _, h := range hosts {
		if h.Gateway == "" || slices.Contains(at[h.Gateway], h.ID) {
			continue
		}
		if net.ParseIP(h.Gateway) == nil { // PPPoE, LTE: a way out of its own
			roots[h.ID] = true
			continue
		}
		var to []string
		for _, id := range at[h.Gateway] {
			if part[id] == part[h.ID] {
				to = append(to, id)
			}
		}
		switch len(to) {
		case 0:
			k := way{part[h.ID], h.Gateway}
			exits[k] = append(exits[k], h.ID)
		case 1:
			if own[to[0]] == "" { // it does not tell where it leads itself
				roots[to[0]] = true
			}
		}
	}
	for _, l := range exits {
		if len(l) == 1 { // several: they are all behind something that is not on the map
			roots[l[0]] = true
		}
	}
	level := map[string]int{}
	todo := slices.Sorted(maps.Keys(roots))
	for _, r := range todo {
		level[r] = 0
	}
	for len(todo) > 0 {
		x := todo[0]
		todo = todo[1:]
		for _, y := range near[x] {
			if _, ok := level[y]; !ok {
				level[y] = level[x] + 1
				todo = append(todo, y)
			}
		}
	}
	return level
}

// powered: the ports others live on, and those that lead up.
func powered(list []model.Interface) (feeds, uplinks []string) {
	for _, i := range list {
		names := []string{i.ID}
		if i.Name != "" && i.Name != i.ID {
			names = append(names, i.Name)
		}
		if i.Feeds || i.PoEWatts != nil && *i.PoEWatts > 0 {
			feeds = append(feeds, names...)
		}
		if i.Uplink {
			uplinks = append(uplinks, names...)
		}
	}
	return feeds, uplinks
}

const treeFor = time.Minute

// Tree is who goes down with whom, as of the last minute.
func (s *Service) Tree() *Tree {
	s.treeMu.Lock()
	defer s.treeMu.Unlock()
	if s.tree == nil || time.Since(s.treeAt) > treeFor {
		g, hosts := s.build()
		s.tree, s.treeAt = treeOf(g, hosts), time.Now()
	}
	return s.tree
}
