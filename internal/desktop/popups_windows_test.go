//go:build windows

package desktop

import (
	"os"
	"testing"
	"time"
	"unsafe"
)

func TestIconData(t *testing.T) {
	if s := unsafe.Sizeof(notifyIcon{}); unsafe.Sizeof(uintptr(0)) == 8 && s != 976 { // as in shellapi.h
		t.Error(s)
	}
	var d notifyIcon
	long := ""
	for range 300 {
		long += "я"
	}
	fill(d.title[:], long)
	fill(d.info[:], long)
	if d.title[62] != '…' || d.title[63] != 0 || d.info[254] != '…' || d.info[255] != 0 {
		t.Error("a long text does not end well")
	}
}

func TestCloseUnused(t *testing.T) {
	p := NewPopups(PopupOptions{})
	p.Close()
	if p.Show(Popup{Title: "x"}) == nil {
		t.Error("shown after the end")
	}
}

// Shows a real notification, so it runs only when asked to: NTB_POPUP=1.
func TestRealPopup(t *testing.T) {
	if os.Getenv("NTB_POPUP") == "" {
		t.Skip("NTB_POPUP is not set")
	}
	seen := make(chan uintptr, 32)
	heardEvent = func(e uintptr) { seen <- e }
	defer func() { heardEvent = nil }()
	opened := make(chan string, 1)
	p := NewPopups(PopupOptions{Open: func(path string) { opened <- path }, Quit: func() {}})
	if err := p.Show(Popup{"NetToolBox", "Test of the notifications. Nothing has to be done.", "/devices/test"}); err != nil {
		t.Fatal(err)
	}
	const balloonShow = 0x402
	for wait := time.After(10 * time.Second); ; {
		select {
		case e := <-seen:
			t.Logf("event %#x", e)
			if e != balloonShow {
				continue
			}
		case <-wait:
			t.Error("Windows did not say that it is shown")
		}
		break
	}
	// The same as Windows does at a click.
	postMessage.Call(p.hwnd, wmIcon, 0, ninBalloonClick)
	select {
	case path := <-opened:
		if path != "/devices/test" {
			t.Error(path)
		}
	case <-time.After(3 * time.Second):
		t.Error("a click does nothing")
	}
	p.Close()
	select {
	case <-p.over:
	default:
		t.Error("the window is still there")
	}
}
