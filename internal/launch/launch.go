// Package launch resolves process-wide project and database arguments.
package launch

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/sehwan505/purpory/internal/store"
)

type Config struct {
	DBPath    string
	ProjectID string
	JSON      bool
	Args      []string
}

// Parse extracts leading global flags (--db, --project, --json) before the first
// subcommand or `--`, leaving subcommand arguments and values untouched.
func Parse(arguments []string) (Config, error) {
	database, err := store.DefaultPath()
	if err != nil {
		return Config{}, err
	}
	config := Config{DBPath: database}
	for index := 0; index < len(arguments); index++ {
		argument := arguments[index]
		switch {
		case argument == "--":
			config.Args = append(config.Args, arguments[index+1:]...)
			return config, nil
		case argument == "--db":
			if index+1 >= len(arguments) {
				return Config{}, fmt.Errorf("%s requires a value", argument)
			}
			index++
			config.DBPath = arguments[index]
		case strings.HasPrefix(argument, "--db="):
			config.DBPath = strings.TrimPrefix(argument, "--db=")
		case argument == "--project":
			if index+1 >= len(arguments) {
				return Config{}, fmt.Errorf("%s requires a value", argument)
			}
			index++
			config.ProjectID = arguments[index]
		case strings.HasPrefix(argument, "--project="):
			config.ProjectID = strings.TrimPrefix(argument, "--project=")
		case argument == "--json":
			config.JSON = true
		case strings.HasPrefix(argument, "--json="):
			parsed, err := strconv.ParseBool(strings.TrimPrefix(argument, "--json="))
			if err != nil {
				return Config{}, fmt.Errorf("invalid value for --json: %w", err)
			}
			config.JSON = parsed
		default:
			config.Args = append(config.Args, arguments[index:]...)
			return config, nil
		}
	}
	return config, nil
}
