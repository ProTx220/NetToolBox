#pragma once

// RutOS 7.x API endpoints used by the hand-made pages (Overview, Interfaces, Mobile, ...).
// All of them are checked against Teltonika's OpenAPI spec for RutOS 7.20 (API v1.12).
// Everything else (Router settings) comes straight from the spec at run time.
namespace Endpoints {
inline constexpr const char *Login        = "/api/login";
inline constexpr const char *Logout       = "/api/logout";
inline constexpr const char *DeviceStatus = "/api/system/device/status";       // static.model, static.fw_version, mnfinfo.*
inline constexpr const char *DeviceUsage  = "/api/system/device/usage/status"; // uptime_seconds, load.min1, memory.ram_*
inline constexpr const char *Modems       = "/api/modems/status";
inline constexpr const char *Interfaces   = "/api/interfaces/status";
inline constexpr const char *Wireless     = "/api/wireless/interfaces/status";
inline constexpr const char *DhcpLeases   = "/api/dhcp/leases/ipv4/status";
inline constexpr const char *Gps          = "/api/gps/position/status";
inline constexpr const char *Reboot       = "/api/system/actions/reboot";

inline const char *const Known[] = {
    DeviceStatus, Modems, Interfaces, Wireless, DhcpLeases, Gps, Reboot,
    "/api/messages/actions/send", "/api/session/status",
};
} // namespace Endpoints
