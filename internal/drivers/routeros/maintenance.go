package routeros

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"nettoolbox/internal/config"
	"nettoolbox/internal/driver"
	"nettoolbox/internal/drivers/netx"
	"nettoolbox/internal/drivers/routeros/api"
)

// Backups, the configuration as an export, and RouterOS updates.
//
// The API has no command to write a binary file to the router, so a backup cannot be put back and an
// update cannot come from a file here: those are left to WinBox or SFTP. Files are read with
// /file/read (RouterOS 7.13+); before that only small text files can be read, through "contents".

var (
	_ driver.Backupper      = (*session)(nil)
	_ driver.ConfigExporter = (*session)(nil)
	_ driver.Firmware       = (*session)(nil)
)

// --- files on the router ---

type rosFile struct {
	id, name, typ string
	size          int64
}

// files lists the router's files (name, size, type).
func (s *session) files(ctx context.Context) ([]rosFile, error) {
	items, err := s.run(ctx, "/file/print", "=.proplist=.id,name,size,type")
	if err != nil {
		return nil, err
	}
	out := make([]rosFile, 0, len(items))
	for _, it := range items {
		n, _ := strconv.ParseInt(strings.ReplaceAll(it["size"], " ", ""), 10, 64)
		out = append(out, rosFile{id: it[".id"], name: it["name"], typ: it["type"], size: n})
	}
	return out, nil
}

// waitFile waits for a file the router is writing (an export, a backup) to be there and stop growing.
// Routers with a "flash" folder put it there.
func (s *session) waitFile(ctx context.Context, name string) (rosFile, error) {
	var last rosFile
	for range 40 {
		list, err := s.files(ctx)
		if err != nil {
			return rosFile{}, err
		}
		for _, f := range list {
			if f.name == name || strings.HasSuffix(f.name, "/"+name) {
				if f.id == last.id && f.size == last.size && f.size > 0 {
					return f, nil
				}
				last = f
			}
		}
		select {
		case <-ctx.Done():
			return rosFile{}, ctx.Err()
		case <-time.After(250 * time.Millisecond):
		}
	}
	if last.id != "" {
		return last, nil
	}
	return rosFile{}, &config.WriteError{Message: "The router did not write " + name}
}

func (s *session) removeFile(ctx context.Context, f rosFile) error {
	if f.id == "" {
		return nil
	}
	_, err := s.run(ctx, "/file/remove", "=.id="+f.id)
	return err
}

// removeNamed clears away a file whose making was cut short.
func (s *session) removeNamed(ctx context.Context, name string) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	list, _ := s.files(ctx)
	for _, f := range list {
		if f.name == name || strings.HasSuffix(f.name, "/"+name) {
			_ = s.removeFile(ctx, f)
		}
	}
}

const chunk = 32 << 10 // the most /file/read gives at once

// readFile downloads a file. text: when /file/read is missing, "contents" may do for a small text file.
func (s *session) readFile(ctx context.Context, f rosFile, text bool) ([]byte, error) {
	data := make([]byte, 0, f.size)
	for int64(len(data)) < f.size {
		c, err := s.connection(ctx)
		if err != nil {
			return nil, err
		}
		items, done, err := c.Call(ctx, "/file/read", "=file="+f.name,
			"=chunk-size="+strconv.Itoa(chunk), "=offset="+strconv.Itoa(len(data)))
		if err != nil {
			if missing(err) {
				return s.contents(ctx, f, text)
			}
			var te *api.Error
			if errors.As(err, &te) {
				return nil, writeError(err)
			}
			return nil, fmt.Errorf("%w: %s", driver.ErrUnreachable, netx.Short(err))
		}
		part := done["data"]
		if len(items) > 0 {
			part = items[0]["data"]
		}
		if part == "" {
			break
		}
		data = append(data, part...)
	}
	if int64(len(data)) != f.size {
		return nil, fmt.Errorf("the router gave %d of the %d bytes of %s", len(data), f.size, f.name)
	}
	return data, nil
}

// errTooOld: "not supported", with words for the person.
var errTooOld = tooOld{&config.WriteError{Message: "Downloading files from the router needs RouterOS 7.13 or newer"}}

