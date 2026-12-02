// Copyright (c) 1998-2026 by Richard A. Wilkes. All rights reserved.
//
// This Source Code Form is subject to the terms of the Mozilla Public
// License, version 2.0. If a copy of the MPL was not distributed with
// this file, You can obtain one at http://mozilla.org/MPL/2.0/.
//
// This Source Code Form is "Incompatible With Secondary Licenses", as
// defined by the Mozilla Public License, version 2.0.

//nolint:goconst // I'd rather have the strings inline than extracted out into a constant for the generation code.
package main

//go:generate go run main.go

import (
	"bufio"
	"bytes"
	_ "embed"
	"flag"
	"fmt"
	"go/format"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"text/template"
	"unicode"

	"github.com/richardwilkes/toolbox/v2/errs"
	"github.com/richardwilkes/toolbox/v2/xos"
	"github.com/richardwilkes/toolbox/v2/xstrings"
	"golang.org/x/text/cases"
	"golang.org/x/text/language"
)

const (
	genSuffix  = "_gen.go"
	modulePath = "github.com/richardwilkes/gcs/v5"
)

//go:embed enum.go.tmpl
var enumTmplData string

type enumValue struct {
	Name          string
	Key           string
	OldKeys       []string
	String        string
	Alt           string
	Groups        []string
	NoLocalize    bool
	NoLocalizeAlt bool
	EmptyStringOK bool
}

// enumInfo describes one enum to generate. DefaultKey names the default value by key, for a default declared between
// other values; no enum sets it yet, as it is groundwork for issue #1222.
type enumInfo struct {
	Pkg            string
	Name           string
	Desc           string
	Values         []*enumValue
	DefaultKey     string
	DefaultLast    bool
	DefaultUnknown bool
}

func main() {
	rootDir := flag.String("root", "", "The `dir`ectory at the root of the GCS source tree. Defaults to the nearest "+
		"directory at or above the working directory that holds a go.mod")
	flag.Parse()
	root, err := findRepoRoot(*rootDir)
	xos.ExitIfErr(err)
	removeExistingGenFiles(root)
	for _, one := range allEnums {
		processEnumTemplate(root, one)
	}
}

// findRepoRoot returns the absolute path of the GCS source tree root: dir if given, otherwise the nearest directory at
// or above the working directory holding a go.mod. Every generated file beneath the root is deleted before
// regenerating, so the root must hold the go.mod of the GCS module itself; a clone or worktree may be named anything.
func findRepoRoot(dir string) (string, error) {
	if dir == "" {
		wd, err := os.Getwd()
		if err != nil {
			return "", errs.Wrap(err)
		}
		dir = wd
		for !xos.FileExists(filepath.Join(dir, "go.mod")) {
			parent := filepath.Dir(dir)
			if parent == dir {
				return "", errs.New("no go.mod found at or above " + wd)
			}
			dir = parent
		}
	}
	dir, err := filepath.Abs(dir)
	if err != nil {
		return "", errs.Wrap(err)
	}
	var module string
	if module, err = readModulePath(filepath.Join(dir, "go.mod")); err != nil {
		return "", err
	}
	if module != modulePath {
		return "", errs.New(dir + " holds module " + module + " rather than " + modulePath)
	}
	return dir, nil
}

// readModulePath returns the module path declared by the go.mod file at path.
func readModulePath(path string) (string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return "", errs.Wrap(err)
	}
	scanner := bufio.NewScanner(bytes.NewReader(data))
	for scanner.Scan() {
		fields := strings.Fields(scanner.Text())
		if len(fields) >= 2 && fields[0] == "module" {
			return strings.Trim(fields[1], "\"`"), nil
		}
	}
	return "", errs.New("no module directive in " + path)
}

// walkGenFiles calls fn with the slash-separated path, relative to rootDir, of every generated file in the source tree
// at rootDir. Dot-prefixed directories and directories holding a go.mod of their own are skipped: neither is part of
// this module's source, and a worktree kept inside the tree (such as those under .claude/worktrees) is a separate
// checkout whose files must be left alone.
func walkGenFiles(rootDir string, fn func(relPath string) error) error {
	return fs.WalkDir(os.DirFS(rootDir), ".", func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		switch {
		case d.IsDir():
			if path != "." && (strings.HasPrefix(d.Name(), ".") ||
				xos.FileExists(filepath.Join(rootDir, path, "go.mod"))) {
				return filepath.SkipDir
			}
		case strings.HasSuffix(d.Name(), genSuffix):
			return fn(path)
		}
		return nil
	})
}

// removeExistingGenFiles removes every generated file that walkGenFiles finds in the source tree at rootDir.
func removeExistingGenFiles(rootDir string) {
	xos.ExitIfErr(walkGenFiles(rootDir, func(relPath string) error {
		return os.Remove(filepath.Join(rootDir, relPath))
	}))
}

func processEnumTemplate(rootDir string, info *enumInfo) {
	data, err := generateEnumSource(info)
	if err != nil {
		if data == nil {
			xos.ExitIfErr(err)
		}
		// Write the unformatted source anyway, since seeing the bad output is what makes such a failure diagnosable.
		fmt.Println("unable to format source file: " + filepath.Join(info.Pkg, info.Name+genSuffix))
	}
	dir := filepath.Join(rootDir, info.Pkg)
	xos.ExitIfErr(os.MkdirAll(dir, 0o750))
	xos.ExitIfErr(os.WriteFile(filepath.Join(dir, info.Name+genSuffix), data, 0o640))
}

// generateEnumSource returns the content of the generated file for the given enum. If the generated source can't be
// formatted, the unformatted source is returned along with the error.
func generateEnumSource(info *enumInfo) ([]byte, error) {
	if err := info.validate(); err != nil {
		return nil, err
	}
	tmpl, err := template.New("enum.go.tmpl").Funcs(template.FuncMap{
		"fileLeaf":     filepath.Base,
		"join":         join,
		"toIdentifier": toIdentifier,
		"wrapComment":  wrapComment,
	}).Parse(enumTmplData)
	if err != nil {
		return nil, errs.Wrap(err)
	}
	var buffer bytes.Buffer
	writeGeneratedFromComment(&buffer, "enum.go.tmpl")
	if err = tmpl.Execute(&buffer, info); err != nil {
		return nil, errs.Wrap(err)
	}
	var data []byte
	if data, err = format.Source(buffer.Bytes()); err != nil {
		return buffer.Bytes(), errs.Wrap(err)
	}
	return data, nil
}

func writeGeneratedFromComment(w io.Writer, tmplName string) {
	_, err := fmt.Fprintf(w, "// Code generated from \"%s\" - DO NOT EDIT.\n\n", tmplName)
	xos.ExitIfErr(err)
}

func join(values []string) string {
	var buffer strings.Builder
	for i, one := range values {
		if i != 0 {
			buffer.WriteString(", ")
		}
		fmt.Fprintf(&buffer, "%q", one)
	}
	return buffer.String()
}

