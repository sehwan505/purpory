package cli

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"time"

	product "github.com/sehwan505/purpory/internal/app"
	"github.com/sehwan505/purpory/internal/memory"
)

const usage = "usage: purpory [--db PATH] [--project ID] <project|remember|get|link|query|ingest|embed|model|maintenance|version>"

func runCLI(ctx context.Context, service *product.Service, arguments []string, input io.Reader, output io.Writer) error {
	if len(arguments) == 0 {
		return errors.New("command is required")
	}
	command := arguments[0]
	switch command {
	case "remember":
		flags := flag.NewFlagSet(command, flag.ContinueOnError)
		flags.SetOutput(io.Discard)
		value := flags.String("value", "", "memory value")
		source := flags.String("source", "", "source reference")
		kind := flags.String("kind", string(memory.Note), "note, decision, or reference")
		list := flags.Bool("list", false, "list memories")
		brief := flags.Bool("brief", false, "render a compact memory index with --list")
		jsonOutput := flags.Bool("json", false, "write output as JSON")
		history := flags.Bool("history", false, "list memory versions")
		deleteMemory := flags.Bool("delete", false, "delete a memory")
		confirm := flags.Bool("confirm", false, "confirm a memory is current and verified")
		batch := flags.String("batch", "", "preview or apply a JSON batch file (- for stdin)")
		apply := flags.Bool("apply", false, "apply a batch after optimistic-hash validation")
		prefix := flags.String("prefix", "", "key prefix")
		verified := flags.Bool("verified", false, "mark memory as verified")
		draft := flags.Bool("draft", false, "mark memory as draft")
		pin := flags.Bool("pin", false, "pin memory as protected core context")
		unpin := flags.Bool("unpin", false, "unpin memory (requires --force)")
		force := flags.Bool("force", false, "force modification, unpinning, or deletion of pinned memories")
		if err := parseFlags(flags, arguments[1:]); err != nil {
			return err
		}
		var kindSet, valueSet, sourceSet bool
		flags.Visit(func(f *flag.Flag) {
			switch f.Name {
			case "kind":
				kindSet = true
			case "value":
				valueSet = true
			case "source":
				sourceSet = true
			}
		})
		if *pin && *unpin {
			return errors.New("remember: --pin and --unpin cannot be combined")
		}
		if *verified && *draft {
			return errors.New("remember: --verified and --draft cannot be combined")
		}
		if *brief && !*list {
			return errors.New("remember --brief requires --list")
		}
		if *list {
			if flags.NArg() != 0 || valueSet || sourceSet || kindSet || *history || *deleteMemory || *confirm || *batch != "" || *apply || *pin || *unpin || *verified || *draft || *force {
				return errors.New("remember --list cannot be combined with a key or other operation flags")
			}
			if *brief {
				items, err := service.BriefMemories(ctx, *prefix)
				if err != nil {
					return err
				}
				if *jsonOutput {
					return writeJSON(output, items, nil)
				}
				_, err = fmt.Fprintln(output, renderBriefMemories(items))
				return err
			}
			result, err := service.Memories(ctx, *prefix)
			return writeJSON(output, result, err)
		}
		if *history {
			if flags.NArg() != 1 || valueSet || sourceSet || kindSet || *prefix != "" || *deleteMemory || *confirm || *batch != "" || *apply || *pin || *unpin || *verified || *draft || *force {
				return errors.New("remember --history requires one key and cannot be combined with other operation flags")
			}
			result, err := service.MemoryVersions(ctx, flags.Arg(0))
			return writeJSON(output, result, err)
		}
		if *batch != "" {
			if flags.NArg() != 0 || valueSet || sourceSet || kindSet || *prefix != "" || *deleteMemory || *confirm || *pin || *unpin || *verified || *draft {
				return errors.New("remember --batch cannot be combined with a key or another operation")
			}
			changes, err := readMemoryBatch(input, *batch)
			if err != nil {
				return err
			}
			result, err := service.MemoryBatchWithForce(ctx, changes, *apply, *force)
			return writeJSON(output, result, err)
		}
		if *apply {
			return errors.New("remember --apply requires --batch")
		}
		if *prefix != "" {
			return errors.New("remember --prefix requires --list")
		}
		if flags.NArg() != 1 {
			return errors.New("remember requires one key")
		}
		if *deleteMemory || *confirm {
			if (*deleteMemory && *confirm) || valueSet || sourceSet || kindSet || *pin || *unpin || *verified || *draft {
				return errors.New("remember --delete or --confirm requires one key and no value or source")
			}
			var result bool
			var err error
			if *deleteMemory {
				result, err = service.DeleteMemoryWithForce(ctx, flags.Arg(0), *force)
			} else {
				result, err = service.ConfirmMemory(ctx, flags.Arg(0))
			}
			return writeJSON(output, result, err)
		}
		opts := product.RememberOptions{
			Pin:      *pin,
			Unpin:    *unpin,
			Verified: *verified,
			Draft:    *draft,
			Force:    *force,
		}
		var valuePointer, sourcePointer *string
		if valueSet {
			valuePointer = value
		}
		if sourceSet {
			sourcePointer = source
		}
		if !valueSet && !sourceSet && (opts.Pin || opts.Unpin || opts.Verified || opts.Draft) {
			if kindSet {
				return errors.New("remember requires --value or --source when setting --kind")
			}
			result, err := service.RememberWithOptions(ctx, flags.Arg(0), "", nil, nil, opts)
			return writeJSON(output, result, err)
		}
		result, err := service.RememberWithOptions(ctx, flags.Arg(0), memory.Kind(*kind), valuePointer, sourcePointer, opts)
		return writeJSON(output, result, err)
	case "get":
		flags := flag.NewFlagSet(command, flag.ContinueOnError)
		flags.SetOutput(io.Discard)
		jsonOutput := flags.Bool("json", false, "write the memory as JSON")
		if err := parseFlags(flags, arguments[1:]); err != nil {
			return err
		}
		if flags.NArg() != 1 {
			return errors.New("get requires one key")
		}
		result, err := service.Get(ctx, flags.Arg(0))
		if err != nil {
			return err
		}
		if *jsonOutput {
			return writeJSON(output, result, nil)
		}
		_, err = fmt.Fprintln(output, renderGet(result))
		return err
	case "link":
		flags := flag.NewFlagSet(command, flag.ContinueOnError)
		flags.SetOutput(io.Discard)
		relation := flags.String("relation", "", "relationship label (default: related_to)")
		list := flags.Bool("list", false, "list links")
		deleteLink := flags.Bool("delete", false, "delete a link")
		jsonOutput := flags.Bool("json", false, "write links as JSON")
		if err := parseFlags(flags, arguments[1:]); err != nil {
			return err
		}
		if *list {
			if *deleteLink || *relation != "" || flags.NArg() > 1 {
				return errors.New("link --list cannot be combined with --delete or --relation and accepts at most one key")
			}
			key := ""
			if flags.NArg() == 1 {
				key = flags.Arg(0)
			}
			result, err := service.Links(ctx, key)
			if err != nil {
				return err
			}
			if *jsonOutput {
				return writeJSON(output, result, nil)
			}
			_, err = fmt.Fprintln(output, renderLinks(result))
			return err
		}
		if *deleteLink {
			if flags.NArg() != 2 {
				return errors.New("link --delete requires <from-key> and <to-key>")
			}
			removed, err := service.Unlink(ctx, flags.Arg(0), flags.Arg(1), *relation)
			return writeJSON(output, removed, err)
		}
		if flags.NArg() != 2 {
			return errors.New("link requires <from-key> and <to-key>")
		}
		result, err := service.Link(ctx, flags.Arg(0), flags.Arg(1), *relation)
		if err != nil {
			return err
		}
		if *jsonOutput {
			return writeJSON(output, result, nil)
		}
		_, err = fmt.Fprintf(output, "%s --%s--> %s\n", result.FromKey, result.Relation, result.ToKey)
		return err
	case "query":
		flags := flag.NewFlagSet(command, flag.ContinueOnError)
		flags.SetOutput(io.Discard)
		limit := flags.Int("limit", defaultQueryLimit, "maximum results")
		scope := flags.String("scope", "all", "search scope: all, memory, or ingested")
		kind := flags.String("kind", "", "memory kind filter: note, decision, or reference")
		prefix := flags.String("prefix", "", "memory key prefix filter")
		verifiedOnly := flags.Bool("verified-only", false, "return only verified memories")
		jsonOutput := flags.Bool("json", false, "write the result as JSON")
		if err := parseFlags(flags, arguments[1:]); err != nil {
			return err
		}
		if flags.NArg() != 1 {
			return errors.New("query requires one question")
		}
		if *limit < 1 || *limit > maximumQueryLimit {
			return fmt.Errorf("query limit must be between 1 and %d", maximumQueryLimit)
		}
		result, err := service.QueryWithOptions(ctx, flags.Arg(0), product.QueryOptions{
			Limit:        *limit,
			Scope:        *scope,
			Kind:         *kind,
			Prefix:       *prefix,
			VerifiedOnly: *verifiedOnly,
		})
		if err != nil {
			return err
		}
		if *jsonOutput {
			return writeJSON(output, result, nil)
		}
		_, err = fmt.Fprintln(output, renderQuery(result, *limit))
		return err
	case "ingest":
		flags := flag.NewFlagSet(command, flag.ContinueOnError)
		flags.SetOutput(io.Discard)
		jsonOutput := flags.Bool("json", false, "write the ingest result as JSON")
		if err := parseFlags(flags, arguments[1:]); err != nil {
			return err
		}
		if flags.NArg() != 1 {
			return errors.New("ingest requires one file or directory path")
		}
		result, err := service.Ingest(ctx, flags.Arg(0))
		if err != nil {
			return err
		}
		if *jsonOutput {
			return writeJSON(output, result, nil)
		}
		_, err = fmt.Fprintf(output, "ingested %d materials (%d added, %d modified, %d removed, %d unchanged); extracted %d; %d entities and %d relations",
			result.MaterialCount, result.Changes.Added, result.Changes.Modified, result.Changes.Removed, result.Changes.Unchanged,
			result.Processed, result.EntityCount, result.RelationCount)
		if err == nil && len(result.Warnings) > 0 {
			_, err = fmt.Fprintf(output, "; %d warnings", len(result.Warnings))
		}
		if err == nil {
			_, err = fmt.Fprintln(output)
		}
		for _, warning := range result.Warnings {
			if err == nil {
				_, err = fmt.Fprintf(output, "warning: %s\n", warning)
			}
		}
		return err
	case "embed":
		if len(arguments) == 2 && arguments[1] == "status" {
			result, err := service.EmbeddingStatus(ctx)
			return writeJSON(output, result, err)
		}
		limit := 0
		if len(arguments) == 2 {
			parsed, err := strconv.Atoi(arguments[1])
			if err != nil || parsed <= 0 {
				return errors.New("embed limit must be a positive integer")
			}
			limit = parsed
		} else if len(arguments) != 1 {
			return errors.New("embed accepts an optional limit")
		}
		result, err := service.SyncEmbeddings(ctx, limit)
		return writeJSON(output, result, err)
	case "model":
		if len(arguments) < 2 {
			return errors.New("model requires status, list, install, select, provider, or start")
		}
		switch arguments[1] {
		case "status":
			result, err := service.ModelState(ctx)
			return writeJSON(output, result, err)
		case "list":
			result, err := service.Models(ctx)
			return writeJSON(output, result, err)
		case "start":
			wait := 10 * time.Second
			if len(arguments) == 3 {
				seconds, err := strconv.Atoi(arguments[2])
				if err != nil || seconds <= 0 || seconds > 60 {
					return errors.New("model start wait must be 1-60 seconds")
				}
				wait = time.Duration(seconds) * time.Second
			} else if len(arguments) != 2 {
				return errors.New("model start accepts an optional wait in seconds")
			}
			status := service.StartModels(ctx, wait)
			if !status.Available {
				if status.Error == "" {
					return errors.New("model start: ollama did not become available")
				}
				return errors.New(status.Error)
			}
			return writeJSON(output, status, nil)
		case "select":
			if len(arguments) == 4 {
				result, err := service.SelectModel(ctx, arguments[2], arguments[3])
				return writeJSON(output, result, err)
			}
			if len(arguments) == 5 {
				result, err := service.SelectModelProvider(ctx, arguments[2], arguments[3], arguments[4], 0)
				return writeJSON(output, result, err)
			}
			return errors.New("model select requires a role, optional provider, and model")
		case "provider":
			return runModelProviderCommand(ctx, service, arguments[2:], input, output)
		case "install":
			if len(arguments) < 3 || len(arguments) > 4 {
				return errors.New("model install requires a model and optional role")
			}
			role := ""
			if len(arguments) == 4 {
				role = arguments[3]
			}
			result, err := service.InstallModel(ctx, arguments[2], role)
			return writeJSON(output, result, err)
		default:
			return errors.New("model requires status, list, install, select, provider, or start")
		}
	case "version":
		_, err := fmt.Fprintln(output, service.Status().Version)
		return err
	case "help", "--help", "-h":
		_, err := fmt.Fprintln(output, usage)
		return err
	default:
		return fmt.Errorf("unknown command %q", command)
	}
}

