package aicmd

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/scolastico-dev/one-man-office/internal/api"
	"github.com/scolastico-dev/one-man-office/internal/apiclient"
	"github.com/scolastico-dev/one-man-office/internal/textsafe"
)

const terminalAccess = `Works only while the user turned the terminal on in the omo ui of that computer;
agents cannot turn it on. The shell runs as the user of that computer, so act
with care. A session belongs to your agent session and ends with it.`

type deviceTerminalOpenIn struct {
	Device string `json:"device,omitempty" flag:"device" help:"connected UI device name (default: the only device with the terminal on)" jsonschema:"connected device name; omit only when exactly one device has the terminal on"`
	Cwd    string `json:"cwd,omitempty" flag:"cwd" help:"working folder on the UI computer" jsonschema:"working folder on the UI computer; omit for the shell's default"`
}

type deviceTerminalSendIn struct {
	ID   string   `json:"id" arg:"0" jsonschema:"the terminal session id"`
	Text *string  `json:"text,omitempty" arg:"1..." text:"text-file,empty" help:"read the text from FILE, or from standard input with -" jsonschema:"text to type; add key enter to run it"`
	Keys []string `json:"keys,omitempty" flag:"key" help:"key sent after the text: enter, tab, esc, backspace, space, up, down, left, right, home, end, delete, pageup, pagedown, ctrl-a to ctrl-z; repeat for several" jsonschema:"keys sent after the text, in order: enter, tab, esc, backspace, space, up, down, left, right, home, end, delete, pageup, pagedown, ctrl-a to ctrl-z"`
}

type deviceTerminalReadIn struct {
	ID   string `json:"id" arg:"0" jsonschema:"the terminal session id"`
	Wait string `json:"wait,omitempty" flag:"wait" default:"0s" help:"wait up to this long for output, for example 5s (at most 2m)" jsonschema:"wait up to this long for output, for example 5s; default 0s, at most 2m"`
}

type deviceTerminalIDIn struct {
	ID string `json:"id" arg:"0" jsonschema:"the terminal session id"`
}

type deviceExecIn struct {
	Device  string `json:"device,omitempty" flag:"device" help:"connected UI device name (default: the only device with the terminal on)" jsonschema:"connected device name; omit only when exactly one device has the terminal on"`
	Cwd     string `json:"cwd,omitempty" flag:"cwd" help:"working folder on the UI computer" jsonschema:"working folder on the UI computer; omit for the shell's default"`
	Timeout string `json:"timeout,omitempty" flag:"timeout" default:"1m" help:"end the command after this long, for example 90s (at most 1h)" jsonschema:"end the command after this long, for example 90s; default 1m, at most 1h"`
	Command string `json:"command" arg:"0..." text:"command-file" help:"read the command from FILE, or from standard input with -" jsonschema:"the shell command line"`
}

func deviceTerminalCommands() []Command {
	return []Command{
		Def("device terminal open", "Start a shell session on a UI computer (terminal must be on)", everyone, deviceTerminalOpen).help("open [--device NAME] [--cwd DIR]",
			"Start a shell session on the computer of an omo ui and print its id.\n"+terminalAccess, "  omo ai device terminal open --device laptop --cwd ~/project"),
		Def("device terminal send", "Type text and keys into a UI-computer shell session", everyone, deviceTerminalSend).help("send ID [TEXT] [--key KEY]...",
			"Type TEXT (or standard input with -) into a session you opened, then the named keys. Text alone does not run a command: add --key enter.\n"+terminalAccess,
			"  omo ai device terminal send ID 'ls -la' --key enter\n  omo ai device terminal send ID --key ctrl-c"),
		Def("device terminal read", "Read the new output of a UI-computer shell session", everyone, deviceTerminalRead).help("read ID [--wait DURATION]",
			`Print the output since the last read (at most 64 KiB per call; "more output"
says to read again) and whether the session ended with its exit code. A session
ends when the shell exits, the user turns the terminal off or the device
disconnects; that is reported after its last output.`, "  omo ai device terminal read ID --wait 5s"),
		Def("device terminal close", "End a UI-computer shell session", everyone, deviceTerminalClose).help("close ID",
			"End a session you opened and forget it.", "  omo ai device terminal close ID"),
		Def("device terminal list", "List your UI-computer shell sessions", everyone, deviceTerminalList).help("list",
			"List the sessions you opened, with their state and unread output.", "  omo ai device terminal list"),
		Def("device exec", "Run one command in the shell of a UI computer and print its output and exit code", everyone, deviceExec).help("exec [--device NAME] [--cwd DIR] [--timeout DURATION] COMMAND",
			"Run COMMAND (or standard input with -) in the user's shell on the UI computer, wait for it and print its output and exit code. After the timeout the command is ended.\n"+terminalAccess,
			"  omo ai device exec --device laptop --timeout 30s 'git status'"),
	}
}

func parseDevDuration(flag, s string, def time.Duration) (time.Duration, error) {
	if s == "" {
		return def, nil
	}
	d, err := time.ParseDuration(s)
	if err != nil || d < 0 {
		return 0, fmt.Errorf("--%s %q is not a duration such as 5s or 2m", flag, s)
	}
	return d, nil
}

func (in deviceTerminalReadIn) check() error {
	_, err := parseDevDuration("wait", in.Wait, 0)
	return err
}
func (in deviceExecIn) check() error {
	_, err := parseDevDuration("timeout", in.Timeout, 0)
	return err
}

