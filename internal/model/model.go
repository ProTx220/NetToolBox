// Package model is the vendor-neutral picture of a device that every driver fills in and the UI shows.
// Optional numbers are pointers: nil means "this device does not report it", never zero.
package model

import "time"

// Facts change rarely: identity, hardware, firmware.
type Facts struct {
	Vendor   string            `json:"vendor"`
	Model    string            `json:"model"`
	Hostname string            `json:"hostname,omitempty"`
	Serial   string            `json:"serial,omitempty"`
	MAC      string            `json:"mac,omitempty"`
	Firmware string            `json:"firmware,omitempty"`
	Kernel   string            `json:"kernel,omitempty"`
	Address  string            `json:"address,omitempty"`  // where it is now, for a device reached through its controller
	Gateway  string            `json:"gateway,omitempty"`  // of its default route: an address, or the name of a port
	Location string            `json:"location,omitempty"` // what its GPS tells: "50.45011, 30.52341"
	CPUCount int               `json:"cpuCount,omitempty"`
	Locating *bool             `json:"locating,omitempty"` // it blinks so that somebody finds it; nil: it cannot tell
	Extra    map[string]string `json:"extra,omitempty"`    // vendor details shown as-is (board, batch, build date...)
}

// Health is what a poll measures.
type Health struct {
	UptimeSec  int64    `json:"uptimeSec"`
	Load1      *float64 `json:"load1,omitempty"`
	Load5      *float64 `json:"load5,omitempty"`
	Load15     *float64 `json:"load15,omitempty"`
	CPUPct     *float64 `json:"cpuPct,omitempty"`
	MemPct     *float64 `json:"memPct,omitempty"`
	MemTotalMB *float64 `json:"memTotalMB,omitempty"`
	MemUsedMB  *float64 `json:"memUsedMB,omitempty"`
	TempC      *float64 `json:"tempC,omitempty"`
}

type Interface struct {
	ID        string   `json:"id"`
	Name      string   `json:"name"` // OS device name: br-lan, eth1, ether1
	Type      string   `json:"type,omitempty"`
	Proto     string   `json:"proto,omitempty"`
	MAC       string   `json:"mac,omitempty"`
	Up        bool     `json:"up"`
	Addrs     []string `json:"addrs,omitempty"`
	RxBytes   uint64   `json:"rxBytes"`
	TxBytes   uint64   `json:"txBytes"`
	UptimeSec int64    `json:"uptimeSec,omitempty"`
	SpeedMbps int      `json:"speedMbps,omitempty"` // link speed of a port that is up
	PoEWatts  *float64 `json:"poeWatts,omitempty"`  // what the port feeds; nil: the port has no PoE
	Feeds     bool     `json:"feeds,omitempty"`     // something lives on its PoE, however much it takes
	PoEMode   string   `json:"poeMode,omitempty"`   // auto, off ...: what is set, when it can be changed from here
	Uplink    bool     `json:"uplink,omitempty"`    // the port towards the rest of the network
	// Filled by the monitor from two polls in a row (bit/s), unless the driver knows them.
	RxBps *float64 `json:"rxBps,omitempty"`
	TxBps *float64 `json:"txBps,omitempty"`
	// CountedAt is when the counters were read, if that was not just now (a controller hears from its
	// devices now and then). Two polls with the same counters say nothing about the rate.
	CountedAt time.Time `json:"-"`
	Index     int       `json:"-"`                   // ifIndex, by which its SNMP traps name it; 0: not known
	Uncounted bool      `json:"uncounted,omitempty"` // the device does not tell the bytes
}

