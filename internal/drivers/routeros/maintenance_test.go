package routeros

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"nettoolbox/internal/config"
	"nettoolbox/internal/configs"
	"nettoolbox/internal/drivers/routeros/rostest"
)

func TestExport(t *testing.T) {
	for _, v6 := range []bool{false, true} {
		srv := &rostest.Server{User: "admin", Password: "pw", V6: v6, Identity: "core-rb5009"}
		s := open(t, start(t, srv), "pw")
		ctx := context.Background()
		text, ext, err := s.ExportConfig(ctx)
		if err != nil {
			t.Fatalf("v6=%v %v", v6, err)
		}
		if ext != ".rsc" || !strings.Contains(text, "set name=core-rb5009") || !strings.Contains(text, "/ip firewall filter") {
			t.Errorf("v6=%v export %q", v6, text)
		}
		if strings.Contains(text, "private-key") {
			t.Errorf("v6=%v the export has a key", v6)
		}
		if f := srv.Files(); len(f) != 0 {
			t.Errorf("v6=%v left on the router: %v", v6, f)
		}
		// The joined commands of the export are what the history compares.
		if c := configs.Commands(text); !strings.Contains(strings.Join(c, "\n"),
			"add action=drop chain=input comment=\"defconf: drop all not coming from LAN\" in-interface-list=!LAN") {
			t.Errorf("v6=%v commands %q", v6, c)
		}
	}
}

