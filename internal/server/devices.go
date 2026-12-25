package server

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"slices"
	"time"

	"nettoolbox/internal/driver"
	"nettoolbox/internal/inventory"
	"nettoolbox/internal/model"
	"nettoolbox/internal/monitor"
)

type deviceView struct {
	inventory.Public
	Snapshot model.Snapshot `json:"snapshot"`
}

func (s *Server) view(d inventory.Device) deviceView {
	return deviceView{Public: d.Public(), Snapshot: s.opt.Monitor.Last(d.ID)}
}

func (s *Server) handleDrivers(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, driver.All())
}

func (s *Server) handleListDevices(w http.ResponseWriter, r *http.Request) {
	list := s.opt.Store.List()
	out := make([]deviceView, 0, len(list))
	v := who(r)
	for _, d := range list {
		if v.Sees(d.Site) {
			out = append(out, s.view(d))
		}
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleGetDevice(w http.ResponseWriter, r *http.Request) {
	d, err := s.opt.Store.Get(r.PathValue("id"))
	if err != nil {
		writeStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, s.view(d))
}

func (s *Server) handleCreateDevice(w http.ResponseWriter, r *http.Request) {
	in, ok := readInput(w, r)
	if !ok {
		return
	}
	d, err := s.opt.Store.Create(in)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	note(r, d.Name)
	go s.opt.Monitor.Poll(context.Background(), d.ID)
	writeJSON(w, http.StatusCreated, s.view(d))
}

func (s *Server) handleUpdateDevice(w http.ResponseWriter, r *http.Request) {
	in, ok := readInput(w, r)
	if !ok {
		return
	}
	id := r.PathValue("id")
	d, err := s.opt.Store.Update(id, in)
	if err != nil {
		writeStoreError(w, err)
		return
	}
	s.opt.Monitor.Forget(id, false)
	go s.opt.Monitor.Poll(context.Background(), id)
	writeJSON(w, http.StatusOK, s.view(d))
}

func (s *Server) handleDeleteDevice(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	gone, err := s.opt.Store.Delete(id)
	if err != nil {
		writeStoreError(w, err)
		return
	}
	if len(gone) > 1 {
		note(r, "With "+count(len(gone)-1, "device")+" added from it")
	}
	for _, id := range slices.Backward(gone) { // the controller last: the others work through it
		s.forget(id)
	}
	w.WriteHeader(http.StatusNoContent)
}

// forget lets go of all that is kept about a removed device.
func (s *Server) forget(id string) {
	s.opt.Monitor.Forget(id, true)
	if err := s.opt.Snaps.Forget(id); err != nil {
		log.Printf("snapshots of removed device %s: %v", id, err)
	}
	if s.opt.Configs != nil {
		if err := s.opt.Configs.Forget(id); err != nil {
			log.Printf("configuration versions of removed device %s: %v", id, err)
		}
	}
	if s.opt.Backups != nil {
		if err := s.opt.Backups.Forget(id); err != nil {
			log.Printf("backups of removed device %s: %v", id, err)
		}
	}
	if err := s.opt.Speed.Forget(id); err != nil {
		log.Printf("speed tests of removed device %s: %v", id, err)
	}
}

func (s *Server) handlePollDevice(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if _, err := s.opt.Store.Get(id); err != nil {
		writeStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, s.opt.Monitor.Poll(r.Context(), id))
}

// POST /api/v1/devices/test: try a connection before saving. For a saved device ("id" given) the
// stored secrets fill in what the form leaves empty, so editing does not require retyping a password.
func (s *Server) handleTestDevice(w http.ResponseWriter, r *http.Request) {
	var body struct {
		inventory.Input
		ID string `json:"id"`
	}
	r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "Bad request")
		return
	}
	t := inventory.TargetFromInput(body.Input)
	if body.ID != "" {
		if d, err := s.opt.Store.Get(body.ID); err == nil {
			if saved, err := s.opt.Store.Target(d); err == nil {
				for k, v := range saved.Secrets {
					if t.Secrets == nil {
						t.Secrets = map[string]string{}
					}
					if t.Secrets[k] == "" {
						t.Secrets[k] = v
					}
				}
			}
		}
	}
	writeJSON(w, http.StatusOK, monitor.Test(r.Context(), body.Driver, t))
}

func (s *Server) handleRebootDevice(w http.ResponseWriter, r *http.Request) {
	sess, err := s.opt.Monitor.Session(r.PathValue("id"))
	if err != nil {
		writeStoreError(w, err)
		return
	}
	rb, ok := sess.(driver.Rebooter)
	if !ok {
		writeError(w, http.StatusBadRequest, "This device cannot be rebooted from here")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	if err := rb.Reboot(ctx); err != nil {
		writeDeviceError(w, err)
		return
	}
	s.expectRestart(r)
	w.WriteHeader(http.StatusNoContent)
}

func readInput(w http.ResponseWriter, r *http.Request) (inventory.Input, bool) {
	var in inventory.Input
	r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		writeError(w, http.StatusBadRequest, "Bad request")
		return in, false
	}
	return in, true
}

func writeStoreError(w http.ResponseWriter, err error) {
	if errors.Is(err, inventory.ErrNotFound) {
		writeError(w, http.StatusNotFound, "No such device")
		return
	}
	writeError(w, http.StatusBadRequest, err.Error())
}
