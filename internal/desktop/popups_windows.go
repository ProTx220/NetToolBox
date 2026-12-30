//go:build windows

package desktop

import (
	"errors"
	"fmt"
	"runtime"
	"sync"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// popups is a hidden window with an icon in the taskbar. Windows turns what such an icon says into a
// notification, with the name and the picture of the program, and needs nothing installed for it.
type popups struct {
	start sync.Once
	ready chan struct{}
	fault error
	hwnd  uintptr
	jobs  chan job
	over  chan struct{}

	// Only for the thread of the window.
	icon  bool
	shown []shown
}

type job struct {
	p    Popup
	done chan error
}

var (
	user32  = windows.NewLazySystemDLL("user32.dll")
	shell32 = windows.NewLazySystemDLL("shell32.dll")

	registerClass   = user32.NewProc("RegisterClassExW")
	createWindow    = user32.NewProc("CreateWindowExW")
	destroyWindow   = user32.NewProc("DestroyWindow")
	defWindowProc   = user32.NewProc("DefWindowProcW")
	getMessage      = user32.NewProc("GetMessageW")
	dispatchMessage = user32.NewProc("DispatchMessageW")
	postMessage     = user32.NewProc("PostMessageW")
	postQuitMessage = user32.NewProc("PostQuitMessage")
	registerMessage = user32.NewProc("RegisterWindowMessageW")
	loadImage       = user32.NewProc("LoadImageW")
	loadIcon        = user32.NewProc("LoadIconW")
	systemMetrics   = user32.NewProc("GetSystemMetrics")
	createPopupMenu = user32.NewProc("CreatePopupMenu")
	destroyMenu     = user32.NewProc("DestroyMenu")
	appendMenu      = user32.NewProc("AppendMenuW")
	trackPopupMenu  = user32.NewProc("TrackPopupMenu")
	setForeground   = user32.NewProc("SetForegroundWindow")
	getCursorPos    = user32.NewProc("GetCursorPos")
	shellNotifyIcon = shell32.NewProc("Shell_NotifyIconW")
	moduleHandle    = windows.NewLazySystemDLL("kernel32.dll").NewProc("GetModuleHandleW")
	windowProcedure = sync.OnceValue(func() uintptr { return windows.NewCallback(popupProc) })
	taskbarCreated  = sync.OnceValue(func() uintptr {
		r, _, _ := registerMessage.Call(uintptr(unsafe.Pointer(wide("TaskbarCreated"))))
		return r
	})
	popupWindows sync.Map // window -> *Popups
)

const (
	wmNull        = 0
	wmDestroy     = 0x02
	wmClose       = 0x10
	wmContextMenu = 0x7B
	wmIcon        = 0x8000 + 1 // from the icon
	wmJob         = 0x8000 + 2 // something to show

	ninSelect       = 0x400
	ninKeySelect    = 0x401
	ninBalloonClick = 0x405
)

type notifyIcon struct { // NOTIFYICONDATAW
	size        uint32
	hwnd        uintptr
	id          uint32
	flags       uint32
	callback    uint32
	icon        uintptr
	tip         [128]uint16
	state, mask uint32
	info        [256]uint16
	version     uint32
	title       [64]uint16
	infoFlags   uint32
	guid        windows.GUID
	balloonIcon uintptr
}

type windowClass struct { // WNDCLASSEXW
	size, style            uint32
	proc                   uintptr
	classExtra, winExtra   int32
	instance, icon, cursor uintptr
	background             uintptr
	menu, name             uintptr
	small                  uintptr
}

// wide is for what is written here; it has no zeros in it.
func wide(s string) *uint16 { return windows.StringToUTF16Ptr(s) }

func fill(to []uint16, s string) {
	u := windows.StringToUTF16(cut(s, len(to)-1))
	copy(to, u)
}

// Show gives a notification to Windows; whether it appears at once is up to the settings there (do not disturb).
func (p *Popups) Show(x Popup) error {
	p.start.Do(func() {
		p.ready, p.jobs, p.over = make(chan struct{}), make(chan job, 8), make(chan struct{})
		go p.loop()
	})
	<-p.ready
	if p.fault != nil {
		return p.fault
	}
	j := job{x, make(chan error, 1)}
	select {
	case p.jobs <- j:
	default:
		return errors.New("Windows is busy with other notifications")
	}
	postMessage.Call(p.hwnd, wmJob, 0, 0)
	select {
	case err := <-j.done:
		return err
	case <-p.over:
		return errNoPopups
	case <-time.After(10 * time.Second): // the taskbar hangs
		return errors.New("Windows did not take the notification")
	}
}

// Close takes the icon away.
func (p *Popups) Close() {
	p.start.Do(func() { p.ready, p.fault = make(chan struct{}), errNoPopups; close(p.ready) })
	<-p.ready
	if p.fault != nil {
		return
	}
	postMessage.Call(p.hwnd, wmClose, 0, 0)
	select {
	case <-p.over:
	case <-time.After(2 * time.Second):
	}
}

func (p *Popups) loop() {
	runtime.LockOSThread() // the window belongs to the thread
	defer runtime.UnlockOSThread()
	defer close(p.over)
	inst, _, _ := moduleHandle.Call(0)
	name := wide("NetToolBoxPopups")
	wc := windowClass{proc: windowProcedure(), instance: inst, name: uintptr(unsafe.Pointer(name))}
	wc.size = uint32(unsafe.Sizeof(wc))
	registerClass.Call(uintptr(unsafe.Pointer(&wc))) // fails when it is there already, and then it is ours
	taskbarCreated()
	// Never shown. Not one of the kind that only gets messages: those are not told that the taskbar is new.
	h, _, err := createWindow.Call(0, uintptr(unsafe.Pointer(name)), uintptr(unsafe.Pointer(wide("NetToolBox"))), 0, 0, 0, 0, 0, 0, 0, inst, 0)
	runtime.KeepAlive(name)
	if h == 0 {
		p.fault = fmt.Errorf("no notifications: %w", err)
		close(p.ready)
		return
	}
	p.hwnd = h
	popupWindows.Store(h, p)
	defer popupWindows.Delete(h)
	close(p.ready)
	var msg struct {
		hwnd           uintptr
		message        uint32
		wParam, lParam uintptr
		time           uint32
		x, y           int32
		private        uint32
	}
	for {
		if r, _, _ := getMessage.Call(uintptr(unsafe.Pointer(&msg)), 0, 0, 0); int32(r) <= 0 {
			return
		}
		dispatchMessage.Call(uintptr(unsafe.Pointer(&msg)))
	}
}

func popupProc(hwnd, msg, wp, lp uintptr) uintptr {
	v, ok := popupWindows.Load(hwnd)
	if !ok {
		r, _, _ := defWindowProc.Call(hwnd, msg, wp, lp)
		return r
	}
	p := v.(*Popups)
	switch msg {
	case wmJob:
		for {
			select {
			case j := <-p.jobs:
				j.done <- p.put(j.p)
				continue
			default:
			}
			return 0
		}
	case wmIcon:
		p.event(lp&0xFFFF, time.Now())
		return 0
	case wmClose:
		if p.icon {
			d := p.data(0)
			shellNotifyIcon.Call(nimDelete, uintptr(unsafe.Pointer(&d)))
		}
		destroyWindow.Call(hwnd)
		return 0
	case wmDestroy:
		postQuitMessage.Call(0)
		return 0
	case taskbarCreated(): // the Explorer was started again, and knows nothing of the icon
		if p.icon {
			p.icon = false
			p.add()
		}
		return 0
	}
	r, _, _ := defWindowProc.Call(hwnd, msg, wp, lp)
	return r
}

const (
	nimAdd, nimModify, nimDelete, nimSetVersion   = 0, 1, 2, 4
	nifMessage, nifIcon, nifTip, nifInfo, showTip = 1, 2, 4, 0x10, 0x80
)

func (p *Popups) data(flags uint32) notifyIcon {
	d := notifyIcon{hwnd: p.hwnd, id: 1, flags: flags}
	d.size = uint32(unsafe.Sizeof(d))
	return d
}

func (p *Popups) add() error {
	if p.icon {
		return nil
	}
	const small, smallHigh = 49, 50
	d := p.data(nifMessage | nifIcon | nifTip | showTip)
	d.callback, d.icon = wmIcon, picture(small, smallHigh)
	fill(d.tip[:], "NetToolBox")
	if r, _, err := shellNotifyIcon.Call(nimAdd, uintptr(unsafe.Pointer(&d))); r == 0 {
		return fmt.Errorf("the taskbar did not take the icon: %w", err)
	}
	d.version = 4
	shellNotifyIcon.Call(nimSetVersion, uintptr(unsafe.Pointer(&d)))
	p.icon = true
	return nil
}

func (p *Popups) put(x Popup) error {
	if err := p.add(); err != nil {
		return err
	}
	const user, large, respectQuiet = 4, 0x20, 0x80
	const big, bigHigh = 11, 12
	d := p.data(nifInfo)
	d.infoFlags, d.balloonIcon = user|large|respectQuiet, picture(big, bigHigh)
	fill(d.title[:], x.Title)
	fill(d.info[:], x.Text)
	if x.Text == "" { // without a text there would be no notification
		fill(d.info[:], " ")
	}
	if r, _, err := shellNotifyIcon.Call(nimModify, uintptr(unsafe.Pointer(&d))); r == 0 {
		return fmt.Errorf("Windows did not take the notification: %w", err)
	}
	p.shown = append(p.shown[max(0, len(p.shown)-20):], shown{x.Path, time.Now()})
	return nil
}

var heardEvent func(e uintptr) // for a test

func (p *Popups) event(e uintptr, now time.Time) {
	if heardEvent != nil {
		heardEvent(e)
	}
	switch e {
	case ninBalloonClick:
		path := aim(p.shown, now)
		p.shown = nil
		go p.o.Open(path)
	case ninSelect, ninKeySelect:
		go p.o.Open("")
	case wmContextMenu:
		p.menu()
	}
}

func (p *Popups) menu() {
	const open, quit = 1, 2
	const rightButton, noNotify, answer = 2, 0x80, 0x100
	m, _, _ := createPopupMenu.Call()
	if m == 0 {
		return
	}
	defer destroyMenu.Call(m)
	appendMenu.Call(m, 0, open, uintptr(unsafe.Pointer(wide("Open NetToolBox"))))
	appendMenu.Call(m, 0, quit, uintptr(unsafe.Pointer(wide("Quit"))))
	var at struct{ x, y int32 }
	getCursorPos.Call(uintptr(unsafe.Pointer(&at)))
	setForeground.Call(p.hwnd) // or the menu would stay when somebody clicks elsewhere
	r, _, _ := trackPopupMenu.Call(m, rightButton|noNotify|answer, uintptr(at.x), uintptr(at.y), 0, p.hwnd, 0)
	postMessage.Call(p.hwnd, wmNull, 0, 0)
	switch r {
	case open:
		go p.o.Open("")
	case quit:
		go p.o.Quit()
	}
}

// picture is the icon of the program, in the size the system uses for this place.
func picture(widthMetric, heightMetric uintptr) uintptr {
	w, _, _ := systemMetrics.Call(widthMetric)
	h, _, _ := systemMetrics.Call(heightMetric)
	inst, _, _ := moduleHandle.Call(0)
	const icon, shared = 1, 0x8000
	if r, _, _ := loadImage.Call(inst, 1, icon, w, h, shared); r != 0 {
		return r
	}
	const application = 32512
	r, _, _ := loadIcon.Call(0, application)
	return r
}
