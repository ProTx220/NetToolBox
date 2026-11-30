#!/usr/bin/lua
-- @PKG@ - Lua (LuaJIT) tool for RutOS: prints a short device summary.
local ubus = require("ubus")
local uci = require("uci")

local conn = assert(ubus.connect(), "cannot connect to ubus")
local board = conn:call("system", "board", {}) or {}
local info = conn:call("system", "info", {}) or {}
local din = conn:call("ioman.gpio.din1", "status", {}) or {}
conn:close()

local cur = uci.cursor()
local lan_ip = cur:get("network", "lan", "ipaddr") or "?"

print(("model    : %s"):format(board.model or "?"))
print(("firmware : %s"):format(board.release and board.release.version or "?"))
print(("kernel   : %s"):format(board.kernel or "?"))
print(("uptime   : %d s"):format(info.uptime or 0))
print(("free RAM : %d KiB"):format(math.floor((info.memory and info.memory.free or 0) / 1024)))
print(("LAN IP   : %s"):format(lan_ip))
print(("DIN1     : %s"):format(din.value or "n/a"))
