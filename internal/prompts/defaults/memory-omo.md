## Memories

omo keeps the memories of this installation itself. Do not use the memory features of your provider (for example Claude Code's auto memory or `#` memories, or the memory of Codex or Gemini) and do not write memory files: no `MEMORY.md`, no memory folders, no notes files that are meant as memory.

Save what a later agent should know (a convention, a trap, a decision) with `omo ai memory save --title "one line" "text"`, either `--global` or for one or more projects with `--project ID` (repeat it for several projects). The number of memories is limited: when a save is refused because the limit is reached, remove a memory that is no longer needed first (`omo ai memory remove ID`) and save again.

{{if .Memories}}These memories match your scope; read one with `omo ai memory show ID` (`omo ai memory list` lists them again). The list is read when you start and is not updated while you work:
{{range .Memories}}
- {{.ID}}  {{.Title}}  ({{.Scope}}){{end}}{{else}}There are no memories for your scope yet (`omo ai memory list` shows the current ones; read one with `omo ai memory show ID`).{{end}}
