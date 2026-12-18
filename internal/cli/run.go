package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"

	product "github.com/sehwan505/purpory/internal/app"
	"github.com/sehwan505/purpory/internal/integration"
	"github.com/sehwan505/purpory/internal/launch"
	"github.com/sehwan505/purpory/internal/project"
)

func Run(arguments []string, input io.Reader, output, errorOutput io.Writer) int {
	config, err := launch.Parse(arguments)
	if err != nil {
		fmt.Fprintf(errorOutput, "purpory: %v\n", err)
		return 2
	}
	if err := validateExpectedProject(config); err != nil {
		fmt.Fprintf(errorOutput, "purpory: %v\n", err)
		return 2
	}
	if len(config.Args) == 1 && (config.Args[0] == "help" || config.Args[0] == "--help" || config.Args[0] == "-h") {
		fmt.Fprintln(output, usage)
		return 0
	}
	if len(config.Args) == 1 && config.Args[0] == "version" {
		fmt.Fprintln(output, product.Version)
		return 0
	}
	if len(config.Args) > 0 && config.Args[0] == "setup" {
		if err := runSetupCommand(context.Background(), config, config.Args[1:], output); err != nil {
			fmt.Fprintf(errorOutput, "purpory: %v\n", err)
			return 1
		}
		return 0
	}
	if len(config.Args) > 0 && config.Args[0] == "project" {
		if err := runProjectCommand(context.Background(), config, config.Args[1:], output); err != nil {
			fmt.Fprintf(errorOutput, "purpory: %v\n", err)
			return 1
		}
		return 0
	}
	if len(config.Args) > 0 && config.Args[0] == "integration" {
		if err := runIntegrationCommand(config.Args[1:], output); err != nil {
			fmt.Fprintf(errorOutput, "purpory: %v\n", err)
			return 1
		}
		return 0
	}
	if len(config.Args) > 0 && config.Args[0] == "maintenance" {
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
		service, err := product.OpenDesktop(context.Background(), config.DBPath, config.ProjectID)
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
	var service *product.Service
	if config.ExpectedProjectID != "" {
		service, err = product.OpenExpectedProject(context.Background(), config.Root, config.DBPath, config.ExpectedProjectID)
	} else {
		service, err = product.Open(context.Background(), config.Root, config.DBPath, config.ProjectID)
	}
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

func validateExpectedProject(config launch.Config) error {
	if !config.ExpectedProjectSet {
		return nil
	}
	if strings.TrimSpace(config.ExpectedProjectID) == "" {
		return errors.New("--expect-project requires a non-empty ID")
	}
	if config.ProjectSet || project.RequestedID(config.ProjectID) != "" {
		return errors.New("--expect-project cannot be combined with --project or PURPORY_PROJECT_ID")
	}
	if len(config.Args) == 0 {
		return errors.New("--expect-project requires remember, query, or explain")
	}
	switch config.Args[0] {
	case "remember", "query", "explain":
		return nil
	default:
		return errors.New("--expect-project supports only remember, query, and explain")
	}
}

func runIntegrationCommand(arguments []string, output io.Writer) error {
	if len(arguments) != 2 {
		return errors.New("integration requires agent and install or uninstall")
	}
	var result string
	var err error
	switch arguments[1] {
	case "install":
		result, err = integration.Install(arguments[0])
	case "uninstall":
		result, err = integration.Uninstall(arguments[0])
	default:
		return errors.New("integration requires install or uninstall")
	}
	if err != nil {
		return err
	}
	_, err = fmt.Fprintln(output, result)
	return err
}
