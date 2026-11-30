#
# starlink-telemetry: starlinkctl - Starlink dish telemetry over its local gRPC API.
# Uses the firmware's libcurl (built with nghttp2 => HTTP/2 cleartext for gRPC).
# SPDX-License-Identifier: MIT
#
include $(TOPDIR)/rules.mk

PKG_NAME:=starlink-telemetry
PKG_VERSION:=1.1.0
PKG_RELEASE:=1
PKG_LICENSE:=MIT
PKG_MAINTAINER:=RUT260 SDK

include $(INCLUDE_DIR)/package.mk

define Package/starlink-telemetry
  SECTION:=utils
  CATEGORY:=RUT260 SDK
  TITLE:=Starlink dish telemetry (gRPC client)
  DEPENDS:=+libcurl
  ifneq (,$(filter m,$(CONFIG_PACKAGE_starlink-telemetry))$(DUMP))
    PKG_TLT_NAME:=Starlink Telemetry CLI
    PKG_ROUTER:=$(TLT_PLATFORM_NAME)
  endif
endef

define Package/starlink-telemetry/description
  starlinkctl queries a Starlink dish (192.168.100.1:9200, SpaceX.API.Device)
  and prints status, 15-minute history and the obstruction map as JSON;
  reboot / stow / unstow; "starlink-monitor" service logs outages, alerts and
  reachability (syslog, /tmp/starlink/events.json), runs a hook, sends SMS.
endef

define Package/starlink-telemetry/conffiles
/etc/config/starlink
endef

define Build/Prepare
	$(INSTALL_DIR) $(PKG_BUILD_DIR)
	$(CP) ./src/* $(PKG_BUILD_DIR)/
endef

define Build/Compile
	$(MAKE) -C $(PKG_BUILD_DIR) \
		CC="$(TARGET_CC)" \
		CFLAGS="$(TARGET_CFLAGS) $(TARGET_CPPFLAGS)" \
		LDFLAGS="$(TARGET_LDFLAGS)"
endef

define Package/starlink-telemetry/install
	$(INSTALL_DIR) $(1)/usr/bin $(1)/etc/config $(1)/etc/init.d
	$(INSTALL_BIN) $(PKG_BUILD_DIR)/starlinkctl $(1)/usr/bin/starlinkctl
	$(INSTALL_CONF) ./files/starlink.config $(1)/etc/config/starlink
	$(INSTALL_BIN) ./files/starlink-monitor.init $(1)/etc/init.d/starlink-monitor
endef

# Start the monitor right after installation (opkg on the router, not image builds).
define Package/starlink-telemetry/postinst
#!/bin/sh
[ -n "$${IPKG_INSTROOT}" ] || { /etc/init.d/starlink-monitor enable; /etc/init.d/starlink-monitor start; }
exit 0
endef

define Package/starlink-telemetry/prerm
#!/bin/sh
[ -n "$${IPKG_INSTROOT}" ] || { /etc/init.d/starlink-monitor stop; /etc/init.d/starlink-monitor disable; }
exit 0
endef

$(eval $(call BuildPackage,starlink-telemetry))
