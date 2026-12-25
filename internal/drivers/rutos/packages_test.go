package rutos

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"nettoolbox/internal/config"
	"nettoolbox/internal/driver"
	"nettoolbox/internal/model"
)

func TestParsePackages(t *testing.T) {
	brief := func(list []model.Package) string {
		var out []string
		for _, p := range list {
			out = append(out, fmt.Sprintf("%s(%s) %s %q>%q %d %v %v %q", p.ID, p.Name, p.State, p.Installed, p.Version, p.Size, p.Depends, p.Reboot, p.Message))
		}
		return strings.Join(out, "\n")
	}
	// RutOS 7.24+, as a RUT260 gives it: "package" is the ID, sizes are strings.
	got := brief(parsePackages(decode(t, `[
		{"depends":"libc, libiperf3","package":"iperf3","size":"3126","tlt_name":"iPerf3","type":2,"type_str":"AVAILABLE","version":"3.19.1-1"},
		{"package":"wg","tlt_name":"WireGuard","type":3,"version":"1.0","upgrade":true},
		{"package":"zt","type":5,"version":"2.0","reboot":true},
		{"package":"bad","type_str":"PENDING_ERRORED","version":"1","messages":[{"code":1,"message":"No space left"}]},
		{"package":"gone","type_str":"REMOVING","version":"3"}
	]`)))
	want := strings.Join([]string{
		`bad(bad) failed "">"1" 0 [] false "No space left"`,
		`gone(gone) removing "3">"" 0 [] false ""`,
		`iperf3(iPerf3) available "">"3.19.1-1" 3126 [libiperf3] false ""`,
		`wg(WireGuard) update "1.0">"" 0 [] false ""`,
		`zt(zt) installing "">"2.0" 0 [] true ""`,
	}, "\n")
	if got != want {
		t.Errorf("7.24:\n%s\nwant\n%s", got, want)
	}

	// Older firmware: installed_version next to the version on offer.
	got = brief(parsePackages(decode(t, `[
		{"name":"mqtt","version":"7.20","installed_version":"7.20","size":"98304"},
		{"name":"wg","version":"7.20.1","installed_version":"7.20","upgrade":true},
		{"name":"zt","version":"7.20","installed_version":""}
	]`)))
	want = strings.Join([]string{
		`mqtt(mqtt) installed "7.20">"7.20" 98304 [] false ""`,
		`wg(wg) update "7.20">"7.20.1" 0 [] false ""`,
		`zt(zt) available "">"7.20" 0 [] false ""`,
	}, "\n")
	if got != want {
		t.Errorf("old:\n%s\nwant\n%s", got, want)
	}

	got = brief(parsePackages(decode(t, `{"b":{"installed":"1","version":"2"},"a":{"version":"1"}}`)))
	if got != "a(a) available \"\">\"1\" 0 [] false \"\"\nb(b) installed \"2\">\"\" 0 [] false \"\"" {
		t.Errorf("by name:\n%s", got)
	}
	if len(parsePackages(decode(t, `[{"description":"no name"}]`))) != 0 {
		t.Error("a package without a name")
	}
}

func TestPackageActions(t *testing.T) {
	var seen []string
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/login", func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"success":true,"data":{"token":"t","expires":299}}`))
	})
	mux.HandleFunc("POST /api/package_manager/actions/{action}", func(w http.ResponseWriter, r *http.Request) {
		if r.PathValue("action") == "upload_package" {
			f, h, err := r.FormFile("file")
			if err != nil {
				t.Fatal(err)
			}
			b, _ := io.ReadAll(f)
			seen = append(seen, "upload "+h.Filename+" "+string(b))
			w.Write([]byte(`{"success":true,"data":[{"package":"demo","name":"Demo app","verified":false,"reboot":true,"code":0},{"package":"x","code":3}]}`))
			return
		}
		b, _ := io.ReadAll(r.Body)
		seen = append(seen, r.PathValue("action")+" "+string(b))
		if strings.Contains(string(b), "nope") {
			w.WriteHeader(404)
			w.Write([]byte(`{"success":false,"errors":[{"code":104,"error":"Package not found","source":"package"}]}`))
			return
		}
		w.Write([]byte(`{"success":true}`))
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	s := open(t, strings.TrimPrefix(srv.URL, "http://"), "x")
	ctx := context.Background()

	for _, a := range []model.PackageAction{model.PackageActInstall, model.PackageActInstallFile, model.PackageActUpdate, model.PackageActRemove, model.PackageActDiscard} {
		if err := s.PackageAction(ctx, "wg", a); err != nil {
			t.Fatal(a, err)
		}
	}
	want := strings.Join([]string{
		`install_package {"data":{"custom":"0","package":"wg"}}`,
		`install_package {"data":{"custom":"1","package":"wg"}}`,
		`update_package {"data":{"package":"wg"}}`,
		`remove_package {"data":{"package":"wg"}}`,
		`delete_install_files `,
	}, "\n")
	if got := strings.Join(seen, "\n"); got != want {
		t.Errorf("bodies:\n%s\nwant\n%s", got, want)
	}

	// A package the device does not know is not "the package manager is not installed".
	err := s.PackageAction(ctx, "nope", model.PackageActRemove)
	var we *config.WriteError
	if !errors.As(err, &we) || we.Message != "Package not found" || errors.Is(err, config.ErrNotInstalled) {
		t.Errorf("not found: %v", err)
	}
	if err := s.PackageAction(ctx, "wg", "explode"); err == nil {
		t.Error("an action that does not exist")
	}

	up, err := s.PackageUpload(ctx, driver.File{Name: "demo.ipk", Data: []byte("IPK")})
	if err != nil || seen[len(seen)-1] != "upload demo.ipk IPK" {
		t.Fatal(err, seen)
	}
	if got := fmt.Sprintf("%+v", up); got != "[{ID:demo Name:Demo app Version: Signed:false Reboot:true NetworkRestart:false Problem:} "+
		"{ID:x Name:x Version: Signed:false Reboot:false NetworkRestart:false Problem:The device refused the file (code 3)}]" {
		t.Errorf("upload: %s", got)
	}
}
