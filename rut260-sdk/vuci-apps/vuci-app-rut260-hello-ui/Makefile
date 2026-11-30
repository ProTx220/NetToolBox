#
# WebUI page "Services > RUT260 Hello" (Vue 3), talks to vuci-app-rut260-hello-api.
# Built by package/feeds/vuci/app.mk with Node.js >= 20 on the build host.
#
include $(TOPDIR)/rules.mk

APP_TITLE:=VuCI UI for RUT260 Hello
APP_NAME:=$(notdir ${CURDIR})
PKG_VERSION:=1.0.0
CLOSED_GPL_INSTALL:=y

# APP_TLT_NAME / APP_ROUTER: show the app in the WebUI Package Manager.
ifneq (,$(filter m,$(CONFIG_PACKAGE_$(APP_NAME)))$(DUMP))
	APP_TLT_NAME:=RUT260 Hello
	APP_ROUTER:=$(TLT_PLATFORM_NAME)
endif

define Package/$(APP_NAME)/description
	Example WebUI page for the rut260-hello daemon.
endef

include ../app.mk

# call BuildPackage - OpenWrt buildroot signature
