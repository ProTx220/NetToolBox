package model

// Access says how people and programs get into a device.
type Access struct {
	Public   []string  `json:"public,omitempty"` // its addresses that the internet can reach
	Services []Service `json:"services"`         // those that are switched on
	// Looked has every service the driver would have seen: one of these that is not among Services is off.
	Looked []string `json:"looked,omitempty"`
}

// From where a service answers.
const (
	ReachInside   = "inside"   // from its own networks, as far as anybody can tell from its settings
	ReachOutside  = "outside"  // also through the port to the provider, but it has no public address there
	ReachSome     = "some"     // from the internet, for some addresses only
	ReachInternet = "internet" // for anybody on the internet
)

// Service is something that listens on a device.
type Service struct {
	ID        string   `json:"id"` // telnet, ftp, http, https, ssh, api, api-tls, winbox, cli, snmp, dns, proxy, socks, btest, smb
	Name      string   `json:"name"`
	Proto     string   `json:"proto"`
	Port      string   `json:"port"`
	Reach     string   `json:"reach"`
	From      []string `json:"from,omitempty"`      // the only addresses it answers, by its own settings
	Plain     bool     `json:"plain,omitempty"`     // what is sent, passwords included, can be read on the way
	Guessable bool     `json:"guessable,omitempty"` // SNMP: the community everybody tries first
	Write     bool     `json:"write,omitempty"`     // SNMP: settings can be changed with a community
	Unsure    bool     `json:"unsure,omitempty"`    // a firewall rule on the way could not be judged
	Page      []string `json:"page,omitempty"`      // where the settings of the device have it
}
