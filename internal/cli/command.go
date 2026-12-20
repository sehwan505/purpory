package cli

import (
	"bufio"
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
	"github.com/sehwan505/purpory/internal/store"
)

const usage = "usage: purpory [--db PATH] [--project ID] [--json] <project|remember|get|link|query|ingest|embed|model|maintenance|version>"

func runCLI(ctx context.Context, service *product.Service, arguments []string, input io.Reader, output io.Writer) error {
	return runCLIWithJSON(ctx, service, arguments, input, output, false)
}

func runCLIWithJSON(ctx context.Context, service *product.Service, arguments []string, input io.Reader, output io.Writer, defaultJSON bool) error {
	if len(arguments) == 0 {
		return errors.New("command is required")
	}
	command := arguments[0]
	switch command {
	case "remember":
		flags := flag.NewFlagSet(command, flag.ContinueOnError)
		flags.SetOutput(io.Discard)
		value := flags.String("value", "", "memory value")
		valueStdin := flags.Bool("value-stdin", false, "read memory value from stdin")
		source := flags.String("source", "", "source reference")
		kind := flags.String("kind", string(memory.Note), "note, decision, or reference")
		batch := flags.String("batch", "", "apply NDJSON memory and link operations from file or - for stdin")
		list := flags.Bool("list", false, "list memories")
		brief := flags.Bool("brief", false, "render a compact memory index with --list")
		status := flags.String("status", "", "filter --list by trust status (draft or verified)")
		pinned := flags.Bool("pinned", false, "filter --list to pinned memories only")
		limit := flags.Int("limit", 0, "maximum memories to return with --list")
		jsonOutput := flags.Bool("json", defaultJSON, "write output as JSON")
		history := flags.Bool("history", false, "list memory versions")
		deleteMemory := flags.Bool("delete", false, "delete a memory")
		prefix := flags.String("prefix", "", "key prefix")
		verified := flags.Bool("verified", false, "mark memory as verified")
		pin := flags.Bool("pin", false, "pin memory as protected core context")
		unpin := flags.Bool("unpin", false, "unpin memory (requires --force)")
		force := flags.Bool("force", false, "force modification, unpinning, or deletion of pinned memories")
		if err := parseFlags(flags, arguments[1:]); err != nil {
			return err
		}
		var kindSet, valueSet, sourceSet, batchSet, statusSet, limitSet bool
		flags.Visit(func(f *flag.Flag) {
			switch f.Name {
			case "kind":
				kindSet = true
			case "value":
				valueSet = true
			case "source":
				sourceSet = true
			case "batch":
				batchSet = true
			case "status":
				statusSet = true
			case "limit":
				limitSet = true
			}
		})
		if *pin && *unpin {
			return errors.New("remember: --pin and --unpin cannot be combined")
		}
		if valueSet && *valueStdin {
			return errors.New("remember: --value and --value-stdin cannot be combined")
		}
		if *brief && !*list {
			return errors.New("remember --brief requires --list")
		}
		if statusSet && !*list {
			return errors.New("remember --status requires --list")
		}
		if *pinned && !*list {
			return errors.New("remember --pinned requires --list")
		}
		if limitSet && !*list {
			return errors.New("remember --limit requires --list")
		}
		if batchSet {
			if flags.NArg() != 0 || valueSet || *valueStdin || sourceSet || kindSet || *list || *brief || *history || *deleteMemory || *prefix != "" || *pin || *unpin || *verified || statusSet || *pinned || limitSet {
				return errors.New("remember --batch cannot be combined with a key or other operation flags (except --force and --json)")
			}
			ops, err := readBatchOperations(*batch, input)
			if err != nil {
				return err
			}
			result, err := service.RememberBatch(ctx, ops, *force)
			return writeBatchResult(output, result, err)
		}
		if *list {
			if flags.NArg() != 0 || valueSet || *valueStdin || sourceSet || *history || *deleteMemory || *pin || *unpin || *verified || *force {
				return errors.New("remember --list cannot be combined with a key or other operation flags")
			}
			filter := store.MemoryFilter{
				Prefix:     *prefix,
				PinnedOnly: *pinned,
			}
			if statusSet {
				trimmed := strings.TrimSpace(*status)
				if trimmed == "" {
					return errors.New("validate memory: unsupported status")
				}
				validated, err := memory.ValidateStatus(memory.Status(trimmed))
				if err != nil {
					return err
				}
				filter.Status = validated
			}
			if kindSet {
				trimmed := memory.Kind(strings.TrimSpace(*kind))
				if trimmed != memory.Note && trimmed != memory.Decision && trimmed != memory.Reference {
					return errors.New("validate memory: unsupported kind")
				}
				filter.Kind = trimmed
			}
			if limitSet {
				if *limit <= 0 {
					return errors.New("remember --limit must be a positive integer")
				}
				filter.Limit = *limit
			}
			if *brief {
				items, err := service.BriefMemoriesFiltered(ctx, filter)
				if err != nil {
					return err
				}
				if *jsonOutput {
					return writeJSON(output, items, nil)
				}
				_, err = fmt.Fprintln(output, renderBriefMemories(items))
				return err
			}
			result, err := service.MemoriesFiltered(ctx, filter)
			return writeJSON(output, result, err)
		}
		if *history {
			if flags.NArg() != 1 || valueSet || *valueStdin || sourceSet || kindSet || *prefix != "" || *deleteMemory || *pin || *unpin || *verified || *force {
				return errors.New("remember --history requires one key and cannot be combined with other operation flags")
			}
			result, err := service.MemoryVersions(ctx, flags.Arg(0))
			return writeJSON(output, result, err)
		}
		if *prefix != "" {
			return errors.New("remember --prefix requires --list")
		}
		if flags.NArg() != 1 {
			return errors.New("remember requires one key")
		}
		if *deleteMemory {
			if valueSet || *valueStdin || sourceSet || kindSet || *pin || *unpin || *verified {
				return errors.New("remember --delete requires one key and no value, source, or state flags")
			}
			result, err := service.DeleteMemoryWithForce(ctx, flags.Arg(0), *force)
			return writeJSON(output, result, err)
		}
		opts := product.RememberOptions{
			Pin:      *pin,
			Unpin:    *unpin,
			Verified: *verified,
			Force:    *force,
		}
		var valuePointer, sourcePointer *string
		if valueSet {
			valuePointer = value
		}
		if *valueStdin {
			var raw string
			if input != nil {
				data, err := io.ReadAll(input)
				if err != nil {
					return fmt.Errorf("remember: read value from stdin: %w", err)
				}
				raw = string(data)
			}
			valuePointer = &raw
			valueSet = true
		}
		if sourceSet {
			sourcePointer = source
		}
		if !valueSet && !sourceSet && (opts.Pin || opts.Unpin || opts.Verified) {
			if kindSet {
				return errors.New("remember requires --value or --source when setting --kind")
			}
			result, err := service.RememberWithOptions(ctx, flags.Arg(0), "", nil, nil, opts)
			return writeRememberResult(output, result, err)
		}
		var kindArg memory.Kind
		if kindSet {
			if strings.TrimSpace(*kind) == "" {
				return errors.New("validate memory: unsupported kind")
			}
			kindArg = memory.Kind(*kind)
		}
		result, err := service.RememberWithOptions(ctx, flags.Arg(0), kindArg, valuePointer, sourcePointer, opts)
		return writeRememberResult(output, result, err)
	case "get":
		flags := flag.NewFlagSet(command, flag.ContinueOnError)
		flags.SetOutput(io.Discard)
		depth := flags.Int("depth", product.DefaultGetDepth, "link traversal depth (1-5)")
		jsonOutput := flags.Bool("json", defaultJSON, "write the memory as JSON")
		if err := parseFlags(flags, arguments[1:]); err != nil {
			return err
		}
		if flags.NArg() != 1 {
			return errors.New("get requires one key")
		}
		if *depth < product.DefaultGetDepth || *depth > product.MaximumGetDepth {
			return fmt.Errorf("get depth must be between %d and %d", product.DefaultGetDepth, product.MaximumGetDepth)
		}
		result, err := service.GetWithDepth(ctx, flags.Arg(0), *depth)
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
		jsonOutput := flags.Bool("json", defaultJSON, "write links as JSON")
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
		verified := flags.Bool("verified", false, "return only verified memories")
		memoryOnly := flags.Bool("memory-only", false, "search durable memories and memory links only")
		noEmbed := flags.Bool("no-embed", false, "skip semantic embeddings and use lexical and graph retrieval only")
		jsonOutput := flags.Bool("json", defaultJSON, "write the result as JSON")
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
			VerifiedOnly: *verified,
			MemoryOnly:   *memoryOnly,
			NoEmbed:      *noEmbed,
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
		jsonOutput := flags.Bool("json", defaultJSON, "write the ingest result as JSON")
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
		flags := flag.NewFlagSet(command, flag.ContinueOnError)
		flags.SetOutput(io.Discard)
		_ = flags.Bool("json", defaultJSON, "write output as JSON")
		if err := parseFlags(flags, arguments[1:]); err != nil {
			return err
		}
		positional := flags.Args()
		if len(positional) == 1 && positional[0] == "status" {
			result, err := service.EmbeddingStatus(ctx)
			return writeJSON(output, result, err)
		}
		limit := 0
		if len(positional) == 1 {
			parsed, err := strconv.Atoi(positional[0])
			if err != nil || parsed <= 0 {
				return errors.New("embed limit must be a positive integer")
			}
			limit = parsed
		} else if len(positional) != 0 {
			return errors.New("embed accepts an optional limit")
		}
		result, err := service.SyncEmbeddings(ctx, limit)
		return writeJSON(output, result, err)
	case "model":
		subArgs, modelJSON, err := consumeLeadingJSON(arguments[1:], defaultJSON)
		if err != nil {
			return err
		}
		if len(subArgs) == 0 {
			return errors.New("model requires status, list, install, select, provider, or start")
		}
		switch subArgs[0] {
		case "status":
			flags := flag.NewFlagSet("model status", flag.ContinueOnError)
			flags.SetOutput(io.Discard)
			_ = flags.Bool("json", modelJSON, "write output as JSON")
			if err := parseFlags(flags, subArgs[1:]); err != nil {
				return err
			}
			if flags.NArg() != 0 {
				return errors.New("model status accepts no arguments")
			}
			result, err := service.ModelState(ctx)
			return writeJSON(output, result, err)
		case "list":
			flags := flag.NewFlagSet("model list", flag.ContinueOnError)
			flags.SetOutput(io.Discard)
			_ = flags.Bool("json", modelJSON, "write output as JSON")
			if err := parseFlags(flags, subArgs[1:]); err != nil {
				return err
			}
			if flags.NArg() != 0 {
				return errors.New("model list accepts no arguments")
			}
			result, err := service.Models(ctx)
			return writeJSON(output, result, err)
		case "start":
			flags := flag.NewFlagSet("model start", flag.ContinueOnError)
			flags.SetOutput(io.Discard)
			_ = flags.Bool("json", modelJSON, "write output as JSON")
			if err := parseFlags(flags, subArgs[1:]); err != nil {
				return err
			}
			wait := 10 * time.Second
			if flags.NArg() == 1 {
				seconds, err := strconv.Atoi(flags.Arg(0))
				if err != nil || seconds <= 0 || seconds > 60 {
					return errors.New("model start wait must be 1-60 seconds")
				}
				wait = time.Duration(seconds) * time.Second
			} else if flags.NArg() != 0 {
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
			flags := flag.NewFlagSet("model select", flag.ContinueOnError)
			flags.SetOutput(io.Discard)
			_ = flags.Bool("json", modelJSON, "write output as JSON")
			if err := parseFlags(flags, subArgs[1:]); err != nil {
				return err
			}
			if flags.NArg() == 2 {
				result, err := service.SelectModel(ctx, flags.Arg(0), flags.Arg(1))
				return writeJSON(output, result, err)
			}
			if flags.NArg() == 3 {
				result, err := service.SelectModelProvider(ctx, flags.Arg(0), flags.Arg(1), flags.Arg(2), 0)
				return writeJSON(output, result, err)
			}
			return errors.New("model select requires a role, optional provider, and model")
		case "provider":
			return runModelProviderCommand(ctx, service, subArgs[1:], input, output, modelJSON)
		case "install":
			flags := flag.NewFlagSet("model install", flag.ContinueOnError)
			flags.SetOutput(io.Discard)
			_ = flags.Bool("json", modelJSON, "write output as JSON")
			if err := parseFlags(flags, subArgs[1:]); err != nil {
				return err
			}
			if flags.NArg() < 1 || flags.NArg() > 2 {
				return errors.New("model install requires a model and optional role")
			}
			role := ""
			if flags.NArg() == 2 {
				role = flags.Arg(1)
			}
			result, err := service.InstallModel(ctx, flags.Arg(0), role)
			return writeJSON(output, result, err)
		default:
			return errors.New("model requires status, list, install, select, provider, or start")
		}
	case "version":
		return runVersionCommand(arguments[1:], defaultJSON, output)
	case "help", "--help", "-h":
		_, err := fmt.Fprintln(output, usage)
		return err
	default:
		return fmt.Errorf("unknown command %q", command)
	}
}

func runVersionCommand(arguments []string, defaultJSON bool, output io.Writer) error {
	flags := flag.NewFlagSet("version", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	jsonOutput := flags.Bool("json", defaultJSON, "write version as JSON")
	if err := parseFlags(flags, arguments); err != nil {
		return err
	}
	if flags.NArg() != 0 {
		return errors.New("version accepts no arguments")
	}
	if *jsonOutput {
		return writeJSON(output, struct {
			Version string `json:"version"`
		}{Version: product.Version}, nil)
	}
	_, err := fmt.Fprintln(output, product.Version)
	return err
}

func consumeLeadingJSON(arguments []string, defaultJSON bool) ([]string, bool, error) {
	jsonEnabled := defaultJSON
	index := 0
	for index < len(arguments) {
		arg := arguments[index]
		switch {
		case arg == "--json":
			jsonEnabled = true
			index++
		case strings.HasPrefix(arg, "--json="):
			parsed, err := strconv.ParseBool(strings.TrimPrefix(arg, "--json="))
			if err != nil {
				return nil, false, fmt.Errorf("invalid value for --json: %w", err)
			}
			jsonEnabled = parsed
			index++
		default:
			return arguments[index:], jsonEnabled, nil
		}
	}
	return arguments[index:], jsonEnabled, nil
}

func runModelProviderCommand(ctx context.Context, service *product.Service, arguments []string, input io.Reader, output io.Writer, defaultJSON bool) error {
	arguments, providerJSON, err := consumeLeadingJSON(arguments, defaultJSON)
	if err != nil {
		return err
	}
	if len(arguments) == 0 {
		return errors.New("model provider requires status, configure, or clear-key")
	}
	switch arguments[0] {
	case "status":
		flags := flag.NewFlagSet("model provider status", flag.ContinueOnError)
		flags.SetOutput(io.Discard)
		_ = flags.Bool("json", providerJSON, "write output as JSON")
		if err := parseFlags(flags, arguments[1:]); err != nil {
			return err
		}
		if flags.NArg() != 0 {
			return errors.New("model provider status accepts no arguments")
		}
		state, err := service.ModelState(ctx)
		if err != nil {
			return err
		}
		return writeJSON(output, state.Providers, nil)
	case "clear-key":
		flags := flag.NewFlagSet("model provider clear-key", flag.ContinueOnError)
		flags.SetOutput(io.Discard)
		_ = flags.Bool("json", providerJSON, "write output as JSON")
		if err := parseFlags(flags, arguments[1:]); err != nil {
			return err
		}
		if flags.NArg() != 1 {
			return errors.New("model provider clear-key requires one provider")
		}
		result, err := service.ClearProviderCredential(ctx, flags.Arg(0))
		return writeJSON(output, result, err)
	case "configure":
		flags := flag.NewFlagSet("model provider configure", flag.ContinueOnError)
		flags.SetOutput(io.Discard)
		endpoint := flags.String("url", "", "OpenAI-compatible base URL")
		apiKeyStdin := flags.Bool("api-key-stdin", false, "read the API key from stdin")
		_ = flags.Bool("json", providerJSON, "write output as JSON")
		if err := parseFlags(flags, arguments[1:]); err != nil {
			return err
		}
		if flags.NArg() != 1 {
			return errors.New("model provider configure requires a provider and accepts only --url, --api-key-stdin, and --json")
		}
		provider := flags.Arg(0)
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
	default:
		return errors.New("model provider requires status, configure, or clear-key")
	}
}

func readBatchOperations(path string, input io.Reader) ([]store.BatchOperation, error) {
	path = strings.TrimSpace(path)
	if path == "" {
		return nil, errors.New("remember --batch requires a file path or -")
	}
	var reader io.Reader
	if path == "-" {
		if input == nil {
			return nil, errors.New("remember --batch: stdin is unavailable")
		}
		reader = input
	} else {
		file, err := os.Open(path)
		if err != nil {
			return nil, fmt.Errorf("remember --batch: open %q: %w", path, err)
		}
		defer file.Close()
		reader = file
	}

	scanner := bufio.NewScanner(reader)
	scanner.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
	var ops []store.BatchOperation
	lineNum := 0
	for scanner.Scan() {
		lineNum++
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		if !strings.HasPrefix(line, "{") {
			return nil, fmt.Errorf("remember --batch: line %d: expected JSON object", lineNum)
		}
		decoder := json.NewDecoder(strings.NewReader(line))
		decoder.DisallowUnknownFields()
		var item store.BatchOperation
		if err := decoder.Decode(&item); err != nil {
			return nil, fmt.Errorf("remember --batch: line %d: %w", lineNum, err)
		}
		var trailing any
		if err := decoder.Decode(&trailing); !errors.Is(err, io.EOF) {
			return nil, fmt.Errorf("remember --batch: line %d: unexpected trailing JSON data", lineNum)
		}
		ops = append(ops, item)
	}
	if err := scanner.Err(); err != nil {
		return nil, fmt.Errorf("remember --batch: read: %w", err)
	}
	if len(ops) == 0 {
		return nil, errors.New("remember --batch: input contains no operations")
	}
	return ops, nil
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

func writeRememberResult(output io.Writer, result store.SaveResult, err error) error {
	if err != nil && !result.Persisted {
		return err
	}
	if writeErr := writeJSON(output, result, nil); writeErr != nil {
		return writeErr
	}
	return err
}

func writeBatchResult(output io.Writer, result store.BatchResult, err error) error {
	if err != nil && !result.Persisted {
		return err
	}
	if writeErr := writeJSON(output, result, nil); writeErr != nil {
		return writeErr
	}
	return err
}

func writeJSON(output io.Writer, value any, err error) error {
	if err != nil {
		return err
	}
	encoder := json.NewEncoder(output)
	encoder.SetIndent("", "  ")
	return encoder.Encode(value)
}
