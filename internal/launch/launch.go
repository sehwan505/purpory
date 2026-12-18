// Package launch resolves process-wide project and database arguments.
package launch

import (
	"fmt"

	"github.com/sehwan505/purpory/internal/store"
)

type Config struct {
	DBPath    string
	ProjectID string
	Args      []string
}

func Parse(arguments []string) (Config, error) {
	database, err := store.DefaultPath()
	if err != nil {
		return Config{}, err
	}
	config := Config{DBPath: database}
	for index := 0; index < len(arguments); index++ {
		argument := arguments[index]
		if argument != "--db" && argument != "--project" {
			config.Args = append(config.Args, argument)
			continue
		}
		if index+1 >= len(arguments) {
			return Config{}, fmt.Errorf("%s requires a value", argument)
		}
		index++
		switch argument {
		case "--db":
			config.DBPath = arguments[index]
		case "--project":
			config.ProjectID = arguments[index]
		}
	}
	return config, nil
}
