include $(TOPDIR)/rules.mk

APP_TITLE:=VuCI UI for @PKG@
APP_NAME:=$(notdir ${CURDIR})
PKG_VERSION:=0.1.0
CLOSED_GPL_INSTALL:=y

ifneq (,$(filter m,$(CONFIG_PACKAGE_$(APP_NAME)))$(DUMP))
	APP_TLT_NAME:=@PKG@
	APP_ROUTER:=$(TLT_PLATFORM_NAME)
endif

define Package/$(APP_NAME)/description
	@PKG@ WebUI page.
endef

include ../app.mk

# call BuildPackage - OpenWrt buildroot signature
