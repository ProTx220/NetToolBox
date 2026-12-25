package model

// Client is a host on one of the device's networks, put together from several sources.
type Client struct {
	Name      string      `json:"name,omitempty"`
	IP        string      `json:"ip,omitempty"`
	MAC       string      `json:"mac,omitempty"` // aa:bb:cc:dd:ee:ff
	Vendor    string      `json:"vendor,omitempty"`
	Interface string      `json:"interface,omitempty"`
	State     ClientState `json:"state"`
	Sources   []string    `json:"sources"` // dhcp, arp, scan, wifi
	LeaseSec  *int64      `json:"leaseSec,omitempty"`
	Signal    *float64    `json:"signal,omitempty"` // dBm, for Wi-Fi clients
}

// Neighbor is a network device next to this one, as discovery protocols (MNDP, LLDP, CDP) tell it.
type Neighbor struct {
	Interface   string   `json:"interface"`            // where this device hears it
	RemotePort  string   `json:"remotePort,omitempty"` // the neighbour's own port name (LLDP, CDP)
	Address     string   `json:"address,omitempty"`    // IPv4
	Address6    string   `json:"address6,omitempty"`
	MAC         string   `json:"mac,omitempty"`
	Identity    string   `json:"identity,omitempty"` // its name
	Platform    string   `json:"platform,omitempty"` // MikroTik, Cisco IOS ...
	Board       string   `json:"board,omitempty"`
	Version     string   `json:"version,omitempty"`
	UptimeSec   *int64   `json:"uptimeSec,omitempty"`
	Description string   `json:"description,omitempty"`
	Caps        string   `json:"caps,omitempty"`      // what it is: bridge, router, phone ...
	Protocols   []string `json:"protocols,omitempty"` // mndp, lldp, cdp
}

type ClientState string

const (
	ClientUnknown ClientState = "unknown" // only a lease: nobody has talked to it lately
	ClientOnline  ClientState = "online"  // answers
	ClientIdle    ClientState = "idle"    // was there, not seen for a while
	ClientOffline ClientState = "offline" // asked, no answer
	ClientBlocked ClientState = "blocked" // kept off the network by hand
)

type LogEntry struct {
	ID     string `json:"id"`
	Time   string `json:"time"` // as the device writes it, in its own time zone
	Group  string `json:"group,omitempty"`
	Sender string `json:"sender,omitempty"`
	Text   string `json:"text"`
	Level  string `json:"level"` // info | warning | error
}

type MessageRef struct {
	Modem string `json:"modem"`
	ID    string `json:"id"`
}

type Message struct {
	MessageRef
	Time   string `json:"time"`
	Sender string `json:"sender"`
	Text   string `json:"text"`
	Unread bool   `json:"unread"`
}

type MessageStorage struct {
	Modem string `json:"modem"`
	Used  int    `json:"used"`
	Total int    `json:"total"`
}

type Inbox struct {
	Messages []Message        `json:"messages"`
	Storage  []MessageStorage `json:"storage"` // a full SIM loses new messages
}

func (b Inbox) Unread() int {
	n := 0
	for _, m := range b.Messages {
		if m.Unread {
			n++
		}
	}
	return n
}
