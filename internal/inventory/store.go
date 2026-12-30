// Package inventory keeps the list of devices (devices.json in the data folder).
// Secret fields are stored sealed by package secrets and never leave the backend in clear.
package inventory

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"nettoolbox/internal/driver"
	"nettoolbox/internal/safefile"
	"nettoolbox/internal/secrets"
)

type Device struct {
	ID      string            `json:"id"`
	Name    string            `json:"name"`
	Driver  string            `json:"driver"`
	Host    string            `json:"host"`
	Site    string            `json:"site,omitempty"`
	Group   string            `json:"group,omitempty"` // within the site
	Tags    []string          `json:"tags,omitempty"`
	Note    string            `json:"note,omitempty"`
	Fields  map[string]string `json:"fields,omitempty"` // the administrator's own, by id
	Place   *Place            `json:"place,omitempty"`  // only when it does not stand where its site does
	Config  map[string]any    `json:"config,omitempty"`
	Secrets map[string]string `json:"secrets,omitempty"` // sealed
	// Parent is the controller this device is reached through, Ref its name there. Such a device has no
	// login of its own, and Host only says where it was when it was added.
	Parent    string    `json:"parent,omitempty"`
	Ref       string    `json:"ref,omitempty"`
	CreatedAt time.Time `json:"createdAt"`
	UpdatedAt time.Time `json:"updatedAt"`
}

// Public is a device as the API shows it: which secrets are set, not their values.
type Public struct {
	ID         string            `json:"id"`
	Name       string            `json:"name"`
	Driver     string            `json:"driver"`
	Host       string            `json:"host"`
	Site       string            `json:"site,omitempty"`
	Group      string            `json:"group,omitempty"`
	Tags       []string          `json:"tags,omitempty"`
	Note       string            `json:"note,omitempty"`
	Fields     map[string]string `json:"fields,omitempty"`
	Place      *Place            `json:"place,omitempty"`
	Config     map[string]any    `json:"config,omitempty"`
	SecretsSet []string          `json:"secretsSet"`
	Parent     string            `json:"parent,omitempty"`
	CreatedAt  time.Time         `json:"createdAt"`
	UpdatedAt  time.Time         `json:"updatedAt"`
}

func (d Device) Public() Public {
	p := Public{ID: d.ID, Name: d.Name, Driver: d.Driver, Host: d.Host, Site: d.Site, Group: d.Group, Tags: d.Tags, Note: d.Note,
		Fields: d.Fields, Place: d.Place, Config: d.Config, SecretsSet: []string{}, Parent: d.Parent, CreatedAt: d.CreatedAt, UpdatedAt: d.UpdatedAt}
	for k := range d.Secrets {
		p.SecretsSet = append(p.SecretsSet, k)
	}
	sort.Strings(p.SecretsSet)
	return p
}

// Input creates or changes a device. In an update, a secret, a field or a place that is absent keeps its value,
// and an empty value removes it.
type Input struct {
	Name    string            `json:"name"`
	Driver  string            `json:"driver"`
	Host    string            `json:"host"`
	Site    string            `json:"site"`
	Group   string            `json:"group"`
	Tags    []string          `json:"tags"`
	Note    string            `json:"note"`
	Fields  map[string]string `json:"fields"`
	Place   *string           `json:"place"` // "50.4501, 30.5234"
	Config  map[string]any    `json:"config"`
	Secrets map[string]string `json:"secrets"`
}

var ErrNotFound = errors.New("no such device")

type Store struct {
	mu      sync.RWMutex
	path    string
	box     *secrets.Box
	devices []Device
	fields  []Field
	places  map[string]Place // of the sites
}

func Open(dataDir string, box *secrets.Box) (*Store, error) {
	s := &Store{path: filepath.Join(dataDir, "devices.json"), box: box}
	b, err := os.ReadFile(s.path)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return s, nil
	case err != nil:
		return nil, err
	}
	var file struct {
		Devices []Device         `json:"devices"`
		Fields  []Field          `json:"fields"`
		Places  map[string]Place `json:"places"`
	}
	if err := json.Unmarshal(b, &file); err != nil {
		return nil, fmt.Errorf("%s: %w", s.path, err)
	}
	s.devices, s.fields, s.places = file.Devices, file.Fields, file.Places
	return s, nil
}