type tooOld struct{ *config.WriteError }

func (e tooOld) Unwrap() []error { return []error{e.WriteError, driver.ErrUnsupported} }

func (s *session) contents(ctx context.Context, f rosFile, text bool) ([]byte, error) {
	if !text {
		return nil, errTooOld
	}
	items, err := s.run(ctx, "/file/print", "=.proplist=contents", "?.id="+f.id)
	if err != nil {
		return nil, err
	}
	if len(items) == 0 {
		return nil, &config.WriteError{Message: "The router removed " + f.name + " too early"}
	}
	b := []byte(items[0]["contents"])
	if int64(len(b)) < f.size {
		return nil, &config.WriteError{Message: fmt.Sprintf(
			"The configuration is too large to read on this RouterOS (%d KB); RouterOS 7.13 or newer reads any size", f.size>>10)}
	}
	return b, nil
}

// tempName: a name no one else uses, so two exports at once do not mix.
func tempName(prefix string) string {
	b := make([]byte, 4)
	rand.Read(b)
	return prefix + "-" + hex.EncodeToString(b)
}

// --- export and backup ---

// ExportConfig: the router's own /export, without passwords and keys. RouterOS 7 leaves them out by
// itself; RouterOS 6 is asked to with hide-sensitive.
func (s *session) ExportConfig(ctx context.Context) (string, string, error) {
	name := tempName("nettoolbox-export")
	_, err := s.run(ctx, "/export", "=file="+name, "=hide-sensitive=")
	var te *api.Error
	if errors.As(err, &te) { // RouterOS 7 has no such flag
		_, err = s.run(ctx, "/export", "=file="+name)
	}
	if err != nil {
		s.removeNamed(context.WithoutCancel(ctx), name+".rsc")
		return "", "", writeError(err)
	}
	f, err := s.waitFile(ctx, name+".rsc")
	if err != nil {
		s.removeNamed(context.WithoutCancel(ctx), name+".rsc")
		return "", "", err
	}
	defer s.removeFile(context.WithoutCancel(ctx), f)
	b, err := s.readFile(ctx, f, true)
	if err != nil {
		return "", "", err
	}
	return strings.ReplaceAll(string(b), "\r\n", "\n"), ".rsc", nil
}

// Backup: /system/backup/save, downloaded and removed from the router. Without a password it is not
// encrypted; RouterOS would otherwise encrypt it with the password of the API user.
func (s *session) Backup(ctx context.Context, password string) (driver.File, error) {
	name := tempName("nettoolbox-backup")
	args := []string{"=name=" + name}
	if password != "" {
		args = append(args, "=password="+password)
	} else {
		args = append(args, "=dont-encrypt=yes")
	}
	_, err := s.run(ctx, "/system/backup/save", args...)
	if err != nil && password == "" && strings.Contains(err.Error(), "dont-encrypt") { // before 6.43
		_, err = s.run(ctx, "/system/backup/save", "=name="+name)
	}
	if err != nil {
		s.removeNamed(context.WithoutCancel(ctx), name+".backup")
		return driver.File{}, writeError(err)
	}
	f, err := s.waitFile(ctx, name+".backup")
	if err != nil {
		s.removeNamed(context.WithoutCancel(ctx), name+".backup")
		return driver.File{}, err
	}
	defer s.removeFile(context.WithoutCancel(ctx), f)
	b, err := s.readFile(ctx, f, false)
	if err != nil {
		return driver.File{}, err
	}
	return driver.File{Name: "backup.backup", ContentType: "application/octet-stream", Data: b}, nil
}

// --- RouterOS updates ---

// The router downloads the packages of the newest version on its channel; they are installed while
// it restarts. The download goes on here in the background and is asked about.
type fwState struct {
	mu      sync.Mutex
	running bool
	percent int
	text    string
	failed  string
	cancel  context.CancelFunc
}

var percentRe = regexp.MustCompile(`(\d+(?:\.\d+)?)\s*%`)

func (s *session) update(ctx context.Context) (map[string]string, error) {
	return s.one(ctx, "/system/package/update/print")
}

