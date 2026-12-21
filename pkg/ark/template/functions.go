package template

import (
	"bytes"
	"cmp"
	"os"
	"strconv"
	"strings"

	"go.n16f.net/pp"
)

var Functions = map[string]any{
	"pp": func(value any) string {
		var buf bytes.Buffer
		pp.PrintTo(&buf, value)
		return buf.String()
	},

	"env": os.Getenv,

	"env2": func(name, defaultValue string) string {
		return cmp.Or(os.Getenv(name), defaultValue)
	},

	"quote": func(s string) string {
		return strconv.Quote(s)
	},

	"split": func(sep, s string) []string {
		return strings.Split(s, sep)
	},

	"join": func(ss []string, sep string) string {
		return strings.Join(ss, sep)
	},
}
