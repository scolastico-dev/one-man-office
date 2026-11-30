package aicmd

import (
	"context"
	"fmt"
	"io"
	"strings"

	"github.com/scolastico-dev/one-man-office/internal/api"
	"github.com/scolastico-dev/one-man-office/internal/apiclient"
)

type memorySaveIn struct {
	Global   bool     `json:"global,omitempty" flag:"global" help:"the memory is for every project" jsonschema:"true when the memory is for every project; give this or projects, not both"`
	Projects []string `json:"projects,omitempty" flag:"project" help:"project id the memory is for; repeat for several projects" jsonschema:"the ids of the projects the memory is for; give this or global, not both"`
	Title    string   `json:"title" flag:"title" required:"true" help:"one line that says what the memory is about" jsonschema:"one line that says what the memory is about"`
	Body     string   `json:"body" arg:"0..." text:"body-file" help:"read the memory from FILE, or from standard input with -" jsonschema:"the memory (Markdown): what a later agent needs to know"`
}

type memoryShowIn struct {
	ID string `json:"id" arg:"0" jsonschema:"the id of the memory"`
}

type memoryListIn struct {
	Global  bool   `json:"global,omitempty" flag:"global" help:"only the global memories" jsonschema:"true to list only the global memories; not together with project"`
	Project string `json:"project,omitempty" flag:"project" help:"only the memories of this project id" jsonschema:"list only the memories of this project id; not together with global"`
}

type memoryRemoveIn struct {
	ID string `json:"id" arg:"0" jsonschema:"the id of the memory to remove"`
}

func (in memorySaveIn) check() error {
	switch {
	case in.Global && len(in.Projects) > 0:
		return fmt.Errorf("a memory is either --global or for --project, not both")
	case !in.Global && len(in.Projects) == 0:
		return fmt.Errorf("say where the memory belongs: --global, or --project ID (repeat it for several projects)")
	}
	return nil
}

func (in memoryListIn) check() error {
	if in.Global && in.Project != "" {
		return fmt.Errorf("list the global memories (--global) or those of one project (--project ID), not both")
	}
	return nil
}

func memoryCommands() []Command {
	return []Command{
		Def("memory save", "Save a memory in omo's memory store, globally or for projects", everyone, memorySave).help("save (--global | --project ID...) --title TITLE [--body-file FILE|-] [TEXT...|-]",
			`Save something a later agent should know: a convention, a trap, a decision.
It is either --global or for one or more projects (--project ID, repeated);
a memory of several projects counts for each of them. The text is the words
after the options, or a file, or standard input with a lone - or --body-file -.
The title is one line. omo keeps only a limited number of global memories and
of memories per project: when the limit is reached the save is refused until
you removed a memory that is no longer needed (omo ai memory list, then
omo ai memory remove ID). Only works while the memory module is set to omo.`,
			`  omo ai memory save --project github.com/acme/api --title "Tests need Postgres" "Start it with make db before go test."`),
		Def("memory show", "Print the title, scope and text of a memory", everyone, memoryShow).help("show ID",
			`Print a memory: its title, where it belongs, who saved it and when, and its
text, indented by four spaces.`,
			"  omo ai memory show 3f9a0c1d2e4b"),
		Def("memory list", "List memories: ids, titles and scopes", everyone, memoryList).help("list [--project ID | --global]",
			`List the memories, newest first, with id, title and scope. --global lists only
the global ones, --project ID only those of that project (global ones are not
included). Print one with omo ai memory show ID.`,
			"  omo ai memory list --project github.com/acme/api"),
		Def("memory remove", "Remove a memory that is no longer needed", everyone, memoryRemove).help("remove ID",
			`Remove a memory, for example one that is out of date or that you must clear to
make room before saving a new one.`,
			"  omo ai memory remove 3f9a0c1d2e4b"),
	}
}

func memoryScope(m api.Memory) string {
	if m.Global {
		return "global"
	}
	ids := make([]string, len(m.Projects))
	for i, p := range m.Projects {
		ids[i] = OneLine(p)
	}
	return "projects " + strings.Join(ids, ", ")
}

func printMemoryLine(w io.Writer, m api.Memory) {
	fmt.Fprintf(w, "%s  %s  (%s)\n", OneLine(m.ID), OneLine(m.Title), memoryScope(m))
}

func memorySave(ctx context.Context, c *apiclient.Client, in memorySaveIn) (Result, error) {
	m, err := c.SaveMemory(ctx, api.CreateMemory{Title: in.Title, Body: in.Body, Global: in.Global, Projects: in.Projects})
	if err != nil {
		return Result{}, err
	}
	return last(c, "memory saved: "+memoryLine(m)), nil
}

func memoryLine(m api.Memory) string {
	var w strings.Builder
	printMemoryLine(&w, m)
	return w.String()
}

func memoryShow(ctx context.Context, c *apiclient.Client, in memoryShowIn) (Result, error) {
	m, err := c.Memory(ctx, in.ID)
	if err != nil {
		return Result{}, err
	}
	return last(c, textOf(func(w *strings.Builder) {
		fmt.Fprintf(w, "memory %s: %s\n", OneLine(m.ID), OneLine(m.Title))
		fmt.Fprintf(w, "scope: %s\n", memoryScope(m))
		by := string(m.SavedBy.Role)
		if m.SavedBy.Name != "" {
			by += " " + OneLine(m.SavedBy.Name)
		}
		if m.SavedBy.Ticket > 0 {
			by += fmt.Sprintf(" on #%d", m.SavedBy.Ticket)
		}
		fmt.Fprintf(w, "saved by: %s, %s\n\n", by, m.CreatedAt.UTC().Format("2006-01-02 15:04"))
		printBody(w, m.Body)
	})), nil
}

func memoryList(ctx context.Context, c *apiclient.Client, in memoryListIn) (Result, error) {
	project := in.Project
	if in.Global {
		project = api.MemoryGlobalFilter
	}
	list, err := c.Memories(ctx, project, "")
	if err != nil {
		return Result{}, err
	}
	return last(c, textOf(func(w *strings.Builder) {
		if len(list.Memories) == 0 {
			fmt.Fprintln(w, "no memories")
		}
		for _, m := range list.Memories {
			printMemoryLine(w, m)
		}
	})), nil
}

func memoryRemove(ctx context.Context, c *apiclient.Client, in memoryRemoveIn) (Result, error) {
	if err := c.RemoveMemory(ctx, in.ID); err != nil {
		return Result{}, err
	}
	return last(c, "memory "+OneLine(in.ID)+" removed\n"), nil
}
