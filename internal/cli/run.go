package cli

import (
	"context"
	"flag"
	"fmt"
	"io"

	product "github.com/sehwan505/purpory/internal/app"
	"github.com/sehwan505/purpory/internal/launch"
)

func Run(arguments []string, input io.Reader, output, errorOutput io.Writer) int {
	config, err := launch.Parse(arguments)
	if err != nil {
		fmt.Fprintf(errorOutput, "purpory: %v\n", err)
		return 2
	}
	if len(config.Args) == 0 || (len(config.Args) == 1 && (config.Args[0] == "help" || config.Args[0] == "--help" || config.Args[0] == "-h")) {
		fmt.Fprintln(output, usage)
		return 0
	}
	if config.Args[0] == "version" {
		if err := runVersionCommand(config.Args[1:], config.JSON, output); err != nil {
			fmt.Fprintf(errorOutput, "purpory: %v\n", err)
			return 2
		}
		return 0
	}
	if config.Args[0] == "project" {
		if err := runProjectCommand(context.Background(), config, config.Args[1:], output); err != nil {
			fmt.Fprintf(errorOutput, "purpory: %v\n", err)
			return 1
		}
		return 0
	}
	if config.Args[0] == "maintenance" {
		flags := flag.NewFlagSet("maintenance", flag.ContinueOnError)
		flags.SetOutput(io.Discard)
		_ = flags.Bool("json", config.JSON, "write output as JSON")
		if err := parseFlags(flags, config.Args[1:]); err != nil {
			fmt.Fprintf(errorOutput, "purpory: %v\n", err)
			return 2
		}
		if flags.NArg() != 0 {
			fmt.Fprintln(errorOutput, "purpory: maintenance accepts no arguments")
			return 2
		}
		result, err := product.Maintain(context.Background(), config.DBPath)
		if err == nil {
			err = writeJSON(output, result, nil)
		}
		if err != nil {
			fmt.Fprintf(errorOutput, "purpory: %v\n", err)
			return 1
		}
		return 0
	}
	if config.Args[0] == "model" {
		service, err := product.OpenGlobal(context.Background(), config.DBPath)
		if err != nil {
			fmt.Fprintf(errorOutput, "purpory: %v\n", err)
			return 1
		}
		defer service.Close()
		if err := runCLIWithJSON(context.Background(), service, config.Args, input, output, config.JSON); err != nil {
			fmt.Fprintf(errorOutput, "purpory: %v\n", err)
			return 1
		}
		return 0
	}
	service, err := product.Open(context.Background(), config.DBPath, config.ProjectID)
	if err != nil {
		fmt.Fprintf(errorOutput, "purpory: %v\n", err)
		return 1
	}
	defer service.Close()
	if err := runCLIWithJSON(context.Background(), service, config.Args, input, output, config.JSON); err != nil {
		fmt.Fprintf(errorOutput, "purpory: %v\n", err)
		return 1
	}
	return 0
}
