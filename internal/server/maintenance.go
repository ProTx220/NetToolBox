package server

import (
	"context"
	"encoding/json"
	"io"
	"mime"
	"net/http"
	"strings"
	"time"

	"nettoolbox/internal/backups"
	"nettoolbox/internal/driver"
)

// Backups, firmware and files of settings pages.
//
//	POST /api/v1/devices/{id}/backup            {"password"}            -> the file
//	POST /api/v1/devices/{id}/restore/upload    multipart file, password -> checksums (nothing changes yet)
//	POST /api/v1/devices/{id}/restore/apply     {"password"}            -> the device restarts
//	POST /api/v1/devices/{id}/restore/cancel
//	GET  /api/v1/devices/{id}/firmware[?check=1]
//	GET  /api/v1/devices/{id}/firmware/progress
//	POST /api/v1/devices/{id}/firmware/{fetch|cancel|verify|discard}
//	POST /api/v1/devices/{id}/firmware/upload   multipart file          -> what the device says about the image
//	POST /api/v1/devices/{id}/firmware/upgrade  {"keepSettings"}        -> the device restarts
//	POST /api/v1/devices/{id}/settings/download {"path","data"}         -> the file
//	POST /api/v1/devices/{id}/settings/upload   multipart path, fields (JSON), files

const maxUpload = 128 << 20

// deviceAs gives the device's open session as T, or answers with an error.
func deviceAs[T any](s *Server, w http.ResponseWriter, r *http.Request) (T, bool) {
	var none T
	sess, err := s.opt.Monitor.Session(r.PathValue("id"))
	if err != nil {
		writeStoreError(w, err)
		return none, false
	}
	t, ok := sess.(T)
	if !ok {
		writeError(w, http.StatusNotFound, "This device does not support it")
		return none, false
	}
	return t, true
}

func readJSON(w http.ResponseWriter, r *http.Request, v any) bool {
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	if err := json.NewDecoder(r.Body).Decode(v); err != nil && err != io.EOF {
		writeError(w, http.StatusBadRequest, "Bad request")
		return false
	}
	return true
}

func longCall(r *http.Request, d time.Duration) (context.Context, context.CancelFunc) {
	return context.WithTimeout(r.Context(), d)
}

func (s *Server) registerMaintenance(mux *routes) {
	h := func(pattern string, f http.HandlerFunc) { mux.Handle(pattern, s.authed(f)) }
	h("POST /api/v1/devices/{id}/backup", s.handleBackup)
	h("POST /api/v1/devices/{id}/restore/upload", s.handleRestoreUpload)
	h("POST /api/v1/devices/{id}/restore/apply", s.handleRestoreApply)
	h("POST /api/v1/devices/{id}/restore/cancel", s.handleRestoreCancel)
	h("GET /api/v1/devices/{id}/firmware", s.handleFirmwareInfo)
	h("GET /api/v1/devices/{id}/firmware/progress", s.handleFirmwareProgress)
	h("POST /api/v1/devices/{id}/firmware/upload", s.handleFirmwareUpload)
	h("POST /api/v1/devices/{id}/firmware/upgrade", s.handleFirmwareUpgrade)
	h("POST /api/v1/devices/{id}/firmware/{action}", s.handleFirmwareAction)
	h("POST /api/v1/devices/{id}/settings/download", s.handleSettingsDownload)
	h("POST /api/v1/devices/{id}/settings/upload", s.handleSettingsUpload)
}

func (s *Server) handleBackup(w http.ResponseWriter, r *http.Request) {
	b, ok := deviceAs[driver.Backupper](s, w, r)
	if !ok {
		return
	}
	var body struct {
		Password string `json:"password"`
	}
	if !readJSON(w, r, &body) {
		return
	}
	ctx, cancel := longCall(r, 3*time.Minute)
	defer cancel()
	f, err := b.Backup(ctx, body.Password)
	if err != nil {
		writeDeviceError(w, err)
		return
	}
	d, _ := s.opt.Store.Get(r.PathValue("id"))
	model := ""
	if facts := s.opt.Monitor.Last(d.ID).Facts; facts != nil {
		model = facts.Model
	}
	f.Name = backups.FileName(model, d.Name, time.Now(), strings.TrimPrefix(f.Name, "backup"))
	writeFile(w, f)
}

func writeFile(w http.ResponseWriter, f driver.File) {
	if f.Name == "" {
		f.Name = "download.bin"
	}
	// Always a download, never rendered: the bytes come from a device.
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": f.Name}))
	w.Header().Set("Cache-Control", "no-store")
	w.Write(f.Data)
}

// formFiles reads a multipart form; every file part is returned under its field name.
func formFiles(w http.ResponseWriter, r *http.Request) (map[string]driver.File, bool) {
	r.Body = http.MaxBytesReader(w, r.Body, maxUpload)
	if err := r.ParseMultipartForm(8 << 20); err != nil {
		writeError(w, http.StatusBadRequest, "The upload is damaged or larger than 128 MB")
		return nil, false
	}
	defer r.MultipartForm.RemoveAll()
	out := map[string]driver.File{}
	for key, list := range r.MultipartForm.File {
		if len(list) == 0 {
			continue
		}
		f, err := list[0].Open()
		if err != nil {
			writeError(w, http.StatusBadRequest, "Could not read the file")
			return nil, false
		}
		data, err := io.ReadAll(f)
		f.Close()
		if err != nil {
			writeError(w, http.StatusBadRequest, "Could not read the file")
			return nil, false
		}
		out[key] = driver.File{Name: list[0].Filename, Data: data}
	}
	return out, true
}

