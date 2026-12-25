package driver

import (
	"context"

	"nettoolbox/internal/model"
)

// ClientLister: who is on the device's networks.
type ClientLister interface {
	Clients(ctx context.Context) ([]model.Client, error)
}

// NeighborLister: devices next to this one that discovery protocols (MNDP, LLDP, CDP) announce.
type NeighborLister interface {
	Neighbors(ctx context.Context) ([]model.Neighbor, error)
}

// AccessReader: which services the device runs, and who can reach them.
type AccessReader interface {
	Access(ctx context.Context) (model.Access, error)
}

// ClientScanner: let the device probe its LAN for hosts that use no DHCP. What a scan found
// shows up in Clients for a while.
type ClientScanner interface {
	ScanStart(ctx context.Context) error
	ScanStatus(ctx context.Context) (ScanStatus, error)
}

type ScanStatus struct {
	Running bool `json:"running"`
	Found   int  `json:"found"`
}

// Waker sends a Wake-on-LAN packet from the device into its LAN.
type Waker interface {
	Wake(ctx context.Context, mac, name string) error
}

// ClientController: a client can be put off the network.
type ClientController interface {
	// ClientBlock keeps a client off the network, or lets it back.
	ClientBlock(ctx context.Context, mac string, block bool) error
	// ClientReconnect drops a Wi-Fi client, which then connects anew.
	ClientReconnect(ctx context.Context, mac string) error
}

// PoEController switches the power a port gives (model.Interface.PoEMode).
type PoEController interface {
	PoESet(ctx context.Context, port string, on bool) error
	// PoECycle takes the power off for a moment, which restarts what hangs on the port.
	PoECycle(ctx context.Context, port string) error
}

// Locator: the device can blink so that somebody finds it (model.Facts.Locating).
type Locator interface {
	Locate(ctx context.Context, on bool) error
}

type LogQuery struct {
	Group  string // one of LogGroups, "" = all
	Search string // searched on the device
	Limit  int    // newest entries
}

type LogReader interface {
	LogGroups() []string
	Log(ctx context.Context, q LogQuery) ([]model.LogEntry, error) // newest first
}

// Messenger: SMS of the device's modems.
type Messenger interface {
	Messages(ctx context.Context) (model.Inbox, error) // newest first
	MessageRead(ctx context.Context, m model.MessageRef) error
	// MessageSend returns how many SMS it took.
	MessageSend(ctx context.Context, modem, number, text string) (int, error)
	MessagesDelete(ctx context.Context, list []model.MessageRef) error
}

// UsageReader: data the device counted, by connection.
type UsageReader interface {
	UsageSources(ctx context.Context) ([]model.UsageSource, error)
	Usage(ctx context.Context, source string, p model.UsagePeriod) ([]model.UsagePoint, error) // oldest first
	UsageLimits(ctx context.Context) ([]model.UsageLimit, error)
}
