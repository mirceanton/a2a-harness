// Command check runs the semantic GitOps checks on agents/ and teams/
// manifests (kubeconform covers the schemas):
//
//	go run ./cmd/check -repo . -paths agents,teams -catalog catalog.json
package main

import (
	"flag"
	"fmt"
	"os"
	"strings"

	"github.com/mirceanton/a2a-harness/gitops/check"
)

func main() {
	repo := flag.String("repo", ".", "gitops repo root")
	paths := flag.String("paths", "agents,teams", "comma-separated manifest roots relative to -repo")
	catalogLoc := flag.String("catalog", "", "MCP catalog JSON: file path or http(s) URL (optional; tool checks are skipped with a warning without it)")
	flag.Parse()
	if err := run(*repo, *paths, *catalogLoc); err != nil {
		fmt.Fprintln(os.Stderr, "check:", err)
		os.Exit(1)
	}
}

func run(repo, paths, catalogLoc string) error {
	opts := check.Options{Repo: repo, Paths: strings.Split(paths, ",")}
	if catalogLoc != "" {
		catalog, err := check.LoadCatalog(catalogLoc)
		if err != nil {
			return err
		}
		opts.Catalog = catalog
	}
	issues, err := check.Run(opts)
	if err != nil {
		return err
	}
	errors := 0
	for _, i := range issues {
		fmt.Printf("%s %s: %s\n", i.Severity, i.File, i.Message)
		if i.Severity == "ERROR" {
			errors++
		}
	}
	fmt.Printf("check: %d error(s), %d warning(s)\n", errors, len(issues)-errors)
	if errors > 0 {
		os.Exit(1)
	}
	return nil
}
