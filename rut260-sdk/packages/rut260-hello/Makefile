#
# rut260-hello: example C daemon (ubus object + procd service + UCI config).
# SPDX-License-Identifier: MIT
#
include $(TOPDIR)/rules.mk

PKG_NAME:=rut260-hello
PKG_VERSION:=1.0.0
PKG_RELEASE:=1
PKG_LICENSE:=MIT
PKG_MAINTAINER:=RUT260 SDK

include $(INCLUDE_DIR)/package.mk

define Package/rut260-hello
  SECTION:=utils
  CATEGORY:=RUT260 SDK
  TITLE:=Example ubus daemon for RUT260
  DEPENDS:=+libubox +libubus
  # PKG_TLT_NAME / PKG_ROUTER make the package visible in the WebUI Package
  # Manager. Only the main package of a bundle sets them, and only when it is
  # built as a module (=m) - same rule as Teltonika's ipk-example.
  ifneq (,$(filter m,$(CONFIG_PACKAGE_rut260-hello))$(DUMP))
    PKG_TLT_NAME:=RUT260 Hello
    PKG_ROUTER:=$(TLT_PLATFORM_NAME)
  endif
endef

define Package/rut260-hello/description
  Small daemon that publishes the ubus object "rut260.hello" (status,
  set_message, io) and emits a periodic "rut260.hello.tick" event.
  Configuration: /etc/config/rut260_hello.
endef

define Package/rut260-hello/conffiles
/etc/config/rut260_hello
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

define Package/rut260-hello/install
	$(INSTALL_DIR) $(1)/usr/sbin $(1)/etc/init.d $(1)/etc/config
	$(INSTALL_BIN) $(PKG_BUILD_DIR)/rut260-hello $(1)/usr/sbin/rut260-hello
	$(INSTALL_BIN) ./files/rut260-hello.init $(1)/etc/init.d/rut260-hello
	$(INSTALL_CONF) ./files/rut260_hello.config $(1)/etc/config/rut260_hello
endef

$(eval $(call BuildPackage,rut260-hello))
