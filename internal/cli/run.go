package cli

import (
	"context"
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
	if len(config.Args) == 1 && config.Args[0] == "version" {
		fmt.Fprintln(output, product.Version)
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
		if len(config.Args) != 1 {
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
	if len(config.Args) >= 2 && config.Args[0] == "model" && config.Args[1] == "provider" {
		service, err := product.OpenGlobal(context.Background(), config.DBPath)
		if err != nil {
			fmt.Fprintf(errorOutput, "purpory: %v\n", err)
			return 1
		}
		defer service.Close()
		if err := runCLI(context.Background(), service, config.Args, input, output); err != nil {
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
	if err := runCLI(context.Background(), service, config.Args, input, output); err != nil {
		fmt.Fprintf(errorOutput, "purpory: %v\n", err)
		return 1
	}
	return 0
}
