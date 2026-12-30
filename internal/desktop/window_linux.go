//go:build linux && desktop

package desktop

// The window on Linux is GTK 3 with WebKitGTK, both of the system. They are looked for when the program
// runs (purego), so it is built without a C compiler, starts where they are missing and then uses the
// browser. Such a build needs glibc; the server build (without the tag "desktop") needs nothing.

import (
	_ "embed"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"github.com/ebitengine/purego"
)

//go:embed icon.png
var icon []byte

// appID is the name of the .desktop file: by it the desktop finds the icon and the name of the window.
const appID = "nettoolbox"

type ptr = uintptr

// What is used of the libraries. Functions with a variable number of arguments are avoided: they cannot
// be called this way on every processor.
var gtk struct {
	initCheck     func(argc, argv ptr) bool
	main          func()
	mainQuit      func()
	windowNew     func(kind int32) ptr
	setTitle      func(w ptr, title string)
	setSize       func(w ptr, width, height int32)
	setIcon       func(w, pixbuf ptr)
	setIconName   func(name string)
	setPosition   func(w ptr, position int32)
	present       func(w ptr)
	minSize       func(w ptr, width, height int32)
	add           func(container, widget ptr)
	showAll       func(w ptr)
	destroy       func(w ptr)
	grabFocus     func(w ptr)
	settings      func() ptr
	dialogNew     func(parent ptr, flags, kind, buttons int32, format ptr) ptr
	dialogMarkup  func(dialog ptr, markup string)
	dialogRun     func(dialog ptr) int32
	chooserNew    func(title string, parent ptr, action int32, accept, cancel ptr) ptr
	chooserName   func(chooser ptr, name string)
	chooserFolder func(chooser ptr, folder string) bool
	chooserAsk    func(chooser ptr, ask bool)
	chooserFile   func(chooser ptr) ptr
	nativeRun     func(dialog ptr) int32
	nativeHide    func(dialog ptr)
	setProgName   func(name string)
	setAppName    func(name string)
	connect       func(object ptr, signal string, callback, data, destroy ptr, flags int32) uint64
	setBoolean    func(object ptr, name string, value ptr)
	valueInit     func(value ptr, kind ptr) ptr
	valueSetBool  func(value ptr, on bool)
	unref         func(object ptr)
	free          func(p ptr)
	idle          func(callback, data ptr) uint32
	downloads     func(directory int32) ptr
	loaderNew     func() ptr
	loaderWrite   func(loader ptr, b *byte, n uint64, err ptr) bool
	loaderClose   func(loader, err ptr) bool
	loaderPixbuf  func(loader ptr) ptr
	bus           func(kind int32, cancel, err ptr) ptr
	call          func(bus ptr, name, path, iface, method string, args, reply ptr, flags, timeout int32, cancel, err ptr) ptr
	subscribe     func(bus ptr, sender, iface, member, path, arg0 string, flags int32, callback, data, destroy ptr) uint32
	variantParse  func(kind ptr, text string, limit, end, err ptr) ptr
	variantPrint  func(v ptr, types bool) ptr
	variantUnref  func(v ptr)
	contextNew    func() ptr
	viewNew       func(context ptr) ptr
	load          func(view ptr, uri string)
	viewSettings  func(view ptr) ptr
	clipboard     func(settings ptr, on bool)
	background    func(view ptr, rgba *[4]float64)
	action        func(decision ptr) ptr
	request       func(action ptr) ptr
	uri           func(request ptr) ptr
	ignore        func(decision ptr)
	download      func(decision ptr)
	showable      func(decision ptr) bool
	destination   func(download ptr, uri string)
	overwrite     func(download ptr, on bool)
	cancel        func(download ptr)
	editable      func(hit ptr) bool
	selection     func(hit ptr) bool
	setenv        func(name, value string, overwrite int32) int32
}

