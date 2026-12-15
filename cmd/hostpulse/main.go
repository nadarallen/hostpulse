// Command hostpulse runs the hostpulse Prometheus exporter, check CLI, and config validator.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/nadarallen/hostpulse/internal/buildinfo"
	"github.com/nadarallen/hostpulse/internal/check"
	"github.com/nadarallen/hostpulse/internal/config"
	"github.com/nadarallen/hostpulse/internal/gather"
	"github.com/nadarallen/hostpulse/internal/model"
	"github.com/nadarallen/hostpulse/internal/server"
)

const (
	exitOK      = 0
	exitUnknown = 3

	defaultCheckTimeout  = 30 * time.Second
	defaultShutdownGrace = 10 * time.Second
)

type snapshotter interface {
	Snapshot(ctx context.Context) (*model.Snapshot, error)
}

type deps struct {
	newGatherer func(config.Config, *slog.Logger) snapshotter
}

func (d deps) gatherer(cfg config.Config, log *slog.Logger) snapshotter {
	if d.newGatherer != nil {
		return d.newGatherer(cfg, log)
	}
	return gather.FromConfig(cfg, log)
}

type subcommand struct {
	name        string
	argsSummary string
	description string
	flags       func() *flag.FlagSet
}

func subcommands() []subcommand {
	return []subcommand{
		{
			name:        "serve",
			argsSummary: "[-config FILE] [-listen ADDR]",
			description: "Run the Prometheus exporter and snapshot HTTP server",
			flags: func() *flag.FlagSet {
				fs := flag.NewFlagSet("serve", flag.ContinueOnError)
				fs.String("config", "", "Path to YAML configuration file")
				fs.String("listen", "", "HTTP listen address override")
				return fs
			},
		},
		{
			name:        "check",
			argsSummary: "[-config FILE] [-json] [-timeout DURATION]",
			description: "Run all enabled collectors once and evaluate health thresholds",
			flags: func() *flag.FlagSet {
				fs := flag.NewFlagSet("check", flag.ContinueOnError)
				fs.String("config", "", "Path to YAML configuration file")
				fs.Bool("json", false, "Print report as JSON")
				fs.Duration("timeout", defaultCheckTimeout, "Maximum time to wait for snapshot gather")
				return fs
			},
		},
		{
			name:        "validate",
			argsSummary: "-config FILE",
			description: "Validate a YAML configuration file and exit",
			flags: func() *flag.FlagSet {
				fs := flag.NewFlagSet("validate", flag.ContinueOnError)
				fs.String("config", "", "Path to YAML configuration file (required)")
				return fs
			},
		},
		{
			name:        "version",
			argsSummary: "",
			description: "Print version, commit, and Go runtime version",
			flags: func() *flag.FlagSet {
				return flag.NewFlagSet("version", flag.ContinueOnError)
			},
		},
		{
			name:        "help",
			argsSummary: "",
			description: "Show this usage information",
			flags: func() *flag.FlagSet {
				return flag.NewFlagSet("help", flag.ContinueOnError)
			},
		},
	}
}

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	code := run(ctx, os.Args[1:], os.Stdout, os.Stderr, deps{})
	stop()
	os.Exit(code)
}

func run(ctx context.Context, args []string, stdout, stderr io.Writer, d deps) int {
	if len(args) == 0 {
		usage(stderr)
		return exitUnknown
	}

	switch args[0] {
	case "serve":
		return runServe(ctx, args[1:], stderr, d)
	case "check":
		return runCheck(ctx, args[1:], stdout, stderr, d)
	case "validate":
		return runValidate(args[1:], stdout, stderr)
	case "version":
		return runVersion(args[1:], stdout, stderr)
	case "help", "-h", "--help", "-help":
		usage(stdout)
		return exitOK
	default:
		_, _ = fmt.Fprintf(stderr, "unknown command %q\n\n", args[0])
		usage(stderr)
		return exitUnknown
	}
}

func usage(w io.Writer) {
	_, _ = fmt.Fprintln(w, "Usage: hostpulse <command> [flags]")
	_, _ = fmt.Fprintln(w)
	_, _ = fmt.Fprintln(w, "Commands:")
	for _, cmd := range subcommands() {
		sig := cmd.name
		if cmd.argsSummary != "" {
			sig += " " + cmd.argsSummary
		}
		_, _ = fmt.Fprintf(w, "  %-46s %s\n", sig, cmd.description)

		fs := cmd.flags()
		fs.SetOutput(w)
		fs.VisitAll(func(f *flag.Flag) {
			def := ""
			if f.DefValue != "" {
				def = fmt.Sprintf(" (default %s)", f.DefValue)
			}
			_, _ = fmt.Fprintf(w, "      -%-12s %s%s\n", f.Name, f.Usage, def)
		})
	}
}

