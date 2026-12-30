package config

import (
	"errors"
	"fmt"
	"os"
	"regexp"
	"strings"

	"github.com/caarlos0/env/v11"
	"go.yaml.in/yaml/v4"
)

var environmentPlaceholder = regexp.MustCompile(`^\$\{([A-Za-z_][A-Za-z0-9_]*)\}$`)

// Load merges files in order, resolves environment over YAML over defaults, then validates and compiles the result.
func Load(paths ...string) (*Config, error) {
	return load(paths, currentEnvironment())
}

func load(paths []string, environment map[string]string) (*Config, error) {
	if len(paths) == 0 {
		return nil, fmt.Errorf("at least one config file is required")
	}

	var document yaml.Node
	for index, path := range paths {
		fragment, err := readDocument(path)
		if err != nil {
			return nil, err
		}
		if len(fragment.Content) != 1 || fragment.Content[0].Kind != yaml.MappingNode {
			return nil, fmt.Errorf("config %s must contain a YAML mapping", path)
		}
		if index == 0 {
			document = fragment
			continue
		}
		mergeNode(document.Content[0], fragment.Content[0])
	}

	bindings := map[yaml.Mark]string{}
	if err := substituteEnvironment(&document, environment, bindings); err != nil {
		return nil, err
	}
	cfg := defaultConfig()
	if err := document.Load(&cfg, yaml.WithKnownFields()); err != nil {
		// A type error can quote even a truncated prefix of the substituted value.
		if problems, ok := errors.AsType[*yaml.LoadErrors](err); ok {
			for _, problem := range problems.Errors {
				mark := problem.Mark
				if name, ok := bindings[yaml.Mark{Line: mark.Line, Column: mark.Column}]; ok {
					return nil, fmt.Errorf("invalid value for %s at %s", name, mark)
				}
			}
		}
		return nil, fmt.Errorf("decode config: %w", err)
	}

	if err := env.ParseWithOptions(&cfg, env.Options{
		Environment: environment,
		Prefix:      "SNIPE_SYNC_",
	}); err != nil {
		if invalid, ok := errors.AsType[env.ParseError](err); ok {
			return nil, fmt.Errorf("invalid environment override for %s", invalid.Name)
		}
		return nil, fmt.Errorf("parse environment: %w", err)
	}
	cfg.normalize()
	if err := cfg.validateAndCompile(); err != nil {
		return nil, err
	}
	return &cfg, nil
}

func currentEnvironment() map[string]string {
	environment := make(map[string]string)
	for _, entry := range os.Environ() {
		name, value, ok := strings.Cut(entry, "=")
		if ok {
			environment[name] = value
		}
	}
	return environment
}

func readDocument(path string) (yaml.Node, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return yaml.Node{}, err
	}

	var document yaml.Node
	if err := yaml.Load(data, &document); err != nil {
		return yaml.Node{}, fmt.Errorf("parse config %s: %w", path, err)
	}
	if err := validateYAML(&document); err != nil {
		return yaml.Node{}, fmt.Errorf("parse config %s: %w", path, err)
	}
	return document, nil
}

func validateYAML(node *yaml.Node) error {
	if node.Kind == yaml.MappingNode {
		seen := make(map[string]struct{}, len(node.Content)/2)
		for index := 0; index < len(node.Content); index += 2 {
			key := node.Content[index]
			if node.Content[index+1].Tag == "!!null" {
				return fmt.Errorf("mapping key %q must have a value", key.Value)
			}
			identity := key.Tag + "\x00" + key.Value
			if _, exists := seen[identity]; exists {
				return fmt.Errorf("mapping key %q is duplicated", key.Value)
			}
			seen[identity] = struct{}{}
		}
	}
	for _, child := range node.Content {
		if node.Kind == yaml.SequenceNode && child.Tag == "!!null" {
			return fmt.Errorf("list item on line %d must have a value", child.Line)
		}
		if err := validateYAML(child); err != nil {
			return err
		}
	}
	return nil
}

func mergeNode(base, overlay *yaml.Node) {
	if base.Kind != yaml.MappingNode || overlay.Kind != yaml.MappingNode {
		*base = *overlay
		return
	}

	for index := 0; index < len(overlay.Content); index += 2 {
		key := overlay.Content[index]
		value := overlay.Content[index+1]
		baseValue := mappingValue(base, key)
		if baseValue == nil {
			base.Content = append(base.Content, key, value)
			continue
		}
		mergeNode(baseValue, value)
	}
}

func mappingValue(mapping, key *yaml.Node) *yaml.Node {
	for index := 0; index < len(mapping.Content); index += 2 {
		candidate := mapping.Content[index]
		if candidate.Tag == key.Tag && candidate.Value == key.Value {
			return mapping.Content[index+1]
		}
	}
	return nil
}

func substituteEnvironment(node *yaml.Node, environment map[string]string, bindings map[yaml.Mark]string) error {
	if node.Kind == yaml.ScalarNode && node.Tag == "!!str" {
		match := environmentPlaceholder.FindStringSubmatch(node.Value)
		if len(match) == 2 {
			value, ok := environment[match[1]]
			if !ok {
				return fmt.Errorf("environment variable %s is not set", match[1])
			}
			bindings[yaml.Mark{Line: node.Line, Column: node.Column}] = match[1]
			node.Value = value
			return nil
		}
		if strings.Contains(node.Value, "${") {
			return fmt.Errorf("environment placeholders must occupy an entire YAML scalar")
		}
	}
	for _, child := range node.Content {
		if err := substituteEnvironment(child, environment, bindings); err != nil {
			return err
		}
	}
	return nil
}
