-- GET  /api/@PKG_ID@/status
-- POST /api/@PKG_ID@/actions/echo  {"data":{"text":"hi"}}
local FunctionService = require("api/FunctionService")
local ubus = require("ubus")

local App = FunctionService:new()

function App:GET_TYPE_status()
	local conn = ubus.connect()
	local info = conn and conn:call("system", "info", {}) or {}
	if conn then conn:close() end
	return self:ResponseOK({ uptime = info.uptime, load = info.load })
end

function App:Echo()
	return self:ResponseOK({ text = self.arguments.data.text })
end

local echo = App:action("echo", App.Echo)
local text = echo:option("text")
text.require = true
text.maxlength = 256

return App
