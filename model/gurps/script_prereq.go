// Copyright (c) 1998-2026 by Richard A. Wilkes. All rights reserved.
//
// This Source Code Form is subject to the terms of the Mozilla Public
// License, version 2.0. If a copy of the MPL was not distributed with
// this file, You can obtain one at http://mozilla.org/MPL/2.0/.
//
// This Source Code Form is "Incompatible With Secondary Licenses", as
// defined by the Mozilla Public License, version 2.0.

package gurps

import (
	"fmt"
	"hash"
	"strings"
	"unicode"

	"github.com/richardwilkes/gcs/v5/model/gurps/enums/prereq"
	"github.com/richardwilkes/gcs/v5/model/nameable"
	"github.com/richardwilkes/toolbox/v2/i18n"
	"github.com/richardwilkes/toolbox/v2/xbytes"
	"github.com/richardwilkes/toolbox/v2/xhash"
)

var _ Prereq = &ScriptPrereq{}

// ScriptPrereq represents a script-based prerequisite.
type ScriptPrereq struct {
	Parent *PrereqList `json:"-"`
	Type   prereq.Type `json:"type"`
	Name   string      `json:"name,omitzero"`
	Script string      `json:"script"`
}

// NewScriptPrereq creates a new ScriptPrereq.
func NewScriptPrereq() *ScriptPrereq {
	var s ScriptPrereq
	s.Type = prereq.Script
	return &s
}

// PrereqType implements Prereq.
func (s *ScriptPrereq) PrereqType() prereq.Type {
	return s.Type
}

// ParentList implements Prereq.
func (s *ScriptPrereq) ParentList() *PrereqList {
	return s.Parent
}

// SetParentList implements Prereq.
func (s *ScriptPrereq) SetParentList(list *PrereqList) {
	s.Parent = list
}

// Clone implements Prereq.
func (s *ScriptPrereq) Clone(parent *PrereqList) Prereq {
	clone := *s
	clone.Parent = parent
	return &clone
}

// Hash implements Prereq.
func (s *ScriptPrereq) Hash(h hash.Hash) {
	if s == nil {
		xhash.Num8(h, uint8(255))
		return
	}
	xhash.Num8(h, s.Type)
	xhash.StringWithLen(h, s.Name)
	xhash.StringWithLen(h, s.Script)
}

// FillWithNameableKeys implements Prereq.
func (s *ScriptPrereq) FillWithNameableKeys(m, existing map[string]string) {
	nameable.Extract(m, existing, s.Name, s.Script)
}

// ResolvedName returns the name with the replacements applied and the surrounding space trimmed.
func (s *ScriptPrereq) ResolvedName(replacements map[string]string) string {
	return strings.TrimSpace(nameable.Apply(s.Name, replacements))
}

// Describe implements Prereq. It returns the name, or a generic description when there is none.
func (s *ScriptPrereq) Describe(_ *Entity, replacements map[string]string, _ func(string) string) string {
	if name := s.ResolvedName(replacements); name != "" {
		return name
	}
	return i18n.Text("A custom check")
}

// Satisfied implements Prereq. An unmet prerequisite writes its description, followed by the reason it gives, if any.
// A reason of more than one line goes on the lines below it, one level deeper.
func (s *ScriptPrereq) Satisfied(entity *Entity, exclude any, tooltip *xbytes.InsertBuffer, prefix string, _ *bool) bool {
	result, _ := s.evaluate(entity, exclude, tooltip, prefix)
	return result == CheckMet
}

// evaluate is Satisfied, returning the script's result and the reason it gives.
func (s *ScriptPrereq) evaluate(entity *Entity, exclude any, tooltip *xbytes.InsertBuffer, prefix string) (result CheckResult, reason string) {
	result, reason = s.Evaluate(entity, exclude)
	reason = strings.TrimSpace(reason)
	if result == CheckMet || tooltip == nil {
		return result, reason
	}
	var replacements map[string]string
	if na, ok := exclude.(nameable.Accesser); ok {
		replacements = na.NameableReplacements()
	}
	name := s.Describe(entity, replacements, plainText)
	multiLine := strings.Contains(reason, "\n")
	tooltip.WriteString(prefix)
	switch {
	case reason == "":
		tooltip.WriteString(name)
	case result == CheckFailed && multiLine:
		fmt.Fprintf(tooltip, i18n.Text("%s (couldn't run):"), name)
	case result == CheckFailed:
		fmt.Fprintf(tooltip, i18n.Text("%s (couldn't run: %s)"), name, reason)
	case multiLine:
		fmt.Fprintf(tooltip, i18n.Text("%s:"), name)
	default:
		fmt.Fprintf(tooltip, i18n.Text("%s (%s)"), name, reason)
	}
	if multiLine {
		nested := strings.ReplaceAll(prefix, "\n", "\n\t")
		for line := range strings.SplitSeq(reason, "\n") {
			tooltip.WriteString(nested)
			tooltip.WriteString(strings.TrimRight(line, "\r"))
		}
	}
	return result, reason
}

