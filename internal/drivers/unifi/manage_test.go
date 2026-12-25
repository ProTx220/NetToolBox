package unifi

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"nettoolbox/internal/config"
	"nettoolbox/internal/driver"
	"nettoolbox/internal/drivers/unifi/unifitest"
	"nettoolbox/internal/model"
)

func refused(err error) bool {
	var we *config.WriteError
	return errors.As(err, &we)
}

func portOf(t *testing.T, s driver.Session, id string) model.Interface {
	t.Helper()
	l, err := s.(driver.InterfaceLister).Interfaces(bg)
	if err != nil {
		t.Fatal(err)
	}
	for _, i := range l {
		if i.ID == id {
			return i
		}
	}
	t.Fatal("no " + id)
	return model.Interface{}
}

func TestPoE(t *testing.T) {
	srv := &unifitest.Server{Report: time.Second, Away: time.Second}
	c := console(t, srv)
	core := one(t, c, "default/"+unifitest.Core)
	hall := one(t, c, "default/"+unifitest.HallAP)
	poe := core.(driver.PoEController)

	if p := portOf(t, core, "Port 1"); p.PoEMode != "auto" {
		t.Fatalf("%+v", p)
	}
	if p := portOf(t, hall, "eth0"); p.PoEMode != "" {
		t.Errorf("an access point feeds nobody: %+v", p)
	}
	if err := poe.PoESet(bg, "Port 1", false); err != nil {
		t.Fatal(err)
	}
	if p := portOf(t, core, "Port 1"); p.PoEMode != "off" || *p.PoEWatts != 0 {
		t.Errorf("%+v", p)
	}
	if _, err := hall.Health(bg); driver.Classify(err) != model.StateOffline {
		t.Errorf("the access point on the port: %v", err)
	}
	// What was set on the controller by hand is still there, unknown fields and all; the new one keeps its profile.
	l := srv.Overrides(unifitest.Core)
	if len(l) != 2 || l[0]["stormctrl_bcast_rate"] != 100.0 || l[0]["name"] != "Camera yard" || l[0]["poe_mode"] != "auto" || l[1]["portconf_id"] != "conf-all" || l[1]["port_idx"] != 1.0 {
		t.Errorf("%v", l)
	}
	if err := poe.PoESet(bg, "Port 7", false); err != nil {
		t.Error(err)
	}
	if l = srv.Overrides(unifitest.Core); len(l) != 2 || l[0]["poe_mode"] != "off" || l[0]["portconf_id"] != "conf-cams" || l[0]["stp_port_mode"] != false {
		t.Errorf("%v", l)
	}
	if err := poe.PoECycle(bg, "Port 1"); !refused(err) {
		t.Errorf("restarted a port without power: %v", err)
	}
	if err := poe.PoESet(bg, "Port 1", true); err != nil {
		t.Error(err)
	}
	n := len(srv.Commands)
	if err := poe.PoESet(bg, "Port 1", true); err != nil || len(srv.Commands) != n {
		t.Errorf("%v, %v", err, srv.Commands)
	}
	if err := poe.PoECycle(bg, "Port 2"); err != nil || srv.Commands[len(srv.Commands)-1] != "power-cycle "+unifitest.Core {
		t.Errorf("%v, %v", err, srv.Commands)
	}
	if err := poe.PoESet(bg, "Port 99", true); !refused(err) {
		t.Error(err)
	}
	gw := one(t, c, "default/"+unifitest.Gateway).(driver.PoEController)
	if err := gw.PoESet(bg, "Port 1", false); !refused(err) {
		t.Error(err)
	}
}

// Without the list of port settings nothing is written: it would wipe them.
func TestPoENeedsTheList(t *testing.T) {
	for _, raw := range []string{``, `null`, `{}`, `"x"`, `[1]`} {
		if _, ok := (&device{Overrides: []byte(raw)}).overrides(); ok {
			t.Errorf("%q counts as a list", raw)
		}
	}
	if l, ok := (&device{Overrides: []byte(`[]`)}).overrides(); !ok || len(l) != 0 {
		t.Error("an empty list is one")
	}
}

