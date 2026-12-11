// Command render turns a New agent / New team form payload (JSON) into the
// full Kagent bundle directory:
//
//	go run ./cmd/render -kind agent -in input.json -out agents/media-agent
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"

	"github.com/mirceanton/a2a-harness/gitops/render"
)

func main() {
	kind := flag.String("kind", "", "agent or team (defaults to the input's kind field)")
	inPath := flag.String("in", "", "input JSON file (required)")
	outDir := flag.String("out", "", "output directory, e.g. agents/media-agent (required)")
	flag.Parse()
	if err := run(*kind, *inPath, *outDir); err != nil {
		fmt.Fprintln(os.Stderr, "render:", err)
		os.Exit(1)
	}
}

func run(kind, inPath, outDir string) error {
	if inPath == "" || outDir == "" {
		return fmt.Errorf("-in and -out are required")
	}
	data, err := os.ReadFile(inPath)
	if err != nil {
		return err
	}
	cfg := render.DefaultConfig()
	var files render.Files
	switch kind {
	case "agent":
		var in render.AgentInput
		if err := json.Unmarshal(data, &in); err != nil {
			return fmt.Errorf("parse agent input: %w", err)
		}
		files, err = render.Agent(in, cfg)
	case "team":
		var in render.TeamInput
		if err := json.Unmarshal(data, &in); err != nil {
			return fmt.Errorf("parse team input: %w", err)
		}
		files, err = render.Team(in, cfg)
	case "":
		var probe struct {
			Kind string `json:"kind"`
		}
		if err := json.Unmarshal(data, &probe); err != nil {
			return fmt.Errorf("parse input: %w", err)
		}
		switch probe.Kind {
		case "agent":
			return run("agent", inPath, outDir)
		case "team":
			return run("team", inPath, outDir)
		default:
			return fmt.Errorf("input has no kind field; pass -kind agent or -kind team")
		}
	default:
		return fmt.Errorf("unknown kind %q (want agent or team)", kind)
	}
	if err != nil {
		return err
	}
	if err := render.Write(outDir, files); err != nil {
		return err
	}
	fmt.Printf("rendered %d files into %s\n", len(files), outDir)
	return nil
}
