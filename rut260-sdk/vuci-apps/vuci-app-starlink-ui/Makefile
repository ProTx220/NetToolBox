#
# WebUI page "Services > Starlink": live dish status, 5-minute charts, settings.
#
include $(TOPDIR)/rules.mk

APP_TITLE:=VuCI UI for Starlink telemetry
APP_NAME:=$(notdir ${CURDIR})
PKG_VERSION:=1.1.0
CLOSED_GPL_INSTALL:=y

ifneq (,$(filter m,$(CONFIG_PACKAGE_$(APP_NAME)))$(DUMP))
	APP_TLT_NAME:=Starlink Telemetry
	APP_ROUTER:=$(TLT_PLATFORM_NAME)
endif

define Package/$(APP_NAME)/description
	Starlink dish telemetry page: state, latency, throughput, obstruction,
	alerts and 5-minute history charts.
endef

include ../app.mk

# call BuildPackage - OpenWrt buildroot signature