// Evaluate runs the script against the entity for the item given as exclude. A result of "" or "true" is met, "false"
// is unmet with no reason, and any other result is unmet, with that text as the reason. It has failed when the script
// could not produce a result, because it threw, timed out or nested too deeply; the reason is then the error,
// positioned in the script as written, before the item's replacements are applied to it. The script sees the sheet as
// the prerequisites being judged see it, without what the item judged grants (see Entity.JudgingPrereqsOf). Its result
// is kept as any other script's when the item carries no grant, which leaves the sheet as any other script sees it, and
// otherwise only when the script was stopped before it could answer, apart from the results of the scripts that see the
// sheet whole; see resolveScript.
func (s *ScriptPrereq) Evaluate(entity *Entity, exclude any) (result CheckResult, reason string) {
	entity.JudgingPrereqsOf(exclude, func() { result, reason = s.evaluateScript(entity, exclude) })
	return result, reason
}

// evaluateScript is Evaluate, run while the prerequisites of exclude are judged.
func (s *ScriptPrereq) evaluateScript(entity *Entity, exclude any) (result CheckResult, reason string) {
	if entity.carriesGrant(exclude) {
		entity.scriptsForPrereqs++
		defer func() { entity.scriptsForPrereqs-- }()
	}
	lead, script, self, field := s.scriptFor(exclude)
	var text string
	var failed bool
	if strings.HasPrefix(script, scriptStart) {
		// The text before the first section is kept as it is, so the lead is the start of the result.
		text, failed = resolveText(entity, self, lead+script, field)
		text = strings.TrimPrefix(text, lead)
	} else if script != "" {
		text, failed = resolveScriptAfter(entity, self, lead, script, field)
	}
	switch {
	case failed:
		return CheckFailed, text
	case text == "" || text == "true":
		return CheckMet, ""
	case text == "false":
		return CheckUnmet, ""
	default:
		return CheckUnmet, text
	}
}

// SyntaxError returns what stops the script, as it is run for the item given as exclude, from compiling, positioned as
// Evaluate gives it, one per line, or "" when it compiles. Nothing is run, so this is all that can be checked without
// an entity.
func (s *ScriptPrereq) SyntaxError(exclude any) string {
	lead, script, self, field := s.scriptFor(exclude)
	if strings.HasPrefix(script, scriptStart) {
		return textScriptError(nil, self, lead+script, field)
	}
	_, problem := scriptProblem(nil, self, lead, script, field)
	return problem
}

// scriptFor returns the script as it is run for the item given as exclude, with that item's replacements applied and
// the space around it left out, along with the space ahead of it, which an error's position still counts, the self it
// runs with, and the field that shows the script as written, so that an error is positioned there.
func (s *ScriptPrereq) scriptFor(exclude any) (lead, script string, self ScriptSelfProvider, field *scriptField) {
	script = s.Script
	if na, ok := exclude.(nameable.Accesser); ok {
		replacements := na.NameableReplacements()
		script = nameable.Apply(script, replacements)
		field = &scriptField{shown: s.Script, replacements: replacements}
	}
	trimmed := strings.TrimLeftFunc(script, unicode.IsSpace)
	lead = script[:len(script)-len(trimmed)]
	script = strings.TrimRightFunc(trimmed, unicode.IsSpace)
	switch what := exclude.(type) {
	case *Equipment:
		self = deferredNewScriptEquipment(what)
	case *Skill:
		self = deferredNewScriptSkill(what)
	case *Spell:
		self = deferredNewScriptSpell(what)
	case *Trait:
		self = deferredNewScriptTrait(what)
	}
	return lead, script, self, field
}
