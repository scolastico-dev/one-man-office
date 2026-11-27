-- The manual action behind the MCP action "notify": hands the agent's
-- arguments to the pushover plugin's action "send" and answers with its
-- outcome. The pushover plugin holds the Pushover keys and the hourly cap.
local args = (event.data or {}).arguments or {}
local out, why = omo.call_plugin("pushover", "send", {
  message = args.message,
  title = args.title,
  url = args.url,
  priority = args.priority,
})
if not out then
  return { message = "Not sent: " .. tostring(why) .. "." }
end
return { message = out }