func runModelProviderCommand(ctx context.Context, service *product.Service, arguments []string, input io.Reader, output io.Writer) error {
	if len(arguments) == 1 && arguments[0] == "status" {
		state, err := service.ModelState(ctx)
		if err != nil {
			return err
		}
		return writeJSON(output, state.Providers, nil)
	}
	if len(arguments) == 2 && arguments[0] == "clear-key" {
		result, err := service.ClearProviderCredential(ctx, arguments[1])
		return writeJSON(output, result, err)
	}
	if len(arguments) < 2 || arguments[0] != "configure" {
		return errors.New("model provider requires status, configure, or clear-key")
	}
	provider := arguments[1]
	flags := flag.NewFlagSet("model provider configure", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	endpoint := flags.String("url", "", "OpenAI-compatible base URL")
	apiKeyStdin := flags.Bool("api-key-stdin", false, "read the API key from stdin")
	if err := parseFlags(flags, arguments[2:]); err != nil {
		return err
	}
	if flags.NArg() != 0 {
		return errors.New("model provider configure accepts only --url and --api-key-stdin")
	}
	apiKey := ""
	if *apiKeyStdin {
		value, err := io.ReadAll(io.LimitReader(input, 2_049))
		if err != nil {
			return fmt.Errorf("configure provider: read API key: %w", err)
		}
		if len(value) > 2_048 {
			return errors.New("configure provider: API key must be at most 2048 characters")
		}
		apiKey = strings.TrimSpace(string(value))
		if apiKey == "" {
			return errors.New("configure provider: API key from stdin is empty")
		}
	}
	result, err := service.ConfigureProvider(ctx, provider, *endpoint, apiKey)
	return writeJSON(output, result, err)
}

func readMemoryBatch(input io.Reader, path string) ([]memory.BatchChange, error) {
	var reader io.Reader = input
	if path != "-" {
		file, err := os.Open(path)
		if err != nil {
			return nil, fmt.Errorf("read memory batch: %w", err)
		}
		defer file.Close()
		reader = file
	}
	data, err := io.ReadAll(io.LimitReader(reader, 1<<20+1))
	if err != nil {
		return nil, fmt.Errorf("read memory batch: %w", err)
	}
	if len(data) > 1<<20 {
		return nil, errors.New("read memory batch: file exceeds 1 MiB")
	}
	var changes []memory.BatchChange
	if err := json.Unmarshal(data, &changes); err != nil {
		return nil, fmt.Errorf("read memory batch: %w", err)
	}
	return changes, nil
}

// parseFlags allows flags to appear before or after positional arguments while
// preserving standard `--` termination.
func parseFlags(fs *flag.FlagSet, arguments []string) error {
	var flagsOnly, positional []string
	for index := 0; index < len(arguments); index++ {
		arg := arguments[index]
		if arg == "--" {
			positional = append(positional, arguments[index+1:]...)
			break
		}
		if !strings.HasPrefix(arg, "-") || arg == "-" {
			positional = append(positional, arg)
			continue
		}
		flagsOnly = append(flagsOnly, arg)
		if strings.Contains(arg, "=") {
			continue
		}
		name := strings.TrimLeft(arg, "-")
		defined := fs.Lookup(name)
		if defined == nil {
			continue
		}
		if boolFlag, ok := defined.Value.(interface{ IsBoolFlag() bool }); ok && boolFlag.IsBoolFlag() {
			continue
		}
		if index+1 < len(arguments) {
			index++
			flagsOnly = append(flagsOnly, arguments[index])
		}
	}
	reordered := append(flagsOnly, "--")
	reordered = append(reordered, positional...)
	return fs.Parse(reordered)
}

func writeJSON(output io.Writer, value any, err error) error {
	if err != nil {
		return err
	}
	encoder := json.NewEncoder(output)
	encoder.SetIndent("", "  ")
	return encoder.Encode(value)
}
