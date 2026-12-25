package model

// PackageState is where a package stands on the device.
type PackageState string

const (
	PackageAvailable  PackageState = "available"  // can be installed
	PackageInstalled  PackageState = "installed"  // installed, nothing newer
	PackageUpdate     PackageState = "update"     // installed, a newer version is on the server
	PackageInstalling PackageState = "installing" // waiting or being installed
	PackageUpdating   PackageState = "updating"
	PackageRemoving   PackageState = "removing"
	PackageFailed     PackageState = "failed"   // the last install or removal went wrong
	PackageDisabled   PackageState = "disabled" // installed but turned off (RouterOS)
)

// Busy: the device is still working on the package.
func (s PackageState) Busy() bool {
	return s == PackageInstalling || s == PackageUpdating || s == PackageRemoving
}

// Package is software the device can add or has added on top of its firmware.
type Package struct {
	ID             string       `json:"id"`   // what the device calls it in actions
	Name           string       `json:"name"` // readable name; the ID when there is none
	Description    string       `json:"description,omitempty"`
	State          PackageState `json:"state"`
	Installed      string       `json:"installed,omitempty"` // installed version
	Version        string       `json:"version,omitempty"`   // version on offer
	Size           int64        `json:"size,omitempty"`      // bytes to download
	InstalledSize  int64        `json:"installedSize,omitempty"`
	Depends        []string     `json:"depends,omitempty"`
	License        string       `json:"license,omitempty"`
	Reboot         bool         `json:"reboot,omitempty"`         // the device restarts after installing it
	NetworkRestart bool         `json:"networkRestart,omitempty"` // the network restarts after installing it
	Message        string       `json:"message,omitempty"`        // what the device said about the last action
	// Required: part of the system itself, it cannot be removed.
	Required bool `json:"required,omitempty"`
	// Pending is a change waiting for PackageActApply (RouterOS applies them on a restart):
	// install, remove, enable or disable.
	Pending PackageAction `json:"pending,omitempty"`
	// Staged: changes to it wait for PackageActApply; it can also be disabled and enabled.
	Staged bool `json:"staged,omitempty"`
}

// PackageAction is what can be done to a package.
type PackageAction string

const (
	PackageActInstall     PackageAction = "install"      // from the vendor's server
	PackageActUpdate      PackageAction = "update"       // from the vendor's server
	PackageActRemove      PackageAction = "remove"       //
	PackageActInstallFile PackageAction = "install-file" // the file uploaded before
	PackageActDiscard     PackageAction = "discard"      // drop uploaded files without installing
	PackageActEnable      PackageAction = "enable"       // turn an installed package back on
	PackageActDisable     PackageAction = "disable"      // keep it installed, turned off
	PackageActCancel      PackageAction = "cancel"       // drop the pending change of a package
	PackageActApply       PackageAction = "apply"        // carry out the pending changes (the device restarts)
)

func (a PackageAction) Valid() bool {
	switch a {
	case PackageActInstall, PackageActUpdate, PackageActRemove, PackageActInstallFile, PackageActDiscard,
		PackageActEnable, PackageActDisable, PackageActCancel, PackageActApply:
		return true
	}
	return false
}

// UploadedPackage is a package file the device took and checked; it is installed on request.
type UploadedPackage struct {
	ID             string `json:"id"`
	Name           string `json:"name"`
	Version        string `json:"version,omitempty"`
	Signed         bool   `json:"signed"` // signed by the vendor
	Reboot         bool   `json:"reboot,omitempty"`
	NetworkRestart bool   `json:"networkRestart,omitempty"`
	Problem        string `json:"problem,omitempty"` // the device refused the file
}
