package unifi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"nettoolbox/internal/config"
	"nettoolbox/internal/driver"
	"nettoolbox/internal/model"
)

// What can be done through the controller: power of ports, blinking, clients, firmware and backups.

var (
	_ driver.PoEController    = (*managed)(nil)
	_ driver.Locator          = (*managed)(nil)
	_ driver.ClientController = (*managed)(nil)
	_ driver.Firmware         = (*managed)(nil)
	_ driver.LogReader        = (*managed)(nil)

	_ driver.ClientCounter    = (*controller)(nil)
	_ driver.ClientController = (*controller)(nil)
	_ driver.PlainBackupper   = (*controller)(nil)
	_ driver.LogReader        = (*controller)(nil)
)

func refuse(format string, a ...any) error {
	return &config.WriteError{Message: fmt.Sprintf(format, a...)}
}

func (m *managed) command(ctx context.Context, body map[string]any) error {
	body["mac"] = m.mac
	err := m.ctl.command(ctx, m.site, body)
	m.ctl.siteDevices(m.site).Drop()
	return err
}

// reachable gives the device as the controller sees it this moment, if a command can get to it.
func (m *managed) reachable(ctx context.Context) (*device, error) {
	m.ctl.siteDevices(m.site).Drop()
	d, err := m.device(ctx)
	if err != nil {
		return nil, err
	}
	return d, d.check(time.Now())
}

func (m *managed) Locate(ctx context.Context, on bool) error {
	if _, err := m.reachable(ctx); err != nil {
		return err
	}
	cmd := "unset-locate"
	if on {
		cmd = "set-locate"
	}
	return m.command(ctx, map[string]any{"cmd": cmd})
}

// Ports

type override = map[string]json.RawMessage

// overrides: ok is false when the controller did not send a list. Writing would then wipe what is set.
func (d *device) overrides() (l []override, ok bool) {
	if len(d.Overrides) == 0 || json.Unmarshal(d.Overrides, &l) != nil || l == nil {
		return nil, false
	}
	return l, true
}

// poeMode is what is set for the port; the port itself follows a few seconds later.
func (d *device) poeMode(p port) string {
	l, ok := d.overrides()
	if !ok || !p.Idx.OK {
		return ""
	}
	for _, o := range l {
		if overrideFor(o, int(p.Idx.V)) {
			var mode text
			if json.Unmarshal(o["poe_mode"], &mode) == nil && mode != "" {
				return string(mode)
			}
		}
	}
	return string(p.Mode)
}

func (d *device) id() string {
	if d.ID != "" {
		return string(d.ID)
	}
	return string(d.ID2)
}

func overrideFor(o override, idx int) bool {
	var n num
	_ = json.Unmarshal(o["port_idx"], &n)
	return n.OK && int(n.V) == idx
}

func (m *managed) poePort(ctx context.Context, id string) (*device, port, error) {
	d, err := m.reachable(ctx)
	if err != nil {
		return nil, port{}, err
	}
	for _, p := range d.Ports {
		if p.id() == id && p.Idx.OK {
			if !p.HasPoE {
				return nil, p, refuse("%s has no PoE", id)
			}
			return d, p, nil
		}
	}
	return nil, port{}, refuse("There is no %s on this device", id)
}

func (m *managed) PoESet(ctx context.Context, id string, on bool) error {
	m.ctl.writing.Lock()
	defer m.ctl.writing.Unlock()
	d, p, err := m.poePort(ctx, id)
	if err != nil {
		return err
	}
	if mode := d.poeMode(p); mode != "" && (mode != "off") == on {
		return nil // it may be passive 24 V: leave it as it is
	}
	l, ok := d.overrides()
	devID := d.id()
	if !ok || devID == "" {
		return refuse("The controller does not tell how the ports are set. Change this one on its own pages")
	}
	mode := json.RawMessage(`"off"`)
	if on {
		mode = json.RawMessage(`"auto"`)
	}
	found := false
	for _, o := range l {
		if overrideFor(o, int(p.Idx.V)) {
			o["poe_mode"], found = mode, true
		}
	}
	if !found {
		o := override{"port_idx": json.RawMessage(strconv.Itoa(int(p.Idx.V))), "poe_mode": mode}
		if p.Conf != "" { // the profile it has now
			o["portconf_id"], _ = json.Marshal(string(p.Conf))
		}
		l = append(l, o)
	}
	err = m.ctl.c.call(ctx, http.MethodPut, siteAPI(m.site, "rest/device/"+url.PathEscape(devID)), map[string]any{"port_overrides": l}, nil)
	m.ctl.siteDevices(m.site).Drop()
	return err
}

