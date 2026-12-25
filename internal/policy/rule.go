package policy

import (
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"nettoolbox/internal/model"
)

// What a rule asks for.
const (
	Service  = "service"  // Services are not open further than Reach
	Backup   = "backup"   // there is one not older than Days
	Update   = "update"   // no newer firmware has been offered for more than Days
	Version  = "version"  // the firmware is Version or newer
	Weakness = "weakness" // no known vulnerability used in attacks, or rated Score and higher
	Template = "template" // the settings are as the watched templates say
)

// Off as Reach: the service is not to run at all.
const Off = "off"

// Rule is one sentence of the policy.
type Rule struct {
	ID   string `json:"id"`
	Kind string `json:"kind"`
	// What it is about; empty: everything.
	Sites   []string `json:"sites,omitempty"`
	Drivers []string `json:"drivers,omitempty"`

	Services []string `json:"services,omitempty"`
	Reach    string   `json:"reach,omitempty"` // off, inside, some
	Days     int      `json:"days,omitempty"`
	Version  string   `json:"version,omitempty"`
	Score    float64  `json:"score,omitempty"`

	Except []Exception `json:"except,omitempty"`
}

// Exception: this device may break the rule.
type Exception struct {
	Device string    `json:"device"`
	Note   string    `json:"note"`
	By     string    `json:"by,omitempty"`
	At     time.Time `json:"at"`
}

// ServiceNames has the services a rule can be about.
var ServiceNames = map[string]string{
	"telnet": "Telnet", "ftp": "FTP", "http": "web pages without encryption", "https": "web pages over HTTPS", "ssh": "SSH",
	"api": "the API without encryption", "api-tls": "the API over TLS", "winbox": "WinBox", "cli": "the CLI in the browser", "snmp": "SNMP",
	"dns": "the DNS server", "proxy": "the web proxy", "socks": "the SOCKS proxy", "btest": "the bandwidth test server", "smb": "SMB file sharing",
}

func named(services []string) string {
	names := make([]string, len(services))
	for i, s := range services {
		names[i] = ServiceNames[s]
	}
	return upper(and(names))
}

func upper(s string) string {
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}

// and: "Telnet, FTP and SNMP".
func and(names []string) string {
	n := len(names)
	if n < 2 {
		return strings.Join(names, "")
	}
	return strings.Join(names[:n-1], ", ") + " and " + names[n-1]
}

func days(n int) string {
	if n == 1 {
		return "a day"
	}
	return fmt.Sprintf("%d days", n)
}

func score(v float64) string { return strconv.FormatFloat(v, 'f', -1, 64) }

// Title is the rule in words.
func (r Rule) Title() string {
	switch r.Kind {
	case Service:
		return named(r.Services) + map[string]string{Off: ": switched off", model.ReachInside: ": only from inside the network",
			model.ReachSome: ": not for the whole internet"}[r.Reach]
	case Backup:
		return "A backup not older than " + days(r.Days)
	case Update:
		return "New firmware installed within " + days(r.Days)
	case Version:
		return "Firmware " + r.Version + " or newer"
	case Weakness:
		return "No vulnerabilities used in attacks or rated " + score(r.Score) + " or higher"
	case Template:
		return "Settings as in the watched templates"
	}
	return r.Kind
}

// check tidies a rule somebody wrote: only what belongs to its kind stays.
func (r Rule) check() (Rule, error) {
	out := Rule{ID: r.ID, Kind: r.Kind, Sites: tidy(r.Sites), Drivers: tidy(r.Drivers), Except: r.Except}
	switch r.Kind {
	case Service:
		out.Services, out.Reach = tidy(r.Services), r.Reach
		if len(out.Services) == 0 {
			return r, errors.New("choose at least one service")
		}
		for _, s := range out.Services {
			if ServiceNames[s] == "" {
				return r, fmt.Errorf("there is no service %q", s)
			}
		}
		if !slices.Contains([]string{Off, model.ReachInside, model.ReachSome}, r.Reach) {
			return r, errors.New("say from where the services may be reached")
		}
	case Backup, Update:
		if out.Days = r.Days; r.Days < 1 || r.Days > 3650 {
			return r, errors.New("the number of days is between 1 and 3650")
		}
	case Version:
		out.Version = strings.TrimSpace(r.Version)
		if !strings.ContainsAny(out.Version, "0123456789") || utf8.RuneCountInString(out.Version) > 60 {
			return r, errors.New("write a version, such as 7.16.2")
		}
		if len(out.Drivers) != 1 { // the numbers of one maker say nothing about those of another
			return r, errors.New("a version is about one type of device; choose which")
		}
	case Weakness:
		if out.Score = r.Score; !(r.Score >= 0.1 && r.Score <= 10) {
			return r, errors.New("the score is between 0.1 and 10")
		}
	case Template:
	default:
		return r, errors.New("there is no such kind of rule")
	}
	return out, nil
}

func tidy(list []string) []string {
	var out []string
	for _, v := range list {
		if v = strings.TrimSpace(v); v != "" && !slices.Contains(out, v) {
			out = append(out, v)
		}
	}
	return out
}
