package routeros

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"
	"time"

	"nettoolbox/internal/config"
	"nettoolbox/internal/driver"
	"nettoolbox/internal/drivers/routeros/api"
	"nettoolbox/internal/model"
)

// RouterOS packages. A change is only scheduled: enable, disable, uninstall wait for a restart, which
// /system/package/apply-changes makes (RouterOS 7.18+; before it, and on RouterOS 6, a plain reboot).
// Extra packages from MikroTik's server (container, zerotier, ...) are listed once check-for-updates has
// run, flagged "available"; enabling one and applying the changes downloads and installs it. Packages
// follow the RouterOS version, so they are updated with RouterOS on the Maintenance tab, and a package
// file cannot be sent through the API.

var _ driver.PackageManager = (*session)(nil)

// What the packages are for, in a line; RouterOS itself says nothing about them.
var packageText = map[string]string{
	"routeros":       "RouterOS itself: the system, routing, firewall, VPN and most features",
	"system":         "The RouterOS system itself",
	"container":      "Runs containers (OCI images, as Docker makes) on the router",
	"wifi-qcom":      "Wi-Fi driver for 802.11ax radios",
	"wifi-qcom-ac":   "Wi-Fi driver of the wifi menu for 802.11ac radios",
	"wireless":       "The older Wi-Fi driver (the wireless menu)",
	"zerotier":       "ZeroTier virtual networks",
	"iot":            "IoT: Bluetooth, MQTT, Modbus and LoRa gateways",
	"gps":            "GPS receivers",
	"lora":           "LoRaWAN gateway",
	"ups":            "UPS monitoring",
	"calea":          "Lawful interception data collection (CALEA)",
	"rose-storage":   "Storage: SMB, NFS, iSCSI and NVMe over TCP, RAID",
	"tr069-client":   "TR-069 remote management client",
	"user-manager":   "User Manager: RADIUS server for hotspot and PPP users",
	"dude":           "The Dude network monitor server",
	"extra-nic":      "Drivers for more network cards (x86, CHR)",
	"switch-marvell": "Support for Marvell switch chips",
	"openflow":       "OpenFlow switching",
	"ntp":            "NTP server and client",
	"hotspot":        "HotSpot captive portal",
	"ppp":            "PPP, PPPoE, L2TP, PPTP and SSTP",
	"dhcp":           "DHCP server and client",
	"security":       "IPsec, SSH and secure WinBox",
	"routing":        "Dynamic routing: OSPF, BGP, RIP",
	"ipv6":           "IPv6",
	"advanced-tools": "Tools: netwatch, ping speed, traffic generator and more",
	"mpls":           "MPLS and VPLS",
	"multicast":      "Multicast routing (PIM)",
	"lte":            "LTE modems",
}

// The system package: RouterOS 7 "routeros", RouterOS 6 "system" (or "routeros-<arch>", the bundle).
func requiredPackage(name string) bool {
	return name == "routeros" || name == "system" || strings.HasPrefix(name, "routeros-")
}

func (s *session) Packages(ctx context.Context, refresh bool) ([]model.Package, error) {
	if refresh {
		cctx, cancel := context.WithTimeout(ctx, 40*time.Second)
		_, err := s.run(cctx, "/system/package/update/check-for-updates")
		cancel()
		var te *api.Error
		switch {
		case errors.As(err, &te):
			return nil, &config.WriteError{Message: "MikroTik's server: " + te.Message}
		case err != nil && ctx.Err() == nil && !errors.Is(err, driver.ErrUnreachable):
			return nil, &config.WriteError{Message: "No answer from MikroTik's server in time. The router needs internet for it."}
		case err != nil:
			return nil, err
		}
	}
	items, err := s.run(ctx, "/system/package/print")
	if err != nil {
		return nil, writeError(err)
	}
	out := make([]model.Package, 0, len(items))
	for _, it := range items {
		out = append(out, packageOf(it))
	}
	rank := func(p model.Package) int {
		switch {
		case p.Required:
			return 0
		case p.State == model.PackageAvailable:
			return 2
		}
		return 1
	}
	slices.SortStableFunc(out, func(a, b model.Package) int {
		if d := rank(a) - rank(b); d != 0 {
			return d
		}
		return strings.Compare(a.Name, b.Name)
	})
	return out, nil
}