func (e *enumInfo) IDFor(v *enumValue) string {
	id := v.Name
	if id == "" {
		id = toIdentifier(v.Key)
	}
	return id
}

func (e *enumInfo) HasAlt() bool {
	return slices.ContainsFunc(e.Values, func(v *enumValue) bool { return v.Alt != "" })
}

func (e *enumInfo) HasOldKeys() bool {
	return slices.ContainsFunc(e.Values, func(v *enumValue) bool { return len(v.OldKeys) != 0 })
}

// validate reports a DefaultKey that names no value.
func (e *enumInfo) validate() error {
	if e.DefaultKey != "" && !slices.ContainsFunc(e.Values, func(v *enumValue) bool { return v.Key == e.DefaultKey }) {
		return errs.Newf("%s: no value has the DefaultKey %q", e.Pkg, e.DefaultKey)
	}
	return nil
}

// ConstValues returns the values in the order their constants are declared. This is the order of Values, except that
// the value whose key is DefaultKey is moved to the end when DefaultLast is set, or otherwise to the start so that it
// is the zero value. This leaves the slices of values free to list the default between others.
func (e *enumInfo) ConstValues() []*enumValue {
	if e.DefaultKey == "" {
		return e.Values
	}
	i := slices.IndexFunc(e.Values, func(v *enumValue) bool { return v.Key == e.DefaultKey })
	if i < 0 {
		return e.Values
	}
	others := slices.Delete(slices.Clone(e.Values), i, i+1)
	if e.DefaultLast {
		return append(others, e.Values[i])
	}
	return slices.Concat([]*enumValue{e.Values[i]}, others)
}

// Default returns the value that acts as the enum's default: the last constant when DefaultLast is set, otherwise the
// first.
func (e *enumInfo) Default() *enumValue {
	if e.DefaultLast {
		return e.Last()
	}
	return e.First()
}

func (e *enumInfo) First() *enumValue {
	values := e.ConstValues()
	if len(values) == 0 {
		return nil
	}
	return values[0]
}

func (e *enumInfo) Last() *enumValue {
	values := e.ConstValues()
	if len(values) == 0 {
		return nil
	}
	return values[len(values)-1]
}

// RealValues returns the values that represent something real, which is all of them unless DefaultUnknown is set, in
// which case the default value (see Default) is a placeholder for "unrecognized" and is left out.
func (e *enumInfo) RealValues() []*enumValue {
	if !e.DefaultUnknown {
		return e.Values
	}
	def := e.Default()
	return slices.DeleteFunc(slices.Clone(e.Values), func(v *enumValue) bool { return v == def })
}

// Groups returns the group memberships declared on this enum's values, keyed by group name, each holding the member
// value identifiers in declaration order. A value whose Groups includes "*" joins every named group declared on any of
// this enum's values; if there are none, "*" is ignored.
func (e *enumInfo) Groups() map[string][]string {
	if len(e.Values) == 0 {
		return nil
	}
	named := make(map[string]bool)
	for _, v := range e.Values {
		for _, g := range v.Groups {
			if g != "*" {
				named[g] = true
			}
		}
	}
	if len(named) == 0 {
		return nil
	}
	groups := make(map[string][]string)
	for _, v := range e.Values {
		id := e.IDFor(v)
		added := make(map[string]bool)
		add := func(name string) {
			if !added[name] {
				added[name] = true
				groups[name] = append(groups[name], id)
			}
		}
		for _, g := range v.Groups {
			if g == "*" {
				for name := range named {
					add(name)
				}
			} else {
				add(g)
			}
		}
	}
	return groups
}

func (e *enumInfo) NeedI18N() bool {
	return slices.ContainsFunc(e.Values, func(v *enumValue) bool {
		return !v.NoLocalize || (v.Alt != "" && !v.NoLocalizeAlt)
	})
}

func (e *enumValue) StringValue() string {
	if e.String == "" && !e.EmptyStringOK {
		return cases.Title(language.AmericanEnglish).String(strings.ReplaceAll(e.Key, "_", " "))
	}
	return e.String
}

func toIdentifier(in string) string {
	var buffer strings.Builder
	useUpper := true
	for i, ch := range in {
		isUpper := ch >= 'A' && ch <= 'Z'
		isLower := ch >= 'a' && ch <= 'z'
		isDigit := ch >= '0' && ch <= '9'
		isAlpha := isUpper || isLower
		if i == 0 && !isAlpha {
			if !isDigit {
				continue
			}
			buffer.WriteString("_")
		}
		if isAlpha {
			if useUpper {
				buffer.WriteRune(unicode.ToUpper(ch))
			} else {
				buffer.WriteRune(unicode.ToLower(ch))
			}
			useUpper = false
		} else {
			if isDigit {
				buffer.WriteRune(ch)
			}
			useUpper = true
		}
	}
	return buffer.String()
}

func wrapComment(in string, cols int) string {
	return xstrings.Wrap("// ", in, cols)
}

