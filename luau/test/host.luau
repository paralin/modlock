--!strict
-- host stands in for the runtime's bridge: it records each call the library sends
-- and answers that it succeeded.
local host = {
	calls = {} :: { string },
	-- schema is the table the library fills with its messages' fields.
	schema = {} :: { [string]: any },
}

function host.hostCall(call: string): string
	table.insert(host.calls, call)
	return ""
end

function host.handle(_serve: (call: string) -> string) end

return host
