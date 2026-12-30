// Package driver is the contract between the core and vendor drivers.
//
// A Driver opens Sessions to devices. Every Session reports Facts and Health; everything else is an
// optional interface (InterfaceLister, ModemLister, Rebooter, ...). The capabilities a device offers
// are worked out from the interfaces its session implements, so the UI shows only what exists.
package driver

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"
	"sync"

	"nettoolbox/internal/config"
	"nettoolbox/internal/model"
)

// Field describes one setting of a device for this driver. The "Add device" form is built from it.
type Field struct {
	Key      string   `json:"key"`
	Label    string   `json:"label"`
	Type     string   `json:"type"` // text | password | number | bool | select
	Default  any      `json:"default,omitempty"`
	Required bool     `json:"required,omitempty"`
	Secret   bool     `json:"secret,omitempty"` // stored encrypted, never sent back to the UI
	Help     string   `json:"help,omitempty"`
	Options  []string `json:"options,omitempty"`
	// When: the field is there only while each of these other fields has one of the values.
	When map[string][]string `json:"when,omitempty"`
}

// Applies says whether the field is there with this configuration.
func (f Field) Applies(cfg map[string]any) bool {
	for k, values := range f.When {
		if v, _ := cfg[k].(string); !slices.Contains(values, v) {
			return false
		}
	}
	return true
}

type Info struct {
	ID     string `json:"id"`     // "rutos"
	Vendor string `json:"vendor"` // "Teltonika"
	Name   string `json:"name"`   // "RutOS (RUT, RUTX, TRB ...)"
	Port   int    `json:"port"`   // default management port, shown as a hint
	// Reach ends "check that this computer can reach ..." when a device does not answer.
	Reach  string  `json:"reach,omitempty"`
	Fields []Field `json:"fields"`
	// Restore says how a backup is put back, when that cannot be done from here.
	Restore string `json:"restore,omitempty"`
	// Undo: the devices can take a change back that has cut them off (Undoer).
	Undo bool `json:"undo,omitempty"`
	// Controller: a device of this driver knows other devices, which are added from it (ControllerSession).
	Controller bool `json:"controller,omitempty"`
	// Generic: for devices that no other driver knows; it comes last in lists.
	Generic bool `json:"generic,omitempty"`
}

// Target is everything needed to reach one device.
type Target struct {
	Host    string            // "192.168.1.1" or "host:port"
	Config  map[string]any    // non-secret fields
	Secrets map[string]string // decrypted secret fields
}

func (t Target) String(key string) string {
	if v, ok := t.Config[key].(string); ok {
		return v
	}
	return ""
}

func (t Target) Bool(key string, def bool) bool {
	if v, ok := t.Config[key].(bool); ok {
		return v
	}
	return def
}

type Driver interface {
	Info() Info
	Open(t Target) (Session, error)
}

type Session interface {
	Facts(ctx context.Context) (model.Facts, error)
	Health(ctx context.Context) (model.Health, error)
	Close()
}

type InterfaceLister interface {
	Interfaces(ctx context.Context) ([]model.Interface, error)
}

type ModemLister interface {
	Modems(ctx context.Context) ([]model.Modem, error)
}

// RadioLister: a Wi-Fi access point.
type RadioLister interface {
	Radios(ctx context.Context) ([]model.Radio, error)
}

// ClientCounter: how many clients are connected, when that costs nothing to know.
type ClientCounter interface {
	ClientCount(ctx context.Context) (int, error)
}

type Rebooter interface {
	Reboot(ctx context.Context) error
}

// Configurable devices publish their settings as a menu of generated pages (package config).
// Read and Write take paths from config.Section (with params filled in). Where ItemMethods has "MOVE", an
// entry can be put right before another one: Write "MOVE" with {"before": id}.
type Configurable interface {
	ConfigTree(ctx context.Context) (*config.Tree, error)
	ConfigPage(ctx context.Context, menu []string) (*config.Page, error)
	ConfigRead(ctx context.Context, path string, allOptions bool) (any, error)
	ConfigWrite(ctx context.Context, method, path string, body any) (any, error)
}

// Lacking: this very device has not all that others of its kind have.
type Lacking interface {
	Lacks(ctx context.Context) []string // capabilities
}

