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
	"crypto/sha256"
	"strings"
	"testing"

	"github.com/richardwilkes/gcs/v5/model/fxp"
	"github.com/richardwilkes/gcs/v5/model/gurps/enums/grantmerge"
	"github.com/richardwilkes/toolbox/v2/check"
	"github.com/richardwilkes/toolbox/v2/xbytes"
)

// TestScriptPrereqEvaluate verifies how a script's result maps to met, the reason and the failed state, and what an
// unmet one writes, and that the syntax check reports what Evaluate does for a script that won't compile and nothing
// for one that only fails when it runs. An error is positioned in the script as written, before the replacements of the
// item judged are applied to it.
func TestScriptPrereqEvaluate(t *testing.T) {
	c := check.New(t)
	entity := NewEntity()
	for _, one := range []struct {
		name, script, reason, text, syntax string
		replacements                       map[string]string
		met, failed                        bool
	}{
		{name: "Big", script: "", met: true},
		{name: "Big", script: "true", met: true},
		{name: "Big", script: "1 < 2", met: true},
		{name: "Big", script: "false", text: "Big"},
		{script: "false", text: "A custom check"},
		{name: "Big", script: `"Too weak"`, reason: "Too weak", text: "Big (Too weak)"},
		{name: "Big", script: `"Needs\n* more"`, reason: "Needs\n* more", text: "Big:\n\t- Needs\n\t- * more"},
		{name: "Big", script: `throw new Error("boom")`, reason: "boom", failed: true, text: "Big (couldn't run: "},
		{script: `throw new Error("boom")`, reason: "boom", failed: true, text: "A custom check (couldn't run: "},
		{
			name: "Big", script: `throw new Error("boom\nagain")`, reason: "boom", failed: true,
			text: "Big (couldn't run):\n\t- Error: boom",
		},
		{
			name: "Big", script: "<script>1 < 2</script> or <script>false</script>", reason: "true or false",
			text: "Big (true or false)",
		},
		{
			script: "\n\nfoo(;", reason: "SyntaxError: Unexpected token ; at 3:5", failed: true,
			text:   "A custom check (couldn't run: SyntaxError: Unexpected token ; at 3:5)",
			syntax: "SyntaxError: Unexpected token ; at 3:5",
		},
		{
			script: "\n\n#!x\nfoo(;", reason: "SyntaxError: Unexpected token ; at 4:5", failed: true,
			syntax: "SyntaxError: Unexpected token ; at 4:5",
		},
		{
			script: "\n  foo(;", reason: "SyntaxError: Unexpected token ; at 2:7", failed: true,
			syntax: "SyntaxError: Unexpected token ; at 2:7",
		},
		{
			script: " <script>foo(;</script>", reason: "SyntaxError: Unexpected token ; at 1:14", failed: true,
			syntax: "SyntaxError: Unexpected token ; at 1:14",
		},
		{
			script: "\n@x@; foo(;", replacements: map[string]string{"x": "1\n+ 2"},
			reason: "SyntaxError: Unexpected token ; at 2:10", failed: true,
			text:   "A custom check (couldn't run: SyntaxError: Unexpected token ; at 2:10)",
			syntax: "SyntaxError: Unexpected token ; at 2:10",
		},
		{
			script: "<script>@x@; foo(;</script>", replacements: map[string]string{"x": "1\n+ 2"},
			reason: "SyntaxError: Unexpected token ; at 1:18", failed: true,
			syntax: "SyntaxError: Unexpected token ; at 1:18",
		},
		{script: "\n<script>true</script> ", met: true},
	} {
		p := NewScriptPrereq()
		p.Name = one.name
		p.Script = one.script
		var exclude any
		if one.replacements != nil {
			trait := NewTrait(entity, nil, false)
			trait.Replacements = one.replacements
			exclude = trait
		}
		c.Equal(one.syntax, p.SyntaxError(exclude), "syntax check of %q", one.script)
		result, reason := p.Evaluate(entity, exclude)
		met, failed := result == CheckMet, result == CheckFailed
		c.Equal(one.met, met, one.script)
		c.Equal(one.failed, failed, one.script)
		if failed {
			c.True(strings.Contains(reason, one.reason), "%s: %q", one.script, reason)
		} else {
			c.Equal(one.reason, reason, one.script)
		}
		var tooltip xbytes.InsertBuffer
		c.Equal(met, p.Satisfied(entity, exclude, &tooltip, "\n- ", nil), one.script)
		if !met {
			c.True(strings.HasPrefix(tooltip.String(), "\n- "+one.text), "%s: %q", one.script, tooltip.String())
		}
	}
}

