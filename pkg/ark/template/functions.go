package template

import (
	"bytes"
	"cmp"
	"fmt"
	"os"
	"strconv"
	"strings"

	goyaml "github.com/goccy/go-yaml"
	"go.n16f.net/ark/pkg/ark/yaml"
	"go.n16f.net/pp"
)

var Functions = map[string]any{
	"pp": funcPP,

	"yamlFile": funcYAMLFile,

	"env":  os.Getenv,
	"env2": funcEnv2,

	"quote":  strconv.Quote,
	"split":  funcSplit,
	"join":   strings.Join,
	"indent": funcIndent,
}

func funcPP(value any) string {
	var buf bytes.Buffer
	pp.PrintTo(&buf, value)
	return buf.String()
}

func funcYAMLFile(filePath string) (string, error) {
	data, err := os.ReadFile(filePath)
	if err != nil {
		return "", fmt.Errorf("cannot read %q: %w", filePath, err)
	}

	var value any
	err = goyaml.UnmarshalWithOptions(data, &value, goyaml.UseOrderedMap())
	if err != nil {
		return "", fmt.Errorf("cannot decode YAML data: %w", err)
	}

	var buf bytes.Buffer
	if err := yaml.EncodeTo(value, &buf); err != nil {
		return "", fmt.Errorf("cannot encode YAML data: %w", err)
	}

	return buf.String(), nil
}

func funcEnv2(name, defaultValue string) string {
	return cmp.Or(os.Getenv(name), defaultValue)
}

func funcSplit(sep, s string) []string {
	// The reason we change the argument order is we want to be able to write a
	// pipeline such as {{.Path | split "/"}} instead of {{"/" | split .Path}}.
	return strings.Split(s, sep)
}

func funcIndent(indent int, s string) string {
	prefix := strings.Repeat(" ", indent)

	lines := strings.Split(strings.TrimSuffix(s, "\n"), "\n")
	for i, line := range lines {
		if i > 0 && line != "" {
			lines[i] = prefix + line
		}
	}

	return strings.Join(lines, "\n")
}
