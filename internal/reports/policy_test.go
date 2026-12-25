package reports

import (
	"strings"
	"testing"
	"time"

	"nettoolbox/internal/policy"
)

func TestPolicyFile(t *testing.T) {
	x := &policy.Report{Made: time.Now(), Sites: []string{"Lviv"}, Count: policy.Count{Kept: 1, Broken: 1, Unknown: 1},
		Rules: []policy.Line{{Rule: policy.Rule{ID: "r", Kind: policy.Backup, Drivers: []string{"plain"}}, Title: "A backup not older than 7 days", Count: policy.Count{Kept: 1, Broken: 1}}},
		Devices: []policy.Device{
			{Name: "<b>Shop</b>", Site: "Lviv", State: policy.Broken, Results: []policy.Result{{Rule: "r", State: policy.Broken, Text: "There is no backup"}, {Rule: "r", State: policy.Unknown, Text: "Not read yet"}}},
			{Name: "Office", State: policy.Kept, Results: []policy.Result{{Rule: "r", State: policy.Excepted, Text: "Old", Except: &policy.Exception{Note: "Being replaced", By: "Anna", At: time.Now()}}}}}}
	b, err := PolicyHTML(x)
	if err != nil {
		t.Fatal(err)
	}
	s := string(b)
	for _, w := range []string{"&lt;b&gt;Shop", "There is no backup", "Not read yet", "Being replaced", "Anna, ", "Lviv", "Plain", "A backup not older than 7 days", "@media print", "</html>"} {
		if !strings.Contains(s, w) {
			t.Errorf("no %q", w)
		}
	}
	r := &Report{Policy: x}
	if b, err = r.HTML(); err != nil || !strings.Contains(string(b), "1 device keeps it, 1 breaks it, for 1 it cannot be told.") {
		t.Error(err, string(b))
	}
	if s := r.Text(); !strings.Contains(s, "The policy is broken on 1 device.") {
		t.Error(s)
	}
}
