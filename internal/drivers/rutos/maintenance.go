package rutos

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"nettoolbox/internal/driver"
)

const (
	epBackupGenerate = "/api/backup/actions/generate"
	epBackupDownload = "/api/backup/actions/download"
	epBackupUpload   = "/api/backup/actions/upload"
	epBackupApply    = "/api/backup/actions/apply"
	epBackupDelete   = "/api/backup/actions/delete"

	epFwStatus   = "/api/firmware/device/status"
	epFwUpdates  = "/api/firmware/device/updates/status"
	epFwProgress = "/api/firmware/device/progress/status"
	epFwUpload   = "/api/firmware/actions/upload_device_firmware"
	epFwVerify   = "/api/firmware/actions/verify"
	epFwUpgrade  = "/api/firmware/actions/upgrade"
	epFwDelete   = "/api/firmware/actions/delete_device_firmware"
	epFotaGet    = "/api/firmware/actions/fota_download"
	epFotaCancel = "/api/firmware/actions/fota_cancel"
)

var (
	_ driver.Backupper        = (*session)(nil)
	_ driver.Restorer         = (*session)(nil)
	_ driver.Firmware         = (*session)(nil)
	_ driver.FirmwareUploader = (*session)(nil)
	_ driver.FileConfigurable = (*session)(nil)
)

// "encrypt" + "password", the way every backup call takes them.
func cryptFields(password string) map[string]string {
	if password == "" {
		return map[string]string{"encrypt": "0"}
	}
	return map[string]string{"encrypt": "1", "password": password}
}

func (s *session) Backup(ctx context.Context, password string) (driver.File, error) {
	if err := s.c.do(ctx, http.MethodPost, epBackupGenerate, map[string]any{"data": cryptFields(password)}, nil); err != nil {
		return driver.File{}, settingsError(err)
	}
	f, err := s.c.download(ctx, epBackupDownload, nil)
	if err != nil {
		return f, settingsError(err)
	}
	f.Name = "backup" + archiveExt(f.Data, f.Name)
	return f, nil
}

// archiveExt: the extension by content, else by the device's file name.
func archiveExt(data []byte, name string) string {
	switch {
	case strings.HasPrefix(string(data[:min(4, len(data))]), "\x1f\x8b"):
		return ".tar.gz"
	case strings.HasPrefix(string(data[:min(4, len(data))]), "PK\x03\x04"):
		return ".zip"
	case strings.HasPrefix(string(data[:min(4, len(data))]), "7z\xbc\xaf"):
		return ".7z"
	}
	for _, ext := range []string{".tar.gz", ".tgz", ".zip", ".7z", ".tar"} {
		if strings.HasSuffix(strings.ToLower(name), ext) {
			return ext
		}
	}
	return ".tar.gz"
}

func (s *session) RestoreUpload(ctx context.Context, f driver.File, password string) (driver.RestoreCheck, error) {
	var c driver.RestoreCheck
	err := s.c.upload(ctx, epBackupUpload, cryptFields(password), map[string]driver.File{"file": f}, &c)
	return c, settingsError(err)
}

func (s *session) RestoreApply(ctx context.Context, password string) (driver.RestoreResult, error) {
	var v any
	if err := s.c.do(ctx, http.MethodPost, epBackupApply, map[string]any{"data": cryptFields(password)}, &v); err != nil {
		_ = s.RestoreCancel(ctx) // don't leave the uploaded archive behind
		return driver.RestoreResult{}, settingsError(err)
	}
	return driver.RestoreResult{Address: text(at(v, "lan_ipv4"))}, nil
}

func (s *session) RestoreCancel(ctx context.Context) error {
	return settingsError(s.c.do(ctx, http.MethodPost, epBackupDelete, nil, nil))
}

func (s *session) FirmwareInfo(ctx context.Context, checkServer bool) (driver.FirmwareInfo, error) {
	var v any
	if err := s.c.do(ctx, http.MethodGet, epFwStatus, nil, &v); err != nil {
		return driver.FirmwareInfo{}, settingsError(err)
	}
	info := driver.FirmwareInfo{
		Installed: text(at(v, "version")),
		BuildDate: text(at(v, "build_date")),
		Kernel:    text(at(v, "kernel_version")),
	}
	if !checkServer {
		return info, nil
	}
	// The router asks Teltonika's server; without internet the rest of the page still works.
	var u any
	if err := s.c.do(ctx, http.MethodGet, epFwUpdates, nil, &u); err != nil {
		info.ServerError = driver.Describe(err)
		return info, nil
	}
	applyUpdates(&info, u)
	return info, nil
}

func applyUpdates(info *driver.FirmwareInfo, u any) {
	latest := text(at(u, "device.version"))
	switch {
	case strings.EqualFold(latest, "newest"): // the installed one is the newest
		info.Latest = info.Installed
	case meaningful(latest) != "":
		info.Latest = latest
		info.LatestSize = size(at(u, "device.size"))
		info.UpdateAvailable = latest != info.Installed
	default:
		info.ServerError = "The router got no answer from Teltonika's server"
	}
	if st := meaningful(text(at(u, "device.stable_version"))); st != "" {
		info.Stable, info.StableSize = st, size(at(u, "device.stable_size"))
	}
}

