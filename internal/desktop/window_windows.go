//go:build windows

package desktop

import (
	"syscall"
	"unsafe"

	"github.com/jchv/go-webview2"
	"golang.org/x/sys/windows/registry"
)

// RunWindow shows the UI in a WebView2 window and returns when it is closed (or o.Quit fires).
// WebView2 ships with Windows 10 / 11; without it this returns ErrNoWindow.
func RunWindow(o WindowOptions) error {
	w := webview2.NewWithOptions(webview2.WebViewOptions{
		DataPath:  o.DataDir,
		AutoFocus: true,
		WindowOptions: webview2.WindowOptions{
			Title:  o.Title,
			Width:  uint(o.Width),
			Height: uint(o.Height),
			IconId: 1, // RT_GROUP_ICON #1 from cmd/nettoolbox/winres (build.ps1 builds it into the exe)
			Center: true,
		},
	})
	if w == nil {
		return ErrNoWindow
	}
	defer w.Destroy()

	if systemUsesDarkTheme() {
		darkTitleBar(uintptr(w.Window()))
	}
	w.SetSize(640, 420, webview2.HintMin)

	// Windows wants these from the window's own thread.
	closed := make(chan struct{})
	defer close(closed)
	go func() {
		for {
			select {
			case <-o.Quit:
				w.Dispatch(w.Terminate)
				return
			case <-o.Show:
				w.Dispatch(func() { toFront(uintptr(w.Window())) })
			case <-closed:
				return
			}
		}
	}()
	w.Navigate(o.URL)
	w.Run()
	return nil
}

func toFront(hwnd uintptr) {
	user32 := syscall.NewLazyDLL("user32.dll")
	if min, _, _ := user32.NewProc("IsIconic").Call(hwnd); min != 0 {
		const swRestore = 9
		user32.NewProc("ShowWindow").Call(hwnd, swRestore)
	}
	user32.NewProc("SetForegroundWindow").Call(hwnd)
}

// Alert shows an error to someone who started the app without a terminal.
func Alert(title, text string) {
	t, err1 := syscall.UTF16PtrFromString(title)
	m, err2 := syscall.UTF16PtrFromString(text)
	if err1 != nil || err2 != nil {
		return
	}
	const iconError, setForeground = 0x10, 0x10000
	syscall.NewLazyDLL("user32.dll").NewProc("MessageBoxW").Call(0,
		uintptr(unsafe.Pointer(m)), uintptr(unsafe.Pointer(t)), iconError|setForeground)
}

func systemUsesDarkTheme() bool {
	k, err := registry.OpenKey(registry.CURRENT_USER,
		`Software\Microsoft\Windows\CurrentVersion\Themes\Personalize`, registry.QUERY_VALUE)
	if err != nil {
		return false
	}
	defer k.Close()
	v, _, err := k.GetIntegerValue("AppsUseLightTheme")
	return err == nil && v == 0
}

// darkTitleBar matches the window frame to the dark UI (DWMWA_USE_IMMERSIVE_DARK_MODE, Windows 10 20H1+).
func darkTitleBar(hwnd uintptr) {
	const dwmwaUseImmersiveDarkMode = 20
	on := int32(1)
	syscall.NewLazyDLL("dwmapi.dll").NewProc("DwmSetWindowAttribute").Call(
		hwnd, dwmwaUseImmersiveDarkMode, uintptr(unsafe.Pointer(&on)), unsafe.Sizeof(on))
}
