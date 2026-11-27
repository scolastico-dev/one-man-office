-- The hidden manual action "send": sends one notification for another
-- plugin that requires this one (omo.call_plugin("pushover", "send", {...})).
-- The arguments are event.data.arguments: message (required), title, url and
-- priority (-2 to 1). The answer is the outcome as one sentence starting with
-- "Sent" or "Not sent"; a failure is never an error of the plugin, so a
-- Pushover outage does not mark it as broken.
--
-- At most max_per_hour notifications (default 20) go out per hour through
-- this action, counted from the first one of the hour, apart from the cap of
-- the plugin's own events. Texts come from agents: they are cut to Pushover's
-- limits and sent as plain text.

local MAX_MESSAGE = 1024
local MAX_TITLE = 250
local MAX_URL = 512
local HOUR = 3600
local DEFAULT_PER_HOUR = 20
local WINDOW_KEY = "send_window"

local function cut(s, limit)
  local length = #s
  local index, count = 1, 0
  while index <= length and count < limit do
    local byte = string.byte(s, index)
    local size = 1
    if byte >= 240 then
      size = 4
    elseif byte >= 224 then
      size = 3
    elseif byte >= 192 then
      size = 2
    end
    if index + size - 1 > length then
      size = 1
    end
    index = index + size
    count = count + 1
  end
  return string.sub(s, 1, index - 1)
end

local function text(v)
  if type(v) == "string" then
    return v
  end
  return ""
end

local data = event.data or {}
local args = data.arguments or {}
local message = text(args.message)
if message == "" then
  return { message = "Not sent: the message is empty." }
end

local settings = config or {}
local user, token = text(settings.user_key), text(settings.app_token)
if user == "" or token == "" then
  omo.log("pushover: not sent, user_key and app_token are not set in the plugin's configuration")
  return { message = "Not sent: Pushover is not configured." }
end

local priority = math.floor(tonumber(args.priority) or 0)
if priority < -2 then
  priority = -2
elseif priority > 1 then
  priority = 1
end

local per_hour = math.floor(tonumber(settings.max_per_hour) or DEFAULT_PER_HOUR)
if per_hour < 1 then
  per_hour = DEFAULT_PER_HOUR
end
local now = os.time()
local window = omo.store_get(WINDOW_KEY)
if type(window) ~= "table" or type(window.start) ~= "number" or type(window.sent) ~= "number"
    or now < window.start or now - window.start >= HOUR then
  window = { start = now, sent = 0 }
end
if window.sent >= per_hour then
  return { message = "Not sent: " .. tostring(per_hour) .. " notifications went out this hour; try again after "
    .. os.date("%H:%M", window.start + HOUR) .. "." }
end
window.sent = window.sent + 1
omo.store_set(WINDOW_KEY, window)

local title = text(args.title)
if title == "" then
  title = "omo: a message from an agent"
end
local form = {
  token = token,
  user = user,
  title = cut(title, MAX_TITLE),
  message = cut(message, MAX_MESSAGE),
  priority = tostring(priority),
}
if text(settings.sound) ~= "" then
  form.sound = text(settings.sound)
end
local link = text(args.url)
if link ~= "" and #link <= MAX_URL and (string.sub(link, 1, 8) == "https://" or string.sub(link, 1, 7) == "http://") then
  form.url = link
end

local api_url = text(settings.api_url)
if api_url == "" then
  api_url = "https://api.pushover.net/1/messages.json"
end
local response, failure = omo.http{ method = "POST", url = api_url, form = form }
if not response then
  omo.log("pushover: not sent: " .. text(failure))
  return { message = "Not sent: " .. text(failure) .. "." }
end
if response.status < 200 or response.status >= 300 then
  omo.log("pushover: not sent: Pushover answered with status " .. tostring(response.status))
  return { message = "Not sent: Pushover answered with status " .. tostring(response.status) .. "." }
end
return { message = "Sent." }
