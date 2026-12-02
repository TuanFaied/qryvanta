package main

import (
	"flag"
	"fmt"
	"io"

	"github.com/TuanFaied/qryvanta/internal/app"
	"github.com/TuanFaied/qryvanta/internal/connection"
)

// cmdData shows or removes the current user's Qryvanta data. The Windows uninstaller runs
// `data remove --yes` when the user asks it to delete their data (build/windows/nsis).
func cmdData(args []string, opts app.Options, stdout io.Writer) error {
	if len(args) == 0 {
		return fmt.Errorf("%w: data needs a subcommand (paths, remove)", errUsage)
	}
	switch args[0] {
	case "paths":
		return cmdDataPaths(args[1:], opts, stdout)
	case "remove":
		return cmdDataRemove(args[1:], opts, stdout)
	default:
		return fmt.Errorf("%w: unknown data subcommand %q", errUsage, args[0])
	}
}

func cmdDataPaths(args []string, opts app.Options, stdout io.Writer) error {
	fs := flag.NewFlagSet("data paths", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	asJSON := fs.Bool("json", false, "print JSON")
	if err := fs.Parse(args); err != nil {
		return fmt.Errorf("%w: %v", errUsage, err)
	}
	if fs.NArg() > 0 {
		return fmt.Errorf("%w: unexpected argument %q", errUsage, fs.Arg(0))
	}
	d, err := app.FindUserData(opts.ConfigPath)
	if err != nil {
		return err
	}
	if *asJSON {
		return writeJSON(stdout, d)
	}
	fmt.Fprintf(stdout, "Settings, connections and history: %s\n", d.ConfigDir)
	if d.LogDir != "" {
		fmt.Fprintf(stdout, "Logs:                              %s\n", d.LogDir)
	}
	if d.WebViewDir != "" {
		fmt.Fprintf(stdout, "Window layout and caches:          %s\n", d.WebViewDir)
	}
	_, err = fmt.Fprintf(stdout, "Saved passwords:                   Windows Credential Manager, for %d connection(s)\n", d.Connections)
	return err
}

func cmdDataRemove(args []string, opts app.Options, stdout io.Writer) error {
	fs := flag.NewFlagSet("data remove", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	yes := fs.Bool("yes", false, "confirm: delete the data without asking")
	asJSON := fs.Bool("json", false, "print JSON")
	if err := fs.Parse(args); err != nil {
		return fmt.Errorf("%w: %v", errUsage, err)
	}
	if fs.NArg() > 0 {
		return fmt.Errorf("%w: unexpected argument %q", errUsage, fs.Arg(0))
	}
	if !*yes {
		return fmt.Errorf("%w: data remove deletes your settings, saved connections and their passwords, "+
			"the query history (with its SQL text) and the logs; it cannot be undone. Add --yes to go ahead", errUsage)
	}
	creds := opts.Credentials
	if creds == nil {
		creds = connection.NewKeyringStore()
	}
	removed, err := app.RemoveUserData(opts.ConfigPath, creds)
	if *asJSON {
		if werr := writeJSON(stdout, removed); werr != nil {
			return werr
		}
	} else {
		fmt.Fprintf(stdout, "Removed %d saved password(s), %d file(s) and %d folder(s).\n", removed.Passwords, len(removed.Files), len(removed.Dirs))
	}
	return err
}
