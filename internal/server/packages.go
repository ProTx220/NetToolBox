package server

import (
	"context"
	"net/http"
	"regexp"
	"strings"
	"time"

	"nettoolbox/internal/driver"
	"nettoolbox/internal/model"
)

// Packages: software added on top of the firmware.
//
//	GET  /api/v1/devices/{id}/packages[?refresh=1]   the list; refresh asks the vendor's server first
//	POST /api/v1/devices/{id}/packages/action        {"id", "action": install|update|remove|install-file|discard|
//	                                                   enable|disable|cancel|apply}
//	POST /api/v1/devices/{id}/packages/upload        multipart file -> what the device found in it

func (s *Server) registerPackages(mux *routes) {
	h := func(pattern string, f http.HandlerFunc) { mux.Handle(pattern, s.authed(f)) }
	h("GET /api/v1/devices/{id}/packages", s.handlePackages)
	h("POST /api/v1/devices/{id}/packages/action", s.handlePackageAction)
	h("POST /api/v1/devices/{id}/packages/upload", s.handlePackageUpload)
}

// Package names as opkg has them.
var packageID = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._+-]{0,127}$`)

func (s *Server) handlePackages(w http.ResponseWriter, r *http.Request) {
	pm, ok := deviceAs[driver.PackageManager](s, w, r)
	if !ok {
		return
	}
	ctx, cancel := longCall(r, 2*time.Minute) // asking the vendor's server can be slow
	defer cancel()
	list, err := pm.Packages(ctx, r.URL.Query().Get("refresh") == "1")
	if err != nil {
		writeDeviceError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

func (s *Server) handlePackageAction(w http.ResponseWriter, r *http.Request) {
	pm, ok := deviceAs[driver.PackageManager](s, w, r)
	if !ok {
		return
	}
	var body struct {
		ID     string              `json:"id"`
		Action model.PackageAction `json:"action"`
	}
	if !readJSON(w, r, &body) {
		return
	}
	if !body.Action.Valid() {
		writeError(w, http.StatusBadRequest, "No such package action")
		return
	}
	if body.Action != model.PackageActDiscard && body.Action != model.PackageActApply && !packageID.MatchString(body.ID) {
		writeError(w, http.StatusBadRequest, "No such package name")
		return
	}
	note(r, strings.TrimSpace(string(body.Action)+" "+body.ID))
	// Installing from the server can take minutes on older firmware, and leaving the page must not
	// cut it off halfway.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 10*time.Minute)
	defer cancel()
	if err := pm.PackageAction(ctx, body.ID, body.Action); err != nil {
		writeDeviceError(w, err)
		return
	}
	if body.Action == model.PackageActApply {
		s.expectRestart(r)
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handlePackageUpload(w http.ResponseWriter, r *http.Request) {
	pm, ok := deviceAs[driver.PackageUploader](s, w, r)
	if !ok {
		return
	}
	f, ok := oneFile(w, r)
	if !ok {
		return
	}
	ctx, cancel := longCall(r, 10*time.Minute)
	defer cancel()
	list, err := pm.PackageUpload(ctx, f)
	if err != nil {
		writeDeviceError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}
