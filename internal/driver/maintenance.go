package driver

import (
	"context"

	"nettoolbox/internal/model"
)

// File is a file a device gives (backup, troubleshoot pack) or takes (firmware image, backup to restore).
type File struct {
	Name        string
	ContentType string
	Data        []byte
}

// Backupper: configuration backups of the whole device.
type Backupper interface {
	// Backup makes a backup on the device and downloads it. A password encrypts it, when the device can.
	// File.Name is "backup" and the extension (backup.tar.gz); the core names the file.
	Backup(ctx context.Context, password string) (File, error)
}

// PlainBackupper: the device cannot put a password on its backups; the one given is not used.
type PlainBackupper interface {
	Backupper
	PlainBackup()
}

// Restorer: a backup file put back on the device, in two steps.
type Restorer interface {
	// RestoreUpload sends a backup to the device, which checks it; nothing changes until RestoreApply.
	RestoreUpload(ctx context.Context, f File, password string) (RestoreCheck, error)
	// RestoreApply applies the uploaded backup; the device restarts.
	RestoreApply(ctx context.Context, password string) (RestoreResult, error)
	RestoreCancel(ctx context.Context) error
}

type RestoreCheck struct {
	SHA256 string `json:"sha256,omitempty"`
	MD5    string `json:"md5,omitempty"`
}

type RestoreResult struct {
	// Address the device comes up at after the restart, when the backup changes it.
	Address string `json:"address,omitempty"`
}

// Firmware: install updates from the vendor's server or from a file.
type Firmware interface {
	FirmwareInfo(ctx context.Context, checkServer bool) (FirmwareInfo, error)
	// FirmwareFetch makes the device download the newest firmware from the vendor's server.
	FirmwareFetch(ctx context.Context) error
	FirmwareProgress(ctx context.Context) (FirmwareProgress, error)
	FirmwareCancel(ctx context.Context) error
	// FirmwareVerify checks the image on the device (after a fetch).
	FirmwareVerify(ctx context.Context) (FirmwareImage, error)
	// FirmwareUpgrade flashes the checked image; the device restarts.
	FirmwareUpgrade(ctx context.Context, keepSettings bool) error
	FirmwareDiscard(ctx context.Context) error
}

// FirmwareUploader: firmware from an image file.
type FirmwareUploader interface {
	// FirmwareUpload sends an image file; the device checks it.
	FirmwareUpload(ctx context.Context, f File) (FirmwareImage, error)
}

// ConfigExporter: the configuration as text the device itself writes (a RouterOS export), for keeping
// versions of it and telling what changed. Passwords and keys are left out.
type ConfigExporter interface {
	// ExportConfig gives the text and the extension of its file (".rsc").
	ExportConfig(ctx context.Context) (text, ext string, err error)
}

type FirmwareInfo struct {
	Installed  string `json:"installed"`
	Channel    string `json:"channel,omitempty"` // the vendor's release channel the device follows
	BuildDate  string `json:"buildDate,omitempty"`
	Kernel     string `json:"kernel,omitempty"`
	Latest     string `json:"latest,omitempty"` // on the vendor's server; "" = unknown
	LatestSize int64  `json:"latestSize,omitempty"`
	Stable     string `json:"stable,omitempty"`
	StableSize int64  `json:"stableSize,omitempty"`
	// UpdateAvailable: the server offers something other than what is installed.
	UpdateAvailable bool   `json:"updateAvailable"`
	ServerError     string `json:"serverError,omitempty"`
	// OneStep: nothing is downloaded beforehand, the upgrade does it all.
	OneStep bool   `json:"oneStep,omitempty"`
	Note    string `json:"note,omitempty"` // why there is nothing to do from here
}

type FirmwareProgress struct {
	State   string `json:"state"` // idle | running | done | failed
	Percent int    `json:"percent"`
	Text    string `json:"text,omitempty"`
}

type FirmwareImage struct {
	Present         bool `json:"present"`
	Valid           bool `json:"valid"`
	ForThisDevice   bool `json:"forThisDevice"`
	Signed          bool `json:"signed"`
	Newer           bool `json:"newer"`
	KeepSettings    bool `json:"keepSettings"` // the image can keep the current settings
	PasswordWarning bool `json:"passwordWarning"`
	// SettingsKept: an upgrade always keeps the settings, there is nothing to choose.
	SettingsKept bool `json:"settingsKept,omitempty"`
	// Unchecked: the device checks the image only while it installs it; Valid, ForThisDevice and
	// Signed are then assumed, and Message says so.
	Unchecked bool   `json:"unchecked,omitempty"`
	Version   string `json:"version,omitempty"`
	Size      int64  `json:"size,omitempty"`
	Message   string `json:"message,omitempty"`
}

// Installable: a real image for this hardware. A missing vendor signature is a warning, not a stop.
func (i FirmwareImage) Installable() bool { return i.Present && i.Valid && i.ForThisDevice }

// FileConfigurable: settings pages whose actions give files or whose forms take them.
type FileConfigurable interface {
	ConfigDownload(ctx context.Context, path string, data any) (File, error)
	ConfigUpload(ctx context.Context, path string, fields map[string]string, files map[string]File) (any, error)
}

// PackageManager: software added on top of the firmware, from the vendor's server or a file.
type PackageManager interface {
	// Packages lists what is installed and what can be; refresh first asks the vendor's server for news.
	Packages(ctx context.Context, refresh bool) ([]model.Package, error)
	// PackageAction installs, updates or removes a package. The device may go on working after it
	// returns: the package's state says when it is done.
	PackageAction(ctx context.Context, id string, a model.PackageAction) error
}

// PackageUploader: package files can be sent to the device (RutOS). The RouterOS API cannot write a
// binary file, so a MikroTik package file still goes through WinBox.
type PackageUploader interface {
	// PackageUpload sends a package file; nothing is installed until PackageActInstallFile.
	PackageUpload(ctx context.Context, f File) ([]model.UploadedPackage, error)
}
