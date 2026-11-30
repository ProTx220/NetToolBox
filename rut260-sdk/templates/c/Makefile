include $(TOPDIR)/rules.mk

PKG_NAME:=@PKG@
PKG_VERSION:=0.1.0
PKG_RELEASE:=1
PKG_LICENSE:=MIT

include $(INCLUDE_DIR)/package.mk

define Package/@PKG@
  SECTION:=utils
  CATEGORY:=RUT260 SDK
  TITLE:=@PKG@ daemon
  DEPENDS:=+libubox +libubus
  ifneq (,$(filter m,$(CONFIG_PACKAGE_@PKG@))$(DUMP))
    PKG_TLT_NAME:=@PKG@
    PKG_ROUTER:=$(TLT_PLATFORM_NAME)
  endif
endef

define Package/@PKG@/conffiles
/etc/config/@PKG_ID@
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

define Package/@PKG@/install
	$(INSTALL_DIR) $(1)/usr/sbin $(1)/etc/init.d $(1)/etc/config
	$(INSTALL_BIN) $(PKG_BUILD_DIR)/@PKG@ $(1)/usr/sbin/@PKG@
	$(INSTALL_BIN) ./files/@PKG@.init $(1)/etc/init.d/@PKG@
	$(INSTALL_CONF) ./files/@PKG_ID@.config $(1)/etc/config/@PKG_ID@
endef

$(eval $(call BuildPackage,@PKG@))
