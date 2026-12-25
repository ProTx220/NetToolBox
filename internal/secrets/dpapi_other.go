//go:build !windows

package secrets

import "errors"

// Linux desktop: the key file is readable by its owner only. The desktop keyring (Secret Service)
// can wrap it later, as TeltoBox did for passwords.
const canProtect = false

func protectKey([]byte) ([]byte, error) { return nil, errors.New("not available") }
func unprotectKey([]byte) ([]byte, error) {
	return nil, errors.New("DPAPI key on a non-Windows system")
}
