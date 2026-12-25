package server

import (
	"errors"
	"net/http"
	"slices"
	"time"

	"nettoolbox/internal/backups"
	"nettoolbox/internal/driver"
	"nettoolbox/internal/inventory"
)

func (s *Server) registerBackups(mux *routes) {
	if s.opt.Backups == nil {
		return
	}
	b := s.opt.Backups
	h := func(pattern string, f http.HandlerFunc) { mux.Handle(pattern, s.authed(f)) }
	overview := func(w http.ResponseWriter, r *http.Request) {
		o, v := b.Overview(), who(r)
		if v.Role != admin {
			o.Settings = backups.Settings{}
		}
		if v.Limited {
			o.Devices = slices.DeleteFunc(o.Devices, func(d backups.DeviceState) bool { return !s.sees(v, d.ID, nil) })
			o.Plans = slices.DeleteFunc(o.Plans, func(p backups.Plan) bool {
				return p.Scope == "site" && !v.Sees(p.Site) || p.Scope == "device" && !s.sees(v, p.DeviceID, nil)
			})
		}
		writeJSON(w, http.StatusOK, o)
	}

	h("GET /api/v1/backups", overview)
	h("PUT /api/v1/backups/plans", func(w http.ResponseWriter, r *http.Request) {
		var p backups.Plan
		if !readJSON(w, r, &p) {
			return
		}
		if _, err := b.SetPlan(p); err != nil {
			writeBackupError(w, err)
			return
		}
		overview(w, r)
	})
	h("DELETE /api/v1/backups/plans/{plan}", func(w http.ResponseWriter, r *http.Request) {
		if err := b.RemovePlan(r.PathValue("plan")); err != nil {
			writeBackupError(w, err)
			return
		}
		overview(w, r)
	})
	h("PUT /api/v1/backups/settings", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Folder   string  `json:"folder"`
			Password *string `json:"password"` // absent: stays as it is
		}
		if !readJSON(w, r, &body) {
			return
		}
		if err := b.SetSettings(body.Folder, body.Password); err != nil {
			writeBackupError(w, err)
			return
		}
		overview(w, r)
	})
	h("POST /api/v1/backups/run", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			IDs []string `json:"ids"` // none: every device with a plan
		}
		if !readJSON(w, r, &body) {
			return
		}
		if v := who(r); v.Limited {
			if len(body.IDs) == 0 {
				for _, d := range b.Overview().Devices {
					if !d.Next.IsZero() && s.sees(v, d.ID, nil) {
						body.IDs = append(body.IDs, d.ID)
					}
				}
				if len(body.IDs) == 0 {
					writeJSON(w, http.StatusAccepted, map[string]int{"queued": 0})
					return
				}
			} else if slices.ContainsFunc(body.IDs, func(id string) bool { return !s.sees(v, id, nil) }) {
				writeStoreError(w, inventory.ErrNotFound)
				return
			}
		}
		n, err := b.Start(body.IDs)
		note(r, count(n, "device"))
		if err != nil {
			writeBackupError(w, err)
			return
		}
		writeJSON(w, http.StatusAccepted, map[string]int{"queued": n})
	})
	h("POST /api/v1/backups/stop", func(w http.ResponseWriter, r *http.Request) {
		b.Stop()
		overview(w, r)
	})
	h("GET /api/v1/devices/{id}/backups", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, b.Files(r.PathValue("id")))
	})
	h("GET /api/v1/devices/{id}/backups/{file}/file", func(w http.ResponseWriter, r *http.Request) {
		m, data, _, err := b.File(r.PathValue("id"), r.PathValue("file"))
		if err != nil {
			writeBackupError(w, err)
			return
		}
		writeFile(w, driver.File{Name: m.Name, Data: data})
	})
	// The password a file was encrypted with: it may have been changed since.
	h("GET /api/v1/devices/{id}/backups/{file}/password", func(w http.ResponseWriter, r *http.Request) {
		_, _, password, err := b.File(r.PathValue("id"), r.PathValue("file"))
		if err != nil {
			writeBackupError(w, err)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		writeJSON(w, http.StatusOK, map[string]string{"password": password})
	})
	// Restoring a kept file: the same two steps as with one from the person (maintenance.go).
	h("POST /api/v1/devices/{id}/backups/{file}/upload", func(w http.ResponseWriter, r *http.Request) {
		dev, ok := deviceAs[driver.Restorer](s, w, r)
		if !ok {
			return
		}
		m, data, password, err := b.File(r.PathValue("id"), r.PathValue("file"))
		if err != nil {
			writeBackupError(w, err)
			return
		}
		ctx, cancel := longCall(r, 5*time.Minute)
		defer cancel()
		c, err := dev.RestoreUpload(ctx, driver.File{Name: m.Name, Data: data}, password)
		if err != nil {
			writeDeviceError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, c)
	})
	h("POST /api/v1/devices/{id}/backups/{file}/apply", func(w http.ResponseWriter, r *http.Request) {
		dev, ok := deviceAs[driver.Restorer](s, w, r)
		if !ok {
			return
		}
		_, _, password, err := b.File(r.PathValue("id"), r.PathValue("file"))
		if err != nil {
			writeBackupError(w, err)
			return
		}
		ctx, cancel := longCall(r, 3*time.Minute)
		defer cancel()
		res, err := dev.RestoreApply(ctx, password)
		if err != nil {
			writeDeviceError(w, err)
			return
		}
		s.expectRestart(r)
		writeJSON(w, http.StatusOK, res)
	})
	h("DELETE /api/v1/devices/{id}/backups/{file}", func(w http.ResponseWriter, r *http.Request) {
		if err := b.RemoveFile(r.PathValue("id"), r.PathValue("file")); err != nil {
			writeBackupError(w, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
}

func writeBackupError(w http.ResponseWriter, err error) {
	status := http.StatusBadRequest
	if errors.Is(err, backups.ErrNotFound) || errors.Is(err, inventory.ErrNotFound) {
		status = http.StatusNotFound
	}
	writeError(w, status, driver.Describe(err))
}