// Radio is one radio of a Wi-Fi access point.
type Radio struct {
	ID         string   `json:"id"`
	Band       string   `json:"band"` // "2.4 GHz"
	Channel    int      `json:"channel,omitempty"`
	WidthMHz   int      `json:"widthMHz,omitempty"`
	TxPowerDBm *float64 `json:"txPowerDbm,omitempty"`
	Clients    int      `json:"clients"`
	// Links over a distance
	FrequencyMHz float64  `json:"frequencyMHz,omitempty"`
	SignalDBm    *float64 `json:"signalDbm,omitempty"` // of the other end
	DownMbps     *float64 `json:"downMbps,omitempty"`  // what the link can carry
	UpMbps       *float64 `json:"upMbps,omitempty"`
	DistanceM    *float64 `json:"distanceM,omitempty"`
	QualityPct   *float64 `json:"qualityPct,omitempty"`   // CCQ: how much gets through without repeating
	Rates        bool     `json:"rates,omitempty"`        // DownMbps and UpMbps are the rates of the radio, of which less gets through
	BusyPct      *float64 `json:"busyPct,omitempty"`      // how much of the time the channel is in use, by anyone
	Satisfaction *float64 `json:"satisfaction,omitempty"` // the vendor's score of the clients' experience, %
}

// Modem is a cellular modem with its SIM and signal.
type Modem struct {
	ID       string   `json:"id"`
	Name     string   `json:"name,omitempty"`
	Model    string   `json:"model,omitempty"`
	State    string   `json:"state,omitempty"`
	Operator string   `json:"operator,omitempty"`
	Network  string   `json:"network,omitempty"` // LTE, 5G-NSA ...
	Band     string   `json:"band,omitempty"`
	CellID   string   `json:"cellId,omitempty"`
	SIM      int      `json:"sim,omitempty"`
	SIMState string   `json:"simState,omitempty"`
	IMEI     string   `json:"imei,omitempty"`
	ICCID    string   `json:"iccid,omitempty"`
	RSRP     *float64 `json:"rsrp,omitempty"` // dBm
	RSRQ     *float64 `json:"rsrq,omitempty"` // dB
	RSSI     *float64 `json:"rssi,omitempty"` // dBm
	SINR     *float64 `json:"sinr,omitempty"` // dB
	TempC    *float64 `json:"tempC,omitempty"`
}

// Connected reports whether the modem has a data connection.
func (m Modem) Connected() bool {
	s := lower(m.State)
	return contains(s, "connected") && !contains(s, "disconnected")
}

type State string

const (
	StateUnknown    State = "unknown"
	StateOnline     State = "online"
	StateOffline    State = "offline"     // no answer
	StateAuthFailed State = "auth_failed" // answers, but the login is refused
	StateError      State = "error"       // answers with an error we do not understand
	// StateNoController: known only through its controller, and that does not answer. The device itself
	// may be fine, so it is no trouble of its own.
	StateNoController State = "no_controller"
)

// Issue is one thing that needs attention on a device.
type Issue struct {
	Kind  string    `json:"kind"` // offline, login, error, signal, cpu, load, memory
	Level string    `json:"level"`
	Text  string    `json:"text"`
	Since time.Time `json:"since"`
}

const (
	LevelFault = "fault" // the device is not there
	LevelWarn  = "warn"
)

// Snapshot is one poll of one device: the unit the monitor stores and the UI receives.
type Snapshot struct {
	DeviceID   string      `json:"deviceId"`
	State      State       `json:"state"`
	Error      string      `json:"error,omitempty"`
	CheckedAt  time.Time   `json:"checkedAt"`
	Since      time.Time   `json:"since,omitzero"`   // in this state since; as far as this run of the app has seen
	Misses     int         `json:"misses,omitempty"` // polls in a row that failed while the device still counts as online
	Issues     []Issue     `json:"issues,omitempty"`
	LatencyMs  int64       `json:"latencyMs,omitempty"`
	Caps       []string    `json:"caps,omitempty"`
	Facts      *Facts      `json:"facts,omitempty"`
	Health     *Health     `json:"health,omitempty"`
	Interfaces []Interface `json:"interfaces,omitempty"`
	Modems     []Modem     `json:"modems,omitempty"`
	Radios     []Radio     `json:"radios,omitempty"`
	Clients    *int        `json:"clients,omitempty"` // how many are connected, when the device says so
	Unread     *int        `json:"unread,omitempty"`  // unread SMS
}

func F(v float64) *float64 { return &v }