// open takes the first one there is; the error is about the one that is wanted most.
func open(names ...string) (ptr, error) {
	var first error
	for _, n := range names {
		lib, err := purego.Dlopen(n, purego.RTLD_NOW|purego.RTLD_GLOBAL)
		if err == nil {
			return lib, nil
		}
		if first == nil {
			first = err
		}
	}
	return 0, first
}

var loaded = sync.OnceValue(func() error {
	c, err := open("libc.so.6")
	if err != nil {
		return err
	}
	// What the program needs is known before anything of it runs, and also what is only used for more.
	var missing string
	from := func(lib ptr, list map[string]any) {
		for name, f := range list {
			at, err := purego.Dlsym(lib, name)
			if err != nil || at == 0 {
				missing = name
				continue
			}
			purego.RegisterFunc(f, at)
		}
	}
	from(c, map[string]any{"setenv": &gtk.setenv})
	if missing == "" {
		// With NVIDIA's own driver the page often stays empty otherwise. It has to be said before WebKit starts.
		if _, err := os.Stat("/proc/driver/nvidia/version"); err == nil {
			gtk.setenv("WEBKIT_DISABLE_DMABUF_RENDERER", "1", 0)
		}
	}
	// 4.0 is the same with an older libsoup: Debian 11, Ubuntu 20.04.
	web, err := open("libwebkit2gtk-4.1.so.0", "libwebkit2gtk-4.0.so.37")
	if err != nil {
		return err
	}
	g, err := open("libgtk-3.so.0")
	if err != nil {
		return err
	}
	from(g, map[string]any{
		"gtk_init_check": &gtk.initCheck, "gtk_main": &gtk.main, "gtk_main_quit": &gtk.mainQuit,
		"gtk_window_new": &gtk.windowNew, "gtk_window_set_title": &gtk.setTitle, "gtk_window_set_default_size": &gtk.setSize,
		"gtk_window_set_icon": &gtk.setIcon, "gtk_window_set_default_icon_name": &gtk.setIconName, "gtk_window_set_position": &gtk.setPosition,
		"gtk_window_present": &gtk.present, "gtk_widget_set_size_request": &gtk.minSize, "gtk_container_add": &gtk.add,
		"gtk_widget_show_all": &gtk.showAll, "gtk_widget_destroy": &gtk.destroy, "gtk_widget_grab_focus": &gtk.grabFocus,
		"gtk_settings_get_default": &gtk.settings, "gtk_message_dialog_new": &gtk.dialogNew, "gtk_message_dialog_set_markup": &gtk.dialogMarkup,
		"gtk_dialog_run": &gtk.dialogRun, "gtk_file_chooser_native_new": &gtk.chooserNew, "gtk_file_chooser_set_current_name": &gtk.chooserName,
		"gtk_file_chooser_set_current_folder": &gtk.chooserFolder, "gtk_file_chooser_set_do_overwrite_confirmation": &gtk.chooserAsk,
		"gtk_file_chooser_get_uri": &gtk.chooserFile, "gtk_native_dialog_run": &gtk.nativeRun, "gtk_native_dialog_hide": &gtk.nativeHide,
		// Of the libraries GTK stands on; they are found through it.
		"g_set_prgname": &gtk.setProgName, "g_set_application_name": &gtk.setAppName, "g_signal_connect_data": &gtk.connect,
		"g_object_set_property": &gtk.setBoolean, "g_value_init": &gtk.valueInit, "g_value_set_boolean": &gtk.valueSetBool,
		"g_object_unref": &gtk.unref, "g_free": &gtk.free, "g_idle_add": &gtk.idle, "g_get_user_special_dir": &gtk.downloads,
		"gdk_pixbuf_loader_new": &gtk.loaderNew, "gdk_pixbuf_loader_write": &gtk.loaderWrite,
		"gdk_pixbuf_loader_close": &gtk.loaderClose, "gdk_pixbuf_loader_get_pixbuf": &gtk.loaderPixbuf,
		"g_bus_get_sync": &gtk.bus, "g_dbus_connection_call_sync": &gtk.call, "g_dbus_connection_signal_subscribe": &gtk.subscribe,
		"g_variant_parse": &gtk.variantParse, "g_variant_print": &gtk.variantPrint, "g_variant_unref": &gtk.variantUnref,
	})
	from(web, map[string]any{
		"webkit_web_context_new_ephemeral": &gtk.contextNew, "webkit_web_view_new_with_context": &gtk.viewNew,
		"webkit_web_view_load_uri": &gtk.load, "webkit_web_view_get_settings": &gtk.viewSettings,
		"webkit_settings_set_javascript_can_access_clipboard": &gtk.clipboard, "webkit_web_view_set_background_color": &gtk.background,
		"webkit_navigation_policy_decision_get_navigation_action": &gtk.action, "webkit_navigation_action_get_request": &gtk.request,
		"webkit_uri_request_get_uri": &gtk.uri, "webkit_policy_decision_ignore": &gtk.ignore, "webkit_policy_decision_download": &gtk.download,
		"webkit_response_policy_decision_is_mime_type_supported": &gtk.showable, "webkit_download_set_destination": &gtk.destination,
		"webkit_download_set_allow_overwrite": &gtk.overwrite, "webkit_download_cancel": &gtk.cancel,
		"webkit_hit_test_result_context_is_editable": &gtk.editable, "webkit_hit_test_result_context_is_selection": &gtk.selection,
	})
	if missing != "" {
		return fmt.Errorf("%s is missing in the system's GTK or WebKitGTK", missing)
	}
	return nil
})

