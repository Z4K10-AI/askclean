package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"math"
	"os"
	"os/signal"
	"regexp"
	"runtime/debug"
	"strconv"
	"strings"
	"syscall"

	"github.com/Z4K10-AI/askclean/internal/ui"
)

// Exit codes.
const (
	exitOK          = 0
	exitError       = 1
	exitUsage       = 2
	exitInterrupted = 130
)

// config is the parsed command line.
type config struct {
	cmd     string   // review, scan, dupes, move, protect, rules, version, help
	args    []string // the command's own arguments
	opt     ui.Options
	noColor bool
}

// usageError is a mistake in the command line.
type usageError struct{ msg string }

func (e *usageError) Error() string { return e.msg }

// sizeValue is --min-size.
type sizeValue struct{ n *int64 }

func (s sizeValue) String() string {
	if s.n == nil {
		return ""
	}
	return strconv.FormatInt(*s.n, 10)
}

func (s sizeValue) Set(v string) error {
	n, err := parseSize(v)
	if err != nil {
		return err
	}
	*s.n = n
	return nil
}

// pathsValue is --path, which may be given more than once.
type pathsValue struct{ p *[]string }

func (p pathsValue) String() string {
	if p.p == nil {
		return ""
	}
	return strings.Join(*p.p, ",")
}

func (p pathsValue) Set(v string) error {
	if strings.TrimSpace(v) == "" {
		return errors.New("needs a folder")
	}
	*p.p = append(*p.p, v)
	return nil
}

// depthValue is --depth: 0 turns the project search off.
type depthValue struct{ d *int }

func (d depthValue) String() string {
	if d.d == nil {
		return ""
	}
	return strconv.Itoa(*d.d)
}

func (d depthValue) Set(v string) error {
	n, err := strconv.Atoi(strings.TrimSpace(v))
	if err != nil || n < 0 {
		return errors.New("must be a whole number, 0 or more")
	}
	if n == 0 {
		*d.d = -1 // no project search
	} else {
		*d.d = n
	}
	return nil
}

// parseSize reads sizes such as "500MB", "1GB", "2.5G", "1.5 GiB" or a plain
// number of bytes. Units are decimal (1 GB = 1,000,000,000 bytes) like the
// sizes askclean shows; KiB, MiB, GiB and TiB are binary.
func parseSize(s string) (int64, error) {
	orig := s
	s = strings.ReplaceAll(strings.TrimSpace(s), " ", "")
	s = strings.ReplaceAll(s, "_", "")
	i := 0
	for i < len(s) && (s[i] >= '0' && s[i] <= '9' || s[i] == '.') {
		i++
	}
	num, unit := s[:i], strings.ToLower(s[i:])
	if num == "" {
		return 0, fmt.Errorf("%q is not a size (try 500MB, 1GB or 2.5G)", orig)
	}
	v, err := strconv.ParseFloat(num, 64)
	if err != nil {
		return 0, fmt.Errorf("%q is not a size (try 500MB, 1GB or 2.5G)", orig)
	}
	mult := map[string]float64{
		"": 1, "b": 1,
		"k": 1e3, "kb": 1e3, "m": 1e6, "mb": 1e6, "g": 1e9, "gb": 1e9, "t": 1e12, "tb": 1e12,
		"ki": 1 << 10, "kib": 1 << 10, "mi": 1 << 20, "mib": 1 << 20,
		"gi": 1 << 30, "gib": 1 << 30, "ti": 1 << 40, "tib": 1 << 40,
	}
	m, ok := mult[unit]
	if !ok {
		return 0, fmt.Errorf("%q has an unknown unit (use B, kB, MB, GB or TB)", orig)
	}
	b := math.Round(v * m)
	if b <= 0 {
		return 0, fmt.Errorf("%q must be more than 0", orig)
	}
	if b >= math.MaxInt64 {
		return 0, fmt.Errorf("%q is too big", orig)
	}
	return int64(b), nil
}

