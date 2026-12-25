package rutos

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strings"

	"nettoolbox/internal/config"
	"nettoolbox/internal/driver"
	"nettoolbox/internal/model"
)

const (
	epPackages   = "/api/package_manager/all_packages/status"
	epPkgActions = "/api/package_manager/actions/"
)

var (
	_ driver.PackageManager  = (*session)(nil)
	_ driver.PackageUploader = (*session)(nil)
)

func (s *session) Packages(ctx context.Context, refresh bool) ([]model.Package, error) {
	path := epPackages
	if refresh {
		path += "?refresh_package_list=1" // as TeltoBox: the device asks Teltonika's server first
	}
	var v any
	if err := s.c.do(ctx, http.MethodGet, path, nil, &v); err != nil {
		return nil, settingsError(err)
	}
	return parsePackages(v), nil
}

func (s *session) PackageAction(ctx context.Context, id string, a model.PackageAction) error {
	var action string
	data := map[string]any{"package": id}
	switch a {
	case model.PackageActInstall:
		action, data["custom"] = "install_package", "0"
	case model.PackageActInstallFile:
		action, data["custom"] = "install_package", "1"
	case model.PackageActUpdate:
		action = "update_package"
	case model.PackageActRemove:
		action = "remove_package"
	case model.PackageActDiscard:
		action, data = "delete_install_files", nil
	default:
		return &config.WriteError{Message: "No such package action"}
	}
	var body any
	if data != nil {
		body = map[string]any{"data": data}
	}
	return packageError(s.c.do(ctx, http.MethodPost, epPkgActions+action, body, nil))
}

func (s *session) PackageUpload(ctx context.Context, f driver.File) ([]model.UploadedPackage, error) {
	var v any
	if err := s.c.upload(ctx, epPkgActions+"upload_package", nil, map[string]driver.File{"file": f}, &v); err != nil {
		return nil, packageError(err)
	}
	list := anyList(v)
	if list == nil && v != nil {
		list = []any{v}
	}
	var out []model.UploadedPackage
	for _, p := range list {
		u := model.UploadedPackage{
			ID:             text(firstOf(p, "package", "name")),
			Version:        text(at(p, "version")),
			Signed:         flag(p, "verified"),
			Reboot:         flag(p, "reboot"),
			NetworkRestart: flag(p, "network_restart"),
		}
		if u.ID == "" {
			continue
		}
		// With a "package" ID, "name" is the readable name.
		if u.Name = text(at(p, "name")); at(p, "package") == nil || u.Name == "" {
			u.Name = u.ID
		}
		if code, ok := num(at(p, "code")); ok && code != 0 {
			u.Problem = text(firstOf(p, "message", "error"))
			if u.Problem == "" {
				u.Problem = fmt.Sprintf("The device refused the file (code %d)", int(code))
			}
		}
		out = append(out, u)
	}
	if len(out) == 0 {
		return nil, &config.WriteError{Message: "The device took the file but named no package in it"}
	}
	return out, nil
}

// packageError: "not found" from an action is about the package, not a missing package manager.
func packageError(err error) error {
	var ae *APIError
	if !errors.As(err, &ae) || ae.Status == 401 || ae.Status == 403 {
		return err
	}
	if ae.Code == 122 || ae.Status == 501 {
		return config.ErrNotInstalled
	}
	if ae.Status >= 400 && ae.Status < 500 { // there is no form to put field messages on
		msg := ae.Message
		if len(ae.Fields) > 0 {
			msg = ae.Fields[0].Message
		}
		return &config.WriteError{Message: msg}
	}
	return err
}

// The type number RutOS 7.24+ gives when it has no type_str.
var packageTypes = []string{"", "PENDING", "AVAILABLE", "INSTALLED", "PENDING_ERRORED", "INSTALLING", "UPDATING", "REMOVING", "ERRORED"}

func parsePackages(v any) []model.Package {
	list := anyList(v)
	if m, ok := v.(map[string]any); ok { // some firmware: {"name": {...}}
		for k, p := range m {
			if po, ok := p.(map[string]any); ok {
				if po["name"] == nil && po["package"] == nil {
					po["package"] = k
				}
				list = append(list, po)
			}
		}
	}
	out := make([]model.Package, 0, len(list))
	for _, p := range list {
		if pk, ok := parsePackage(p); ok {
			out = append(out, pk)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		a, b := strings.ToLower(out[i].Name), strings.ToLower(out[j].Name)
		if a != b {
			return a < b
		}
		return out[i].ID < out[j].ID
	})
	return out
}

func parsePackage(p any) (model.Package, bool) {
	pk := model.Package{
		ID:             text(firstOf(p, "package", "name", "pkg_name", "id")),
		Description:    text(at(p, "description")),
		License:        text(at(p, "license")),
		Reboot:         flag(p, "reboot"),
		NetworkRestart: flag(p, "network_restart"),
	}
	if pk.ID == "" {
		return pk, false
	}
	pk.Name = text(firstOf(p, "tlt_name", "title"))
	if pk.Name == "" {
		pk.Name = pk.ID
	}
	if f, ok := num(at(p, "size")); ok {
		pk.Size = int64(f)
	}
	if f, ok := num(at(p, "installed_size")); ok {
		pk.InstalledSize = int64(f)
	}
	for _, d := range strings.Split(text(at(p, "depends")), ",") {
		if d = strings.TrimSpace(d); d != "" && d != "libc" {
			pk.Depends = append(pk.Depends, d)
		}
	}
	for _, m := range anyList(at(p, "messages")) {
		if t := text(firstOf(m, "message", "text")); t != "" {
			pk.Message = t
		}
	}

	kind := strings.ToUpper(text(at(p, "type_str")))
	if t, ok := num(at(p, "type")); kind == "" && ok && int(t) > 0 && int(t) < len(packageTypes) {
		kind = packageTypes[int(t)]
	}
	installed := false
	switch {
	case kind != "":
		installed = kind == "INSTALLED" || kind == "UPDATING" || kind == "REMOVING"
	case at(p, "installed") != nil:
		installed = flag(p, "installed")
	default:
		installed = text(at(p, "installed_version")) != ""
	}
	// Older firmware: installed_version and version (on offer). 7.24+: one version, the installed
	// one for installed packages.
	version := text(at(p, "version"))
	if at(p, "installed_version") != nil {
		pk.Installed, pk.Version = text(at(p, "installed_version")), version
	} else if installed {
		pk.Installed = version
	} else {
		pk.Version = version
	}
	upgrade := flag(p, "upgrade")
	if upgrade && pk.Version == pk.Installed {
		pk.Version = "" // newer, but the device does not say which
	}

	switch {
	case kind == "PENDING" || kind == "INSTALLING":
		pk.State = model.PackageInstalling
	case kind == "UPDATING":
		pk.State = model.PackageUpdating
	case kind == "REMOVING":
		pk.State = model.PackageRemoving
	case strings.Contains(kind, "ERROR"):
		pk.State = model.PackageFailed
	case installed && upgrade:
		pk.State = model.PackageUpdate
	case installed:
		pk.State = model.PackageInstalled
	default:
		pk.State = model.PackageAvailable
	}
	return pk, true
}
