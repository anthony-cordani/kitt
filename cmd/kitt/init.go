package main

import (
	"bufio"
	"errors"
	"flag"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/anthony-cordani/kitt/internal/install"
	"github.com/anthony-cordani/kitt/internal/manifest"
	"github.com/anthony-cordani/kitt/internal/scaffold"
	"github.com/anthony-cordani/kitt/internal/source"
)

// sourceFlags collects repeated --source alias=url flags.
type sourceFlags map[string]string

func (s sourceFlags) String() string { return "" }

func (s sourceFlags) Set(v string) error {
	alias, url, ok := strings.Cut(v, "=")
	if !ok || alias == "" || url == "" {
		return errors.New("want alias=url")
	}
	s[alias] = url
	return nil
}

func initCmd(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("init", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() {
		fmt.Fprintln(stderr, "Usage: kitt init [-g] [--source alias=url]... [--no-defaults]")
		fs.PrintDefaults()
	}
	sources := sourceFlags{}
	fs.Var(sources, "source", "skills repository as alias=url (repeatable)")
	global := fs.Bool("g", false, "save sources in the user kitt.toml")
	noDefaults := fs.Bool("no-defaults", false, "do not add the default skills of the sources")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 1
	}
	if fs.NArg() != 0 {
		fs.Usage()
		return 1
	}
	var err error
	if *global {
		var hasNoDefaults bool
		fs.Visit(func(f *flag.Flag) {
			hasNoDefaults = hasNoDefaults || f.Name == "no-defaults"
		})
		switch {
		case hasNoDefaults:
			fmt.Fprintln(stderr, "kitt init: --no-defaults cannot be used with -g")
			fs.Usage()
			return 1
		case len(sources) == 0 && !isTerminal(os.Stdin):
			fmt.Fprintln(stderr, "kitt init: -g requires at least one --source alias=url when stdin is not a terminal")
			fs.Usage()
			return 1
		}
		err = initGlobal(sources, stdout)
	} else {
		err = initProject(sources, stdout, *noDefaults)
	}
	if err != nil {
		fmt.Fprintf(stderr, "kitt init: %v\n", err)
		return 1
	}
	return 0
}

func initGlobal(sources sourceFlags, out io.Writer) error {
	if len(sources) == 0 {
		if err := askSources(bufio.NewReader(os.Stdin), out, sources); err != nil {
			return err
		}
		if len(sources) == 0 {
			return nil
		}
	}
	return install.InitGlobalSources(sources, out)
}

func initProject(sources sourceFlags, out io.Writer, noDefaults bool) error {
	root, err := os.Getwd()
	if err != nil {
		return err
	}
	if len(sources) == 0 {
		if _, err := os.Stat(filepath.Join(root, manifest.FileName)); os.IsNotExist(err) {
			inherited, err := userSources()
			if err != nil {
				return err
			}
			if len(inherited) > 0 {
				sources = inherited
				aliases := slices.Sorted(maps.Keys(sources))
				fmt.Fprintf(out, "using user-level sources: %s\n", strings.Join(aliases, ", "))
			} else if isTerminal(os.Stdin) {
				if err := askSources(bufio.NewReader(os.Stdin), out, sources); err != nil {
					return err
				}
			}
		}
	}
	return scaffold.Init(scaffold.Options{Root: root, Sources: sources, Out: out, NoDefaults: noDefaults})
}

func userSources() (sourceFlags, error) {
	path, err := manifest.GlobalPath()
	if err != nil {
		return nil, err
	}
	m, err := manifest.Load(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", path, err)
	}
	return m.Sources, nil
}

// askSources asks for skills repositories until an empty answer.
func askSources(in *bufio.Reader, out io.Writer, sources sourceFlags) error {
	question := "Skills repository URL (empty to skip): "
	for {
		url, err := prompt(in, out, question)
		if err != nil || url == "" {
			return err
		}
		if err := source.Check(url); err != nil {
			fmt.Fprintln(out, "  not a reachable git repository, check the URL and your access")
			continue
		}
		name := defaultAlias(url)
		alias, err := prompt(in, out, fmt.Sprintf("Short name for this repository [%s]: ", name))
		if err != nil {
			return err
		}
		if alias == "" {
			alias = name
		}
		sources[alias] = url
		question = "Another repository URL (empty to finish): "
	}
}

// defaultAlias derives a short name from the last element of a repository URL.
func defaultAlias(url string) string {
	name := strings.TrimSuffix(strings.TrimRight(url, "/"), ".git")
	if i := strings.LastIndexAny(name, "/:"); i >= 0 {
		name = name[i+1:]
	}
	if name == "" {
		return "default"
	}
	return name
}

func prompt(in *bufio.Reader, out io.Writer, question string) (string, error) {
	fmt.Fprint(out, question)
	line, err := in.ReadString('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		return "", err
	}
	return strings.TrimSpace(line), nil
}

func isTerminal(f *os.File) bool {
	info, err := f.Stat()
	if err != nil || info.Mode()&os.ModeCharDevice == 0 || f.Name() == os.DevNull {
		return false
	}
	// Redirected stdin can refer to /dev/null, which is also a character device.
	null, err := os.Stat(os.DevNull)
	return err != nil || !os.SameFile(info, null)
}