func TestBackup(t *testing.T) {
	srv := &rostest.Server{User: "admin", Password: "pw"}
	s := open(t, start(t, srv), "pw")
	ctx := context.Background()
	f, err := s.Backup(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	// Bigger than one /file/read, every byte value through the API unharmed.
	if f.Name != "backup.backup" || len(f.Data) != 70_004 || f.Data[0] != 0x88 || f.Data[4+200] != byte(200*7%256) {
		t.Fatalf("backup %s, %d bytes", f.Name, len(f.Data))
	}
	if !strings.Contains(strings.Join(srv.Asked(), " "), "/system/backup/save") || len(srv.Files()) != 0 {
		t.Errorf("files left: %v", srv.Files())
	}
	enc, err := s.Backup(ctx, "s3cret")
	if err != nil || string(enc.Data[4:10]) != "s3cret" {
		t.Errorf("the password did not reach the router: %v", err)
	}

	old := &rostest.Server{User: "admin", Password: "pw", V6: true}
	s6 := open(t, start(t, old), "pw")
	_, err = s6.Backup(ctx, "")
	var we *config.WriteError
	if !errors.As(err, &we) || !strings.Contains(we.Message, "7.13") {
		t.Errorf("RouterOS 6: %v", err)
	}
	if len(old.Files()) != 0 {
		t.Errorf("RouterOS 6 kept %v", old.Files())
	}
}

func TestUpdate(t *testing.T) {
	for _, v6 := range []bool{false, true} {
		t.Run(fmt.Sprintf("v6=%v", v6), func(t *testing.T) { testUpdate(t, v6) })
	}
}

func testUpdate(t *testing.T, v6 bool) {
	size := map[bool]int64{false: 0, true: 15_500_000}[v6] // RouterOS 7 does not show the downloaded package
	srv := &rostest.Server{User: "admin", Password: "pw", V6: v6, Step: 5 * time.Millisecond, RebootFor: 200 * time.Millisecond}
	s := open(t, start(t, srv), "pw")
	ctx := context.Background()

	info, err := s.FirmwareInfo(ctx, false)
	if err != nil || info.Installed != "7.16.1" || info.Channel != "stable" || info.UpdateAvailable {
		t.Fatalf("before a check %+v %v", info, err)
	}
	if info, _ = s.FirmwareInfo(ctx, true); info.Latest != "7.16.2" || !info.UpdateAvailable || info.ServerError != "" {
		t.Fatalf("after a check %+v", info)
	}
	if err := s.FirmwareFetch(ctx); err != nil {
		t.Fatal(err)
	}
	seen := map[int]bool{}
	var p = struct{ State string }{}
	for range 400 {
		pr, err := s.FirmwareProgress(ctx)
		if err != nil {
			t.Fatal(err)
		}
		seen[pr.Percent] = true
		if p.State = pr.State; pr.State != "running" {
			break
		}
		time.Sleep(2 * time.Millisecond)
	}
	if p.State != "done" || !seen[100] {
		t.Fatalf("download ended %q, seen %v", p.State, seen)
	}
	img, err := s.FirmwareVerify(ctx)
	if err != nil || !img.Present || !img.Newer || img.Version != "7.16.2" || !img.Unchecked || !img.SettingsKept ||
		img.Size != size {
		t.Fatalf("image %+v %v", img, err)
	}
	if err := s.FirmwareUpgrade(ctx, false); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if info, err = s.FirmwareInfo(ctx, false); err == nil {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if info.Installed != "7.16.2" || info.UpdateAvailable {
		t.Errorf("after the restart %+v %v", info, err)
	}
	if err := s.FirmwareUpgrade(ctx, true); err == nil {
		t.Error("restarted with nothing to install")
	}
}

// A downloaded update that is discarded must not come with the next restart.
func TestUpdateDiscard(t *testing.T) {
	for _, v6 := range []bool{false, true} {
		srv := &rostest.Server{User: "admin", Password: "pw", V6: v6, Step: time.Millisecond, RebootFor: 100 * time.Millisecond}
		s := open(t, start(t, srv), "pw")
		ctx := context.Background()
		s.FirmwareInfo(ctx, true)
		if err := s.FirmwareFetch(ctx); err != nil {
			t.Fatal(err)
		}
		state := ""
		for i := 0; i < 400 && state != "done"; i++ {
			p, _ := s.FirmwareProgress(ctx)
			state = p.State
			time.Sleep(2 * time.Millisecond)
		}
		if state != "done" {
			t.Fatalf("v6=%v download %q", v6, state)
		}
		if err := s.FirmwareDiscard(ctx); err != nil {
			t.Fatal(err)
		}
		if img, err := s.FirmwareVerify(ctx); err != nil || img.Present {
			t.Errorf("v6=%v still there %+v %v", v6, img, err)
		}
		if err := s.Reboot(ctx); err != nil {
			t.Fatal(err)
		}
		time.Sleep(300 * time.Millisecond)
		if v := srv.Installed(); v != "7.16.1" {
			t.Errorf("v6=%v the restart installed %s", v6, v)
		}
	}
}

func TestUpdateCancel(t *testing.T) {
	srv := &rostest.Server{User: "admin", Password: "pw", Step: 50 * time.Millisecond}
	s := open(t, start(t, srv), "pw")
	ctx := context.Background()
	if _, err := s.FirmwareInfo(ctx, true); err != nil {
		t.Fatal(err)
	}
	s.FirmwareFetch(ctx)
	time.Sleep(80 * time.Millisecond)
	if err := s.FirmwareCancel(ctx); err != nil {
		t.Fatal(err)
	}
	if p, _ := s.FirmwareProgress(ctx); p.State != "idle" {
		t.Errorf("after cancel %+v", p)
	}
	time.Sleep(400 * time.Millisecond)
	if f := srv.Files(); len(f) != 0 {
		t.Errorf("the cancelled download left %v", f)
	}
}

func TestNewerVersion(t *testing.T) {
	for _, c := range []struct {
		a, b string
		want bool
	}{
		{"7.16.2", "7.16.1", true}, {"7.17", "7.16.2", true}, {"7.17", "7.17rc3", true},
		{"7.17rc3", "7.17beta2", true}, {"7.16.1", "7.16.1", false}, {"6.49.15", "7.1", false},
	} {
		if got := newerVersion(c.a, c.b); got != c.want {
			t.Errorf("newer(%s, %s) = %v", c.a, c.b, got)
		}
	}
}