func oneFile(w http.ResponseWriter, r *http.Request) (driver.File, bool) {
	files, ok := formFiles(w, r)
	if !ok {
		return driver.File{}, false
	}
	f, ok := files["file"]
	if !ok || len(f.Data) == 0 {
		writeError(w, http.StatusBadRequest, "Choose a file first")
		return f, false
	}
	return f, true
}

func (s *Server) handleRestoreUpload(w http.ResponseWriter, r *http.Request) {
	b, ok := deviceAs[driver.Restorer](s, w, r)
	if !ok {
		return
	}
	f, ok := oneFile(w, r)
	if !ok {
		return
	}
	ctx, cancel := longCall(r, 5*time.Minute)
	defer cancel()
	c, err := b.RestoreUpload(ctx, f, r.FormValue("password"))
	if err != nil {
		writeDeviceError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, c)
}

func (s *Server) handleRestoreApply(w http.ResponseWriter, r *http.Request) {
	b, ok := deviceAs[driver.Restorer](s, w, r)
	if !ok {
		return
	}
	var body struct {
		Password string `json:"password"`
	}
	if !readJSON(w, r, &body) {
		return
	}
	ctx, cancel := longCall(r, 3*time.Minute)
	defer cancel()
	res, err := b.RestoreApply(ctx, body.Password)
	if err != nil {
		writeDeviceError(w, err)
		return
	}
	s.expectRestart(r)
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleRestoreCancel(w http.ResponseWriter, r *http.Request) {
	b, ok := deviceAs[driver.Restorer](s, w, r)
	if !ok {
		return
	}
	if err := b.RestoreCancel(r.Context()); err != nil {
		writeDeviceError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleFirmwareInfo(w http.ResponseWriter, r *http.Request) {
	fw, ok := deviceAs[driver.Firmware](s, w, r)
	if !ok {
		return
	}
	ctx, cancel := longCall(r, time.Minute)
	defer cancel()
	info, err := fw.FirmwareInfo(ctx, r.URL.Query().Get("check") == "1")
	if err != nil {
		writeDeviceError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, info)
}

func (s *Server) handleFirmwareProgress(w http.ResponseWriter, r *http.Request) {
	fw, ok := deviceAs[driver.Firmware](s, w, r)
	if !ok {
		return
	}
	p, err := fw.FirmwareProgress(r.Context())
	if err != nil {
		writeDeviceError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, p)
}

func (s *Server) handleFirmwareUpload(w http.ResponseWriter, r *http.Request) {
	fw, ok := deviceAs[driver.FirmwareUploader](s, w, r)
	if !ok {
		return
	}
	f, ok := oneFile(w, r)
	if !ok {
		return
	}
	ctx, cancel := longCall(r, 15*time.Minute)
	defer cancel()
	img, err := fw.FirmwareUpload(ctx, f)
	if err != nil {
		writeDeviceError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, img)
}

func (s *Server) handleFirmwareUpgrade(w http.ResponseWriter, r *http.Request) {
	fw, ok := deviceAs[driver.Firmware](s, w, r)
	if !ok {
		return
	}
	var body struct {
		KeepSettings bool `json:"keepSettings"`
	}
	if !readJSON(w, r, &body) {
		return
	}
	// The browser may go away; a flash that has started must not be cut off by that.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 3*time.Minute)
	defer cancel()
	if err := fw.FirmwareUpgrade(ctx, body.KeepSettings); err != nil {
		writeDeviceError(w, err)
		return
	}
	s.expectRestart(r)
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleFirmwareAction(w http.ResponseWriter, r *http.Request) {
	fw, ok := deviceAs[driver.Firmware](s, w, r)
	if !ok {
		return
	}
	ctx, cancel := longCall(r, 2*time.Minute)
	defer cancel()
	var err error
	switch r.PathValue("action") {
	case "fetch":
		err = fw.FirmwareFetch(ctx)
	case "cancel":
		err = fw.FirmwareCancel(ctx)
	case "discard":
		err = fw.FirmwareDiscard(ctx)
	case "verify":
		img, verr := fw.FirmwareVerify(ctx)
		if verr == nil {
			writeJSON(w, http.StatusOK, img)
			return
		}
		err = verr
	default:
		writeError(w, http.StatusNotFound, "No such API endpoint")
		return
	}
	if err != nil {
		writeDeviceError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleSettingsDownload(w http.ResponseWriter, r *http.Request) {
	c, ok := deviceAs[driver.FileConfigurable](s, w, r)
	if !ok {
		return
	}
	var body struct {
		Path string `json:"path"`
		Data any    `json:"data"`
	}
	if !readJSON(w, r, &body) {
		return
	}
	ctx, cancel := longCall(r, 5*time.Minute)
	defer cancel()
	f, err := c.ConfigDownload(ctx, body.Path, body.Data)
	if err != nil {
		writeDeviceError(w, err)
		return
	}
	writeFile(w, f)
}

func (s *Server) handleSettingsUpload(w http.ResponseWriter, r *http.Request) {
	c, ok := deviceAs[driver.FileConfigurable](s, w, r)
	if !ok {
		return
	}
	files, ok := formFiles(w, r)
	if !ok {
		return
	}
	fields := map[string]string{}
	if err := json.Unmarshal([]byte(r.FormValue("fields")), &fields); err != nil && r.FormValue("fields") != "" {
		writeError(w, http.StatusBadRequest, "Bad request")
		return
	}
	ctx, cancel := longCall(r, 5*time.Minute)
	defer cancel()
	v, err := c.ConfigUpload(ctx, r.FormValue("path"), fields, files)
	if err != nil {
		writeDeviceError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"data": v})
}