// begin starts GTK; an error means that there is no screen or no library.
func begin() error {
	if err := loaded(); err != nil {
		return fmt.Errorf("%w: %v", ErrNoWindow, err)
	}
	gtk.setProgName(appID)
	gtk.setAppName("NetToolBox")
	if !gtk.initCheck(0, 0) {
		return fmt.Errorf("%w: there is no screen", ErrNoWindow)
	}
	keepSignals()
	gtk.setIconName(appID)
	return nil
}

// RunWindow shows the UI in a WebKitGTK window and returns when it is closed (or o.Quit fires).
func RunWindow(o WindowOptions) error {
	asked, quit := o.Quit, make(chan struct{}, 1)
	o.Quit = quit
	done := make(chan error, 1)
	go func() { done <- window(o) }()
	select {
	case err := <-done:
		return err
	case <-asked:
		quit <- struct{}{}
	}
	select {
	case <-done:
	case <-time.After(time.Second): // a question on the screen holds it; the program ends all the same
	}
	return nil
}

func window(o WindowOptions) error {
	runtime.LockOSThread() // GTK wants to be called from one thread
	defer runtime.UnlockOSThread()
	if err := begin(); err != nil {
		return err
	}
	followTheme()

	win := gtk.windowNew(0)
	gtk.setTitle(win, o.Title)
	gtk.setSize(win, int32(o.Width), int32(o.Height))
	gtk.minSize(win, 640, 420)
	gtk.setPosition(win, 1) // in the middle
	if p := pixbuf(icon); p != 0 {
		gtk.setIcon(win, p)
	}

	// The address has another port at every start, so nothing the page keeps could be found again: it stays in memory.
	ctx := gtk.contextNew()
	view := gtk.viewNew(ctx)
	gtk.clipboard(gtk.viewSettings(view), true)
	bg := [4]float64{0.07, 0.07, 0.08, 1}
	if !isDark() {
		bg = [4]float64{1, 1, 1, 1}
	}
	gtk.background(view, &bg) // until the page is there

	own, _ := url.Parse(o.URL)
	on := func(object ptr, signal string, f any) { gtk.connect(object, signal, purego.NewCallback(f), 0, 0, 0) }
	open := true
	on(win, "destroy", func(_, _ ptr) ptr {
		open = false
		gtk.mainQuit()
		return 0
	})
	on(view, "decide-policy", func(_, decision ptr, kind int32, _ ptr) ptr {
		const navigate, newWindow, response = 0, 1, 2
		if kind == response {
			if gtk.showable(decision) {
				return 0
			}
			gtk.download(decision)
			return 1
		}
		to := text(gtk.uri(gtk.request(gtk.action(decision))))
		u, err := url.Parse(to)
		if err != nil || kind == navigate && (u.Host == own.Host || u.Scheme != "http" && u.Scheme != "https") {
			return 0
		}
		if u.Scheme == "http" || u.Scheme == "https" { // a page of somebody else belongs into the browser
			openURL(to)
		}
		gtk.ignore(decision)
		return 1
	})
	on(ctx, "download-started", func(_, download, _ ptr) ptr {
		on(download, "decide-destination", func(download, name, _ ptr) ptr {
			if to := askWhere(win, text(name)); to != "" {
				gtk.overwrite(download, true) // it was asked
				gtk.destination(download, to)
			} else {
				gtk.cancel(download)
			}
			return 1
		})
		return 0
	})
	on(view, "context-menu", func(_, _, _, hit, _ ptr) ptr { // Back and Reload are for browsers; Copy and Paste stay
		if gtk.editable(hit) || gtk.selection(hit) {
			return 0
		}
		return 1
	})
	var again time.Time
	on(view, "web-process-terminated", func(_ ptr, _ int32, _ ptr) ptr {
		if time.Since(again) > 30*time.Second { // not over and over
			again = time.Now()
			gtk.load(view, o.URL)
		}
		return 0
	})
	on(view, "load-changed", func(_ ptr, _ int32, _ ptr) ptr {
		keepSignals()
		return 0
	})

	// Everything of GTK happens on this thread, also what others ask for.
	var mu sync.Mutex
	var todo []func()
	idle := purego.NewCallback(func(ptr) ptr {
		mu.Lock()
		list := todo
		todo = nil
		mu.Unlock()
		for _, f := range list {
			f()
		}
		return 0
	})
	do := func(f func()) {
		mu.Lock()
		todo = append(todo, f)
		mu.Unlock()
		gtk.idle(idle, 0)
	}
	closed := make(chan struct{})
	defer close(closed)
	go func() {
		for {
			select {
			case <-o.Quit:
				do(func() {
					if asking != 0 {
						gtk.nativeHide(asking) // or the window would wait for an answer
					}
					if open {
						gtk.destroy(win)
					}
				})
				return
			case <-o.Show:
				do(func() {
					if open {
						gtk.present(win)
					}
				})
			case <-closed:
				return
			}
		}
	}()

	gtk.add(win, view)
	gtk.load(view, o.URL)
	gtk.showAll(win)
	gtk.grabFocus(view)
	windowRuns.Store(true)
	defer windowRuns.Store(false)
	gtk.main()
	return nil
}

