package server

import (
	"errors"
	"math"
	"net/http"
	"strconv"
	"time"

	"nettoolbox/internal/driver"
	"nettoolbox/internal/inventory"
	"nettoolbox/internal/tiles"
)

// Where things stand on the land.
//
//	GET /api/v1/places                {"sites": {name: {"lat","lon"}}, "base": what the map under them is}
//	PUT /api/v1/places                {"site" or "device", "place": "50.4501, 30.5234"}; "" takes it off
//	PUT /api/v1/places/base           tiles.Settings
//	GET /api/v1/tiles/{z}/{x}/{y}     a piece of the map
//
// A device tells its own place in the list of devices.
func (s *Server) registerPlaces(mux *routes) {
	t := s.opt.Tiles
	if t == nil {
		return
	}
	h := func(pattern string, f http.HandlerFunc) { mux.Handle(pattern, s.authed(f)) }

	type baseView struct {
		tiles.Base
		// For the administrator
		Settings *tiles.Settings `json:"settings,omitempty"`
		Trouble  string          `json:"trouble,omitempty"`
	}
	base := func(r *http.Request) baseView {
		b := baseView{Base: t.Base()}
		if who(r).Role == admin {
			c, trouble := t.Settings()
			b.Settings, b.Trouble = &c, trouble
		}
		return b
	}
	h("GET /api/v1/places", func(w http.ResponseWriter, r *http.Request) {
		v, sites := who(r), s.opt.Store.Places()
		for name := range sites {
			if !v.Sees(name) {
				delete(sites, name)
			}
		}
		writeJSON(w, http.StatusOK, map[string]any{"sites": sites, "base": base(r)})
	})
	h("PUT /api/v1/places", func(w http.ResponseWriter, r *http.Request) {
		var in struct{ Site, Device, Place string }
		if !decode(w, r, &in) {
			return
		}
		p, err := inventory.ParsePlace(in.Place)
		if err != nil {
			writeError(w, http.StatusBadRequest, driver.Describe(err))
			return
		}
		if in.Device == "" {
			note(r, in.Site)
			if err := s.opt.Store.PlaceSite(in.Site, p); err != nil {
				writeError(w, http.StatusBadRequest, driver.Describe(err))
				return
			}
			w.WriteHeader(http.StatusNoContent)
			return
		}
		d, err := s.opt.Store.PlaceDevice(in.Device, p)
		if err != nil {
			writeStoreError(w, err)
			return
		}
		note(r, d.Name)
		w.WriteHeader(http.StatusNoContent)
	})
	h("PUT /api/v1/places/base", func(w http.ResponseWriter, r *http.Request) {
		var in tiles.Settings
		if !decode(w, r, &in) {
			return
		}
		note(r, map[string]string{tiles.None: "No map", tiles.OSM: "OpenStreetMap", tiles.Own: "Own map server"}[in.Source])
		if err := t.Set(in); err != nil {
			writeError(w, http.StatusBadRequest, driver.Describe(err))
			return
		}
		writeJSON(w, http.StatusOK, base(r))
	})
	h("GET /api/v1/tiles/{z}/{x}/{y}", func(w http.ResponseWriter, r *http.Request) {
		var n [3]int
		for i, k := range []string{"z", "x", "y"} {
			v, err := strconv.Atoi(r.PathValue(k))
			if err != nil {
				v = -1
			}
			n[i] = v
		}
		p, err := t.Get(r.Context(), n[0], n[1], n[2])
		switch {
		case errors.Is(err, tiles.ErrNone):
			writeError(w, http.StatusNotFound, driver.Describe(err))
			return
		case err != nil:
			writeError(w, http.StatusBadGateway, driver.Describe(err))
			return
		}
		left := math.Max(0, math.Min(time.Until(p.Until).Seconds(), 24*3600))
		w.Header().Set("Content-Type", p.Type)
		w.Header().Set("Cache-Control", "private, max-age="+strconv.Itoa(int(left)))
		w.Write(p.Body)
	})
}