func (m *managed) PoECycle(ctx context.Context, id string) error {
	_, p, err := m.poePort(ctx, id)
	if err != nil {
		return err
	}
	if !p.PoEOn || p.PoE.V <= 0 {
		return refuse("%s gives no power now, so there is nothing to restart", id)
	}
	return m.command(ctx, map[string]any{"cmd": "power-cycle", "port_idx": int(p.Idx.V)})
}

// Clients

func (st station) client(state model.ClientState) model.Client {
	c := model.Client{Name: string(st.Name), IP: string(st.IP), MAC: mac(st.MAC), Vendor: string(st.OUI), State: state}
	if c.Name == "" {
		c.Name = string(st.Hostname)
	}
	return c
}

func (s *controller) blockedAt(site string) *cached[[]station] {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.refused == nil {
		s.refused = map[string]*cached[[]station]{}
	}
	if s.refused[site] == nil {
		s.refused[site] = &cached[[]station]{}
	}
	return s.refused[site]
}

func (s *controller) blocked(ctx context.Context, site string) ([]station, error) {
	return s.blockedAt(site).Get(ctx, time.Minute, func(ctx context.Context) ([]station, error) {
		var all list[station] // everybody the controller has ever seen
		if err := s.c.get(ctx, siteAPI(site, "rest/user"), &all); err != nil {
			return nil, err
		}
		out := []station{}
		for _, st := range all {
			if st.Blocked && st.MAC != "" {
				out = append(out, st)
			}
		}
		return out, nil
	})
}

// withBlocked adds the clients kept off the network, so that they can be let back. on: only those that were
// on this device.
func (s *controller) withBlocked(ctx context.Context, site, on string, l []model.Client) []model.Client {
	off, err := s.blocked(ctx, site)
	if err != nil { // an account that may not see them still sees the others
		return l
	}
	at := map[string]int{}
	for i, c := range l {
		at[c.MAC] = i
	}
	for _, st := range off {
		if i, ok := at[mac(st.MAC)]; ok { // just blocked, on its way out
			l[i].State = model.ClientBlocked
			continue
		}
		if on != "" && mac(st.LastOn) != on {
			continue
		}
		c := st.client(model.ClientBlocked)
		if c.IP == "" {
			c.IP = string(st.LastIP)
		}
		c.Sources = []string{}
		l = append(l, c)
	}
	sortClients(l)
	return l
}

func (s *controller) clientCommand(ctx context.Context, site, cmd, mac string) error {
	err := s.c.call(ctx, http.MethodPost, siteAPI(site, "cmd/stamgr"), map[string]any{"cmd": cmd, "mac": mac}, nil)
	s.blockedAt(site).Drop()
	return err
}

func blockCommand(block bool) string {
	if block {
		return "block-sta"
	}
	return "unblock-sta"
}

func (m *managed) ClientBlock(ctx context.Context, mac string, block bool) error {
	return m.ctl.clientCommand(ctx, m.site, blockCommand(block), mac)
}

func (m *managed) ClientReconnect(ctx context.Context, mac string) error {
	return m.ctl.clientCommand(ctx, m.site, "kick-sta", mac)
}

func (s *controller) ClientBlock(ctx context.Context, mac string, block bool) error {
	return s.whereClientIs(ctx, mac, blockCommand(block))
}

func (s *controller) ClientReconnect(ctx context.Context, mac string) error {
	return s.whereClientIs(ctx, mac, "kick-sta")
}

func (s *controller) whereClientIs(ctx context.Context, addr, cmd string) error {
	sites, err := s.allSites(ctx)
	if err != nil {
		return err
	}
	if len(sites) == 1 {
		return s.clientCommand(ctx, string(sites[0].Name), cmd, addr)
	}
	lists, err := each(ctx, sites, func(ctx context.Context, st site) ([]station, error) {
		if cmd == "unblock-sta" {
			return s.blocked(ctx, string(st.Name))
		}
		return s.stations(ctx, string(st.Name))
	})
	if err != nil {
		return err
	}
	done := false
	for i, l := range lists {
		for _, st := range l {
			if mac(st.MAC) == addr {
				if err := s.clientCommand(ctx, string(sites[i].Name), cmd, addr); err != nil {
					return err
				}
				done = true
				break
			}
		}
	}
	if !done {
		return refuse("This client is not connected any more")
	}
	return nil
}

// Firmware. The controller tells the device where to get it, and the device does the rest.

