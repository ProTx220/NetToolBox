package rutos

import "nettoolbox/internal/driver"

var _ driver.Shell = (*session)(nil)

// RutOS takes SSH logins as root, with the password of the web UI's admin.
func (s *session) ShellTarget() driver.ShellTarget {
	return driver.ShellTarget{Host: s.c.base.Hostname(), Port: 22, User: "root", Password: s.c.pass}
}
