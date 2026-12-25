package server

import (
	"errors"
	"net/http"
	"strings"
	"time"

	"nettoolbox/internal/topology"
)

func (s *Server) registerTopology(mux *routes) {
	mux.Handle("GET /api/v1/topology", s.authed(http.HandlerFunc(s.handleTopology)))
	mux.Handle("POST /api/v1/topology/poll", s.authed(http.HandlerFunc(s.handleTopologyRead)))
	mux.Handle("POST /api/v1/topology/links", s.authed(http.HandlerFunc(s.handleTopologyDraw)))
	mux.Handle("DELETE /api/v1/topology/links/{link}", s.authed(http.HandlerFunc(s.handleTopologyErase)))
	mux.Handle("PUT /api/v1/topology/hidden", s.authed(http.HandlerFunc(s.handleTopologyHide)))
	mux.Handle("PUT /api/v1/topology/layout", s.authed(http.HandlerFunc(s.handleTopologyLayout)))
}

type topologyView struct {
	topology.Graph
	Failed map[string]string         `json:"failed"`           // devices that did not tell their neighbours -> why
	Hidden []topology.Hidden         `json:"hidden,omitempty"` // for those who may bring it back
	Layout map[string]topology.Point `json:"layout"`
}

// handleTopology: GET /api/v1/topology?view=<site>: the map, and where its nodes were put in that view.
func (s *Server) handleTopology(w http.ResponseWriter, r *http.Request) {
	v, t := who(r), s.opt.Topology
	sees := func(id string) bool { return s.sees(v, id, nil) }
	out := topologyView{Graph: t.Map(), Failed: t.Failed(), Layout: map[string]topology.Point{}}
	if v.Limited {
		out.Graph = out.Graph.For(sees)
	} else if v.Role.Rank() >= operator.Rank() {
		out.Hidden = t.Hidden()
	}
	for id := range out.Failed {
		if !sees(id) {
			delete(out.Failed, id)
		}
	}
	at := t.Layout(r.URL.Query().Get("view"))
	for _, n := range out.Nodes {
		if p, ok := at[n.ID]; ok {
			out.Layout[n.ID] = p
		}
	}
	writeJSON(w, http.StatusOK, out)
}

// handleTopologyRead asks the devices now, unless that was just done, and answers with the new map.
func (s *Server) handleTopologyRead(w http.ResponseWriter, r *http.Request) {
	s.opt.Topology.Read(r.Context(), 10*time.Second)
	if r.Context().Err() == nil {
		s.handleTopology(w, r)
	}
}

func (s *Server) deviceName(id string) string {
	d, err := s.opt.Store.Get(id)
	if err != nil {
		return id
	}
	return d.Name
}

func (s *Server) handleTopologyDraw(w http.ResponseWriter, r *http.Request) {
	var in topology.Drawn
	if !decode(w, r, &in) {
		return
	}
	if v := who(r); !s.sees(v, in.A, nil) || !s.sees(v, in.B, nil) {
		writeError(w, http.StatusBadRequest, "Choose two devices")
		return
	}
	d, err := s.opt.Topology.Draw(in)
	if err != nil {
		writeTopologyError(w, err)
		return
	}
	note(r, s.deviceName(d.A)+" – "+s.deviceName(d.B))
	writeJSON(w, http.StatusCreated, d)
}

func (s *Server) handleTopologyErase(w http.ResponseWriter, r *http.Request) {
	d, ok := s.opt.Topology.Drawn(r.PathValue("link"))
	if v := who(r); !ok || !s.sees(v, d.A, nil) || !s.sees(v, d.B, nil) {
		writeTopologyError(w, topology.ErrNotFound)
		return
	}
	if err := s.opt.Topology.Erase(d.ID); err != nil {
		writeTopologyError(w, err)
		return
	}
	note(r, s.deviceName(d.A)+" – "+s.deviceName(d.B))
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleTopologyHide(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Key  string `json:"key"`
		Hide bool   `json:"hide"`
	}
	if !decode(w, r, &in) {
		return
	}
	name := ""
	if in.Hide { // only what is there and is not a device
		g := s.opt.Topology.Map()
		names := map[string]string{}
		for _, n := range g.Nodes {
			names[n.ID] = n.Name
			if n.ID == in.Key && n.Kind == "neighbor" {
				name = n.Name
			}
		}
		for _, l := range g.Links {
			if topology.PairKey(l.A, l.B) == in.Key {
				name = names[l.A] + " – " + names[l.B]
			}
		}
		if name == "" {
			writeError(w, http.StatusNotFound, "This is not on the map")
			return
		}
	} else {
		for _, h := range s.opt.Topology.Hidden() {
			if h.Key == in.Key {
				name = h.Name
			}
		}
	}
	if err := s.opt.Topology.Hide(in.Key, name, in.Hide); err != nil {
		writeTopologyError(w, err)
		return
	}
	note(r, map[bool]string{true: "Hidden: ", false: "Shown again: "}[in.Hide]+name)
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleTopologyLayout(w http.ResponseWriter, r *http.Request) {
	var in struct {
		View string                    `json:"view"`
		At   map[string]topology.Point `json:"at"` // none: lay it out anew
	}
	if !decode(w, r, &in) {
		return
	}
	if v := who(r); v.Limited && (in.View == "" || !v.Sees(in.View)) {
		writeError(w, http.StatusForbidden, "You see only some of the sites: arrange the map of one of them")
		return
	}
	if err := s.opt.Topology.Arrange(in.View, in.At); err != nil {
		writeTopologyError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func writeTopologyError(w http.ResponseWriter, err error) {
	msg := err.Error()
	msg = strings.ToUpper(msg[:1]) + msg[1:]
	if errors.Is(err, topology.ErrNotFound) {
		writeError(w, http.StatusNotFound, msg)
		return
	}
	writeError(w, http.StatusBadRequest, msg)
}
