include $(TOPDIR)/rules.mk

PKG_NAME:=@PKG@
PKG_VERSION:=0.1.0
PKG_RELEASE:=1
PKG_LICENSE:=MIT

include $(INCLUDE_DIR)/package.mk

# /usr/bin/lua on RutOS is LuaJIT 2.1 (Lua 5.1 API); the ubus and uci
# bindings are part of the firmware.
define Package/@PKG@
  SECTION:=utils
  CATEGORY:=RUT260 SDK
  TITLE:=@PKG@ Lua tool
  DEPENDS:=+libubus-lua +libuci-lua
  PKGARCH:=all
  ifneq (,$(filter m,$(CONFIG_PACKAGE_@PKG@))$(DUMP))
    PKG_TLT_NAME:=@PKG@
    PKG_ROUTER:=$(TLT_PLATFORM_NAME)
  endif
endef

define Build/Compile
endef

define Package/@PKG@/install
	$(INSTALL_DIR) $(1)/usr/bin
	$(INSTALL_BIN) ./files/@PKG@.lua $(1)/usr/bin/@PKG@
endef

$(eval $(call BuildPackage,@PKG@))