func (s *session) FirmwareInfo(ctx context.Context, checkServer bool) (driver.FirmwareInfo, error) {
	var info driver.FirmwareInfo
	if checkServer {
		cctx, cancel := context.WithTimeout(ctx, 40*time.Second)
		_, err := s.run(cctx, "/system/package/update/check-for-updates")
		cancel()
		var te *api.Error
		switch {
		case errors.As(err, &te):
			info.ServerError = te.Message
		case err != nil && ctx.Err() == nil && !errors.Is(err, driver.ErrUnreachable):
			info.ServerError = "no answer from the update server in time"
		case err != nil:
			return info, err
		}
	}
	u, err := s.update(ctx)
	if err != nil {
		return info, err
	}
	res, err := s.one(ctx, "/system/resource/print")
	if err != nil {
		return info, err
	}
	info.Installed = firstNonEmpty(u["installed-version"], firstWord(res["version"]))
	info.Channel = u["channel"]
	info.BuildDate = res["build-time"]
	info.Latest = u["latest-version"]
	if st := strings.ToLower(u["status"]); info.ServerError == "" &&
		(strings.Contains(st, "error") || strings.Contains(st, "could not") || strings.Contains(st, "failed")) {
		info.ServerError = u["status"]
	}
	info.UpdateAvailable = info.Latest != "" && info.Latest != info.Installed
	return info, nil
}

func (s *session) FirmwareFetch(ctx context.Context) error {
	c, err := s.connection(ctx)
	if err != nil {
		return err
	}
	s.fw.mu.Lock()
	defer s.fw.mu.Unlock()
	if s.fw.running {
		return nil
	}
	bg, cancel := context.WithTimeout(context.Background(), time.Hour)
	s.fw.running, s.fw.percent, s.fw.text, s.fw.failed, s.fw.cancel = true, 0, "", "", cancel
	go func() {
		defer cancel()
		err := c.Stream(bg, func(it map[string]string) bool {
			s.fw.mu.Lock()
			defer s.fw.mu.Unlock()
			if st := it["status"]; st != "" {
				s.fw.text = st
				if m := percentRe.FindStringSubmatch(st); m != nil {
					p, _ := strconv.ParseFloat(m[1], 64)
					s.fw.percent = max(0, min(100, int(p)))
				}
			}
			return true
		}, "/system/package/update/download")
		s.fw.mu.Lock()
		defer s.fw.mu.Unlock()
		s.fw.running = false
		var te *api.Error
		switch {
		case bg.Err() == context.Canceled: // cancelled here
		case errors.As(err, &te):
			s.fw.failed = te.Message
		case err != nil:
			s.fw.failed = netx.Short(err)
		default:
			s.fw.percent = 100
		}
	}()
	return nil
}

func (s *session) FirmwareProgress(ctx context.Context) (driver.FirmwareProgress, error) {
	s.fw.mu.Lock()
	p := driver.FirmwareProgress{State: "idle", Percent: s.fw.percent, Text: s.fw.text}
	switch {
	case s.fw.running:
		p.State = "running"
	case s.fw.failed != "":
		p.State, p.Text = "failed", s.fw.failed
	}
	s.fw.mu.Unlock()
	if p.State != "idle" {
		return p, nil
	}
	// Downloaded earlier, from here or from WinBox: ready to install.
	u, err := s.update(ctx)
	if err != nil {
		return p, err
	}
	if downloaded(u) {
		return driver.FirmwareProgress{State: "done", Percent: 100, Text: u["status"]}, nil
	}
	return p, nil
}

// downloaded: the update waits for a restart. RouterOS tells only by the status ("Downloaded, please
// reboot router to upgrade it"): seen on 6.49, 7.24 and 7.25, the package is not among the files. Package
// files are looked for as well, for those put there by hand.
func downloaded(u map[string]string) bool {
	st := strings.ToLower(u["status"])
	return strings.Contains(st, "downloaded") && strings.Contains(st, "reboot")
}

