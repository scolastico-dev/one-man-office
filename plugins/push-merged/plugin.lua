-- Pushes the branch a ticket was merged into.
--
-- ticket_moved to Done by the action "merged", with the ticket completed
-- (resolution "completed"): omo merged it into its target branch itself. An
-- exported ticket ends with the resolution "exported" (it is merged outside
-- of omo) and is never pushed. event.data.merge_targets lists, per project,
-- the branch the work went into and the project's repository folder.
--
-- config.push_tickets (default true): tickets and stories.
-- config.push_story_tasks (default false): tickets that belong to a story,
-- whose merge goes into the story's branch.
--
-- Only the plain push of that one branch to its remote, never forced:
--   git push <remote> refs/heads/<branch>:refs/heads/<branch>
-- The remote is the one of branch.<name>.remote, else origin, else the only
-- remote. Nothing is fetched, merged, checked out or reset.

local POLL_SECONDS = 0.1
local TOTAL_SECONDS = 270 -- the hook's time limit is 5 minutes

local function number(key, default, low, high)
  local v = tonumber(config[key])
  if not v then
    return default
  end
  if v < low then
    return low
  end
  if v > high then
    return high
  end
  return v
end

local function trim(s)
  return (string.gsub(s, "^%s+", ""):gsub("%s+$", ""))
end

local function git(dir, ...)
  local out, err = omo.exec("git", "-C", dir, "-c", "gc.auto=0", "-c", "maintenance.auto=false", ...)
  return out, err == ""
end

-- remote_of names the remote the branch is pushed to, or nil and why.
local function remote_of(dir, branch)
  local out, ok = git(dir, "config", "--get", "branch." .. branch .. ".remote")
  local remote = ok and trim(out) or ""
  if remote ~= "" and remote ~= "." then
    return remote
  end
  local list, listed = git(dir, "remote")
  if not listed then
    return nil, "its remotes cannot be read"
  end
  local names = {}
  for name in string.gmatch(list, "[^\r\n]+") do
    names[#names + 1] = trim(name)
  end
  for _, name in ipairs(names) do
    if name == "origin" then
      return name
    end
  end
  if #names == 1 then
    return names[1]
  end
  return nil, "it has no upstream remote"
end

local spent = 0

-- push pushes one branch; it returns true, or false and a short why.
local function push(dir, branch, remote, limit)
  local ref = "refs/heads/" .. branch
  local name = "push-" .. string.sub(omo.sha256_hex(dir .. "\0" .. branch), 1, 16)
  local task, err = omo.task_start{
    name = name,
    command = "git",
    args = {"-C", dir, "-c", "gc.auto=0", "-c", "maintenance.auto=false", "push", "--no-recurse-submodules", "--", remote, ref .. ":" .. ref},
    env = {GIT_TERMINAL_PROMPT = "0"},
  }
  if not task then
    return false, tostring(err)
  end
  local budget = math.min(limit, TOTAL_SECONDS - spent)
  local waited = 0
  while true do
    local record
    for _, t in ipairs(omo.task_list() or {}) do
      if t.id == task.id then
        record = t
      end
    end
    if record and record.state == "exited" then
      spent = spent + waited
      if record.error and record.error ~= "" then
        local last = ""
        for _, line in ipairs(record.output or {}) do
          if trim(line) ~= "" then
            last = trim(line)
          end
        end
        return false, last ~= "" and last or "git push failed"
      end
      return true
    end
    if waited >= budget then
      omo.task_stop(name)
      spent = spent + waited
      return false, "timed out"
    end
    omo.sleep(POLL_SECONDS)
    waited = waited + POLL_SECONDS
  end
end

local d = event.data
if d.to ~= "done" or d.action ~= "merged" then
  return
end
local ticket = d.ticket or {}
if ticket.resolution ~= "completed" then
  return
end
local in_story = ticket.story ~= nil
if in_story and config.push_story_tasks ~= true then
  return
end
if not in_story and config.push_tickets == false then
  return
end

local timeout = number("push_timeout_seconds", 60, 1, 240)
for _, target in ipairs(d.merge_targets or {}) do
  local folder = target.folder or {}
  local label = "`" .. tostring(target.branch) .. "` of " .. tostring(target.project)
  if not (folder.available and folder.path and target.branch and target.branch ~= "") then
    omo.log("push-merged: " .. label .. " is not pushed: its folder is not known")
  else
    local _, exists = git(folder.path, "rev-parse", "--verify", "--quiet", "refs/heads/" .. target.branch)
    if not exists then
      omo.log("push-merged: " .. label .. " is not pushed: the branch does not exist")
    else
      local remote, why = remote_of(folder.path, target.branch)
      if not remote then
        omo.log("push-merged: " .. label .. " is not pushed: " .. why)
      else
        local ok, reason = push(folder.path, target.branch, remote, timeout)
        if ok then
          omo.log("push-merged: pushed " .. label .. " to " .. remote .. " after the merge of #" .. tostring(ticket.number))
        else
          omo.log("push-merged: " .. label .. " was not pushed to " .. remote .. ": " .. reason)
        end
      end
    end
  end
end
