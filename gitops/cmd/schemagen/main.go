// Command schemagen converts CRDs (kubectl get crd -o json) into the
// standalone JSON schemas kubeconform validates against, mirroring
// kubeconform's openapi2jsonschema behaviour: nested objects with properties
// get additionalProperties: false (unless they preserve unknown fields),
// x-kubernetes-int-or-string becomes oneOf{string,integer}, and the root
// stays open. Output: <out>/<group>/<kind>_<version>.json (lowercase kind),
// matching -schema-location '{{.Group}}/{{.ResourceKind}}_{{.ResourceAPIVersion}}.json'.
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

func main() {
	out := flag.String("out", "schemas", "output directory")
	flag.Parse()
	if flag.NArg() == 0 {
		fmt.Fprintln(os.Stderr, "schemagen: usage: schemagen -out schemas crd-list.json [...]")
		os.Exit(1)
	}
	if err := run(*out, flag.Args()); err != nil {
		fmt.Fprintln(os.Stderr, "schemagen:", err)
		os.Exit(1)
	}
}

func run(out string, paths []string) error {
	for _, p := range paths {
		data, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		var doc map[string]any
		if err := json.Unmarshal(data, &doc); err != nil {
			return fmt.Errorf("%s: %w", p, err)
		}
		crds := []any{doc}
		if items, ok := doc["items"].([]any); ok {
			crds = items
		}
		for _, c := range crds {
			crd, ok := c.(map[string]any)
			if !ok || crd["kind"] != "CustomResourceDefinition" {
				continue
			}
			if err := convertCRD(out, crd); err != nil {
				return err
			}
		}
	}
	return nil
}

func convertCRD(out string, crd map[string]any) error {
	spec, _ := crd["spec"].(map[string]any)
	group, _ := spec["group"].(string)
	names, _ := spec["names"].(map[string]any)
	kind, _ := names["kind"].(string)
	versions, _ := spec["versions"].([]any)
	for _, v := range versions {
		ver, _ := v.(map[string]any)
		vname, _ := ver["name"].(string)
		schema, _ := ver["schema"].(map[string]any)
		root, _ := schema["openAPIV3Schema"].(map[string]any)
		if root == nil {
			continue
		}
		converted := transform(root, true)
		dir := filepath.Join(out, group)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return err
		}
		file := filepath.Join(dir, strings.ToLower(kind)+"_"+vname+".json")
		data, err := json.MarshalIndent(converted, "", "  ")
		if err != nil {
			return err
		}
		if err := os.WriteFile(file, append(data, '\n'), 0o644); err != nil {
			return err
		}
		fmt.Println("wrote", file)
	}
	return nil
}

// transform rewrites one schema node. root=true leaves additionalProperties
// unset at the top level (kubeconform's converter default).
func transform(node any, root bool) any {
	switch n := node.(type) {
	case map[string]any:
		if n["x-kubernetes-int-or-string"] == true {
			out := map[string]any{
				"oneOf": []any{
					map[string]any{"type": "string"},
					map[string]any{"type": "integer"},
				},
			}
			if d, ok := n["description"]; ok {
				out["description"] = d
			}
			return out
		}
		out := map[string]any{}
		for k, v := range n {
			if strings.HasPrefix(k, "x-kubernetes-") {
				continue
			}
			out[k] = transform(v, false)
		}
		if nullable, _ := n["nullable"].(bool); nullable {
			if t, ok := out["type"].(string); ok {
				out["type"] = []any{t, "null"}
			}
			delete(out, "nullable")
		}
		if _, hasProps := out["properties"]; hasProps && !root {
			if _, hasAP := out["additionalProperties"]; !hasAP {
				if n["x-kubernetes-preserve-unknown-fields"] != true {
					out["additionalProperties"] = false
				}
			}
		}
		// The API server applies CRD defaults before validation; offline
		// validation cannot, so defaulted fields are not truly required.
		if req, ok := out["required"].([]any); ok {
			props, _ := out["properties"].(map[string]any)
			kept := make([]any, 0, len(req))
			for _, r := range req {
				name, _ := r.(string)
				if p, ok := props[name].(map[string]any); ok {
					if _, hasDefault := p["default"]; hasDefault {
						continue
					}
				}
				kept = append(kept, r)
			}
			if len(kept) == 0 {
				delete(out, "required")
			} else {
				out["required"] = kept
			}
		}
		return out
	case []any:
		out := make([]any, len(n))
		for i, v := range n {
			out[i] = transform(v, false)
		}
		return out
	default:
		return node
	}
}
