package topology

import (
	"slices"
	"time"

	"nettoolbox/internal/model"
)

// Stranger is a neighbour that is not in the list, with the devices that hear it.
type Stranger struct {
	Node
	By []Ear
}

type Ear struct{ Device, Port string }

// Strangers gives them, and the devices that told their neighbours at all. Who was taken off the map is
// left out here too.
func (s *Service) Strangers() (out []Stranger, told []string) {
	hosts, hidden, _ := s.hosts()
	b := &builder{hosts: hosts}
	for _, h := range hosts {
		b.nodes = append(b.nodes, Node{ID: h.ID, Kind: "device", Name: h.Name})
		if !h.At.IsZero() {
			told = append(told, h.ID)
		}
	}
	b.collect(hidden, time.Now())
	for _, n := range b.nodes[len(hosts):] {
		out = append(out, Stranger{Node: n})
	}
	for _, e := range b.list {
		if i := e.y - len(hosts); i >= 0 {
			if ear := (Ear{hosts[e.x].ID, e.port}); !slices.Contains(out[i].By, ear) {
				out[i].By = append(out[i].By, ear)
			}
		}
	}
	return out, told
}

// Known tells which devices of the list these are; "" is none of them. The name alone is not enough here as
// it is on the map: a second device with the name of the first one would never be shown.
func (s *Service) Known(list []model.Neighbor) []string {
	hosts, _, _ := s.hosts()
	hosts = append(hosts, Host{}) // the one who asks: not on the map
	f := newFinder(hosts)
	out := make([]string, len(list))
	for i, n := range list {
		j := f.device(len(hosts)-1, n)
		if j >= 0 && (slices.Contains(hosts[j].MACs, normMAC(n.MAC)) || slices.Contains(hosts[j].Addrs, n.Address)) {
			out[i] = hosts[j].ID
		}
	}
	return out
}
