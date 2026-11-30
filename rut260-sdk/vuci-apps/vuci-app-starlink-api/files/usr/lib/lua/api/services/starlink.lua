-- Starlink telemetry API (backed by /usr/bin/starlinkctl)
--
--   GET  /api/starlink/status            status; from the monitor's cache when fresh
--   GET  /api/starlink/history           last 300 s of latency / drop / throughput
--   GET  /api/starlink/obstruction_map   sky obstruction grid
--   GET  /api/starlink/events            monitor event log, newest first
--   POST /api/starlink/actions/reboot | stow | unstow
--
-- Errors talking to the dish are returned as data ({ok=false, error=...}),
-- not as HTTP errors, so clients can show "dish unreachable" inline.
local FunctionService = require("api/FunctionService")
local jsonc = require("luci.jsonc")
local nfs = require("nixio.fs")
local uci = require("uci")

local Starlink = FunctionService:new()

local STATE_DIR = "/tmp/starlink"

local function settings()
	local c = uci.cursor()
	local s = {
		host = c:get("starlink", "main", "host") or "192.168.100.1",
		web = c:get("starlink", "main", "web") == "1",
		timeout = tonumber(c:get("starlink", "main", "timeout") or "") or 3,
		monitor = c:get("starlink", "main", "monitor") ~= "0",
		interval = tonumber(c:get("starlink", "main", "interval") or "") or 10,
	}
	s.port = tonumber(c:get("starlink", "main", "port") or "") or (s.web and 9201 or 9200)
	-- host is validated on save; refuse anything shell-unsafe anyway
	if not s.host:match("^[%w%.%-:]+$") then
		s.host = "192.168.100.1"
	end
	return s
end

local function read_json(path)
	local f = io.open(path, "r")
	if not f then
		return nil
	end
	local data = jsonc.parse(f:read("*a") or "")
	f:close()
	return data
end

local function starlinkctl(args)
	local s = settings()
	local cmd = string.format("/usr/bin/starlinkctl -H '%s' -p %d -t %d %s %s 2>/dev/null",
		s.host, s.port, s.timeout, s.web and "-w" or "", args)
	local f = io.popen(cmd)
	if not f then
		return { ok = false, error = "cannot run starlinkctl" }
	end
	local out = f:read("*a")
	f:close()
	local data = jsonc.parse(out or "")
	if type(data) ~= "table" then
		return { ok = false, error = "starlinkctl returned no data" }
	end
	data.dish = s.host .. ":" .. s.port
	return data
end

function Starlink:GET_TYPE_status()
	local s = settings()
	-- The monitor polls every `interval` s; reuse its result while it is fresh,
	-- so several open WebUI tabs / TeltoBox windows don't each hit the dish.
	if s.monitor then
		local path = STATE_DIR .. "/status.json"
		local mtime = nfs.stat(path, "mtime")
		local max_age = math.max(2 * s.interval, 5)
		if mtime and os.time() - mtime <= max_age then
			local data = read_json(path)
			if type(data) == "table" then
				data.dish = s.host .. ":" .. s.port
				data.cached_age_s = os.time() - mtime
				return self:ResponseOK(data)
			end
		end
	end
	return self:ResponseOK(starlinkctl("status"))
end

function Starlink:GET_TYPE_history()
	return self:ResponseOK(starlinkctl("history 300"))
end

function Starlink:GET_TYPE_obstruction_map()
	return self:ResponseOK(starlinkctl("obstruction-map"))
end

function Starlink:GET_TYPE_events()
	local list = read_json(STATE_DIR .. "/events.json")
	local out = {}
	if type(list) == "table" then
		for i = #list, 1, -1 do
			out[#out + 1] = list[i]
		end
	end
	return self:ResponseOK({ ok = true, monitor = settings().monitor, events = out })
end

local function action(name)
	return function(self)
		return self:ResponseOK(starlinkctl(name))
	end
end

Starlink:action("reboot", action("reboot"))
Starlink:action("stow", action("stow"))
Starlink:action("unstow", action("unstow"))

return Starlink
