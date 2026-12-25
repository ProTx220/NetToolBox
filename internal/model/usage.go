package model

import "time"

// UsagePeriod is how far back data usage goes, and so how it is split: by hour, day or month.
type UsagePeriod string

const (
	UsageDay   UsagePeriod = "day"   // last 24 hours, by hour
	UsageWeek  UsagePeriod = "week"  // last 7 days, by day
	UsageMonth UsagePeriod = "month" // last 30 days, by day
	UsageTotal UsagePeriod = "total" // everything kept, by month
)

func (p UsagePeriod) Valid() bool {
	switch p {
	case UsageDay, UsageWeek, UsageMonth, UsageTotal:
		return true
	}
	return false
}

// UsageSource is what data usage can be counted for: all of it, a modem, a SIM card.
type UsageSource struct {
	ID    string `json:"id"` // "" = everything the device counts
	Label string `json:"label"`
	Of    string `json:"of,omitempty"` // the source this one is part of
}

// UsagePoint is the data used in one hour, day or month, starting at Time.
type UsagePoint struct {
	Time time.Time `json:"time"`
	Rx   float64   `json:"rx"` // bytes received
	Tx   float64   `json:"tx"` // bytes sent
}

// UsageLimit is a data plan limit the device keeps for one connection.
type UsageLimit struct {
	Label    string     `json:"label"`
	Enabled  bool       `json:"enabled"`
	Limit    float64    `json:"limit"` // bytes
	Used     float64    `json:"used"`
	Warn     float64    `json:"warn,omitempty"` // bytes: an SMS warning goes out above it
	ResetsAt *time.Time `json:"resetsAt,omitempty"`
}
