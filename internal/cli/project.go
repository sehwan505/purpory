package cli

import (
	"context"
	"errors"
	"flag"
	"io"

	product "github.com/sehwan505/purpory/internal/app"
	"github.com/sehwan505/purpory/internal/launch"
)

func runProjectCommand(ctx context.Context, config launch.Config, arguments []string, output io.Writer) error {
	if len(arguments) == 0 {
		return errors.New("project requires add <ID>, list, use <ID>, or remove <ID>")
	}
	switch arguments[0] {
	case "list":
		if len(arguments) != 1 {
			return errors.New("project list accepts no arguments")
		}
		values, defaultID, err := product.ListProjects(ctx, config.DBPath)
		if err != nil {
			return err
		}
		return writeJSON(output, map[string]any{"default": defaultID, "projects": values}, nil)
	case "use":
		if len(arguments) != 2 {
			return errors.New("project use requires one project ID")
		}
		selected, err := product.UseProject(ctx, config.DBPath, arguments[1])
		return writeJSON(output, selected, err)
	case "remove":
		if len(arguments) != 2 {
			return errors.New("project remove requires one project ID")
		}
		removed, err := product.RemoveProject(ctx, config.DBPath, arguments[1])
		return writeJSON(output, removed, err)
	case "add":
		flags := flag.NewFlagSet("project add", flag.ContinueOnError)
		flags.SetOutput(io.Discard)
		name := flags.String("name", "", "project display name")
		description := flags.String("desc", "", "optional project description")
		if err := parseFlags(flags, arguments[1:]); err != nil {
			return err
		}
		if flags.NArg() != 1 {
			return errors.New("project add requires one project ID")
		}
		value, err := product.AddProject(ctx, config.DBPath, flags.Arg(0), *name, *description)
		return writeJSON(output, value, err)
	default:
		return errors.New("project requires add <ID>, list, use <ID>, or remove <ID>")
	}
}
