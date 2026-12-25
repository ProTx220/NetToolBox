package model

import "time"

// Ping is one run of ping on a device.
type Ping struct {
	Address  string      `json:"address,omitempty"` // what the name stands for
	Sent     int         `json:"sent"`
	Received int         `json:"received"`
	Replies  []PingReply `json:"replies"` // one for every packet sent, in order
	Problem  string      `json:"problem,omitempty"`
	Output   string      `json:"output,omitempty"` // as the device printed it
}

type PingReply struct {
	Ms *float64 `json:"ms"` // nil = lost
}

// Trace is the way packets take to a host.
type Trace struct {
	Address string `json:"address,omitempty"`
	Hops    []Hop  `json:"hops"`
	Reached bool   `json:"reached"`
	Problem string `json:"problem,omitempty"`
	Output  string `json:"output,omitempty"`
}

type Hop struct {
	N     int        `json:"n"`
	Nodes []HopNode  `json:"nodes"` // several when packets take different ways, none when nobody answers
	Times []*float64 `json:"times"` // ms; nil = no answer
	Note  string     `json:"note,omitempty"`
}

type HopNode struct {
	Address string `json:"address"`
	Name    string `json:"name,omitempty"`
}

// Lookup is what the device's DNS says about a name or an address.
type Lookup struct {
	Server  string      `json:"server,omitempty"`
	Answers []DNSAnswer `json:"answers"`
	Problem string      `json:"problem,omitempty"`
	Output  string      `json:"output,omitempty"`
}

type DNSAnswer struct {
	Name  string `json:"name"`
	Type  string `json:"type"` // A, AAAA, CNAME, PTR
	Value string `json:"value"`
}

type SpeedServer struct {
	URL      string   `json:"url"`
	Name     string   `json:"name"` // who runs it
	Place    string   `json:"place,omitempty"`
	Km       *float64 `json:"km,omitempty"`
	Selected bool     `json:"selected"` // the one the device would take
}

type SpeedPhase string

const (
	SpeedIdle       SpeedPhase = "idle"
	SpeedConnecting SpeedPhase = "connecting"
	SpeedDownload   SpeedPhase = "download"
	SpeedUpload     SpeedPhase = "upload"
	SpeedDone       SpeedPhase = "done"
	SpeedFailed     SpeedPhase = "failed"
)

// SpeedStatus is how far the device's speed test is.
type SpeedStatus struct {
	Phase      SpeedPhase `json:"phase"`
	Text       string     `json:"text,omitempty"` // the device's own word for it
	DownBps    float64    `json:"downBps"`        // bit/s
	UpBps      float64    `json:"upBps"`
	DownBytes  float64    `json:"downBytes"`
	UpBytes    float64    `json:"upBytes"`
	WAN        string     `json:"wan,omitempty"` // the interface it went through
	ISP        string     `json:"isp,omitempty"`
	ExternalIP string     `json:"externalIp,omitempty"`
}

// SpeedResult is a finished test.
type SpeedResult struct {
	Time       time.Time `json:"time"`
	Server     string    `json:"server"`
	DownBps    float64   `json:"downBps"`
	UpBps      float64   `json:"upBps"`
	DownBytes  float64   `json:"downBytes"`
	UpBytes    float64   `json:"upBytes"`
	WAN        string    `json:"wan,omitempty"`
	ISP        string    `json:"isp,omitempty"`
	ExternalIP string    `json:"externalIp,omitempty"`
}
