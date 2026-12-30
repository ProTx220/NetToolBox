package server

import (
	"errors"
	"net/http"
	"strings"

	"nettoolbox/internal/backups"
	"nettoolbox/internal/driver"
	"nettoolbox/internal/inventory"
	"nettoolbox/internal/snapshots"
)

// Configuration snapshots. Reading a device takes a while, so it runs on its own and is asked about.
//
//	GET    /api/v1/devices/{id}/snapshots              {"snapshots", "now", "job"}
//	GET    /api/v1/devices/{id}/snapshots/job          {"now", "job"}
//	POST   /api/v1/devices/{id}/snapshots              {"note"}: read the device and save
//	POST   /api/v1/devices/{id}/snapshots/read         read the device to compare with it ("now")
//	POST   /api/v1/devices/{id}/snapshots/cancel
//	GET    /api/v1/devices/{id}/snapshots/diff?from=ID&to=ID|now
//	POST   /api/v1/devices/{id}/snapshots/restore/plan {"from", "now", "changes"} -> {"steps"}
//	POST   /api/v1/devices/{id}/snapshots/restore      the same, does it
//	POST   /api/v1/devices/{id}/snapshots/import       multipart file
//	GET    /api/v1/devices/{id}/snapshots/{sid}/file   without passwords and keys
//	PUT    /api/v1/devices/{id}/snapshots/{sid}        {"note"}
//	DELETE /api/v1/devices/{id}/snapshots/{sid}
func (s *Server) registerSnapshots(mux *routes) {
	h := func(pattern string, f func(http.ResponseWriter, *http.Request, inventory.Device)) {
		mux.Handle(pattern, s.authed(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			d, err := s.opt.Store.Get(r.PathValue("id"))
			if err != nil {
				writeStoreError(w, err)
				return
			}
			f(w, r, d)
		})))
	}
	const base = "/api/v1/devices/{id}/snapshots"
	h("GET "+base, s.handleSnapshots)
	h("GET "+base+"/job", s.handleSnapshotJob)
	h("POST "+base, s.handleSnapshotTake)
	h("POST "+base+"/read", s.handleSnapshotRead)
	h("POST "+base+"/cancel", s.handleSnapshotCancel)
	h("GET "+base+"/diff", s.handleSnapshotDiff)
	h("POST "+base+"/restore/plan", s.handleSnapshotPlan)
	h("POST "+base+"/restore", s.handleSnapshotRestore)
	h("POST "+base+"/import", s.handleSnapshotImport)
	h("GET "+base+"/{sid}/file", s.handleSnapshotExport)
	h("PUT "+base+"/{sid}", s.handleSnapshotNote)
	h("DELETE "+base+"/{sid}", s.handleSnapshotDelete)
}

func labelOf(d inventory.Device) snapshots.Label {
	return snapshots.Label{Name: d.Name, Address: d.Host}
}

func writeSnapshotError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, snapshots.ErrNotFound):
		writeError(w, http.StatusNotFound, "No such snapshot")
	case errors.Is(err, snapshots.ErrBusy), errors.Is(err, snapshots.ErrStale):
		writeError(w, http.StatusConflict, driver.Describe(err))
	case errors.Is(err, driver.ErrUnsupported):
		writeError(w, http.StatusNotFound, "This device has no settings to take snapshots of")
	default:
		writeError(w, http.StatusBadRequest, driver.Describe(err))
	}
}

func (s *Server) handleSnapshots(w http.ResponseWriter, r *http.Request, d inventory.Device) {
	st, err := s.opt.Snaps.State(d.ID)
	if err != nil {
		writeSnapshotError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, st)
}

func (s *Server) handleSnapshotJob(w http.ResponseWriter, r *http.Request, d inventory.Device) {
	now, job := s.opt.Snaps.Progress(d.ID)
	writeJSON(w, http.StatusOK, map[string]any{"now": now, "job": job})
}

// started answers for everything that goes on after the request.
func started(w http.ResponseWriter, err error) {
	if err != nil {
		writeSnapshotError(w, err)
		return
	}
	w.WriteHeader(http.StatusAccepted)
	w.Write([]byte("{}"))
}

func (s *Server) handleSnapshotTake(w http.ResponseWriter, r *http.Request, d inventory.Device) {
	var body struct {
		Note string `json:"note"`
	}
	if readJSON(w, r, &body) {
		started(w, s.opt.Snaps.Take(d.ID, labelOf(d), body.Note))
	}
}

func (s *Server) handleSnapshotRead(w http.ResponseWriter, r *http.Request, d inventory.Device) {
	started(w, s.opt.Snaps.Read(d.ID, labelOf(d)))
}

func (s *Server) handleSnapshotCancel(w http.ResponseWriter, r *http.Request, d inventory.Device) {
	s.opt.Snaps.Cancel(d.ID)
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleSnapshotDiff(w http.ResponseWriter, r *http.Request, d inventory.Device) {
	q := r.URL.Query()
	res, err := s.opt.Snaps.Diff(d.ID, q.Get("from"), q.Get("to"))
	if err != nil {
		writeSnapshotError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

type restoreBody struct {
	From    string `json:"from"`
	Now     string `json:"now"`
	Changes []int  `json:"changes"`
	NoUndo  bool   `json:"noUndo"` // as in settingsWrite
}

func (s *Server) handleSnapshotPlan(w http.ResponseWriter, r *http.Request, d inventory.Device) {
	var b restoreBody
	if !readJSON(w, r, &b) {
		return
	}
	steps, err := s.opt.Snaps.PlanRestore(d.ID, b.From, b.Now, b.Changes)
	if err != nil {
		writeSnapshotError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"steps": steps})
}

func (s *Server) handleSnapshotRestore(w http.ResponseWriter, r *http.Request, d inventory.Device) {
	var b restoreBody
	if readJSON(w, r, &b) {
		started(w, s.opt.Snaps.Restore(d.ID, labelOf(d), b.From, b.Now, b.Changes, !b.NoUndo))
	}
}

func (s *Server) handleSnapshotImport(w http.ResponseWriter, r *http.Request, d inventory.Device) {
	f, ok := oneFile(w, r)
	if !ok {
		return
	}
	m, err := s.opt.Snaps.Import(d.ID, f.Data)
	if err != nil {
		writeSnapshotError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, m)
}

func (s *Server) handleSnapshotExport(w http.ResponseWriter, r *http.Request, d inventory.Device) {
	m, b, err := s.opt.Snaps.Export(d.ID, r.PathValue("sid"))
	if err != nil {
		writeSnapshotError(w, err)
		return
	}
	writeFile(w, driver.File{Name: backups.FileName(m.Model, d.Name, m.Taken.Local(), "_snapshot.json"), Data: b})
}

func (s *Server) handleSnapshotNote(w http.ResponseWriter, r *http.Request, d inventory.Device) {
	var body struct {
		Note string `json:"note"`
	}
	if !readJSON(w, r, &body) {
		return
	}
	if err := s.opt.Snaps.SetNote(d.ID, r.PathValue("sid"), strings.TrimSpace(body.Note)); err != nil {
		writeSnapshotError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleSnapshotDelete(w http.ResponseWriter, r *http.Request, d inventory.Device) {
	if err := s.opt.Snaps.Delete(d.ID, r.PathValue("sid")); err != nil {
		writeSnapshotError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