func TestLocate(t *testing.T) {
	c := console(t, &unifitest.Server{})
	hall := one(t, c, "default/"+unifitest.HallAP)
	for _, on := range []bool{true, false} {
		if err := hall.(driver.Locator).Locate(bg, on); err != nil {
			t.Fatal(err)
		}
		if f, _ := hall.Facts(bg); f.Locating == nil || *f.Locating != on {
			t.Errorf("%+v", f)
		}
	}
}

func TestBlockClients(t *testing.T) {
	const phone, scanner = "a4:83:e7:10:00:00", "a4:83:e7:20:00:01"
	srv := &unifitest.Server{}
	c := console(t, srv)
	hall, gw := one(t, c, "default/"+unifitest.HallAP), one(t, c, "default/"+unifitest.Gateway)
	state := func(s driver.Session, mac string) string {
		l, err := s.(driver.ClientLister).Clients(bg)
		if err != nil {
			t.Fatal(err)
		}
		i := slices.IndexFunc(l, func(c model.Client) bool { return c.MAC == mac })
		if i < 0 {
			return ""
		}
		return string(l[i].State) + " " + l[i].Name + " " + l[i].IP
	}
	before, _ := c.(driver.ClientCounter).ClientCount(bg)
	if err := hall.(driver.ClientController).ClientBlock(bg, phone, true); err != nil {
		t.Fatal(err)
	}
	for _, s := range []driver.Session{c, gw, hall} {
		if got := state(s, phone); got != "blocked Anna's phone 10.10.1.10" {
			t.Errorf("%q", got)
		}
	}
	if got := state(one(t, c, "default/"+unifitest.Core), phone); got != "" {
		t.Errorf("at the switch: %q", got)
	}
	if n, _ := c.(driver.ClientCounter).ClientCount(bg); n != before-1 {
		t.Errorf("%d clients of %d", n, before)
	}
	ctl := c.(driver.ClientController)
	if err := ctl.ClientBlock(bg, phone, false); err != nil || state(c, phone) != "online Anna's phone 10.10.1.10" {
		t.Errorf("%v, %q", err, state(c, phone))
	}
	// Through the controller: at the site where the client is.
	if err := ctl.ClientBlock(bg, scanner, true); err != nil || !strings.HasPrefix(state(c, scanner), "blocked") {
		t.Errorf("%v, %q", err, state(c, scanner))
	}
	if got := state(gw, scanner); got != "" {
		t.Errorf("the office gateway shows a client of the warehouse: %q", got)
	}
	if err := ctl.ClientReconnect(bg, phone); err != nil || srv.Commands[len(srv.Commands)-1] != "kick-sta "+phone {
		t.Errorf("%v, %v", err, srv.Commands)
	}
	if err := ctl.ClientReconnect(bg, "00:00:00:00:00:01"); !refused(err) {
		t.Error(err)
	}
}

func TestFirmware(t *testing.T) {
	srv := &unifitest.Server{Report: time.Second, Away: 1500 * time.Millisecond}
	c := console(t, srv)
	hall := one(t, c, "default/"+unifitest.HallAP).(driver.Firmware)
	i, err := hall.FirmwareInfo(bg, true)
	if err != nil || !i.UpdateAvailable || i.Latest != unifitest.NewFirmware || !i.OneStep {
		t.Fatalf("%+v, %v", i, err)
	}
	if img, err := hall.FirmwareVerify(bg); err != nil || !img.Installable() || img.Version != i.Latest {
		t.Errorf("%+v, %v", img, err)
	}
	if err := hall.FirmwareUpgrade(bg, true); err != nil {
		t.Fatal(err)
	}
	if _, err := hall.(driver.Session).Health(bg); driver.Classify(err) != model.StateOffline || !strings.Contains(err.Error(), "installing firmware") {
		t.Error(err)
	}
	if err := hall.FirmwareUpgrade(bg, true); err == nil {
		t.Error("asked again while it installs")
	}
	time.Sleep(3500 * time.Millisecond)
	c.(*controller).siteDevices("default").Drop()
	if i, err = hall.FirmwareInfo(bg, false); err != nil || i.Installed != unifitest.NewFirmware || i.UpdateAvailable {
		t.Errorf("%+v, %v", i, err)
	}
	if err := hall.FirmwareUpgrade(bg, true); !refused(err) {
		t.Errorf("nothing is offered: %v", err)
	}
	gw := one(t, c, "default/"+unifitest.Gateway).(driver.Firmware)
	if i, err := gw.FirmwareInfo(bg, false); err != nil || i.UpdateAvailable || i.Note == "" {
		t.Errorf("%+v, %v", i, err)
	}
}

