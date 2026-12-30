//go:build linux && !desktop

package desktop

type busPopups struct{}

func (busPopups) show(PopupOptions, Popup) error { return errNoPopups }