// TestScriptPrereqSeesItsOwnerAsSelf verifies that the script of a prerequisite judged for a trait, skill, spell or
// piece of equipment sees that item as self.
func TestScriptPrereqSeesItsOwnerAsSelf(t *testing.T) {
	c := check.New(t)
	e := NewEntity()
	trait := NewTrait(e, nil, false)
	trait.Name = "Owner"
	skill := NewSkill(e, nil, false)
	skill.Name = "Owner"
	spell := NewSpell(e, nil, false)
	spell.Name = "Owner"
	eqp := NewEquipment(e, nil, false)
	eqp.Name = "Owner"
	p := NewScriptPrereq()
	p.Script = `self.name === "Owner"`
	for _, owner := range []any{trait, skill, spell, eqp} {
		var result CheckResult
		var reason string
		SuppressScriptResolveErrorLogging(func() { result, reason = p.Evaluate(e, owner) })
		c.Equal(CheckMet, result, "%T: %s", owner, reason)
	}
}

// TestScriptPrereqStoppedRunsOncePerRecalculation verifies that a script prerequisite stopped for running too long is
// not run again before the next recalculation, whether or not its item carries a grant: judged again in the meantime,
// it is still reported as stopped, though it would now answer at once.
func TestScriptPrereqStoppedRunsOncePerRecalculation(t *testing.T) {
	// The time limit is lowered only for the recalculation in which the script is meant to run out of it, since a
	// legitimate script has run out of so short a limit on a slow runner, and nothing checked depends on whether one
	// does there.
	recalculateWithShortLimit := func(e *Entity) {
		prev := scriptExecTimeLimitOverride.Load()
		SetScriptExecTimeLimitForTesting(fxp.FromStringForced("0.01"))
		defer scriptExecTimeLimitOverride.Store(prev)
		SuppressScriptResolveErrorLogging(e.Recalculate)
	}
	c := check.New(t)
	for _, carriesGrant := range []bool{false, true} {
		e := NewEntity()
		training := addTraitWithFeatures(e, "Training")
		if carriesGrant {
			training.Features = Features{
				newTraitGrant(newGrantLeveledTrait("Night Vision", fxp.One), fxp.One, grantmerge.Ignore),
			}
		}
		training.Prereq = NewPrereqList()
		addScriptPrereq(training.Prereq, `entity.hasTrait("Ready") || (() => { for (;;); })()`)
		recalculateWithShortLimit(e)
		c.NotEqual("", training.UnsatisfiedReason, "carries a grant %v: the script is stopped", carriesGrant)
		addTraitWithFeatures(e, "Ready")
		stopped := abandonedScripts(e)
		var result CheckResult
		SuppressScriptResolveErrorLogging(func() { result = training.Prereq.Evaluate(e, training, nil) })
		c.Equal(CheckFailed, result, "carries a grant %v: judged again, it is not run again", carriesGrant)
		c.Equal(int64(1), abandonedScripts(e)-stopped, "carries a grant %v: and is reported as stopped", carriesGrant)
		SuppressScriptResolveErrorLogging(e.Recalculate)
		c.Equal("", training.UnsatisfiedReason, "carries a grant %v: the next recalculation runs it again", carriesGrant)
	}
}

// TestScriptPrereqName verifies that the name describes the prerequisite, takes nameable replacements, offers its
// markers for filling in and is part of the hash.
func TestScriptPrereqName(t *testing.T) {
	c := check.New(t)
	p := NewScriptPrereq()
	c.Equal("A custom check", p.Describe(nil, nil, plainText))
	p.Name = "Knows @Lore@"
	c.Equal("Knows Demons", p.Describe(nil, map[string]string{"Lore": "Demons"}, plainText))
	keys := make(map[string]string)
	p.FillWithNameableKeys(keys, nil)
	_, exists := keys["Lore"]
	c.True(exists, "the name's marker must be offered for filling in")
	hash := func() []byte {
		h := sha256.New()
		p.Hash(h)
		return h.Sum(nil)
	}
	before := hash()
	p.Name = "Other"
	c.NotEqual(before, hash(), "the name must be part of the hash")
}
