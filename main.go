package main

import (
	"context"
	"os"
	"strings"

	"dokku-event-listener/commands"

	"github.com/josegonzalez/cli-skeleton/command"
	"github.com/mitchellh/cli"
)

// The name of the cli tool
var AppName = "dokku-event-listener"

// Holds the version
var Version string

func main() {
	os.Exit(Run(os.Args[1:]))
}

// Executes the specified subcommand
func Run(args []string) int {
	return command.Main(context.Background(), AppName, Version, defaultArgs(args), Commands,
		command.WithUi(func(u cli.Ui) cli.Ui {
			return command.HumanZerologUiWithFields(u, make(map[string]interface{}, 0))
		}),
	)
}

// defaultArgs runs the watch command when no subcommand is given, so running
// the binary without arguments or with only flags keeps watching containers
func defaultArgs(args []string) []string {
	for _, arg := range args {
		if !strings.HasPrefix(arg, "-") {
			return args
		}

		switch arg {
		case "-h", "--help", "-v", "--version":
			return args
		}
	}

	return append([]string{"watch"}, args...)
}

// Returns a list of implemented commands
func Commands(ctx context.Context, meta command.Meta) map[string]cli.CommandFactory {
	return map[string]cli.CommandFactory{
		"watch": func() (cli.Command, error) {
			return &commands.WatchCommand{Meta: meta}, nil
		},
		"version": func() (cli.Command, error) {
			return &command.VersionCommand{Meta: meta}, nil
		},
	}
}
