package exposure

import (
	"strings"

	"nettoolbox/internal/model"
)

// How bad it is that a service can be reached from where it can.
const (
	Danger  = "danger"
	Warning = "warning"
	Fine    = "fine"
)

var reaches = []string{model.ReachInside, model.ReachOutside, model.ReachSome, model.ReachInternet}

func rank(reach string) int {
	for i, r := range reaches {
		if r == reach {
			return i
		}
	}
	return -1
}

const clear = "passwords cross it unencrypted"

// judge says how bad a service is, why, and what to do about it.
func judge(s model.Service) (level, why, fix string) {
	level, why, fix = asSure(s)
	if s.Unsure && s.Reach != model.ReachInside {
		if level == Danger {
			level = Warning
		}
		why = "Only maybe, as one of the firewall rules could not be judged: " + strings.ToLower(why[:1]) + why[1:]
	}
	return level, why, fix
}

func asSure(s model.Service) (level, why, fix string) {
	const closeIt = "Close it from outside in the firewall, or allow only the addresses you work from"
	switch s.Reach {
	case model.ReachInternet:
		switch s.ID {
		case "dns":
			return Danger, "Answers anybody on the internet, which is used to attack others", "Close port 53 from outside in the firewall"
		case "proxy", "socks":
			return Danger, "Lets anybody on the internet go on through this device", "Switch it off, or close it from outside in the firewall"
		case "btest":
			return Danger, "Anybody on the internet can try to fill the line with it", "Switch it off when nobody is measuring"
		case "smb":
			return Danger, "Anybody on the internet can reach the shared files", "Switch it off, or close it from outside in the firewall"
		case "snmp":
			switch {
			case s.Guessable && s.Write:
				return Danger, "Anybody on the internet can change settings with the community everybody tries first", closeIt
			case s.Guessable:
				return Danger, "Anybody on the internet can read it with the community everybody tries first", closeIt
			case s.Plain:
				return Danger, "Anybody on the internet can reach it, and the community crosses it unencrypted", closeIt
			}
		}
		if s.Plain {
			return Danger, "Anybody on the internet can reach it, and " + clear, closeIt
		}
		return Warning, "Anybody on the internet can try passwords on it", "Allow only the addresses you work from, or go in through a VPN"
	case model.ReachSome:
		if s.Plain {
			return Warning, "Some addresses on the internet can reach it, and " + clear, "Go in through a VPN, or use the encrypted way in"
		}
		return Fine, "Only some addresses on the internet can reach it", ""
	case model.ReachOutside:
		if s.Plain {
			return Warning, "Also open on the port to the provider, and " + clear, "Close it from outside"
		}
		return Fine, "Also open on the port to the provider, but without a public address there", ""
	}
	switch {
	case s.Guessable && s.Write:
		return Warning, "Settings can be changed with the community everybody tries first", "Choose another community, and let it only read"
	case s.Guessable:
		return Warning, "Uses the community everybody tries first", "Choose another community"
	case s.ID == "telnet":
		return Warning, "Passwords cross it unencrypted", "Switch it off and use SSH"
	case s.ID == "ftp":
		return Warning, "Passwords cross it unencrypted", "Switch it off and copy files over SSH"
	}
	return Fine, "Only from its own networks", ""
}
