#
# REST API for Starlink telemetry:
#   GET /api/starlink/status, GET /api/starlink/history  (runs starlinkctl)
#   GET|PUT /api/starlink_c/config/main                  (/etc/config/starlink)
#
include $(TOPDIR)/rules.mk

APP_TITLE:=VuCI API for Starlink telemetry
APP_DEPENDS:=+starlink-telemetry +libuci-lua +luci-lib-jsonc +luci-lib-nixio
PKG_VERSION:=1.1.0
CLOSED_GPL_INSTALL:=y

include ../api.mk

# call BuildPackage - OpenWrt buildroot signature
