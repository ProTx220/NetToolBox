-- GET|PUT /api/starlink_c/config/main  - /etc/config/starlink
local ConfigService = require("api/ConfigService")

local Cfg = ConfigService:new({ create = false, delete = false })

local Main = Cfg:section("starlink", "starlink")
Main:make_primary()

local function int_between(lo, hi, msg)
	return function(_, value)
		local n = tonumber(value)
		if n and n == math.floor(n) and n >= lo and n <= hi then
			return true
		end
		return false, msg
	end
end

local host = Main:option("host")
host.maxlength = 253
function host:validate(value)
	if type(value) == "string" and value:match("^[%w%.%-:]+$") then
		return true
	end
	return false, "Enter an IP address or host name"
end

Main:option("port").validate = int_between(1, 65535, "Port must be 1-65535")
Main:option("timeout").validate = int_between(1, 30, "Timeout must be 1-30 seconds")
Main:option("interval").validate = int_between(2, 3600, "Interval must be 2-3600 seconds")

for _, name in ipairs({ "web", "monitor" }) do
	local o = Main:option(name)
	function o:validate(value)
		return self.dt:is_bool(value)
	end
end

local hook = Main:option("hook")
hook.maxlength = 255
function hook:validate(value)
	if value == "" or (type(value) == "string" and value:match("^/[%w%._/%-]+$")) then
		return true
	end
	return false, "Absolute path to an executable"
end

local sms = Main:option("sms_number")
function sms:validate(value)
	if value == "" or (type(value) == "string" and value:match("^%+?%d+$")) then
		return true
	end
	return false, "Phone number: digits with an optional leading +"
end

local EVENTS = {
	monitor_started = true, dish_unreachable = true, dish_reachable = true, outage_start = true,
	outage_end = true, alert_on = true, alert_off = true, dish_rebooted = true,
}
local sms_events = Main:option("sms_events")
function sms_events:validate(value)
	for ev in tostring(value):gmatch("[^%s,]+") do
		if not EVENTS[ev] then
			return false, "Unknown event: " .. ev
		end
	end
	return true
end

-- Settings feed the monitor service: restart it after every change.
local function restart()
	os.execute("/etc/init.d/starlink-monitor restart >/dev/null 2>&1")
end

function Cfg:PUT_after_commit_hook()
	restart()
end

function Cfg:POST_after_commit_hook()
	restart()
end

return Cfg
