package routeros

import (
	"context"
	"os"
	"testing"
	"time"

	"nettoolbox/internal/driver"
)

// TestRealSettings reads every settings page of a real router and changes nothing:
//
//	NTB_ROUTEROS=192.168.88.1 NTB_ROUTEROS_USER=admin NTB_ROUTEROS_PASSWORD=... go test -run TestRealSettings ./internal/drivers/routeros
//
// check-routeros.ps1 does that and asks for the password.
func TestRealSettings(t *testing.T) {
	host := os.Getenv("NTB_ROUTEROS")
	if host == "" {
		t.Skip("NTB_ROUTEROS is not set")
	}
	user := os.Getenv("NTB_ROUTEROS_USER")
	if user == "" {
		user = "admin"
	}
	ds, err := Driver{}.Open(driver.Target{Host: host, Config: map[string]any{"username": user},
		Secrets: map[string]string{"password": os.Getenv("NTB_ROUTEROS_PASSWORD")}})
	if err != nil {
		t.Fatal(err)
	}
	defer ds.Close()
	s := ds.(*session)
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Second)
	defer cancel()
	tree, err := s.ConfigTree(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range tree.Search {
		began := time.Now()
		p, err := s.ConfigPage(ctx, e.Path)
		if err != nil {
			t.Errorf("%v: %v", e.Path, err)
			continue
		}
		for _, sec := range p.Sections {
			if len(sec.Fields) == 0 {
				t.Errorf("%s has no fields", sec.Path)
			}
			for _, f := range sec.Fields {
				if f.Input == "select" && len(f.Options) < 2 {
					t.Errorf("%s %s: %v", sec.Path, f.Key, f.Options)
				}
			}
			if _, err := s.ConfigRead(ctx, sec.Path, false); err != nil {
				t.Errorf("%s: %v", sec.Path, err)
			}
		}
		t.Logf("%v %v", e.Path, time.Since(began).Round(time.Millisecond))
	}
}
