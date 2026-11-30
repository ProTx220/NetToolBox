#
# rut260-io-watch: example shell service using the RUT260 digital I/O via iomand.
# Architecture independent (PKGARCH:=all) - no compiler needed.
# SPDX-License-Identifier: MIT
#
include $(TOPDIR)/rules.mk

PKG_NAME:=rut260-io-watch
PKG_VERSION:=1.0.0
PKG_RELEASE:=1
PKG_LICENSE:=MIT
PKG_MAINTAINER:=RUT260 SDK

include $(INCLUDE_DIR)/package.mk

define Package/rut260-io-watch
  SECTION:=utils
  CATEGORY:=RUT260 SDK
  TITLE:=React to RUT260 digital input changes
  DEPENDS:=+jshn
  PKGARCH:=all
  ifneq (,$(filter m,$(CONFIG_PACKAGE_rut260-io-watch))$(DUMP))
    PKG_TLT_NAME:=RUT260 I/O Watch
    PKG_ROUTER:=$(TLT_PLATFORM_NAME)
  endif
endef

define Package/rut260-io-watch/description
  Polls DIN1 through iomand (ubus ioman.gpio.din1) and on change logs it,
  optionally mirrors it to DOUT1, sends an SMS or runs a user script.
endef

define Package/rut260-io-watch/conffiles
/etc/config/rut260_io_watch
endef

define Build/Compile
endef

define Package/rut260-io-watch/install
	$(INSTALL_DIR) $(1)/usr/bin $(1)/etc/init.d $(1)/etc/config
	$(INSTALL_BIN) ./files/rut260-io-watch.sh $(1)/usr/bin/rut260-io-watch
	$(INSTALL_BIN) ./files/rut260-io-watch.init $(1)/etc/init.d/rut260-io-watch
	$(INSTALL_CONF) ./files/rut260_io_watch.config $(1)/etc/config/rut260_io_watch
endef

$(eval $(call BuildPackage,rut260-io-watch))
