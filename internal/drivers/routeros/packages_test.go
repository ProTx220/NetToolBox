package routeros

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"nettoolbox/internal/config"
	"nettoolbox/internal/driver"
	"nettoolbox/internal/drivers/routeros/rostest"
	"nettoolbox/internal/model"
)

func names(list []model.Package) string {
	var out []string
	for _, p := range list {
		s := p.Name + ":" + string(p.State)
		if p.Pending != "" {
			s += "+" + string(p.Pending)
		}
		out = append(out, s)
	}
	return strings.Join(out, " ")
}

func TestPackages(t *testing.T) {
	srv := &rostest.Server{User: "admin", Password: "pw", RebootFor: 300 * time.Millisecond}
	s := open(t, start(t, srv), "pw")
	ctx := context.Background()

	list, err := s.Packages(ctx, false)
	if err != nil {
		t.Fatal(err)
	}
	if got := names(list); got != "routeros:installed gps:disabled wifi-qcom:installed" {
		t.Errorf("before the check: %s", got)
	}
	r := list[0]
	if !r.Required || r.Installed != "7.16.1" || r.InstalledSize != 12478054 || !r.Staged || r.Reboot || r.Description == "" {
		t.Errorf("routeros %+v", r)
	}

	// The server's extra packages after a check.
	list, err = s.Packages(ctx, true)
	if err != nil {
		t.Fatal(err)
	}
	want := "routeros:installed gps:disabled wifi-qcom:installed container:available iot:available rose-storage:available zerotier:available"
	if got := names(list); got != want {
		t.Errorf("after the check: %s", got)
	}

	for _, a := range []struct {
		id  string
		act model.PackageAction
	}{{"container", model.PackageActInstall}, {"gps", model.PackageActEnable}, {"wifi-qcom", model.PackageActRemove},
		{"iot", model.PackageActInstall}, {"iot", model.PackageActCancel}} {
		if err := s.PackageAction(ctx, a.id, a.act); err != nil {
			t.Fatalf("%s %s: %v", a.act, a.id, err)
		}
	}
	list, _ = s.Packages(ctx, false)
	want = "routeros:installed gps:disabled+enable wifi-qcom:installed+remove container:available+install iot:available rose-storage:available zerotier:available"
	if got := names(list); got != want {
		t.Errorf("scheduled: %s", got)
	}
	for _, p := range list {
		if p.Name == "container" && (p.Message != "" || p.Version != "" || p.Size != 106496) {
			t.Errorf("container %+v", p)
		}
	}

	// Refused before the router is asked.
	for _, c := range []struct {
		id  string
		act model.PackageAction
	}{{"routeros", model.PackageActRemove}, {"routeros", model.PackageActDisable}, {"gps", model.PackageActInstall},
		{"nope", model.PackageActEnable}, {"gps", model.PackageActUpdate}, {"gps", model.PackageActInstallFile}} {
		var we *config.WriteError
		if err := s.PackageAction(ctx, c.id, c.act); !errors.As(err, &we) {
			t.Errorf("%s %s: %v", c.act, c.id, err)
		}
	}

	// Apply: the router restarts and makes the changes.
	if err := s.PackageAction(ctx, "", model.PackageActApply); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(strings.Join(srv.Asked(), " "), "/system/package/apply-changes") {
		t.Error("apply-changes not asked")
	}
	time.Sleep(500 * time.Millisecond)
	list, err = s.Packages(ctx, false)
	if err != nil {
		t.Fatal(err)
	}
	want = "routeros:installed container:installed gps:installed iot:available rose-storage:available wifi-qcom:installed zerotier:available"
	if got := names(list); !strings.HasPrefix(got, "routeros:installed container:installed gps:installed") || strings.Contains(got, "wifi-qcom") {
		t.Errorf("after the restart: %s (want %s without wifi-qcom)", got, want)
	}
	if _, ok := driver.PackageManager(s).(driver.PackageUploader); ok {
		t.Error("RouterOS takes no package files through the API")
	}
}

// RouterOS 6: no server packages, no apply-changes; a reboot makes the changes.
func TestPackagesV6(t *testing.T) {
	srv := &rostest.Server{User: "admin", Password: "pw", V6: true, RebootFor: 300 * time.Millisecond}
	s := open(t, start(t, srv), "pw")
	ctx := context.Background()
	list, err := s.Packages(ctx, false)
	if err != nil {
		t.Fatal(err)
	}
	if list[0].Name != "system" || !list[0].Required || list[0].Installed != "6.49.17" {
		t.Errorf("first %+v", list[0])
	}
	if err := s.PackageAction(ctx, "ntp", model.PackageActEnable); err != nil {
		t.Fatal(err)
	}
	if err := s.PackageAction(ctx, "hotspot", model.PackageActDisable); err != nil {
		t.Fatal(err)
	}
	if err := s.PackageAction(ctx, "", model.PackageActApply); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(strings.Join(srv.Asked(), " "), "/system/reboot") {
		t.Error("no reboot")
	}
	time.Sleep(500 * time.Millisecond)
	p := srv.Packages()
	if p["ntp"] != "installed" || p["hotspot"] != "disabled" {
		t.Errorf("after the restart %v", p)
	}
}

func TestSizeOf(t *testing.T) {
	for in, want := range map[string]int64{"11.9MiB": 12478054, "180.0KiB": 184320, "1024": 1024, "": 0, "x": 0, "1.5GiB": 1610612736} {
		if got := sizeOf(in); got != want {
			t.Errorf("%q: %d", in, got)
		}
	}
}
