#
# REST API for rut260-hello: /api/rut260_hello_c/... (UCI CRUD) and
# /api/rut260_hello_f/... (live status + actions over ubus).
# Built by package/feeds/vuci/api.mk - the folder must sit in package/feeds/vuci/
# (./rsdk sync copies it there).
#
include $(TOPDIR)/rules.mk

APP_TITLE:=VuCI API for RUT260 Hello
APP_DEPENDS:=+rut260-hello +libubus-lua +libuci-lua
PKG_VERSION:=1.0.0
CLOSED_GPL_INSTALL:=y

include ../api.mk

# call BuildPackage - OpenWrt buildroot signature
