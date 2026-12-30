//go:build !windows && !linux

package desktop

type popups struct{}

func (p *Popups) Show(Popup) error { return errNoPopups }
func (p *Popups) Close()           {}
