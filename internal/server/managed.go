package server

import (
	"encoding/json"
	"net/http"

	"nettoolbox/internal/driver"
	"nettoolbox/internal/inventory"
)

// The devices of a controller, and taking them into the list.
//
//	GET  /api/v1/devices/{id}/managed
//	POST /api/v1/devices/{id}/managed   {"devices":[{"ref","site"}],"tags":[]}
func (s *Server) registerManaged(mux *routes) {
	mux.Handle("GET /api/v1/devices/{id}/managed", s.authed(http.HandlerFunc(s.handleManaged)))
	mux.Handle("POST /api/v1/devices/{id}/managed", s.authed(http.HandlerFunc(s.handleAdopt)))
}

type managedView struct {
	driver.ManagedDevice
	Known string `json:"known,omitempty"` // id of the device in the list
}

func (s *Server) handleManaged(w http.ResponseWriter, r *http.Request) {
	c, ok := deviceAs[driver.ControllerSession](s, w, r)
	if !ok {
		return
	}
	list, err := c.Managed(r.Context())
	if err != nil {
		writeDeviceError(w, err)
		return
	}
	known, v := map[string]string{}, who(r)
	for _, d := range s.opt.Store.Managed(r.PathValue("id")) {
		if s.sees(v, d.ID, nil) {
			known[d.Ref] = d.ID
		}
	}
	out := make([]managedView, 0, len(list))
	for _, d := range list {
		out = append(out, managedView{d, known[d.Ref]})
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleAdopt(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Devices []struct{ Ref, Site string } `json:"devices"`
		Tags    []string                     `json:"tags"`
	}
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil || len(body.Devices) == 0 {
		writeError(w, http.StatusBadRequest, "Choose at least one device")
		return
	}
	c, ok := deviceAs[driver.ControllerSession](s, w, r)
	if !ok {
		return
	}
	list, err := c.Managed(r.Context())
	if err != nil {
		writeDeviceError(w, err)
		return
	}
	by := map[string]driver.ManagedDevice{}
	for _, d := range list {
		by[d.Ref] = d
	}
	var add []inventory.Adopted
	for _, want := range body.Devices {
		d, ok := by[want.Ref]
		if !ok {
			writeError(w, http.StatusConflict, "The controller does not have one of these devices any more. Look at its list again")
			return
		}
		host := d.Address
		if host == "" { // it has not told yet
			host = d.MAC
		}
		add = append(add, inventory.Adopted{Ref: d.Ref, Name: d.Name, Host: host, Site: want.Site, Tags: body.Tags})
	}
	made, err := s.opt.Store.Adopt(r.PathValue("id"), add)
	if err != nil {
		writeStoreError(w, err)
		return
	}
	note(r, count(len(made), "device"))
	out := make([]deviceView, 0, len(made))
	ids := make([]string, 0, len(made))
	for _, d := range made {
		out = append(out, s.view(d))
		ids = append(ids, d.ID)
	}
	s.opt.Monitor.PollSoon(ids)
	writeJSON(w, http.StatusCreated, out)
}
