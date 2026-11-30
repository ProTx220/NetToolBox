-- /api/rut260_hello_f/...  - live data and actions, backed by ubus
--
--   GET  /api/rut260_hello_f/status
--        -> {"success":true,"data":{"daemon":{...},"io":{"din1":"0"}}}
--   POST /api/rut260_hello_f/actions/set_message  {"data":{"message":"hi"}}
--
-- FunctionService: GET_TYPE_<name> handles GET /<path>/<name>,
-- :action(<name>, fn) handles POST /<path>/actions/<name>.
local FunctionService = require("api/FunctionService")
local ubus = require("ubus") -- libubus-lua, part of the firmware

local Hello = FunctionService:new()

local OBJ = "rut260.hello"

local function ubus_call(object, method, args)
	local conn = ubus.connect()
	if not conn then
		return nil, "cannot connect to ubus"
	end
	local res, err = conn:call(object, method, args or {})
	conn:close()
	return res, err
end

function Hello:GET_TYPE_status()
	local daemon, err = ubus_call(OBJ, "status")
	if not daemon then
		-- 100: generic error code; the WebUI shows the message
		self:add_critical_error(100, "rut260-hello is not running (" .. tostring(err) .. ")", "daemon")
		return self:ResponseError()
	end
	local io = ubus_call(OBJ, "io") or {}
	return self:ResponseOK({ daemon = daemon, io = io })
end

function Hello:SetMessage()
	local res, err = ubus_call(OBJ, "set_message", { message = self.arguments.data.message })
	if not res then
		self:add_critical_error(100, "set_message failed: " .. tostring(err), "message")
		return self:ResponseError()
	end
	return self:ResponseOK(res)
end

local set_message = Hello:action("set_message", Hello.SetMessage)
local message = set_message:option("message")
message.require = true
message.maxlength = 127

return Hello
