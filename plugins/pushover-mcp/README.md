# Pushover MCP plugin

Gives agents an MCP action, `plugin.pushover-mcp.notify`, that sends a
[Pushover](https://pushover.net/) notification to your phone. It sends through
the [pushover plugin](../pushover/README.md), which it requires: omo installs
the pushover plugin with this one if it is missing, and this plugin does not
run while the pushover plugin is not installed and enabled. The Pushover keys
and the hourly cap stay in the pushover plugin's configuration.

## Who may send

By default only agents started outside of omo are offered the action: a
program that connects to omo's MCP endpoint (`/mcp`) with a personal access
token or an OAuth grant, or over the socket without an omo session. Agents that
omo started do not see it. The configuration key `audience` changes that:

| Value | Offered to |
|---|---|
| `external` (default) | agents started outside of omo |
| `omo` | agents started by omo |
| `all` | both |

## The action

Arguments: `message` (required, up to 1,024 characters), `title` (up to 250),
`url` (an http or https address the notification links to) and `priority`
(`-2` to `1`, default `0`; the emergency priority is not offered). The answer
is `Sent.` or a sentence starting with `Not sent` that says why (Pushover not
configured, the hourly cap reached, Pushover's answer).

Texts come from agents and are sent as plain text, cut to Pushover's limits.
The action's notifications count against the pushover plugin's
`max_per_hour` through a counter of their own, apart from the notifications for
tickets.

## Needs pushover 2.2.0 or newer

The `send` action it calls was added in pushover 2.2.0. A pushover plugin that
was installed earlier is not replaced when this plugin is installed; with it the
action answers that the pushover plugin is too old. Press "Update" on the
pushover plugin on the Plugins page.
