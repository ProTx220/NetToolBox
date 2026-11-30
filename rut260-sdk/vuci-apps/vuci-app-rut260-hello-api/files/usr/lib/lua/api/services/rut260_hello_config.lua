-- /api/rut260_hello_c/config[/main]  - CRUD over /etc/config/rut260_hello
--
--   GET /api/rut260_hello_c/config/main
--   PUT /api/rut260_hello_c/config/main  {"data":{"message":"hi","interval":"30"}}
--
-- ConfigService maps one UCI section type to a REST collection; validation
-- errors are returned to the client in the standard {"success":false,
-- "errors":[...]} form.
local ConfigService = require("api/ConfigService")

local Hello = ConfigService:new({
	create = false, -- the package ships exactly one section: 'main'
	delete = false,
})

local Main = Hello:section(
	"rut260_hello", -- UCI config name
	"hello"         -- UCI section type
)
Main:make_primary()

local opt_enabled = Main:option("enabled")
function opt_enabled:validate(value)
	return self.dt:is_bool(value)
end

local opt_message = Main:option("message")
opt_message.minlength = 1
opt_message.maxlength = 127

local opt_interval = Main:option("interval")
function opt_interval:validate(value)
	local n = tonumber(value)
	if n and n == math.floor(n) and n >= 1 and n <= 86400 then
		return true
	end
	return false, "Interval must be an integer from 1 to 86400 seconds"
end

-- procd restarts the daemon on "reload"; the init script's reload trigger
-- covers 'uci commit' from the CLI, this hook covers changes made via API.
local function reload()
	os.execute("/etc/init.d/rut260-hello reload >/dev/null 2>&1")
end

function Hello:PUT_after_commit_hook()
	reload()
end

function Hello:POST_after_commit_hook()
	reload()
end

return Hello