var asking ptr // the dialog that is open

// askWhere has somebody choose where a file goes; empty: nowhere. It gives an address (file://...).
func askWhere(win ptr, name string) string {
	const save, accept, downloads = 1, -3, 2
	d := gtk.chooserNew("Save file", win, save, 0, 0)
	defer gtk.unref(d)
	gtk.chooserAsk(d, true)
	if dir := text(gtk.downloads(downloads)); dir != "" {
		gtk.chooserFolder(d, dir)
	}
	gtk.chooserName(d, name)
	asking = d
	answer := gtk.nativeRun(d)
	asking = 0
	if answer != accept {
		return ""
	}
	at := gtk.chooserFile(d)
	defer gtk.free(at)
	return text(at)
}

func openURL(u string) {
	cmd := exec.Command("xdg-open", u)
	if cmd.Start() == nil {
		go cmd.Wait()
	}
}

func pixbuf(png []byte) ptr {
	l := gtk.loaderNew()
	ok := gtk.loaderWrite(l, &png[0], uint64(len(png)), 0)
	if !gtk.loaderClose(l, 0) || !ok {
		return 0
	}
	return gtk.loaderPixbuf(l) // the loader stays, and with it the picture
}

// text copies a string of C.
func text(p ptr) string {
	if p == 0 {
		return ""
	}
	return strings.Clone(unsafe.String((*byte)(at(p)), length(p)))
}