func (s *Store) List() []Device {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := slices.Clone(s.devices)
	sort.SliceStable(out, func(i, j int) bool { return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name) })
	return out
}

func (s *Store) Get(id string) (Device, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if i := s.index(id); i >= 0 {
		return s.devices[i], nil
	}
	return Device{}, ErrNotFound
}

func (s *Store) Create(in Input) (Device, error) {
	id, err := newID()
	if err != nil {
		return Device{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	d := Device{ID: id, CreatedAt: time.Now().UTC()}
	if err := s.apply(&d, in, true); err != nil {
		return Device{}, err
	}
	s.devices = append(s.devices, d)
	return d, s.save()
}

func (s *Store) Update(id string, in Input) (Device, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	i := s.index(id)
	if i < 0 {
		return Device{}, ErrNotFound
	}
	d := s.devices[i]
	d.Secrets = cloneMap(d.Secrets)
	if err := s.apply(&d, in, false); err != nil {
		return Device{}, err
	}
	s.devices[i] = d
	return d, s.save()
}

// Adopted is a device a controller manages, on its way into the list.
type Adopted struct {
	Ref  string
	Name string
	Host string
	Site string
	Tags []string
}

// Adopt adds devices of a controller. One that is in the list already is left as it is.
func (s *Store) Adopt(parent string, list []Adopted) ([]Device, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	i := s.index(parent)
	if i < 0 {
		return nil, ErrNotFound
	}
	ctl := s.devices[i]
	next := slices.Clone(s.devices)
	var out []Device
	for _, a := range list {
		if slices.ContainsFunc(next, func(d Device) bool { return d.Parent == parent && d.Ref == a.Ref }) {
			continue
		}
		id, err := newID()
		if err != nil {
			return nil, err
		}
		d := Device{ID: id, Parent: parent, Ref: a.Ref, CreatedAt: time.Now().UTC()}
		if err := s.apply(&d, Input{Name: a.Name, Driver: ctl.Driver, Host: a.Host, Site: a.Site, Tags: a.Tags}, true); err != nil {
			return nil, fmt.Errorf("%s: %w", a.Name, err)
		}
		next = append(next, d)
		out = append(out, d)
	}
	if len(out) == 0 {
		return nil, nil
	}
	return out, s.commit(next)
}

// Managed lists the devices added from a controller.
func (s *Store) Managed(parent string) []Device {
	s.mu.RLock()
	defer s.mu.RUnlock()
	var out []Device
	for _, d := range s.devices {
		if parent != "" && d.Parent == parent {
			out = append(out, d)
		}
	}
	return out
}

// Change is one device of a Batch: ID empty makes a new one.
type Change struct {
	ID    string
	Input Input
}

// Batch makes and changes many devices with one write of the file. A change that is not valid is left
// out and has its error at the same place in errs. dry: only check, keep nothing.
func (s *Store) Batch(changes []Change, dry bool) (out []Device, errs []error, err error) {
	return s.batch(changes, nil, dry)
}

// batch: at has for each change where the site of its device is, nil when that is not told.
func (s *Store) batch(changes []Change, at []*Place, dry bool) (out []Device, errs []error, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	next := slices.Clone(s.devices)
	places := maps.Clone(s.places)
	out, errs = make([]Device, len(changes)), make([]error, len(changes))
	done := 0
	for i, c := range changes {
		var d Device
		old := -1
		if c.ID != "" {
			if old = slices.IndexFunc(next, func(d Device) bool { return d.ID == c.ID }); old < 0 {
				errs[i] = ErrNotFound
				continue
			}
			d = next[old]
			d.Secrets = cloneMap(d.Secrets)
		} else {
			id, err := newID()
			if err != nil {
				return nil, nil, err
			}
			d = Device{ID: id, CreatedAt: time.Now().UTC()}
		}
		if errs[i] = s.apply(&d, c.Input, c.ID == ""); errs[i] != nil {
			continue
		}
		if old >= 0 {
			next[old] = d
		} else {
			next = append(next, d)
		}
		if at != nil && at[i] != nil {
			if places == nil {
				places = map[string]Place{}
			}
			places[d.Site] = *at[i]
		}
		out[i] = d
		done++
	}
	if dry || done == 0 {
		return out, errs, nil
	}
	return out, errs, s.commitAll(next, s.fields, places)
}

// Labels changes where many devices belong and what is written about them. Site and Group nil leave it as it is,
// "" clears it, and so it is with the values of the fields.
type Labels struct {
	IDs        []string          `json:"ids"`
	Site       *string           `json:"site"`
	Group      *string           `json:"group"`
	AddTags    []string          `json:"addTags"`
	RemoveTags []string          `json:"removeTags"`
	Fields     map[string]string `json:"fields"`
}

// Label applies l and returns the devices it names. UpdatedAt stays: it tells sessions to reconnect, and
// nothing about reaching the device changed.
func (s *Store) Label(l Labels) ([]Device, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	next := slices.Clone(s.devices)
	var out []Device
	for _, id := range l.IDs {
		i := s.index(id)
		if i < 0 {
			return nil, ErrNotFound
		}
		d := &next[i]
		if l.Site != nil {
			d.Site = strings.TrimSpace(*l.Site)
		}
		if l.Group != nil {
			d.Group = strings.TrimSpace(*l.Group)
		}
		if err := s.setFields(d, l.Fields); err != nil {
			return nil, err
		}
		d.Tags = cleanTags(append(slices.Clone(d.Tags), l.AddTags...))
		d.Tags = slices.DeleteFunc(d.Tags, func(t string) bool {
			return slices.ContainsFunc(l.RemoveTags, func(r string) bool { return strings.EqualFold(strings.TrimSpace(r), t) })
		})
		out = append(out, *d)
	}
	if len(out) == 0 {
		return nil, nil
	}
	return out, s.commit(next)
}

// cleanTags trims tags and drops empty and repeated ones ("Core" and "core" are the same tag).
func cleanTags(tags []string) []string {
	var out []string
	for _, t := range tags {
		t = strings.Join(strings.Fields(strings.ReplaceAll(t, ",", " ")), " ")
		if t != "" && !slices.ContainsFunc(out, func(o string) bool { return strings.EqualFold(o, t) }) {
			out = append(out, t)
		}
	}
	return out
}

// commit saves a new list and only then uses it: when the disk is full the old one stays.
func (s *Store) commit(next []Device) error { return s.commitAll(next, s.fields, s.places) }

func (s *Store) commitAll(devices []Device, fields []Field, places map[string]Place) error {
	oldDevices, oldFields, oldPlaces := s.devices, s.fields, s.places
	s.devices, s.fields, s.places = devices, fields, places
	if err := s.save(); err != nil {
		s.devices, s.fields, s.places = oldDevices, oldFields, oldPlaces
		return err
	}
	return nil
}

// Delete removes a device, and with a controller the devices added from it: without it nobody can ask
// them. It returns the ids of all that went.
func (s *Store) Delete(id string) ([]string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.index(id) < 0 {
		return nil, ErrNotFound
	}
	gone := []string{id}
	next := make([]Device, 0, len(s.devices))
	for _, d := range s.devices {
		switch {
		case d.ID == id:
		case d.Parent == id:
			gone = append(gone, d.ID)
		default:
			next = append(next, d)
		}
	}
	return gone, s.commit(next)
}

// Target decrypts what a driver needs to reach the device.
func (s *Store) Target(d Device) (driver.Target, error) {
	t := driver.Target{Host: d.Host, Config: d.Config, Secrets: map[string]string{}}
	for k, sealed := range d.Secrets {
		v, err := s.box.Unseal(sealed, d.ID+"/"+k)
		if err != nil {
			return t, fmt.Errorf("%s: %w", k, err)
		}
		t.Secrets[k] = v
	}
	return t, nil
}

// TargetFromInput is used to test a connection before the device is saved.
func TargetFromInput(in Input) driver.Target {
	return driver.Target{Host: strings.TrimSpace(in.Host), Config: in.Config, Secrets: in.Secrets}
}

func (s *Store) apply(d *Device, in Input, create bool) error {
	drv, ok := driver.Get(in.Driver)
	if !ok {
		return fmt.Errorf("unknown driver %q", in.Driver)
	}
	if !create && in.Driver != d.Driver {
		return errors.New("the driver of a device cannot be changed")
	}
	info := drv.Info()
	d.Name = strings.TrimSpace(in.Name)
	d.Driver = in.Driver
	d.Host = strings.TrimSpace(in.Host)
	d.Site = strings.TrimSpace(in.Site)
	d.Group = strings.TrimSpace(in.Group)
	d.Tags = cleanTags(in.Tags)
	d.Note = in.Note
	if err := s.setFields(d, in.Fields); err != nil {
		return err
	}
	if in.Place != nil {
		p, err := ParsePlace(*in.Place)
		if err != nil {
			return err
		}
		d.Place = p
	}
	if d.Host == "" {
		return errors.New("address is required")
	}
	if d.Name == "" {
		d.Name = d.Host
	}

	if d.Parent != "" { // the login is the controller's
		d.Config, d.Secrets = nil, nil
		d.UpdatedAt = time.Now().UTC()
		return nil
	}

	cfg := map[string]any{}
	for _, f := range info.Fields {
		if f.Secret {
			continue
		}
		if v, ok := in.Config[f.Key]; ok {
			cfg[f.Key] = v
		} else if f.Default != nil {
			cfg[f.Key] = f.Default
		}
		if f.Required && isEmpty(cfg[f.Key]) && f.Applies(cfg) {
			return fmt.Errorf("%s is required", f.Label)
		}
		if v, _ := cfg[f.Key].(string); len(f.Options) > 0 && !slices.Contains(f.Options, v) {
			return fmt.Errorf("%s: choose one of %s", f.Label, strings.Join(f.Options, ", "))
		}
	}
	chosen := maps.Clone(cfg)
	for _, f := range info.Fields {
		if !f.Applies(chosen) {
			delete(cfg, f.Key)
		}
	}
	d.Config = cfg

	if d.Secrets == nil {
		d.Secrets = map[string]string{}
	}
	for _, f := range info.Fields {
		if !f.Secret {
			continue
		}
		v, given := in.Secrets[f.Key]
		switch {
		case given && v == "":
			delete(d.Secrets, f.Key)
		case given:
			sealed, err := s.box.Seal(v, d.ID+"/"+f.Key)
			if err != nil {
				return err
			}
			d.Secrets[f.Key] = sealed
		}
		if f.Required && d.Secrets[f.Key] == "" && f.Applies(chosen) {
			return fmt.Errorf("%s is required", f.Label)
		}
	}
	d.UpdatedAt = time.Now().UTC()
	return nil
}

func (s *Store) index(id string) int {
	return slices.IndexFunc(s.devices, func(d Device) bool { return d.ID == id })
}

// save writes atomically: a crash never leaves a half-written device list.
func (s *Store) save() error {
	b, err := json.MarshalIndent(struct {
		Devices []Device         `json:"devices"`
		Fields  []Field          `json:"fields,omitempty"`
		Places  map[string]Place `json:"places,omitempty"`
	}{s.devices, s.fields, s.places}, "", "  ")
	if err != nil {
		return err
	}
	tmp := s.path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return safefile.Rename(tmp, s.path)
}

func newID() (string, error) {
	b := make([]byte, 8)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

func isEmpty(v any) bool {
	s, ok := v.(string)
	return v == nil || (ok && strings.TrimSpace(s) == "")
}

func cloneMap(m map[string]string) map[string]string {
	out := make(map[string]string, len(m))
	for k, v := range m {
		out[k] = v
	}
	return out
}
