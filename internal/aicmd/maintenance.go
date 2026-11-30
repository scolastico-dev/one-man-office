package aicmd

import (
	"context"
	"fmt"
	"strings"

	"github.com/scolastico-dev/one-man-office/internal/api"
	"github.com/scolastico-dev/one-man-office/internal/apiclient"
)

type projectAddIn struct {
	Path string `json:"path" arg:"0" jsonschema:"absolute local repository path; a leading ~ is expanded"`
	Name string `json:"name,omitempty" flag:"name" help:"project name (defaults to folder name)" jsonschema:"project name (defaults to folder name)"`
}

func maintenanceAudience(a Audience) bool { return a.Role == api.RoleCEO }

const maintenancePermission = "Use only when the user explicitly requested or approved this maintenance operation."

func maintenanceCommands() []Command {
	return []Command{
		Def("project create", "Create a local repository and register it as a project", maintenanceAudience, projectCreate).help("create PATH [--name NAME]",
			`Create a local Git repository on main in a new folder and add it to omo's project
list. PATH must be absolute (a leading ~ is expanded), its parent must exist,
and the destination must not exist or lie inside a repository or omo's home.
No remote or initial commit is created. Make the first commit before starting
code work on a ticket. Files created on failure are kept; if only registration
failed, use project add to register the repository.
`+maintenancePermission, "  omo ai project create /workspace/example --name Example"),
		Def("project add", "Register an existing local repository as a project", maintenanceAudience, projectAdd).help("add PATH [--name NAME]",
			"Add the existing repository at absolute PATH (a leading ~ is expanded) to omo's project list.\n"+maintenancePermission,
			"  omo ai project add /workspace/example"),
		Def("project rescan", "Rescan configured workspace directories and wait for the report", maintenanceAudience, projectRescan).help("rescan",
			"Run omo's workspace scanner and wait for its report, including limits and failures.\n"+maintenancePermission,
			"  omo ai project rescan"),
		Def("config reload", "Reload omo's live settings and report ignored files", maintenanceAudience, configReload).help("reload",
			`Reload settings.yaml and the settings folders now. Broken files keep their last
valid content and are listed in the answer. This does not reload server.yaml;
server start options need a restart.
`+maintenancePermission, "  omo ai config reload"),
	}
}

func projectCreate(ctx context.Context, c *apiclient.Client, in projectAddIn) (Result, error) {
	p, err := c.CreateRepository(ctx, api.CreateProject{Path: in.Path, Name: in.Name})
	if err != nil {
		return Result{}, err
	}
	return last(c, projectLine(p)+"\nRepository has no commits; make the first commit before starting code work on a ticket.\n"), nil
}

func projectAdd(ctx context.Context, c *apiclient.Client, in projectAddIn) (Result, error) {
	p, err := c.AddProject(ctx, api.CreateProject{Path: in.Path, Name: in.Name})
	if err != nil {
		return Result{}, err
	}
	return last(c, projectLine(p)+"\n"), nil
}

func projectRescan(ctx context.Context, c *apiclient.Client, _ noInput) (Result, error) {
	report, err := c.RescanProjects(ctx)
	if err != nil {
		return Result{}, err
	}
	return last(c, textOf(func(w *strings.Builder) {
		fmt.Fprintf(w, "scan finished: %d added, %d missing\n", len(report.Added), report.Missing)
		for _, root := range report.Roots {
			fmt.Fprintf(w, "%s: %s, %d found, %d added\n", OneLine(root.Path), OneLine(root.State), root.Found, len(root.Added))
			if root.Message != "" {
				fmt.Fprintln(w, OneLine(root.Message))
			}
			for _, path := range root.Skipped {
				fmt.Fprintf(w, "skipped: %s\n", OneLine(path))
			}
		}
	})), nil
}

func configReload(ctx context.Context, c *apiclient.Client, _ noInput) (Result, error) {
	out, err := c.ReloadSettings(ctx)
	if err != nil {
		return Result{}, err
	}
	return last(c, textOf(func(w *strings.Builder) {
		fmt.Fprintln(w, "live settings reloaded; server.yaml start options require a restart")
		for _, problem := range out.Errors {
			fmt.Fprintf(w, "ignored %s: %s\n", OneLine(problem.File), OneLine(problem.Message))
		}
	})), nil
}