func parseSubcommandFlags(fs *flag.FlagSet, args []string, stderr io.Writer) (int, bool) {
	fs.SetOutput(stderr)
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return exitOK, false
		}
		return exitUnknown, false
	}
	if fs.NArg() > 0 {
		_, _ = fmt.Fprintf(stderr, "%s: unexpected arguments: %v\n", fs.Name(), fs.Args())
		return exitUnknown, false
	}
	return exitOK, true
}

func loadConfig(path string) (config.Config, error) {
	if path == "" {
		return config.Default(), nil
	}
	return config.Load(path)
}

func newLogger(cfg config.Log, w io.Writer) *slog.Logger {
	opts := &slog.HandlerOptions{Level: cfg.SlogLevel()}
	if cfg.Format == "json" {
		return slog.New(slog.NewJSONHandler(w, opts))
	}
	return slog.New(slog.NewTextHandler(w, opts))
}

func runServe(ctx context.Context, args []string, stderr io.Writer, d deps) int {
	fs := flag.NewFlagSet("serve", flag.ContinueOnError)
	configPath := fs.String("config", "", "Path to YAML configuration file")
	listenAddr := fs.String("listen", "", "HTTP listen address override")
	if code, ok := parseSubcommandFlags(fs, args, stderr); !ok {
		return code
	}

	cfg, err := loadConfig(*configPath)
	if err != nil {
		_, _ = fmt.Fprintln(stderr, err)
		return exitUnknown
	}
	if *listenAddr != "" {
		if _, _, err := net.SplitHostPort(*listenAddr); err != nil {
			_, _ = fmt.Fprintf(stderr, "serve: invalid -listen %q: %v\n", *listenAddr, err)
			return exitUnknown
		}
		cfg.Listen = *listenAddr
	}

	log := newLogger(cfg.Log, stderr)
	g := d.gatherer(cfg, log)
	h := server.Handler(g, buildinfo.Get(), log)
	if err := server.Run(ctx, cfg.Listen, h, defaultShutdownGrace, log); err != nil {
		log.Error("server exited with error", "error", err)
		return 1
	}
	return exitOK
}

func runCheck(ctx context.Context, args []string, stdout, stderr io.Writer, d deps) int {
	fs := flag.NewFlagSet("check", flag.ContinueOnError)
	configPath := fs.String("config", "", "Path to YAML configuration file")
	jsonOut := fs.Bool("json", false, "Print report as JSON")
	timeout := fs.Duration("timeout", defaultCheckTimeout, "Maximum time to wait for snapshot gather")
	if code, ok := parseSubcommandFlags(fs, args, stderr); !ok {
		return code
	}

	if *timeout <= 0 {
		_, _ = fmt.Fprintln(stderr, "check: -timeout must be > 0")
		return exitUnknown
	}

	cfg, err := loadConfig(*configPath)
	if err != nil {
		_, _ = fmt.Fprintln(stderr, err)
		return exitUnknown
	}

	log := newLogger(cfg.Log, stderr)
	g := d.gatherer(cfg, log)

	checkCtx, cancel := context.WithTimeout(ctx, *timeout)
	defer cancel()

	snap, err := g.Snapshot(checkCtx)
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			msg := fmt.Sprintf("timed out after %s", *timeout)
			if *jsonOut {
				rep := check.Report{
					Status:  check.Unknown,
					Results: []check.Result{{Name: "check", Status: check.Unknown, Message: msg}},
				}
				_ = rep.WriteJSON(stdout)
			} else {
				_, _ = fmt.Fprintf(stdout, "UNKNOWN: %s\n", msg)
			}
			return exitUnknown
		}
		_, _ = fmt.Fprintf(stderr, "UNKNOWN: %v\n", err)
		return exitUnknown
	}

	rep := check.Evaluate(snap, cfg, time.Now())
	if *jsonOut {
		if err := rep.WriteJSON(stdout); err != nil {
			_, _ = fmt.Fprintf(stderr, "write json report: %v\n", err)
			return exitUnknown
		}
	} else {
		if err := rep.WriteText(stdout); err != nil {
			_, _ = fmt.Fprintf(stderr, "write text report: %v\n", err)
			return exitUnknown
		}
	}
	return int(rep.Status)
}

func runValidate(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("validate", flag.ContinueOnError)
	configPath := fs.String("config", "", "Path to YAML configuration file (required)")
	if code, ok := parseSubcommandFlags(fs, args, stderr); !ok {
		return code
	}

	if *configPath == "" {
		_, _ = fmt.Fprintln(stderr, "validate: -config is required")
		return exitUnknown
	}
	if _, err := config.Load(*configPath); err != nil {
		_, _ = fmt.Fprintln(stderr, err)
		return exitUnknown
	}
	_, _ = fmt.Fprintf(stdout, "config %s is valid\n", *configPath)
	return exitOK
}

func runVersion(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("version", flag.ContinueOnError)
	if code, ok := parseSubcommandFlags(fs, args, stderr); !ok {
		return code
	}
	_, _ = fmt.Fprintln(stdout, buildinfo.Get().String())
	return exitOK
}