func (m *managed) FirmwareInfo(ctx context.Context, checkServer bool) (driver.FirmwareInfo, error) {
	if checkServer {
		m.ctl.askForFirmware(ctx, m.site)
	}
	d, err := m.device(ctx)
	if err != nil {
		return driver.FirmwareInfo{}, err
	}
	i := driver.FirmwareInfo{Installed: string(d.Version), Kernel: string(d.Kernel), OneStep: true}
	switch {
	case isConsole(d):
		i.Note = "This is the console itself. UniFi OS on it is updated on its own pages, under Settings, Control Plane."
	case bool(d.CanNew) && d.NewFW != "" && d.NewFW != d.Version:
		i.Latest, i.UpdateAvailable = string(d.NewFW), true
	default:
		i.Latest = i.Installed
	}
	return i, nil
}

// isConsole: the gateway UniFi Network itself runs on.
func isConsole(d *device) bool { return d.Type == "udm" }

// askForFirmware makes the controller look for news now, not only once a day. It may not know this request
// (Ubiquiti changes them); then its last answer has to do.
func (s *controller) askForFirmware(ctx context.Context, site string) {
	s.mu.Lock()
	due := time.Since(s.asked) > 10*time.Minute
	if due {
		s.asked = time.Now()
	}
	s.mu.Unlock()
	if due {
		_ = s.c.call(ctx, http.MethodPost, siteAPI(site, "cmd/productinfo"), map[string]any{"cmd": "check-firmware-update"}, nil)
		s.siteDevices(site).Drop()
	}
}

func (m *managed) FirmwareFetch(context.Context) error { return nil } // OneStep

func (m *managed) FirmwareProgress(context.Context) (driver.FirmwareProgress, error) {
	return driver.FirmwareProgress{State: "done", Percent: 100}, nil
}

func (m *managed) FirmwareCancel(context.Context) error  { return nil }
func (m *managed) FirmwareDiscard(context.Context) error { return nil }

func (m *managed) FirmwareVerify(ctx context.Context) (driver.FirmwareImage, error) {
	i, err := m.FirmwareInfo(ctx, false)
	if err != nil || !i.UpdateAvailable {
		return driver.FirmwareImage{Message: "The controller offers no update"}, err
	}
	return driver.FirmwareImage{Present: true, Valid: true, ForThisDevice: true, Signed: true, Newer: true, KeepSettings: true, SettingsKept: true,
		Unchecked: true, Version: i.Latest, Message: "The device downloads the firmware, checks and installs it by itself"}, nil
}

func (m *managed) FirmwareUpgrade(ctx context.Context, _ bool) error {
	d, err := m.reachable(ctx)
	if err != nil {
		return err
	}
	if isConsole(d) || !bool(d.CanNew) {
		return refuse("The controller offers no update for this device")
	}
	return m.command(ctx, map[string]any{"cmd": "upgrade"})
}

// Backups

func (s *controller) PlainBackup() {}

// Backup is the settings of UniFi Network with all its sites, without the statistics.
func (s *controller) Backup(ctx context.Context, _ string) (driver.File, error) {
	ctx = patient(ctx)
	sites, err := s.allSites(ctx)
	if err != nil {
		return driver.File{}, err
	}
	at := string(sites[0].Name)
	for _, st := range sites {
		if st.Name == "default" {
			at = "default"
		}
	}
	var made list[struct {
		URL text `json:"url"`
	}]
	if err := s.c.call(ctx, http.MethodPost, siteAPI(at, "cmd/backup"), map[string]any{"cmd": "backup", "days": 0}, &made); err != nil {
		return driver.File{}, err
	}
	if len(made) == 0 || made[0].URL == "" {
		return driver.File{}, errors.New("the controller made no backup")
	}
	// Only a file of this controller: the request carries the login.
	u, err := url.Parse(string(made[0].URL))
	if err != nil {
		return driver.File{}, errors.New("the controller gives an address of the backup that cannot be read")
	}
	path := strings.TrimPrefix(u.EscapedPath(), "/proxy/network")
	if !strings.HasPrefix(path, "/dl/") || strings.Contains(u.Path, "..") {
		return driver.File{}, errors.New("the controller gives an address of the backup that cannot be right")
	}
	status, data, err := s.c.raw(ctx, http.MethodGet, path, nil)
	if err != nil {
		return driver.File{}, err
	}
	if status != http.StatusOK {
		return driver.File{}, &apiError{Status: status}
	}
	if head := bytes.TrimSpace(data[:min(len(data), 64)]); len(head) == 0 || head[0] == '<' || head[0] == '{' {
		return driver.File{}, errors.New("the controller sent a page instead of the backup")
	}
	return driver.File{Name: "backup.unf", Data: data}, nil
}
