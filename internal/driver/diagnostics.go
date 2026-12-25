package driver

import (
	"context"

	"nettoolbox/internal/model"
)

// Diagnoser runs network tests on the device, so they show what the device sees.
// A host that does not answer is a result, not an error.
type Diagnoser interface {
	Ping(ctx context.Context, host string, ipv6 bool) (model.Ping, error)
	Traceroute(ctx context.Context, host string, ipv6 bool) (model.Trace, error)
	Lookup(ctx context.Context, host string) (model.Lookup, error)
}

// SpeedTester: the device measures its own internet speed.
type SpeedTester interface {
	// SpeedServers lists servers near the device; search asks for other ones.
	SpeedServers(ctx context.Context, search string) ([]model.SpeedServer, error)
	SpeedStart(ctx context.Context, url string) error
	SpeedStatus(ctx context.Context) (model.SpeedStatus, error)
}
