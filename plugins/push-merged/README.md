# Push merged plugin

The counterpart of [pull-base](../pull-base/README.md): after omo merged a
ticket into its target branch, this plugin pushes that branch to its remote.

**It pushes from the project folder you registered**: the branch the work was
merged into is pushed with a plain `git push`, so a remote branch moves. It is
built only from plugin capabilities (the `ticket_moved` event, `omo.exec`, a
task for the push); nothing of it is in omo's core.

It is an official plugin of omo's list: install it on the Plugins page under
"Available plugins". It installs from the `release` branch of omo's
repository, folder `plugins/push-merged`.

## What it pushes

A push follows only a **local merge**: the ticket moved to Done as completed
by the merge. A ticket that was **exported** is merged outside of omo (its
pull request) and is never pushed, nor is a cancelled ticket.

For every project of the merged ticket the plugin pushes the branch the work
went into:

- a story, or a ticket that does not belong to a story: its base branch;
- a ticket that belongs to a story: the story's branch.

The push is `git push <remote> refs/heads/<branch>:refs/heads/<branch>`, from
the project's folder, and nothing else: it is never forced, so a remote branch
that moved on makes it fail, and nothing is fetched, merged, rebased, checked
out or reset. The remote is the one of `branch.<name>.remote`, else `origin`,
else the only remote. A branch that does not exist, has no remote, or whose
folder is not available is left alone. The result of each push, and why a
push did not happen, is in the plugin's log.

## Configuration

| Key | Meaning |
|---|---|
| `push_tickets` | Push after the merge of a ticket or a story (one that does not belong to a story). Default `true`. |
| `push_story_tasks` | Push after the merge of a ticket that belongs to a story, into the story's branch. Default `false`. |
| `push_timeout_seconds` | How long one push may take, 1 to 240. Default 60. All pushes of one merge together never run longer than 270 seconds. |

The two push settings are independent: with the second one on and the first
one off, only tickets of a story are pushed.

## Limits

The plugin sees the merge as the event omo sends when the ticket reaches
Done; a ticket whose export left every project out ("Nothing to export") ends
the same way as a local merge, and its target branch is pushed too. A push
that fails (no network, rejected, no credentials; the push never asks for
a password) is only logged: the ticket stays done.