func length(p ptr) (n int) {
	for *(*byte)(unsafe.Add(at(p), n)) != 0 {
		n++
	}
	return n
}

// at: the memory is not Go's, so it neither moves nor goes away under us.
func at(p ptr) unsafe.Pointer { return *(*unsafe.Pointer)(unsafe.Pointer(&p)) }

// --- light or dark ---

const (
	portal     = "org.freedesktop.portal.Desktop"
	portalPath = "/org/freedesktop/portal/desktop"
	portalSet  = "org.freedesktop.portal.Settings"
	appearance = "org.freedesktop.appearance"
)

var dark bool

func isDark() bool { return dark }

func preferDark(on bool) {
	const boolean = 5 << 2 // G_TYPE_BOOLEAN
	dark = on
	var v [3]uint64 // GValue
	p := ptr(unsafe.Pointer(&v))
	gtk.valueInit(p, boolean)
	gtk.valueSetBool(p, on)
	gtk.setBoolean(gtk.settings(), "gtk-application-prefer-dark-theme", p)
	runtime.KeepAlive(&v)
}

// followTheme takes over what the desktop is set to. GTK 3 does not look there by itself, and the page
// gets it from GTK. Without an answer everything stays as the theme of GTK is.
func followTheme() {
	const session = 2
	bus := gtk.bus(session, 0, 0)
	if bus == 0 {
		return
	}
	args := gtk.variantParse(0, "('"+appearance+"', 'color-scheme')", 0, 0, 0)
	if r := gtk.call(bus, portal, portalPath, portalSet, "Read", args, 0, 0, 1000, 0, 0); r != 0 {
		take(r)
		gtk.variantUnref(r)
	}
	gtk.subscribe(bus, portal, portalSet, "SettingChanged", portalPath, appearance, 0,
		purego.NewCallback(func(_, _, _, _, _, values, _ ptr) ptr {
			take(values)
			return 0
		}), 0, 0)
}

// take reads (<<uint32 1>>,) or ('org...', 'color-scheme', <uint32 1>): 1 is dark, 2 light, 0 no wish.
func take(v ptr) {
	p := gtk.variantPrint(v, true)
	defer gtk.free(p)
	s := text(p)
	if strings.Contains(s, "'"+appearance+"'") && !strings.Contains(s, "'color-scheme'") {
		return
	}
	if strings.Contains(s, "uint32 ") {
		preferDark(strings.Contains(s, "uint32 1"))
	}
}

// keepSignals: WebKit sets signal handlers without SA_ONSTACK, and Go ends the program when such a one is
// called on one of its threads.
func keepSignals() {
	const onStack = 0x08000000
	type action struct { // of the kernel, amd64 and arm64
		handler  uintptr
		flags    uint64
		restorer uintptr
		mask     uint64
	}
	for sig := uintptr(1); sig < 32; sig++ {
		var a action
		if _, _, e := syscall.RawSyscall6(syscall.SYS_RT_SIGACTION, sig, 0, uintptr(unsafe.Pointer(&a)), 8, 0, 0); e != 0 || a.handler <= 1 || a.flags&onStack != 0 {
			continue
		}
		a.flags |= onStack
		syscall.RawSyscall6(syscall.SYS_RT_SIGACTION, sig, uintptr(unsafe.Pointer(&a)), 0, 8, 0, 0)
	}
}

// Alert shows an error to someone who started the app without a terminal.
func Alert(title, message string) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if begin() != nil {
		return
	}
	followTheme()
	const failed, closeButton = 3, 2
	escape := strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;")
	d := gtk.dialogNew(0, 0, failed, closeButton, 0)
	gtk.setTitle(d, title)
	gtk.dialogMarkup(d, escape.Replace(message))
	gtk.dialogRun(d)
	gtk.destroy(d)
}