func size(v any) int64 {
	n, _ := num(v)
	return int64(n)
}

func (s *session) FirmwareFetch(ctx context.Context) error {
	return settingsError(s.c.do(ctx, http.MethodPost, epFotaGet, nil, nil))
}

func (s *session) FirmwareCancel(ctx context.Context) error {
	return settingsError(s.c.do(ctx, http.MethodPost, epFotaCancel, nil, nil))
}

func (s *session) FirmwareDiscard(ctx context.Context) error {
	return settingsError(s.c.do(ctx, http.MethodPost, epFwDelete, nil, nil))
}

func (s *session) FirmwareProgress(ctx context.Context) (driver.FirmwareProgress, error) {
	var v any
	if err := s.c.do(ctx, http.MethodGet, epFwProgress, nil, &v); err != nil {
		return driver.FirmwareProgress{}, settingsError(err)
	}
	return parseProgress(v), nil
}

// "percents" + a free-text "process" ("downloading", "done", "cancelled" ...).
func parseProgress(v any) driver.FirmwareProgress {
	n, _ := num(at(v, "percents"))
	p := driver.FirmwareProgress{Percent: max(0, min(100, int(n))), Text: text(at(v, "process")), State: "running"}
	t := strings.ToLower(p.Text)
	any := func(words ...string) bool {
		for _, w := range words {
			if strings.Contains(t, w) {
				return true
			}
		}
		return false
	}
	switch {
	case any("fail", "error", "cancel"):
		p.State = "failed"
	case any("done", "finish", "success", "complete"), p.Percent >= 100 && !any("start"):
		p.State, p.Percent = "done", 100
	case any("idle"), t == "" && p.Percent == 0:
		p.State = "idle"
	}
	return p
}

func (s *session) FirmwareUpload(ctx context.Context, f driver.File) (driver.FirmwareImage, error) {
	var v any
	if err := s.c.upload(ctx, epFwUpload, nil, map[string]driver.File{"file": f}, &v); err != nil {
		return driver.FirmwareImage{}, settingsError(err)
	}
	if at(v, "valid") != nil {
		return parseImage(v), nil
	}
	return s.FirmwareVerify(ctx) // some versions only store the file
}

func (s *session) FirmwareVerify(ctx context.Context) (driver.FirmwareImage, error) {
	var v any
	if err := s.c.do(ctx, http.MethodPost, epFwVerify, nil, &v); err != nil {
		return driver.FirmwareImage{}, settingsError(err)
	}
	return parseImage(v), nil
}

func parseImage(v any) driver.FirmwareImage {
	yes := func(k string) bool {
		switch strings.ToLower(text(at(v, k))) {
		case "1", "true", "yes":
			return true
		}
		return false
	}
	m, _ := v.(map[string]any)
	return driver.FirmwareImage{
		Present:         len(m) > 0,
		Valid:           yes("valid"),
		ForThisDevice:   yes("hw_support"),
		Signed:          yes("authorized"),
		Newer:           yes("newer"),
		KeepSettings:    yes("allow_backup"),
		PasswordWarning: yes("passwd_warning"),
		Version:         text(at(v, "fw_version")),
		Size:            size(at(v, "size")),
		Message:         text(at(v, "message_code")),
	}
}

// FirmwareUpgrade checks the image on the router once more: only a checked image is ever flashed.
func (s *session) FirmwareUpgrade(ctx context.Context, keepSettings bool) error {
	img, err := s.FirmwareVerify(ctx)
	if err != nil {
		return err
	}
	if !img.Installable() {
		return errors.New("the router rejected this firmware image")
	}
	if keepSettings && !img.KeepSettings {
		return errors.New("this image cannot keep the current settings")
	}
	keep := "0"
	if keepSettings {
		keep = "1"
	}
	return settingsError(s.c.do(ctx, http.MethodPost, epFwUpgrade,
		map[string]any{"data": map[string]string{"keep_settings": keep}}, nil))
}

// --- files in settings pages ---

func (s *session) ConfigDownload(ctx context.Context, path string, data any) (driver.File, error) {
	p, err := apiPath(path)
	if err != nil {
		return driver.File{}, err
	}
	var body any
	if data != nil {
		body = map[string]any{"data": data}
	}
	f, err := s.c.download(ctx, p, body)
	return f, settingsError(err)
}

func (s *session) ConfigUpload(ctx context.Context, path string, fields map[string]string, files map[string]driver.File) (any, error) {
	p, err := apiPath(path)
	if err != nil {
		return nil, err
	}
	var v any
	err = s.c.upload(ctx, p, fields, files, &v)
	return v, settingsError(err)
}