// commands and how many arguments each takes.
var commands = map[string]struct{ min, max int }{
	"review":  {0, 0},
	"scan":    {0, 1},
	"dupes":   {1, -1},
	"move":    {2, 2},
	"protect": {1, 2},
	"rules":   {0, 0},
	"status":  {0, 0},
	"undo":    {0, 0},
	"version": {0, 0},
	"help":    {0, -1},
}

// parseArgs reads the command line. Options may come before or after the
// command and between its arguments; "--" ends the options.
func parseArgs(args []string) (config, error) {
	var c config
	fs := flag.NewFlagSet("askclean", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.BoolVar(&c.opt.DryRun, "dry-run", false, "")
	fs.BoolVar(&c.opt.Permanent, "permanent", false, "")
	fs.BoolVar(&c.noColor, "no-color", false, "")
	fs.Var(sizeValue{&c.opt.MinSize}, "min-size", "")
	fs.Var(pathsValue{&c.opt.Paths}, "path", "")
	fs.Var(depthValue{&c.opt.Depth}, "depth", "")
	help := false
	fs.BoolVar(&help, "h", false, "")
	fs.BoolVar(&help, "help", false, "")

	rest, after := args, []string(nil)
	for i, a := range args {
		if a == "--" {
			rest, after = args[:i], args[i+1:]
			break
		}
	}
	var pos []string
	for {
		if err := fs.Parse(rest); err != nil {
			return c, &usageError{friendlyFlagError(err)}
		}
		rest = fs.Args()
		if len(rest) == 0 {
			break
		}
		pos = append(pos, rest[0])
		rest = rest[1:]
	}
	pos = append(pos, after...)

	c.cmd = "review"
	if len(pos) > 0 {
		c.cmd = strings.ToLower(pos[0])
		c.args = pos[1:]
	}
	if help {
		c.cmd, c.args = "help", nil
	}
	spec, ok := commands[c.cmd]
	if !ok {
		return c, &usageError{fmt.Sprintf("unknown command %q", pos[0])}
	}
	if len(c.args) < spec.min || (spec.max >= 0 && len(c.args) > spec.max) {
		return c, &usageError{argsMessage(c.cmd)}
	}
	if c.cmd == "protect" {
		sub := strings.ToLower(c.args[0])
		switch {
		case sub == "list" && len(c.args) == 1:
		case (sub == "add" || sub == "remove") && len(c.args) == 2:
		default:
			return c, &usageError{argsMessage("protect")}
		}
		c.args[0] = sub
	}
	return c, nil
}

func friendlyFlagError(err error) string {
	msg := err.Error()
	switch {
	case strings.HasPrefix(msg, "flag provided but not defined: "):
		return "unknown option " + strings.TrimPrefix(msg, "flag provided but not defined: ")
	case strings.HasPrefix(msg, "flag needs an argument: -"):
		return "-" + strings.TrimPrefix(msg, "flag needs an argument: ") + " needs a value"
	case strings.HasPrefix(msg, "invalid value "):
		// invalid value "x" for flag -min-size: <reason>
		if i := strings.Index(msg, " for flag -"); i > 0 {
			rest := msg[i+len(" for flag -"):]
			name, reason, _ := strings.Cut(rest, ": ")
			return "--" + name + ": " + reason
		}
	case strings.HasPrefix(msg, "invalid boolean value "):
		return msg
	}
	return msg
}

func argsMessage(cmd string) string {
	switch cmd {
	case "review":
		return "askclean (review) takes no arguments; to look at one folder use: askclean scan <folder>"
	case "scan":
		return "usage: askclean scan [folder]"
	case "dupes":
		return "usage: askclean dupes <folder>... (at least one folder)"
	case "move":
		return "usage: askclean move <path> <destination-folder>"
	case "protect":
		return "usage: askclean protect list | askclean protect add <path> | askclean protect remove <path>"
	}
	return "usage: askclean " + cmd + " (no arguments)"
}

// pseudoVersion matches the versions Go makes up for untagged builds, such
// as v0.0.0-20261127120000-abcdef123456 or v1.2.4-0.20261127120000-abcdef123456.
var pseudoVersion = regexp.MustCompile(`\d{14}-[0-9a-f]{12}`)

// buildVersion is the module version when installed with
// `go install github.com/Z4K10-AI/askclean/cmd/askclean@v1.2.3`; "" for
// local, untagged or modified builds.
var buildVersion = func() string {
	bi, ok := debug.ReadBuildInfo()
	if !ok {
		return ""
	}
	v := bi.Main.Version
	if !strings.HasPrefix(v, "v") || strings.Contains(v, "+") || pseudoVersion.MatchString(v) {
		return ""
	}
	return v
}

// versionLine is what `askclean version` prints.
func versionLine() string {
	v := version
	if v == "" || v == "dev" {
		v = "dev"
		if bv := buildVersion(); bv != "" {
			v = strings.TrimPrefix(bv, "v")
		}
	}
	var extra []string
	if commit != "" {
		extra = append(extra, commit)
	}
	if date != "" {
		extra = append(extra, date)
	}
	if len(extra) == 0 {
		return "askclean " + v
	}
	return "askclean " + v + " (" + strings.Join(extra, ", ") + ")"
}

// newEnv builds the real environment (disk, Trash, settings, terminal).
// Tests replace it with one on a fake home folder.
var newEnv = ui.NewSystemEnv

// run is the whole program; main only calls it. It returns the exit code.
func run(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	c, err := parseArgs(args)
	if err != nil {
		fmt.Fprintln(stderr, "askclean: "+err.Error())
		fmt.Fprintln(stderr, `Run "askclean help" to see the commands and options.`)
		return exitUsage
	}
	switch c.cmd {
	case "help":
		io.WriteString(stdout, helpText())
		return exitOK
	case "version":
		fmt.Fprintln(stdout, versionLine())
		return exitOK
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	go func() {
		// After the first Ctrl+C askclean stops safely by itself; a second
		// one ends it at once.
		<-ctx.Done()
		stop()
	}()

	env := newEnv(stdin, stdout, c.noColor)
	return exitCode(dispatch(ctx, env, c), stderr)
}

func dispatch(ctx context.Context, env *ui.Env, c config) error {
	switch c.cmd {
	case "review":
		return ui.Review(ctx, env, c.opt)
	case "scan":
		path := ""
		if len(c.args) == 1 {
			path = c.args[0]
		}
		return ui.ScanReport(ctx, env, c.opt, path)
	case "dupes":
		return ui.Dupes(ctx, env, c.opt, c.args)
	case "move":
		return ui.Move(ctx, env, c.opt, c.args[0], c.args[1])
	case "protect":
		switch c.args[0] {
		case "list":
			return ui.ProtectList(env)
		case "add":
			if c.opt.DryRun {
				env.Term.Line("DRY RUN: would add " + c.args[1] + " to your protected list. Nothing was changed.")
				return nil
			}
			return ui.ProtectAdd(env, c.args[1])
		case "remove":
			if c.opt.DryRun {
				env.Term.Line("DRY RUN: would remove " + c.args[1] + " from your protected list. Nothing was changed.")
				return nil
			}
			return ui.ProtectRemove(env, c.args[1])
		}
	case "rules":
		return ui.Rules(env)
	case "status":
		return ui.Status(env)
	case "undo":
		return ui.Undo(ctx, env, c.opt)
	}
	return &usageError{"unknown command " + c.cmd}
}

func exitCode(err error, stderr io.Writer) int {
	if err == nil {
		return exitOK
	}
	if errors.Is(err, ui.ErrInterrupted) {
		return exitInterrupted
	}
	var ue *ui.UsageError
	var ce *usageError
	if errors.As(err, &ue) || errors.As(err, &ce) {
		fmt.Fprintln(stderr, "askclean: "+err.Error())
		return exitUsage
	}
	fmt.Fprintln(stderr, "askclean: "+err.Error())
	return exitError
}
