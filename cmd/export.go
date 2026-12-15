package cmd

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/rogerio/passman/internal/vault"
	"github.com/spf13/cobra"
)

var exportCmd = &cobra.Command{
	Use:   "export [secret-name] (--output <file> | --eval -- <command...> | --print)",
	Short: "Export secrets as environment variables",
	Long: `Export secrets as environment variables.

Secret values are never written to the terminal by default. Pick a destination:

  -o, --output <file>   write KEY='value' lines to <file> (mode 0600)
      --eval -- <cmd>   run <cmd> with the secrets injected into its environment
  -p, --print           print the values to stdout (explicit opt-in)

Other flags:
      --eval            with --print, emit "export KEY='value'" statements
  -f, --force           overwrite an existing --output file
      --vault <name>    vault to read from`,
	Example: `  passman secret export github -o .env
  passman secret export github --vault work --eval -- ./deploy.sh
  eval "$(passman secret export github --eval --print)"`,
	DisableFlagParsing: true,
	RunE: func(cmd *cobra.Command, rawArgs []string) error {
		opts, err := parseExportArgs(rawArgs)
		if err != nil {
			return err
		}
		if opts.help {
			cmd.SetOut(app.Out)
			return cmd.Help()
		}
		if err := opts.validate(); err != nil {
			return err
		}
		if opts.output != "" && !opts.force {
			if _, err := os.Lstat(opts.output); err == nil {
				return fmt.Errorf("output file %s already exists (use --force to overwrite)", opts.output)
			}
		}

		if err := cmd.Root().PersistentFlags().Parse(opts.rootFlags); err != nil {
			return err
		}

		v, _, password, err := app.loadVault()
		if err != nil {
			return err
		}
		defer vault.ZeroBytes(password)

		entries := v.Search(opts.secretName)

		switch {
		case len(opts.command) > 0:
			return runWithSecrets(entries, opts.command)
		case opts.output != "":
			n, err := writeEnvFile(opts.output, entries)
			if err != nil {
				return err
			}
			fmt.Fprintf(app.Out, "Exported %d secret(s) to %s\n", n, opts.output)
			return nil
		default:
			prefix := ""
			if opts.eval {
				prefix = "export "
			}
			for _, line := range envLines(entries) {
				fmt.Fprintln(app.Out, prefix+line)
			}
			return nil
		}
	},
}

type exportOptions struct {
	secretName string
	output     string
	eval       bool
	print      bool
	force      bool
	help       bool
	command    []string
	rootFlags  []string
}

func parseExportArgs(args []string) (exportOptions, error) {
	var opts exportOptions
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case a == "--":
			opts.command = args[i+1:]
			return opts, nil
		case a == "-h" || a == "--help":
			opts.help = true
		case a == "--eval":
			opts.eval = true
		case a == "-p" || a == "--print":
			opts.print = true
		case a == "-f" || a == "--force":
			opts.force = true
		case a == "-o" || a == "--output" || a == "--vault":
			if i+1 >= len(args) || args[i+1] == "--" {
				return opts, fmt.Errorf("flag needs an argument: %s", a)
			}
			i++
			if a == "--vault" {
				opts.rootFlags = append(opts.rootFlags, a, args[i])
			} else {
				opts.output = args[i]
			}
		case strings.HasPrefix(a, "--output="):
			opts.output = strings.TrimPrefix(a, "--output=")
		case strings.HasPrefix(a, "--vault="):
			opts.rootFlags = append(opts.rootFlags, a)
		case strings.HasPrefix(a, "-"):
			return opts, fmt.Errorf("unknown flag: %s", a)
		case opts.secretName == "":
			opts.secretName = a
		default:
			return opts, fmt.Errorf("unexpected argument %q (only one secret name is allowed)", a)
		}
	}
	return opts, nil
}

func (o exportOptions) validate() error {
	destinations := 0
	if len(o.command) > 0 {
		destinations++
	}
	if o.output != "" {
		destinations++
	}
	if o.print {
		destinations++
	}
	switch {
	case destinations == 0 && o.eval:
		return errors.New("--eval needs a command after --, or --print to emit export statements")
	case destinations == 0:
		return errors.New("refusing to print secrets to the terminal: use --output <file>, --eval -- <command>, or --print")
	case destinations > 1:
		return errors.New("use only one of --output, --print, or --eval -- <command>")
	case len(o.command) > 0 && !o.eval:
		return errors.New("a command after -- requires --eval")
	case o.output != "" && o.eval:
		return errors.New("--eval cannot be combined with --output")
	}
	return nil
}

func envLines(entries []vault.Entry) []string {
	lines := make([]string, 0, len(entries))
	for _, e := range entries {
		envName := toEnvVar(e.Name)
		if envName == "" {
			continue
		}
		lines = append(lines, fmt.Sprintf("%s='%s'", envName, shellEscape(e.Value)))
	}
	return lines
}

func writeEnvFile(path string, entries []vault.Entry) (int, error) {
	lines := envLines(entries)
	var content strings.Builder
	for _, l := range lines {
		content.WriteString(l)
		content.WriteByte('\n')
	}

	tmp, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".*.tmp")
	if err != nil {
		return 0, fmt.Errorf("create %s: %w", path, err)
	}
	defer os.Remove(tmp.Name())
	if err := tmp.Chmod(0600); err != nil {
		tmp.Close()
		return 0, fmt.Errorf("create %s: %w", path, err)
	}
	if _, err := tmp.WriteString(content.String()); err != nil {
		tmp.Close()
		return 0, fmt.Errorf("write %s: %w", path, err)
	}
	if err := tmp.Close(); err != nil {
		return 0, fmt.Errorf("write %s: %w", path, err)
	}
	if err := os.Rename(tmp.Name(), path); err != nil {
		return 0, fmt.Errorf("write %s: %w", path, err)
	}
	return len(lines), nil
}

func runWithSecrets(entries []vault.Entry, command []string) error {
	env := os.Environ()
	for _, e := range entries {
		if envName := toEnvVar(e.Name); envName != "" {
			env = append(env, envName+"="+e.Value)
		}
	}

	child := exec.Command(command[0], command[1:]...)
	child.Env = env
	child.Stdin = os.Stdin
	child.Stdout = app.Out
	child.Stderr = app.ErrOut

	if err := child.Run(); err != nil {
		if exitErr, ok := err.(*exec.ExitError); ok {
			os.Exit(exitErr.ExitCode())
		}
		return err
	}
	return nil
}

var invalidEnvChars = regexp.MustCompile(`[^A-Z0-9_]`)

func toEnvVar(name string) string {
	if name == "" {
		return ""
	}
	s := strings.ToUpper(name)
	s = strings.ReplaceAll(s, "-", "_")
	s = strings.ReplaceAll(s, " ", "_")
	s = invalidEnvChars.ReplaceAllString(s, "_")
	if len(s) > 0 && s[0] >= '0' && s[0] <= '9' {
		s = "_" + s
	}
	return s
}

func shellEscape(s string) string {
	return strings.ReplaceAll(s, "'", "'\"'\"'")
}

func init() {
	secretCmd.AddCommand(exportCmd)
}