// Capabilities a session offers, from the optional interfaces it implements.
func Caps(s Session) []string {
	caps := []string{"overview"}
	if _, ok := s.(InterfaceLister); ok {
		caps = append(caps, "interfaces")
	}
	if _, ok := s.(ControllerSession); ok {
		caps = append(caps, "managed")
	}
	if _, ok := s.(ModemLister); ok {
		caps = append(caps, "mobile")
	}
	if _, ok := s.(ClientLister); ok {
		caps = append(caps, "clients")
	}
	if _, ok := s.(ClientScanner); ok {
		caps = append(caps, "scan")
	}
	if _, ok := s.(Waker); ok {
		caps = append(caps, "wake")
	}
	if _, ok := s.(ClientController); ok {
		caps = append(caps, "clients-control")
	}
	if _, ok := s.(PoEController); ok {
		caps = append(caps, "poe")
	}
	if _, ok := s.(Locator); ok {
		caps = append(caps, "locate")
	}
	if _, ok := s.(NeighborLister); ok {
		caps = append(caps, "neighbors")
	}
	if _, ok := s.(AccessReader); ok {
		caps = append(caps, "access")
	}
	if _, ok := s.(Messenger); ok {
		caps = append(caps, "messages")
	}
	if _, ok := s.(LogReader); ok {
		caps = append(caps, "log")
	}
	if _, ok := s.(UsageReader); ok {
		caps = append(caps, "usage")
	}
	if _, ok := s.(Diagnoser); ok {
		caps = append(caps, "diagnostics")
	}
	if _, ok := s.(SpeedTester); ok {
		caps = append(caps, "speedtest")
	}
	if _, ok := s.(Configurable); ok {
		caps = append(caps, "settings")
	}
	if _, ok := s.(ConfigExporter); ok {
		caps = append(caps, "export")
	}
	if _, ok := s.(Backupper); ok {
		caps = append(caps, "backup")
	}
	if _, ok := s.(PlainBackupper); ok {
		caps = append(caps, "backup-plain")
	}
	if _, ok := s.(Restorer); ok {
		caps = append(caps, "restore")
	}
	if _, ok := s.(Firmware); ok {
		caps = append(caps, "firmware")
	}
	if _, ok := s.(FirmwareUploader); ok {
		caps = append(caps, "firmware-file")
	}
	if _, ok := s.(PackageManager); ok {
		caps = append(caps, "packages")
	}
	if _, ok := s.(PackageUploader); ok {
		caps = append(caps, "packages-file")
	}
	if _, ok := s.(Shell); ok {
		caps = append(caps, "terminal")
	}
	if _, ok := s.(Rebooter); ok {
		caps = append(caps, "reboot")
	}
	if _, ok := s.(Undoer); ok {
		caps = append(caps, "undo")
	}
	return caps
}

// Errors drivers return so the core can tell the states apart.
var (
	ErrUnreachable = errors.New("not answering")
	ErrAuth        = errors.New("login refused")
	ErrUnsupported = errors.New("not supported by this device")
	// ErrNoController: the controller that knows the device cannot be asked.
	ErrNoController = errors.New("its controller cannot be asked")
)

// Describe turns an error into a sentence for the UI ("Login refused: Unauthorized access").
func Describe(err error) string {
	s := err.Error()
	if errors.Is(err, ErrNoController) { // "not answering" is said of the controller already
		s = strings.Replace(s, ErrUnreachable.Error()+": ", "", 1)
	}
	if s == "" {
		return s
	}
	r := []rune(s)
	return strings.ToUpper(string(r[0])) + string(r[1:])
}

// Classify maps a poll error to a device state.
func Classify(err error) model.State {
	switch {
	case err == nil:
		return model.StateOnline
	case errors.Is(err, ErrNoController): // before the others: it wraps the reason
		return model.StateNoController
	case errors.Is(err, ErrUnreachable):
		return model.StateOffline
	case errors.Is(err, ErrAuth):
		return model.StateAuthFailed
	default:
		return model.StateError
	}
}

// Registry of built-in drivers. Nothing is loaded from user input.
var (
	mu       sync.RWMutex
	registry = map[string]Driver{}
)

func Register(d Driver) {
	mu.Lock()
	defer mu.Unlock()
	id := d.Info().ID
	if _, dup := registry[id]; dup {
		panic(fmt.Sprintf("driver %q registered twice", id))
	}
	registry[id] = d
}

func Get(id string) (Driver, bool) {
	mu.RLock()
	defer mu.RUnlock()
	d, ok := registry[id]
	return d, ok
}

func All() []Info {
	mu.RLock()
	defer mu.RUnlock()
	out := make([]Info, 0, len(registry))
	for _, d := range registry {
		out = append(out, d.Info())
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Generic != out[j].Generic {
			return out[j].Generic
		}
		return out[i].Vendor+out[i].ID < out[j].Vendor+out[j].ID
	})
	return out
}