func (s *session) FirmwareCancel(ctx context.Context) error {
	s.fw.mu.Lock()
	cancel := s.fw.cancel
	s.fw.running, s.fw.failed, s.fw.text, s.fw.percent = false, "", "", 0
	s.fw.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	return s.FirmwareDiscard(ctx)
}

// packageFiles: downloaded packages waiting for the restart.
func (s *session) packageFiles(ctx context.Context) ([]rosFile, error) {
	list, err := s.files(ctx)
	if err != nil {
		return nil, err
	}
	var out []rosFile
	for _, f := range list {
		if f.typ == "package" || strings.HasSuffix(f.name, ".npk") {
			out = append(out, f)
		}
	}
	return out, nil
}

var npkVersion = regexp.MustCompile(`-(\d+\.\d+(?:\.\d+)?(?:(?:beta|rc)\d+)?)(?:-[a-z0-9]+)?\.npk$`)

// FirmwareVerify tells what is downloaded. RouterOS checks the packages itself while it installs them,
// so this cannot say more than that they are there.
func (s *session) FirmwareVerify(ctx context.Context) (driver.FirmwareImage, error) {
	pk, err := s.packageFiles(ctx)
	if err != nil {
		return driver.FirmwareImage{}, err
	}
	u, err := s.update(ctx)
	if err != nil {
		return driver.FirmwareImage{}, err
	}
	if len(pk) == 0 && !downloaded(u) {
		return driver.FirmwareImage{Message: "No downloaded packages on the router"}, nil
	}
	img := driver.FirmwareImage{Present: true, Valid: true, ForThisDevice: true, Signed: true,
		KeepSettings: true, SettingsKept: true, Unchecked: true, Version: u["latest-version"],
		Message: "RouterOS checks and installs the packages while it restarts"}
	for _, f := range pk {
		img.Size += f.size
		if m := npkVersion.FindStringSubmatch(f.name); m != nil && img.Version == "" {
			img.Version = m[1]
		}
	}
	installed := u["installed-version"]
	img.Newer = img.Version != "" && newerVersion(img.Version, installed)
	return img, nil
}

// FirmwareUpgrade restarts the router, which installs the downloaded packages. Settings always stay.
func (s *session) FirmwareUpgrade(ctx context.Context, _ bool) error {
	pk, err := s.packageFiles(ctx)
	if err != nil {
		return err
	}
	if len(pk) == 0 {
		u, err := s.update(ctx)
		if err != nil {
			return err
		}
		if !downloaded(u) {
			return &config.WriteError{Message: "Nothing to install: download the update first"}
		}
	}
	return s.Reboot(ctx)
}

func (s *session) FirmwareDiscard(ctx context.Context) error {
	pk, err := s.packageFiles(ctx)
	if err != nil {
		return err
	}
	for _, f := range pk {
		if err := s.removeFile(ctx, f); err != nil {
			return writeError(err)
		}
	}
	// Ready or still coming, the next restart would install what is not cancelled.
	if _, err = s.run(ctx, "/system/package/update/cancel"); err != nil && !missing(err) {
		return writeError(err)
	}
	return nil
}

// newerVersion: a is a later RouterOS than b ("7.16.2" > "7.16.1", "7.17" > "7.17rc3").
func newerVersion(a, b string) bool {
	pa, pb := versionParts(a), versionParts(b)
	for i := range max(len(pa), len(pb)) {
		var x, y int
		if i < len(pa) {
			x = pa[i]
		}
		if i < len(pb) {
			y = pb[i]
		}
		if x != y {
			return x > y
		}
	}
	return false
}

var versionRe = regexp.MustCompile(`^(\d+)\.(\d+)(?:\.(\d+))?(beta|rc)?(\d+)?`)

// versionParts: major, minor, patch, then 0 beta / 1 rc / 2 release, then the beta or rc number.
func versionParts(v string) []int {
	m := versionRe.FindStringSubmatch(strings.TrimSpace(v))
	if m == nil {
		return nil
	}
	n := func(s string) int { i, _ := strconv.Atoi(s); return i }
	stage := map[string]int{"beta": 0, "rc": 1, "": 2}[m[4]]
	return []int{n(m[1]), n(m[2]), n(m[3]), stage, n(m[5])}
}
