package driver

import (
	"context"

	"nettoolbox/internal/model"
)

// ControllerSession: a device that manages others (a UniFi console). They go into the inventory with a
// link to it, and their sessions work through this one, so they share its login and what it answered.
type ControllerSession interface {
	Session
	// Managed lists the devices the controller has adopted.
	Managed(ctx context.Context) ([]ManagedDevice, error)
	// OpenManaged gives the session of one of them. It talks to nobody yet.
	OpenManaged(ref string) (Session, error)
}

type ManagedDevice struct {
	Ref      string      `json:"ref"` // names it on this controller, for good
	Name     string      `json:"name"`
	Site     string      `json:"site,omitempty"` // the controller's own division, as it is called there
	Kind     string      `json:"kind"`           // access point, switch, gateway ...
	Model    string      `json:"model"`
	MAC      string      `json:"mac,omitempty"`
	Address  string      `json:"address,omitempty"`
	Firmware string      `json:"firmware,omitempty"`
	State    model.State `json:"state"`
	Customer string      `json:"customer,omitempty"` // whose place it is at, in a provider's network: not added unless asked
	Note     string      `json:"note,omitempty"`     // why it is not online
}
