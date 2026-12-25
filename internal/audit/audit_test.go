package audit

import (
	"fmt"
	"os"
	"testing"
)

func TestLog(t *testing.T) {
	l := Open(t.TempDir())
	l.max = 2000
	for i := range 40 {
		if err := l.Add(Entry{User: "Anna", UserID: "a", Act: "Restarted", Device: fmt.Sprintf("R%d", i)}); err != nil {
			t.Fatal(err)
		}
		if i == 38 { // the power went off in the middle of a line
			f, _ := os.OpenFile(l.path, os.O_APPEND|os.O_WRONLY, 0)
			f.WriteString(`{"act":"Rest`)
			f.Close()
		}
	}
	l.Add(Entry{User: "Bob", UserID: "b", Act: "Removed", Device: "R7"})
	got, more, err := l.List(Filter{Limit: 3})
	if err != nil || !more || len(got) != 3 || got[0].User != "Bob" || got[1].Device != "R39" || got[2].Device != "R38" {
		t.Fatalf("%+v %v %v", got, more, err)
	}
	if got, _, _ = l.List(Filter{Limit: 1, Offset: 2}); got[0].Device != "R38" {
		t.Errorf("%+v", got)
	}
	if got, more, _ = l.List(Filter{Text: "r7", User: "b", Limit: 9}); len(got) != 1 || more {
		t.Errorf("%+v", got)
	}
	if all, _, _ := l.List(Filter{Limit: 1000}); len(all) < 15 || len(all) > 41 {
		t.Errorf("%d kept", len(all))
	}
	if _, err := os.Stat(l.old()); err != nil {
		t.Error("never turned over")
	}
}