func packageOf(it map[string]string) model.Package {
	name := it["name"]
	p := model.Package{ID: name, Name: name, Description: packageText[name], Required: requiredPackage(name), Staged: true}
	version := firstWord(it["version"])
	switch {
	case yes(it["available"]):
		p.State, p.Version, p.Size = model.PackageAvailable, version, sizeOf(it["size"])
	case yes(it["disabled"]):
		p.State, p.Installed, p.InstalledSize = model.PackageDisabled, version, sizeOf(it["size"])
	default:
		p.State, p.Installed, p.InstalledSize = model.PackageInstalled, version, sizeOf(it["size"])
	}
	sch := strings.ToLower(it["scheduled"])
	switch {
	case sch == "":
	case strings.Contains(sch, "uninstall"):
		p.Pending = model.PackageActRemove
	case strings.Contains(sch, "disable"):
		p.Pending = model.PackageActDisable
	case p.State == model.PackageAvailable:
		p.Pending = model.PackageActInstall // "scheduled for enable", "Use apply-changes to proceed with install"
	case strings.Contains(sch, "enable"):
		p.Pending = model.PackageActEnable
	}
	return p
}

// firstWord: "7.25.3" of "7.25.3 (stable)"; nothing of nothing (a package that is not installed has no version).
func firstWord(v string) string {
	v, _, _ = strings.Cut(strings.TrimSpace(v), " ")
	return v
}

// sizeOf reads "11.0MiB", "740.0KiB" or plain bytes.
func sizeOf(v string) int64 {
	v = strings.TrimSpace(v)
	mult := 1.0
	for _, u := range []struct {
		s string
		m float64
	}{{"KiB", 1 << 10}, {"MiB", 1 << 20}, {"GiB", 1 << 30}} {
		if strings.HasSuffix(v, u.s) {
			v, mult = strings.TrimSuffix(v, u.s), u.m
		}
	}
	f, err := strconv.ParseFloat(v, 64)
	if err != nil || f < 0 {
		return 0
	}
	return int64(f * mult)
}

var packageCommands = map[model.PackageAction]string{
	model.PackageActInstall: "enable", model.PackageActEnable: "enable", model.PackageActDisable: "disable",
	model.PackageActRemove: "uninstall", model.PackageActCancel: "unschedule",
}

func (s *session) PackageAction(ctx context.Context, id string, a model.PackageAction) error {
	switch a {
	case model.PackageActApply:
		return s.applyPackages(ctx)
	case model.PackageActUpdate:
		return &config.WriteError{Message: "Packages are updated together with RouterOS, on the Maintenance tab"}
	case model.PackageActInstallFile, model.PackageActDiscard:
		return &config.WriteError{Message: "A package file goes to a MikroTik router through WinBox or FTP: the RouterOS API cannot send files"}
	}
	cmd, ok := packageCommands[a]
	if !ok {
		return &config.WriteError{Message: "This change is not possible here"}
	}
	items, err := s.run(ctx, "/system/package/print", "?name="+id)
	if err != nil {
		return writeError(err)
	}
	if len(items) == 0 {
		return &config.WriteError{Message: "No such package: " + id}
	}
	p := packageOf(items[0])
	switch {
	case p.Required && (a == model.PackageActRemove || a == model.PackageActDisable):
		return &config.WriteError{Message: "RouterOS cannot work without " + id}
	case a == model.PackageActInstall && p.State != model.PackageAvailable:
		return &config.WriteError{Message: id + " is already installed"}
	}
	_, err = s.run(ctx, "/system/package/"+cmd, "=numbers="+items[0][".id"])
	return writeError(err)
}

// applyPackages restarts the router to carry out the scheduled changes; apply-changes also downloads
// the packages to install first.
func (s *session) applyPackages(ctx context.Context) error {
	_, err := s.run(ctx, "/system/package/apply-changes")
	var te *api.Error
	switch {
	case err == nil, errors.Is(err, driver.ErrUnreachable): // the router drops the connection as it restarts
		return nil
	case errors.As(err, &te) && strings.Contains(te.Message, "no such command"): // before 7.18
		return s.Reboot(ctx)
	}
	return writeError(err)
}