func deviceTerminalOpen(ctx context.Context, c *apiclient.Client, in deviceTerminalOpenIn) (Result, error) {
	var out api.UIDeviceTerminal
	if err := c.Do(ctx, "POST", "/api/devices/terminal/open", api.UIDeviceTerminalOpen{Device: in.Device, Cwd: in.Cwd}, &out); err != nil {
		return Result{}, err
	}
	return last(c, fmt.Sprintf("terminal session %s on %s\n", OneLine(out.ID), OneLine(out.Device))), nil
}

func deviceTerminalSend(ctx context.Context, c *apiclient.Client, in deviceTerminalSendIn) (Result, error) {
	req := api.UIDeviceTerminalSend{ID: in.ID, Keys: in.Keys}
	if in.Text != nil {
		req.Text = *in.Text
	}
	if err := c.Do(ctx, "POST", "/api/devices/terminal/send", req, nil); err != nil {
		return Result{}, err
	}
	return last(c, "sent\n"), nil
}

// terminalText makes terminal output printable: line ends are kept, every
// other character textsafe.IsHidden names (escape sequences included) is
// written as \u{N}.
func terminalText(s string) string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	var b strings.Builder
	for _, r := range s {
		if r != '\n' && r != '\t' && textsafe.IsHidden(r) {
			fmt.Fprintf(&b, `\u{%X}`, r)
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}

func writeTerminalText(b *strings.Builder, s string) {
	if s == "" {
		return
	}
	for _, line := range strings.SplitAfter(s, "\n") {
		if line != "" {
			b.WriteString(bodyIndent + terminalText(line))
		}
	}
	if !strings.HasSuffix(s, "\n") {
		b.WriteString("\n")
	}
}

func deviceTerminalRead(ctx context.Context, c *apiclient.Client, in deviceTerminalReadIn) (Result, error) {
	d, err := parseDevDuration("wait", in.Wait, 0)
	if err != nil {
		return Result{}, err
	}
	var out api.UIDeviceTerminalOutput
	if err := c.Do(ctx, "POST", "/api/devices/terminal/read", api.UIDeviceTerminalRead{ID: in.ID, WaitMS: int(d.Milliseconds())}, &out); err != nil {
		return Result{}, err
	}
	return last(c, textOf(func(w *strings.Builder) {
		if out.Dropped > 0 {
			fmt.Fprintf(w, "%d bytes of older output were dropped\n", out.Dropped)
		}
		writeTerminalText(w, out.Output)
		if out.Output == "" && !out.Ended {
			fmt.Fprintln(w, "no new output")
		}
		if out.More {
			fmt.Fprintln(w, "more output: read again")
		}
		if out.Ended {
			code := "no exit code"
			if out.ExitCode != nil {
				code = fmt.Sprintf("exit code %d", *out.ExitCode)
			}
			fmt.Fprintf(w, "session ended: %s (%s)\n", OneLine(out.EndNote), code)
		}
	})), nil
}

func deviceTerminalClose(ctx context.Context, c *apiclient.Client, in deviceTerminalIDIn) (Result, error) {
	if err := c.Do(ctx, "POST", "/api/devices/terminal/close", api.UIDeviceTerminalClose{ID: in.ID}, nil); err != nil {
		return Result{}, err
	}
	return last(c, "terminal session closed\n"), nil
}

func deviceTerminalList(ctx context.Context, c *apiclient.Client, _ noInput) (Result, error) {
	var out api.UIDeviceTerminalList
	if err := c.Do(ctx, "GET", "/api/devices/terminal", nil, &out); err != nil {
		return Result{}, err
	}
	return last(c, textOf(func(w *strings.Builder) {
		if len(out.Terminals) == 0 {
			fmt.Fprintln(w, "no terminal sessions")
		}
		for _, t := range out.Terminals {
			state := t.State
			if t.ExitCode != nil {
				state += fmt.Sprintf(" (exit code %d)", *t.ExitCode)
			}
			fmt.Fprintf(w, "%s: %s on %s, %d bytes unread\n", OneLine(t.ID), OneLine(state), OneLine(t.Device), t.Unread)
		}
	})), nil
}

func deviceExec(ctx context.Context, c *apiclient.Client, in deviceExecIn) (Result, error) {
	d, err := parseDevDuration("timeout", in.Timeout, 0)
	if err != nil {
		return Result{}, err
	}
	var out api.UIDeviceExecResult
	if err := c.Do(ctx, "POST", "/api/devices/exec", api.UIDeviceExec{Device: in.Device, Cwd: in.Cwd, Command: in.Command, TimeoutMS: int(d.Milliseconds())}, &out); err != nil {
		return Result{}, err
	}
	return last(c, textOf(func(w *strings.Builder) {
		if out.Truncated {
			fmt.Fprintln(w, "output was cut: only the last part is shown")
		}
		writeTerminalText(w, out.Output)
		switch {
		case out.TimedOut:
			fmt.Fprintln(w, "timed out: the command was ended")
		case out.ExitCode != nil:
			fmt.Fprintf(w, "exit code %d\n", *out.ExitCode)
		default:
			fmt.Fprintf(w, "ended without an exit code: %s\n", OneLine(out.EndNote))
		}
	})), nil
}