func TestBackup(t *testing.T) {
	for _, classic := range []bool{false, true} {
		f, err := console(t, &unifitest.Server{Classic: classic}).(driver.PlainBackupper).Backup(bg, "")
		if err != nil || f.Name != "backup.unf" || !strings.HasPrefix(string(f.Data), "UNF") {
			t.Errorf("classic %v: %q, %v", classic, f.Data, err)
		}
	}
}

func TestLog(t *testing.T) {
	for _, old := range []bool{false, true} {
		t.Run(fmt.Sprintf("events %v", old), func(t *testing.T) {
			srv := &unifitest.Server{Events: old}
			c := console(t, srv)
			l, err := c.(driver.LogReader).Log(bg, driver.LogQuery{Limit: 500})
			if err != nil || len(l) != 500 {
				t.Fatalf("%d, %v", len(l), err)
			}
			if !slices.IsSortedFunc(l, func(a, b model.LogEntry) int { return strings.Compare(b.Time, a.Time) }) {
				t.Error("not newest first")
			}
			if l[0].Sender != "Office" || !strings.Contains(l[0].Text, "connected to") || strings.Contains(l[0].Text, unifitest.HallAP) || !strings.Contains(l[0].Text, "Hall AP") {
				t.Errorf("%+v", l[0])
			}
			seen := map[string]bool{}
			for _, e := range l {
				if seen[e.ID] {
					t.Fatalf("%s twice", e.ID)
				}
				seen[e.ID] = true
			}
			g := c.(driver.LogReader).LogGroups()
			if !slices.Contains(g, "internet") || !slices.Contains(g, "admins") {
				t.Error(g)
			}
			hall := one(t, c, "default/"+unifitest.HallAP).(driver.LogReader)
			if l, err = hall.Log(bg, driver.LogQuery{Limit: 500}); err != nil || len(l) != 2 || l[0].Sender != "Hall AP" || l[1].Level == "info" {
				t.Errorf("%+v, %v", l, err)
			}
			if l, err = c.(driver.LogReader).Log(bg, driver.LogQuery{Limit: 500, Group: "internet"}); err != nil || len(l) != 1 || l[0].Level != "warning" {
				t.Errorf("%+v, %v", l, err)
			}
			if l, err = c.(driver.LogReader).Log(bg, driver.LogQuery{Limit: 500, Search: "WIRELESS uplink"}); err != nil || len(l) != 1 || l[0].Sender != "Warehouse" {
				t.Errorf("%+v, %v", l, err)
			}
		})
	}
	// A placeholder nobody explains stays as it is.
	e := systemEntry{Message: "{A} and {B}"}
	e.Params.V = map[string]logParam{"A": {ID: "7"}}
	if got := e.line(nil).entry.Text; got != "7 and {B}" {
		t.Error(got)
	}
}

func TestNoRights(t *testing.T) {
	c := console(t, &unifitest.Server{ReadOnly: true})
	hall, core := one(t, c, "default/"+unifitest.HallAP), one(t, c, "default/"+unifitest.Core)
	_, backup := c.(driver.Backupper).Backup(bg, "")
	for what, err := range map[string]error{
		"locate": hall.(driver.Locator).Locate(bg, true), "firmware": hall.(driver.Firmware).FirmwareUpgrade(bg, true), "backup": backup,
		"power": core.(driver.PoEController).PoESet(bg, "Port 1", false), "block": hall.(driver.ClientController).ClientBlock(bg, "a4:83:e7:10:00:00", true),
	} {
		if err == nil || !strings.Contains(driver.Describe(err), "no rights") || driver.Classify(err) == model.StateAuthFailed {
			t.Errorf("%s: %v", what, err)
		}
	}
}