var allEnums = []*enumInfo{
	{
		Pkg:  "model/criteria",
		Name: "numeric_comparison",
		Desc: "holds the type for a numeric comparison",
		Values: []*enumValue{
			{
				Name:   "AnyNumber",
				Key:    "",
				String: "is anything",
				Alt:    "anything",
			},
			{
				Name:          "EqualsNumber",
				Key:           "is",
				String:        "is",
				NoLocalizeAlt: true,
			},
			{
				Name:   "NotEqualsNumber",
				Key:    "is_not",
				String: "is not",
				Alt:    "not",
			},
			{
				Name:   "AtLeastNumber",
				Key:    "at_least",
				String: "is at least",
				Alt:    "at least",
			},
			{
				Name:   "AtMostNumber",
				Key:    "at_most",
				String: "is at most",
				Alt:    "at most",
			},
		},
	},
	{
		Pkg:  "model/criteria",
		Name: "string_comparison",
		Desc: "holds the type for a string comparison. The alternate string is the plural form, which only differs for the \"not\" cases",
		Values: []*enumValue{
			{
				Name:   "AnyText",
				Key:    "",
				String: "is anything",
				Alt:    "is anything",
			},
			{
				Name:   "IsText",
				Key:    "is",
				String: "is",
				Alt:    "is",
			},
			{
				Name:   "IsNotText",
				Key:    "is_not",
				String: "is not",
				Alt:    "are not",
			},
			{
				Name:   "ContainsText",
				Key:    "contains",
				String: "contains",
				Alt:    "contains",
			},
			{
				Name:   "DoesNotContainText",
				Key:    "does_not_contain",
				String: "does not contain",
				Alt:    "do not contain",
			},
			{
				Name:   "StartsWithText",
				Key:    "starts_with",
				String: "starts with",
				Alt:    "starts with",
			},
			{
				Name:   "DoesNotStartWithText",
				Key:    "does_not_start_with",
				String: "does not start with",
				Alt:    "do not start with",
			},
			{
				Name:   "EndsWithText",
				Key:    "ends_with",
				String: "ends with",
				Alt:    "ends with",
			},
			{
				Name:   "DoesNotEndWithText",
				Key:    "does_not_end_with",
				String: "does not end with",
				Alt:    "do not end with",
			},
		},
	},
	{
		Pkg:  "model/fxp",
		Name: "length_unit",
		Desc: "holds the length unit type. Note that conversions to/from metric are done using the simplified GURPS metric conversion of 2.5 cm = 1 inch. For consistency, all metric lengths are converted to inches, rather than the variations at different lengths that the GURPS rules suggest",
		Values: []*enumValue{
			{
				Name:   "FeetAndInches",
				Key:    "ft_in",
				String: "Feet & Inches",
			},
			{
				Name:       "Inch",
				Key:        "in",
				String:     "in",
				NoLocalize: true,
			},
			{
				Name:       "Feet",
				Key:        "ft",
				String:     "ft",
				NoLocalize: true,
			},
			{
				Name:       "Yard",
				Key:        "yd",
				String:     "yd",
				NoLocalize: true,
			},
			{
				Name:       "Mile",
				Key:        "mi",
				String:     "mi",
				NoLocalize: true,
			},
			{
				Name:       "Centimeter",
				Key:        "cm",
				String:     "cm",
				NoLocalize: true,
			},
			{
				Name:       "Kilometer",
				Key:        "km",
				String:     "km",
				NoLocalize: true,
			},
			{
				Name:       "Meter",
				Key:        "m",
				String:     "m",
				NoLocalize: true,
			},
		},
	},
	{
		Pkg:  "model/fxp",
		Name: "weight_unit",
		Desc: "holds the weight unit type. Note that conversions to/from metric are done using the simplified GURPS metric conversion of 1 lb = 0.5kg. For consistency, all metric weights are converted to kilograms, then to pounds, rather than the variations at different weights that the GURPS rules suggest",
		Values: []*enumValue{
			{
				Name:       "Pound",
				Key:        "lb",
				String:     "lb",
				NoLocalize: true,
			},
			{
				Name:       "PoundAlt",
				Key:        "#",
				String:     "#",
				NoLocalize: true,
			},
			{
				Name:       "Ounce",
				Key:        "oz",
				String:     "oz",
				NoLocalize: true,
			},
			{
				Name:       "Ton",
				Key:        "tn",
				String:     "tn",
				NoLocalize: true,
			},
			{
				Name:       "TonAlt",
				Key:        "t",
				String:     "t",
				NoLocalize: true,
			},
			{
				Name:       "Kilogram",
				Key:        "kg",
				String:     "kg",
				NoLocalize: true,
			},
			{
				Name:       "Gram",
				Key:        "g",
				String:     "g",
				NoLocalize: true,
			},
		},
	},
	{
		Pkg:  "model/fxp",
		Name: "decimal_place",
		Desc: "holds the number of decimal places to display for a value. AsNeeded shows as many as the value has (up to the fixed-point maximum) with trailing zeros removed, while the explicit choices round to that many places",
		Values: []*enumValue{
			{
				Name:   "AsNeeded",
				Key:    "as_needed",
				String: "As Needed",
			},
			{
				Name:       "ZeroPlaces",
				Key:        "0",
				String:     "0",
				NoLocalize: true,
			},
			{
				Name:       "OnePlace",
				Key:        "1",
				String:     "1",
				NoLocalize: true,
			},
			{
				Name:       "TwoPlaces",
				Key:        "2",
				String:     "2",
				NoLocalize: true,
			},
			{
				Name:       "ThreePlaces",
				Key:        "3",
				String:     "3",
				NoLocalize: true,
			},
			{
				Name:       "FourPlaces",
				Key:        "4",
				String:     "4",
				NoLocalize: true,
			},
		},
	},
	{
		Pkg:  "model/gurps/enums/affects",
		Name: "option",
		Desc: "describes how a TraitModifier affects the point cost",
		Values: []*enumValue{
			{
				Key:           "total",
				String:        "to cost",
				NoLocalizeAlt: true,
			},
			{
				Key:    "base_only",
				String: "to base cost only",
				Alt:    "(base only)",
			},
			{
				Key:    "levels_only",
				String: "to leveled cost only",
				Alt:    "(levels only)",
			},
		},
	},
	{
		Pkg:  "model/gurps/enums/attribute",
		Name: "placement",
		Desc: "determines the placement of the attribute on the sheet",
		Values: []*enumValue{
			{Key: "automatic"},
			{Key: "primary"},
			{Key: "secondary"},
			{Key: "hidden"},
		},
	},
	{
		Pkg:  "model/gurps/enums/attribute",
		Name: "type",
		Desc: "holds the type of an attribute definition",
		Values: []*enumValue{
			{Key: "integer"},
			{Key: "integer_ref", String: "Integer (Display Only)"},
			{Key: "decimal"},
			{Key: "decimal_ref", String: "Decimal (Display Only)"},
			{Key: "pool"},
			{Key: "pool_ref", String: "Pool (Display Only for Maximum)"},
			{Key: "primary_separator"},
			{Key: "secondary_separator"},
			{Key: "pool_separator"},
		},
	},
	{
		Pkg:  "model/gurps/enums/autoscale",
		Name: "option",
		Desc: "holds the possible auto-scaling options",
		Values: []*enumValue{
			{Key: "no", String: "No Auto-Scaling"},
			{Key: "fit_width"},
			{Key: "fit_page"},
		},
	},
	{
		Pkg:  "model/gurps/enums/cell",
		Name: "type",
		Desc: "holds the type of table cell",
		Values: []*enumValue{
			{Key: "text"},
			{Key: "tags"},
			{Key: "toggle"},
			{Key: "page_ref"},
			{Key: "markdown"},
			{Key: "switch"},
		},
	},
	{
		Pkg:  "model/gurps/enums/container",
		Name: "type",
		Desc: "holds the type of a trait container",
		Values: []*enumValue{
			{Key: "group"},
			{Key: "alternative_abilities", Alt: "Alternate"},
			{Key: "ancestry", Alt: "Ancestry", OldKeys: []string{"race"}},
			{Key: "attributes", Alt: "Attribute"},
			{Key: "meta_trait", String: "Meta-Trait", Alt: "Meta"},
		},
	},
	{
		Pkg:  "model/gurps/enums/eqcontainer",
		Name: "type",
		Desc: "holds the type of an equipment container",
		Values: []*enumValue{
			{Key: "container"},
			{Key: "group"},
		},
	},
	{
		Pkg:  "model/gurps/enums/dgroup",
		Name: "group",
		Desc: "holds the set of dockable groupings",
		Values: []*enumValue{
			{Key: "character_sheets"},
			{Key: "character_templates"},
			{Key: "loot_sheets"},
			{Key: "editors"},
			{Key: "images"},
			{Key: "libraries"},
			{Key: "markdown"},
			{Key: "pdfs", Name: "PDFs", String: "PDFs"},
			{Key: "settings"},
			{Key: "sub-editors"},
		},
	},
	{
		Pkg:  "model/gurps/enums/difficulty",
		Name: "level",
		Desc: "holds the difficulty level of a skill",
		Values: []*enumValue{
			{
				Name:       "Easy",
				Key:        "e",
				NoLocalize: true,
			},
			{
				Name:       "Average",
				Key:        "a",
				NoLocalize: true,
			},
			{
				Name:       "Hard",
				Key:        "h",
				NoLocalize: true,
			},
			{
				Name:       "VeryHard",
				Key:        "vh",
				String:     "VH",
				NoLocalize: true,
			},
			{
				Name:       "Wildcard",
				Key:        "w",
				NoLocalize: true,
			},
		},
	},
	{
		Pkg:  "model/gurps/enums/display",
		Name: "option",
		Desc: "holds a display option",
		Values: []*enumValue{
			{Key: "not_shown"},
			{Key: "inline"},
			{Key: "tooltip"},
			{
				Key:    "inline_and_tooltip",
				String: "Inline & Tooltip",
			},
		},
	},
	{
		Pkg:  "model/gurps/enums/emcost",
		Name: "type",
		Desc: "describes how an Equipment Modifier's cost is applied",
		Values: []*enumValue{
			{
				Name:   "Original",
				Key:    "to_original_cost",
				String: "to original cost",
				Alt:    `"+5", "-5", "+10%", "-10%", "x3.2"`,
			},
			{
				Name:   "Base",
				Key:    "to_base_cost",
				String: "to base cost",
				Alt:    `"x2", "+2 CF", "-0.2 CF"`,
			},
			{
				Name:   "FinalBase",
				Key:    "to_final_base_cost",
				String: "to final base cost",
				Alt:    `"+5", "-5", "+10%", "-10%", "x3.2"`,
			},
			{
				Name:   "Final",
				Key:    "to_final_cost",
				String: "to final cost",
				Alt:    `"+5", "-5", "+10%", "-10%", "x3.2"`,
			},
		},
	},
	{
		Pkg:  "model/gurps/enums/emcost",
		Name: "value",
		Desc: "describes how an Equipment Modifier's cost value is applied",
		Values: []*enumValue{
			{
				Name: "Addition",
				Key:  "+",
			},
			{
				Name: "Percentage",
				Key:  "%",
			},
			{
				Name:   "Multiplier",
				Key:    "x",
				String: "x",
			},
			{
				Name:   "CostFactor",
				Key:    "cf",
				String: "CF",
			},
		},
	},
	{
		Pkg:  "model/gurps/enums/emweight",
		Name: "type",
		Desc: "describes how an Equipment Modifier's weight is applied",
		Values: []*enumValue{
			{
				Name:   "Original",
				Key:    "to_original_weight",
				String: "to original weight",
				Alt:    `"+5 lb", "-5 lb", "+10%", "-10%"`,
			},
			{
				Name:   "Base",
				Key:    "to_base_weight",
				String: "to base weight",
				Alt:    `"+5 lb", "-5 lb", "x10%", "x3", "x2/3"`,
			},
			{
				Name:   "FinalBase",
				Key:    "to_final_base_weight",
				String: "to final base weight",
				Alt:    `"+5 lb", "-5 lb", "x10%", "x3", "x2/3"`,
			},
			{
				Name:   "Final",
				Key:    "to_final_weight",
				String: "to final weight",
				Alt:    `"+5 lb", "-5 lb", "x10%", "x3", "x2/3"`,
			},
		},
	},
	{
		Pkg:  "model/gurps/enums/emweight",
		Name: "value",
		Desc: "describes how an Equipment Modifier's weight value is applied",
		Values: []*enumValue{
			{
				Name:       "Addition",
				Key:        "+",
				NoLocalize: true,
			},
			{
				Name:       "PercentageAdder",
				Key:        "%",
				NoLocalize: true,
			},
			{
				Name:       "PercentageMultiplier",
				Key:        "x%",
				String:     "x%",
				NoLocalize: true,
			},
			{
				Name:       "Multiplier",
				Key:        "x",
				String:     "x",
				NoLocalize: true,
			},
		},
	},
	{
		Pkg:  "model/gurps/enums/encumbrance",
		Name: "level",
		Desc: "holds the encumbrance level",
		Values: []*enumValue{
			{
				Name: "No",
				Key:  "none",
			},
			{Key: "light"},
			{Key: "medium"},
			{Key: "heavy"},
			{
				Key:    "extra_heavy",
				String: "X-Heavy",
			},
		},
	},
	{
		Pkg:  "model/gurps/enums/feature",
		Name: "type",
		Desc: "holds the type of a Feature",
		Values: []*enumValue{
			{
				Key:    "attribute_bonus",
				String: "Gives an attribute modifier of",
			},
			{
				Key:    "conditional_modifier",
				String: "Gives a conditional modifier of",
			},
			{
				Name:   "DRBonus",
				Key:    "dr_bonus",
				String: "Gives a DR bonus of",
			},
			{
				Key:    "equipment_max_uses_bonus",
				String: "Gives equipment a maximum uses modifier of",
			},
			{
				Key:    "reaction_bonus",
				String: "Gives a reaction modifier of",
			},
			{
				Key:    "skill_bonus",
				String: "Gives a skill level modifier of",
			},
			{
				Key:    "skill_point_bonus",
				String: "Gives a skill point modifier of",
			},
			{
				Key:    "spell_bonus",
				String: "Gives a spell level modifier of",
			},
			{
				Key:    "spell_point_bonus",
				String: "Gives a spell point modifier of",
			},
			{
				Key:    "trait_bonus",
				String: "Gives a trait level modifier of",
			},
			{
				Key:    "trait_max_level_bonus",
				String: "Gives a trait maximum level modifier of",
			},
			{
				Key:    "weapon_bonus",
				String: "Gives a weapon damage modifier of",
			},
			{
				Key:    "weapon_acc_bonus",
				String: "Gives a weapon accuracy modifier of",
			},
			{
				Key:    "weapon_scope_acc_bonus",
				String: "Gives a weapon scope accuracy modifier of",
			},
			{
				Name:   "WeaponDRDivisorBonus",
				Key:    "weapon_dr_divisor_bonus",
				String: "Gives a weapon armor divisor modifier of",
			},
			{
				Name:   "WeaponEffectiveSTBonus",
				Key:    "weapon_effective_st_bonus",
				String: "Gives a weapon effective ST modifier of",
			},
			{
				Name:   "WeaponMinSTBonus",
				Key:    "weapon_min_st_bonus",
				String: "Gives a weapon minimum ST modifier of",
			},
			{
				Key:    "weapon_min_reach_bonus",
				String: "Gives a weapon minimum reach modifier of",
			},
			{
				Key:    "weapon_max_reach_bonus",
				String: "Gives a weapon maximum reach modifier of",
			},
			{
				Key:    "weapon_half_damage_range_bonus",
				String: "Gives a weapon half-damage range modifier of",
			},
			{
				Key:    "weapon_min_range_bonus",
				String: "Gives a weapon minimum range modifier of",
			},
			{
				Key:    "weapon_max_range_bonus",
				String: "Gives a weapon maximum range modifier of",
			},
			{
				Key:    "weapon_recoil_bonus",
				String: "Gives a weapon recoil modifier of",
			},
			{
				Key:    "weapon_bulk_bonus",
				String: "Gives a weapon bulk modifier of",
			},
			{
				Key:    "weapon_parry_bonus",
				String: "Gives a weapon parry modifier of",
			},
			{
				Key:    "weapon_block_bonus",
				String: "Gives a weapon block modifier of",
			},
			{
				Key:    "weapon_rof_mode_1_shots_bonus",
				String: "Gives a weapon shots per attack (mode 1) modifier of",
			},
			{
				Key:    "weapon_rof_mode_1_secondary_bonus",
				String: "Gives a weapon secondary projectiles (mode 1) modifier of",
			},
			{
				Key:    "weapon_rof_mode_2_shots_bonus",
				String: "Gives a weapon shots per attack (mode 2) modifier of",
			},
			{
				Key:    "weapon_rof_mode_2_secondary_bonus",
				String: "Gives a weapon secondary projectiles (mode 2) modifier of",
			},
			{
				Key:    "weapon_non_chamber_shots_bonus",
				String: "Gives a weapon non-chamber shots modifier of",
			},
			{
				Key:    "weapon_chamber_shots_bonus",
				String: "Gives a weapon chamber shots modifier of",
			},
			{
				Key:    "weapon_shot_duration_bonus",
				String: "Gives a weapon shot duration modifier of",
			},
			{
				Key:    "weapon_reload_time_bonus",
				String: "Gives a weapon reload time modifier of",
			},
			{
				Key:    "weapon_switch",
				String: "Sets the weapon flag",
			},
			{
				Name:   "SelectorOverride",
				Key:    "selector_override",
				String: "Sets the value of",
			},
			{
				Key:    "cost_reduction",
				String: "Reduces the cost of",
			},
			{
				Key:    "contained_weight_reduction",
				String: "Reduces the contained weight by",
			},
			{
				Key:    "grant_trait",
				String: "Grants the trait",
			},
			{
				Key:    "grant_skill",
				String: "Grants the skill",
			},
			{
				Key:    "grant_spell",
				String: "Grants the spell",
			},
			{
				Key:    "title_note",
				String: "Adds the title note",
			},
			{
				Key:    "unknown",
				String: "Is an unknown feature type",
			},
		},
		DefaultLast:    true,
		DefaultUnknown: true,
	},
	{
		Pkg:  "model/gurps/enums/grantadjust",
		Name: "kind",
		Desc: "holds how the amount of a grant adjusts the item it grants",
		Values: []*enumValue{
			{Key: "add_levels", Alt: "adjusting its level by"},
			{Key: "add_points", Alt: "adjusting its points by"},
			{Key: "set_level", Alt: "setting its level to"},
			// An unknown kind means nothing to any item, so that a grant falls back to the kind its item allows first
			// (see gurps.Grant.EffectiveAdjust), while the zero value, which a file leaves out, stays AddLevels.
			{Key: "unknown", String: "Unknown", Alt: "adjusting it in an unknown way"},
		},
		DefaultLast:    true,
		DefaultUnknown: true,
	},
	{
		Pkg:  "model/gurps/enums/grantmerge",
		Name: "mode",
		Desc: "holds what a grant that sets the level of the item it grants does when the character already has the item",
		Values: []*enumValue{
			{Key: "ignore"},
			{Key: "keep_highest"},
			{Key: "keep_lowest"},
		},
	},
	{
		Pkg:  "model/gurps/enums/layoutedge",
		Name: "enum",
		Desc: "holds the edge of a sheet layout block that a drop targets",
		Values: []*enumValue{
			{
				Key:        "top",
				NoLocalize: true,
			},
			{
				Key:        "left",
				NoLocalize: true,
			},
			{
				Key:        "bottom",
				NoLocalize: true,
			},
			{
				Key:        "right",
				NoLocalize: true,
			},
		},
	},
	{
		Pkg:  "model/gurps/enums/layoutnode",
		Name: "type",
		Desc: "holds the type of a sheet layout node",
		Values: []*enumValue{
			{
				Key:        "block",
				NoLocalize: true,
			},
			{
				Key:        "row",
				NoLocalize: true,
			},
			{
				Key:        "column",
				NoLocalize: true,
			},
		},
	},
	{
		Pkg:  "model/gurps/enums/equipmentsel",
		Name: "type",
		Desc: "holds the type of an equipment selection",
		Values: []*enumValue{
			{
				Key:    "this_equipment",
				String: "to this equipment",
			},
			{
				Key:    "equipment_with_name",
				String: "to equipment whose name",
			},
		},
	},
	{
		Pkg:  "model/gurps/enums/traitsel",
		Name: "type",
		Desc: "holds the type of a trait selection",
		Values: []*enumValue{
			{
				Key:    "this_trait",
				String: "to this trait",
			},
			{
				Key:    "trait_with_name",
				String: "to traits whose name",
			},
		},
	},
	{
		Pkg:  "model/gurps/enums/maxusesmod",
		Name: "type",
		Desc: "describes how a maximum uses adjustment is applied",
		Values: []*enumValue{
			{
				Name: "Addition",
				Key:  "+",
			},
			{
				Name: "Percentage",
				Key:  "%",
			},
			{
				Name:   "Multiplier",
				Key:    "x",
				String: "x",
			},
		},
	},
	{
		Pkg:  "model/gurps/enums/namegen",
		Name: "builtin",
		Desc: "holds a built-in name data type",
		Values: []*enumValue{
			{Key: "none"},
			{Key: "american_male"},
			{Key: "american_female"},
			{Key: "american_last"},
			{Key: "unweighted_american_male"},
			{Key: "unweighted_american_female"},
			{Key: "unweighted_american_last"},
		},
	},
	{
		Pkg:  "model/gurps/enums/namegen",
		Name: "type",
		Desc: "holds a name generation type",
		Values: []*enumValue{
			{Key: "simple"},
			{Key: "markov_letter", OldKeys: []string{"markov_chain"}},
			{Key: "markov_run"},
			{Key: "compound"},
		},
	},
	{
		Pkg:  "model/gurps/enums/picker",
		Name: "type",
		Desc: "holds the type of template picker",
		Values: []*enumValue{
			{Key: "not_applicable", Groups: []string{"*"}},
			{Key: "count", Groups: []string{"*"}},
			{Key: "points", Groups: []string{"traits", "skills", "spells"}},
			{Key: "value", Groups: []string{"equipment"}},
			{Key: "weight", Groups: []string{"equipment"}},
		},
	},
	{
		Pkg:  "model/gurps/enums/filternode",
		Name: "type",
		Desc: "holds the type of a FilterNode",
		Values: []*enumValue{
			{
				Name:   "Group",
				Key:    "group",
				String: "a group",
			},
			{
				Name:   "Condition",
				Key:    "condition",
				String: "a condition",
			},
			{
				Name:   "Unknown",
				Key:    "unknown",
				String: "an unknown filter node type",
			},
		},
		DefaultLast:    true,
		DefaultUnknown: true,
	},
	{
		Pkg:  "model/gurps/enums/levelcap",
		Name: "type",
		Desc: "holds the type of a LevelCap",
		Values: []*enumValue{
			{
				Name:   "Group",
				Key:    "group",
				String: "the lowest or highest of",
				Alt:    "Group",
			},
			{
				Name:   "Fixed",
				Key:    "fixed",
				String: "a fixed level",
				Alt:    "Fixed Level",
			},
			{
				Name:   "Skill",
				Key:    "skill",
				String: "a skill's level",
				Alt:    "Skill Level",
			},
			{
				Name:   "Spell",
				Key:    "spell",
				String: "a spell's level",
				Alt:    "Spell Level",
			},
			{
				Name:   "Trait",
				Key:    "trait",
				String: "a trait's level",
				Alt:    "Trait Level",
			},
			{
				Name:   "Attribute",
				Key:    "attribute",
				String: "an attribute's value",
				Alt:    "Attribute Value",
			},
			{
				Name:   "Unknown",
				Key:    "unknown",
				String: "an unknown level cap type",
				Alt:    "Unknown",
			},
		},
		DefaultLast:    true,
		DefaultUnknown: true,
	},
	{
		Pkg:  "model/gurps/enums/levelcap",
		Name: "target",
		Desc: "holds the kind of item a SkillLevelCap applies to",
		Values: []*enumValue{
			{
				Name:   "Skills",
				Key:    "skills",
				String: "Skills",
			},
			{
				Name:   "Spells",
				Key:    "spells",
				String: "Spells",
			},
			{
				Name:   "SkillsAndSpells",
				Key:    "skills_and_spells",
				String: "Skills and spells",
			},
			{
				Name:   "UnknownTarget",
				Key:    "unknown",
				String: "Items of an unknown kind",
			},
		},
		DefaultLast:    true,
		DefaultUnknown: true,
	},
	{
		Pkg:  "model/gurps/enums/prereq",
		Name: "type",
		Desc: "holds the type of a Prereq",
		Values: []*enumValue{
			{
				Name:   "List",
				Key:    "prereq_list",
				String: "a list",
				Alt:    "List",
			},
			{
				Name:    "Trait",
				Key:     "trait_prereq",
				OldKeys: []string{"advantage_prereq"},
				String:  "a trait",
				Alt:     "Trait",
			},
			{
				Name:   "Attribute",
				Key:    "attribute_prereq",
				String: "the attribute",
				Alt:    "Attribute",
			},
			{
				Name:   "ContainedQuantity",
				Key:    "contained_quantity_prereq",
				String: "a contained quantity of",
				Alt:    "Contained Quantity",
			},
			{
				Name:   "ContainedWeight",
				Key:    "contained_weight_prereq",
				String: "a contained weight",
				Alt:    "Contained Weight",
			},
			{
				Name:   "EquippedEquipment",
				Key:    "equipped_equipment",
				String: "equipped equipment",
				Alt:    "Equipped Equipment",
			},
			{
				Name:   "CarriedEquipment",
				Key:    "carried_equipment",
				String: "unequipped carried equipment",
				Alt:    "Carried Equipment",
			},
			{
				Name:   "Skill",
				Key:    "skill_prereq",
				String: "a skill",
				Alt:    "Skill",
			},
			{
				Name:   "Spell",
				Key:    "spell_prereq",
				String: "spell(s)",
				Alt:    "Spell",
			},
			{
				Name:   "Script",
				Key:    "script_prereq",
				String: "has script",
				Alt:    "Script",
			},
			{
				Name:   "Unknown",
				Key:    "unknown_prereq",
				String: "an unknown prerequisite type",
				Alt:    "Unknown Prerequisite",
			},
		},
		DefaultLast:    true,
		DefaultUnknown: true,
	},
	{
		Pkg:  "model/gurps/enums/progression",
		Name: "option",
		Desc: "controls how Thrust and Swing are calculated",
		Values: []*enumValue{
			{
				Key: "basic_set",
				Alt: "*The standard damage progression*",
			},
			{
				Key: "knowing_your_own_strength",
				Alt: "*From [Pyramid 3-83, pages 16-19](PY83:16)*",
			},
			{
				Key:    "knowing_your_own_strength_no_lift",
				String: "Knowing Your Own Strength (without Basic Lift adjustment)",
				Alt:    "*From [Pyramid 3-83, pages 16-19](PY83:16)*",
			},
			{
				Key: "no_school_grognard_damage",
				Alt: "*From [Adjusting Swing Damage in Dungeon Fantasy](https://noschoolgrognard.blogspot.com/2013/04/adjusting-swing-damage-in-dungeon.html)*",
			},
			{
				Key:    "thrust_equals_swing_minus_2",
				String: "Thrust = Swing-2",
				Alt:    "*From [Alternate Damage Scheme (Thr = Sw-2)](https://github.com/richardwilkes/gcs/issues/97)*",
			},
			{
				Key:    "swing_equals_thrust_plus_2",
				String: "Swing = Thrust+2",
				Alt:    "*From a [house rule](https://gamingballistic.com/2020/12/04/df-eastmarch-boss-fight-and-house-rules/) originating with Kevin Smyth*",
			},
			{
				Key:    "tbone_1",
				String: "T Bone's New Damage for ST (option 1)",
				Alt:    "*Thrust is 1d per 10 ST and swing is 3d per 20 ST (1d and 1d+2 at ST 10), the Medium and Large columns from [T Bone's Games Diner](https://www.gamesdiner.com/rules-nugget-gurps-new-damage-for-st/)*",
			},
			{
				Key:    "tbone_1_clean",
				String: "T Bone's New Damage for ST (option 1, cleaned)",
				Alt:    "*Option 1 with 2d-2 replaced by 1d+1 and 1d+3 by 2d-1, and likewise for more dice. From [T Bone's Games Diner](https://www.gamesdiner.com/rules-nugget-gurps-new-damage-for-st/)*",
			},
			{
				Key:    "tbone_2",
				String: "T Bone's New Damage for ST (option 2)",
				Alt:    "*Thrust is 1d per 15 ST and swing is 1d per 10 ST (1d-2 and 1d at ST 10), the Small and Medium columns from [T Bone's Games Diner](https://www.gamesdiner.com/rules-nugget-gurps-new-damage-for-st/)*",
			},
			{
				Key:    "tbone_2_clean",
				String: "T Bone's New Damage for ST (option 2, cleaned)",
				Alt:    "*Option 2 with 2d-2 replaced by 1d+1 and 1d+3 by 2d-1, and likewise for more dice. From [T Bone's Games Diner](https://www.gamesdiner.com/rules-nugget-gurps-new-damage-for-st/)*",
			},
			{
				Key: "phoenix_flame_d3",
				Alt: "*From a [house rule](https://github.com/richardwilkes/gcs/pull/393) that uses d3s instead of d6s for damage*",
			},
			{
				Key: "extreme_damage",
				Alt: "*From [Pyramid 3-34, page 24](PY34:24)*",
			},
		},
	},
	{
		Pkg:  "model/gurps/enums/selfctrl",
		Name: "adjustment",
		Desc: "holds an Adjustment for a self-control roll",
		Values: []*enumValue{
			{
				Name: "NoAdjustment",
				Key:  "none",
				Alt:  "None",
			},
			{
				Key:    "action_penalty",
				String: "Includes an Action Penalty even on Success",
				Alt:    "%d Action Penalty",
			},
			{
				Key:    "reaction_penalty",
				String: "Includes a Reaction Penalty",
				Alt:    "%d Reaction Penalty",
			},
			{
				Key:    "fright_check_penalty",
				String: "Includes Fright Check Penalty",
				Alt:    "%d Fright Check Penalty",
			},
			{
				Key:    "fright_check_bonus",
				String: "Includes Fright Check Bonus",
				Alt:    "+%d Fright Check Bonus",
			},
			{
				Key:    "minor_cost_of_living_increase",
				String: "Includes a Minor Cost of Living Increase",
				Alt:    "+%d%% Cost of Living Increase",
			},
			{
				Key:    "major_cost_of_living_increase",
				String: "Includes a Major Cost of Living Increase and Merchant Skill Penalty",
				Alt:    "+%d%% Cost of Living Increase",
			},
		},
	},
	{
		Pkg:  "model/gurps/enums/skillsel",
		Name: "type",
		Desc: "holds the type of a selection",
		Values: []*enumValue{
			{
				Name:   "Name",
				Key:    "skills_with_name",
				String: "to skills whose name",
			},
			{
				Key:    "this_weapon",
				String: "to this weapon",
			},
			{
				Key:    "weapons_with_name",
				String: "to weapons whose name",
			},
		},
	},
	{
		Pkg:  "model/gurps/enums/spellcmp",
		Name: "type",
		Desc: "holds the type of a comparison",
		Values: []*enumValue{
			{
				Key:    "name",
				String: "whose name",
			},
			{
				Key:     "tag",
				OldKeys: []string{"category"},
				String:  "with a tag which",
			},
			{
				Key:    "title_note",
				String: "with a title note which",
			},
			{
				Key:    "college",
				String: "whose college name",
			},
			{
				Key:    "college_count",
				String: "from different colleges",
			},
			{
				Key:    "any",
				String: "of any kind",
			},
		},
	},
	{
		Pkg:  "model/gurps/enums/spellmatch",
		Name: "type",
		Desc: "holds the type of a match",
		Values: []*enumValue{
			{
				Key:    "all_colleges",
				String: "to all colleges",
			},
			{
				Key:    "college_name",
				String: "to the college whose name",
			},
			{
				Name:   "PowerSource",
				Key:    "power_source_name",
				String: "to the power source whose name",
			},
			{
				Name:   "Name",
				Key:    "spell_name",
				String: "to the spell whose name",
			},
		},
	},
	{
		Pkg:  "model/gurps/enums/srcstate",
		Name: "value",
		Desc: "describes the state of a source compared to a piece of data",
		Values: []*enumValue{
			{
				Key:           "custom",
				String:        "Custom data which did not come from a library source",
				Alt:           "—",
				NoLocalizeAlt: true,
			},
			{
				Key:           "matched",
				String:        "Data matches library source data",
				NoLocalizeAlt: true,
			},
			{
				Key:           "mismatched",
				String:        "Data does NOT match library source data",
				Alt:           "!",
				NoLocalizeAlt: true,
			},
			{
				Key:           "missing",
				String:        "Unable to locate the library source data to compare against",
				Alt:           "?",
				NoLocalizeAlt: true,
			},
			{
				Key:           "incompatible",
				String:        "Data is of a different kind than the library source data and can't be synced with it",
				Alt:           "≠",
				NoLocalizeAlt: true,
			},
		},
	},
	{
		Pkg:  "model/gurps/enums/stdmg",
		Name: "option",
		Desc: "holds the type of strength dice to add to damage",
		Values: []*enumValue{
			{
				Key:    "none",
				String: "None",
			},
			{
				Name:       "Thrust",
				Key:        "thr",
				String:     "thr",
				NoLocalize: true,
			},
			{
				Name:   "LiftingThrust",
				Key:    "lift_thr",
				String: "lifting thr",
			},
			{
				Name:   "TelekineticThrust",
				Key:    "tk_thr",
				String: "telekinetic thr",
			},
			{
				Name:   "IQThrust",
				Key:    "iq_thr",
				String: "iq thr",
			},
			{
				Name:       "Swing",
				Key:        "sw",
				String:     "sw",
				NoLocalize: true,
			},
			{
				Name:   "LiftingSwing",
				Key:    "lift_sw",
				String: "lifting sw",
			},
			{
				Name:   "TelekineticSwing",
				Key:    "tk_sw",
				String: "telekinetic sw",
			},
			{
				Name:   "IQSwing",
				Key:    "iq_sw",
				String: "iq sw",
			},
			// The following entries are only here to allow loading of old data and will be converted at load
			{
				Name:   "OldLeveledThrust",
				Key:    "thr_leveled",
				String: "thr (leveled)",
			},
			{
				Name:   "OldLeveledSwing",
				Key:    "sw_leveled",
				String: "sw (leveled)",
			},
		},
	},
	{
		Pkg:  "model/gurps/enums/stlimit",
		Name: "option",
		Desc: "holds a limitation for a Strength AttributeBonus",
		Values: []*enumValue{
			{
				Key:           "none",
				EmptyStringOK: true,
				NoLocalize:    true,
			},
			{
				Key:    "striking_only",
				String: "for striking only",
			},
			{
				Key:    "lifting_only",
				String: "for lifting only",
			},
			{
				Key:    "throwing_only",
				String: "for throwing only",
			},
		},
	},
	{
		Pkg:  "model/gurps/enums/study",
		Name: "level",
		Desc: "holds the number of study hours required per point",
		Values: []*enumValue{
			{
				Name:   "Standard",
				Key:    "",
				String: "Standard",
			},
			{
				Name:   "Level1",
				Key:    "180",
				String: "Reduction for Talent level 1",
			},
			{
				Name:   "Level2",
				Key:    "160",
				String: "Reduction for Talent level 2",
			},
			{
				Name:   "Level3",
				Key:    "140",
				String: "Reduction for Talent level 3",
			},
			{
				Name:   "Level4",
				Key:    "120",
				String: "Reduction for Talent level 4",
			},
		},
	},
	{
		Pkg:  "model/gurps/enums/study",
		Name: "type",
		Desc: "holds the type of study",
		Values: []*enumValue{
			{
				Key:    "self",
				String: "Self-Taught",
			},
			{
				Key:    "job",
				String: "On-the-Job Training",
			},
			{
				Key:    "teacher",
				String: "Professional Teacher",
			},
			{
				Key:    "intensive",
				String: "Intensive Training",
			},
		},
	},
	{
		Pkg:  "model/gurps/enums/updatecheck",
		Name: "option",
		Desc: "holds how often to check for updates",
		Values: []*enumValue{
			{
				Key:    "at_launch",
				String: "At launch",
			},
			{
				Key:    "hourly",
				String: "At launch and every hour",
			},
			{
				Key:    "daily",
				String: "At launch and every day",
			},
			{
				Key: "never",
			},
		},
	},
	{
		Pkg:  "model/gurps/enums/wsel",
		Name: "type",
		Desc: "holds the type of a weapon selection",
		Values: []*enumValue{
			{
				Name:   "WithRequiredSkill",
				Key:    "weapons_with_required_skill",
				String: "to weapons whose required skill name",
			},
			{
				Key:    "this_weapon",
				String: "to this weapon",
			},
			{
				Name:   "WithName",
				Key:    "weapons_with_name",
				String: "to weapons whose name",
			},
		},
	},
	{
		Pkg:  "model/gurps/enums/promptstep",
		Name: "step",
		Desc: "identifies the step of an operation a prompt is for, such as settling the modifiers of rows being applied",
		Values: []*enumValue{
			{
				Key:           "none",
				EmptyStringOK: true,
				NoLocalize:    true,
			},
			{
				Key:    "destination",
				String: "Destination",
			},
			{
				Key:    "targets",
				String: "Targets",
			},
			{
				Key:    "choice",
				String: "Choice",
			},
			{
				Key:    "level",
				String: "Level",
			},
			{
				Key:    "points",
				String: "Points",
			},
			{
				Key:    "quantity",
				String: "Quantity",
			},
			{
				Key:    "remove_choices",
				String: "Remove Choices",
			},
			{
				Key:    "modifiers",
				String: "Modifiers",
			},
			{
				Key:    "substitutions",
				String: "Substitutions",
			},
			{
				Key:    "ancestry",
				String: "Ancestry",
			},
			{
				Key:    "randomize",
				String: "Randomize",
			},
		},
	},
	{
		Pkg:  "model/gurps/enums/selector",
		Name: "field",
		Desc: "identifies a multi-state field that a SelectorOverride can replace",
		// Fields are grouped by the type of data they apply to, and within each group follow the order the detail
		// editor presents them, so the field picker reads the same way the editor does.
		Values: []*enumValue{
			{
				Name:   "TraitSelfControlRoll",
				Key:    "trait_self_control_roll",
				String: "trait self-control roll",
			},
			{
				Name:   "TraitSelfControlAdjustment",
				Key:    "trait_self_control_adjustment",
				String: "trait self-control adjustment",
			},
			{
				Name:   "TraitFrequency",
				Key:    "trait_frequency",
				String: "trait frequency of appearance",
			},
			{
				Name:   "WeaponDamageStrengthBasis",
				Key:    "weapon_damage_strength_basis",
				String: "weapon damage strength basis",
			},
			{
				Name:   "WeaponDamageStrengthMultiplier",
				Key:    "weapon_damage_strength_multiplier",
				String: "weapon damage strength multiplier",
			},
			{
				Name:   "WeaponBaseDamageDice",
				Key:    "weapon_base_damage_dice",
				String: "weapon base damage dice",
			},
			{
				Name:   "WeaponBaseDamageDicePerLevel",
				Key:    "weapon_base_damage_dice_per_level",
				String: "weapon base damage dice per level",
			},
			{
				Name:   "WeaponDamagePerDieModifier",
				Key:    "weapon_damage_per_die_modifier",
				String: "weapon damage per-die modifier",
			},
			{
				Name:   "WeaponArmorDivisor",
				Key:    "weapon_armor_divisor",
				String: "weapon armor divisor",
			},
			{
				Name:   "WeaponDamageType",
				Key:    "weapon_damage_type",
				String: "weapon damage type",
			},
			{
				Name:   "WeaponFragmentationDice",
				Key:    "weapon_fragmentation_dice",
				String: "weapon fragmentation dice",
			},
			{
				Name:   "WeaponFragmentationArmorDivisor",
				Key:    "weapon_fragmentation_armor_divisor",
				String: "weapon fragmentation armor divisor",
			},
			{
				Name:   "WeaponFragmentationType",
				Key:    "weapon_fragmentation_type",
				String: "weapon fragmentation damage type",
			},
		},
	},
	{
		Pkg:  "model/gurps/enums/wswitch",
		Name: "type",
		Desc: "holds the type of a weapon switch",
		Values: []*enumValue{
			{
				Key:           "not_switched",
				EmptyStringOK: true,
				NoLocalize:    true,
			},
			{Key: "can_block"},
			{Key: "can_parry"},
			{Key: "close_combat"},
			{Key: "fencing"},
			{
				Key:    "full_auto_1",
				String: "Fully Automatic (Mode 1)",
			},
			{
				Key:    "full_auto_2",
				String: "Fully Automatic (Mode 2)",
			},
			{
				Key:    "bipod",
				String: "Has Bipod",
			},
			{
				Key:    "controlled_bursts_1",
				String: "High-cyclic Controlled Bursts (Mode 1)",
			},
			{
				Key:    "controlled_bursts_2",
				String: "High-cyclic Controlled Bursts (Mode 2)",
			},
			{Key: "jet"},
			{Key: "mounted"},
			{Key: "muscle_powered"},
			{Key: "range_in_miles"},
			{Key: "reach_change_requires_ready"},
			{Key: "reload_time_is_per_shot"},
			{Key: "retracting_stock"},
			{
				Key:    "two-handed",
				String: "Two-handed",
			},
			{Key: "thrown"},
			{Key: "unbalanced"},
			{
				Key:    "two-handed_and_unready_after_attack",
				String: "Two-handed and Unready After Attack",
			},
			{
				Key:    "musket_rest",
				String: "Uses a Musket Rest",
			},
		},
	},
	{
		Pkg:  "model/paper",
		Name: "orientation",
		Desc: "holds the orientation of the page",
		Values: []*enumValue{
			{Key: "portrait"},
			{Key: "landscape"},
		},
	},
	{
		Pkg:  "model/paper",
		Name: "unit",
		Desc: "holds the real-world length unit type",
		Values: []*enumValue{
			{
				Name:       "Inch",
				Key:        "in",
				String:     "in",
				NoLocalize: true,
			},
			{
				Name:       "Centimeter",
				Key:        "cm",
				String:     "cm",
				NoLocalize: true,
			},
			{
				Name:       "Millimeter",
				Key:        "mm",
				String:     "mm",
				NoLocalize: true,
			},
		},
	},
}
