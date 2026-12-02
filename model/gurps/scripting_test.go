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
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/dop251/goja"
	"github.com/richardwilkes/gcs/v5/model/fxp"
	"github.com/richardwilkes/gcs/v5/model/gurps/enums/attribute"
	"github.com/richardwilkes/gcs/v5/model/gurps/enums/container"
	"github.com/richardwilkes/gcs/v5/model/gurps/enums/grantmerge"
	"github.com/richardwilkes/gcs/v5/model/gurps/enums/progression"
	"github.com/richardwilkes/toolbox/v2/check"
)

// Math.exp2 is exposed as a real member of the built-in Math object (rather than an unreachable global with a dotted
// name), leaving the standard Math members intact.
func TestScriptMathExp2(t *testing.T) {
	c := check.New(t)
	for _, tc := range []struct {
		script string
		want   string
	}{
		{script: "typeof Math.exp2", want: "function"},
		{script: "Math.exp2(3)", want: "8"},
		{script: "typeof Math.pow", want: "function"}, // ensure the built-in Math members are still present
	} {
		v, err := runScript(0, tc.script)
		c.NoError(err, "script %q", tc.script)
		c.Equal(tc.want, v, "script %q", tc.script)
	}
}

// TestScriptIffSignedValueAndFormatNum verifies that the iff global picks one of two values by a condition,
// signedValue gives a number an explicit sign, and formatNum adds thousands separators, an explicit sign, or both.
func TestScriptIffSignedValueAndFormatNum(t *testing.T) {
	c := check.New(t)
	for _, tc := range []struct {
		script string
		want   string
	}{
		{script: "iff(true, 'yes', 'no')", want: "yes"},
		{script: "iff(false, 'yes', 'no')", want: "no"},
		{script: "signedValue(3)", want: "+3"},
		{script: "formatNum(1234.5, false, false)", want: "1234.5"},
		{script: "formatNum(1234.5, true, false)", want: "1,234.5"},
		{script: "formatNum(1234.5, false, true)", want: "+1234.5"},
		{script: "formatNum(1234.5, true, true)", want: "+1,234.5"},
	} {
		v, err := runScript(0, tc.script)
		c.NoError(err, "script %q", tc.script)
		c.Equal(tc.want, v, "script %q", tc.script)
	}
}

// The fields of entity.points report values consistent with entity.PointsBreakdown(). The breakdown is computed once
// per access to entity.points and every field read from that single result, so this also guards against the fields
// drifting apart from the canonical breakdown. Every category holds a different amount, so a field that read another's
// would be caught.
func TestScriptEntityPoints(t *testing.T) {
	c := check.New(t)
	e := NewEntity()
	e.Attributes.Set[StrengthID].Adjustment = fxp.One
	ancestry := NewTrait(e, nil, true)
	ancestry.ContainerType = container.Ancestry
	member := NewTrait(e, ancestry, false)
	member.BasePoints = fxp.Seven
	ancestry.Children = []*Trait{member}
	for _, points := range []fxp.Int{fxp.Fifteen, -fxp.Twenty, -fxp.One} {
		trait := NewTrait(e, nil, false)
		trait.BasePoints = points
		e.Traits = append(e.Traits, trait)
	}
	e.Traits = append(e.Traits, ancestry)
	sk := NewSkill(e, nil, false)
	sk.Points = fxp.FromInteger(2)
	e.Skills = append(e.Skills, sk)
	sp := NewSpell(e, nil, false)
	sp.Points = fxp.FromInteger(3)
	e.Spells = append(e.Spells, sp)
	e.Recalculate()
	e.TotalPoints = fxp.Hundred

	pb := e.PointsBreakdown()
	seen := make(map[fxp.Int]bool)
	for _, amount := range []fxp.Int{
		pb.Total(), e.TotalPoints - pb.Total(), pb.Ancestry, pb.Attributes, pb.Advantages, pb.Disadvantages, pb.Quirks,
		pb.Skills, pb.Spells,
	} {
		c.False(seen[amount], "precondition: %v is the amount of more than one field", amount)
		seen[amount] = true
	}
	entityArg := ScriptArg{Name: entityScriptArgName, Value: func(r *goja.Runtime) any { return newScriptEntity(r, e) }}
	for _, tc := range []struct {
		field string
		want  fxp.Int
	}{
		{field: "total", want: pb.Total()},
		{field: "unspent", want: e.TotalPoints - pb.Total()},
		{field: "ancestry", want: pb.Ancestry},
		{field: "attributes", want: pb.Attributes},
		{field: "advantages", want: pb.Advantages},
		{field: "disadvantages", want: pb.Disadvantages},
		{field: "quirks", want: pb.Quirks},
		{field: "skills", want: pb.Skills},
		{field: "spells", want: pb.Spells},
	} {
		v, err := runScript(0, "entity.points."+tc.field, entityArg)
		c.NoError(err, "field %q", tc.field)
		got, err := fxp.FromString(v)
		c.NoError(err, "field %q result %q", tc.field, v)
		c.Equal(tc.want, got, "field %q", tc.field)
	}
}

// entity.skills and entity.spells leave out disabled items, as entity.traits, a container's children and the find
// functions do.
func TestScriptEntitySkillsAndSpellsSkipDisabled(t *testing.T) {
	c := check.New(t)
	e := NewEntity()
	_, skill, spell, _ := newSwitchableItemSet(e)
	e.Recalculate()
	entityArg := ScriptArg{Name: entityScriptArgName, Value: func(r *goja.Runtime) any { return newScriptEntity(r, e) }}
	for _, field := range []string{"skills", "spells"} {
		v, err := runScript(0, "entity."+field+".length", entityArg)
		c.NoError(err)
		c.Equal("1", v, field)
	}
	skill.SetDisabled(true)
	spell.SetDisabled(true)
	e.Recalculate()
	for _, field := range []string{"skills", "spells"} {
		v, err := runScript(0, "entity."+field+".length", entityArg)
		c.NoError(err)
		c.Equal("0", v, field)
	}
}

// A container's children leave out what a disabled container above it holds, as the find functions do.
func TestScriptEquipmentChildrenSkipDisabledAncestor(t *testing.T) {
	c := check.New(t)
	e := NewEntity()
	outer := NewEquipment(e, nil, true)
	inner := NewEquipment(e, outer, true)
	item := NewEquipment(e, inner, false)
	inner.Children = []*Equipment{item}
	outer.Children = []*Equipment{inner}
	e.CarriedEquipment = append(e.CarriedEquipment, outer)
	e.Recalculate()
	selfArg := ScriptArg{Name: "self", Value: func(r *goja.Runtime) any { return newScriptEquipment(r, inner) }}
	v, err := runScript(0, "self.children.length", selfArg)
	c.NoError(err)
	c.Equal("1", v)
	outer.SetDisabled(true)
	v, err = runScript(0, "self.children.length", selfArg)
	c.NoError(err)
	c.Equal("0", v)
}

// entity.thrustFor and entity.swingFor give the damage the sheet's damage progression assigns to an ST, formatted per
// the sheet's UseModifyingDicePlusAdds setting. With swing at thrust+2, ST 17 swings for 1d+4, which that setting
// turns into 2d; no progression gives thrust a modifier large enough to become a die.
func TestScriptThrustSwingFor(t *testing.T) {
	c := check.New(t)
	for _, tc := range []struct {
		extra  bool
		thrust string
		swing  string
	}{
		{extra: false, thrust: "1d+2", swing: "1d+4"},
		{extra: true, thrust: "1d+2", swing: "2d"},
	} {
		e := NewEntity()
		e.SheetSettings.DamageProgression = progression.SwingEqualsThrustPlus2
		e.SheetSettings.UseModifyingDicePlusAdds = tc.extra
		entityArg := ScriptArg{Name: entityScriptArgName, Value: func(r *goja.Runtime) any { return newScriptEntity(r, e) }}
		v, err := runScript(0, "entity.thrustFor(17)", entityArg)
		c.NoError(err, "extra=%v", tc.extra)
		c.Equal(tc.thrust, v, "thrust, extra=%v", tc.extra)
		v, err = runScript(0, "entity.swingFor(17)", entityArg)
		c.NoError(err, "extra=%v", tc.extra)
		c.Equal(tc.swing, v, "swing, extra=%v", tc.extra)
	}
}

// self.points on a trait script returns the trait's AdjustedPoints(), which already accounts for base points,
// cost-per-level, trait modifiers, and the reduced cost of children within an Alternative Abilities container. See
// GitHub issue #1053 (exposing a trait's total value to scripts).
func TestScriptTraitPoints(t *testing.T) {
	c := check.New(t)
	e := NewEntity()

	simple := NewTrait(e, nil, false)
	simple.BasePoints = fxp.FromInteger(10)

	leveled := NewTrait(e, nil, false)
	leveled.CanLevel = true
	leveled.PointsPerLevel = fxp.FromInteger(5)
	leveled.Levels = fxp.FromInteger(3)

	// The container total is reduced per the Alternative Abilities rules rather than being the simple sum.
	altAbilities := NewTrait(e, nil, true)
	altAbilities.ContainerType = container.AlternativeAbilities
	child1 := NewTrait(e, altAbilities, false)
	child1.BasePoints = fxp.FromInteger(20)
	child2 := NewTrait(e, altAbilities, false)
	child2.BasePoints = fxp.FromInteger(10)
	altAbilities.Children = []*Trait{child1, child2}

	for _, trait := range []*Trait{simple, leveled, altAbilities} {
		want := trait.AdjustedPoints(nil)
		selfArg := ScriptArg{Name: "self", Value: func(r *goja.Runtime) any { return newScriptTrait(r, trait) }}
		v, err := runScript(0, "self.points", selfArg)
		c.NoError(err, "trait %q", trait.NameWithReplacements())
		got, err := fxp.FromString(v)
		c.NoError(err, "trait %q result %q", trait.NameWithReplacements(), v)
		c.Equal(want, got, "trait %q", trait.NameWithReplacements())
	}

	// Sanity checks on the expected values so the test is meaningful even if AdjustedPoints changes.
	c.Equal(fxp.FromInteger(10), simple.AdjustedPoints(nil))
	c.Equal(fxp.FromInteger(15), leveled.AdjustedPoints(nil))
	// 20 (the most expensive) + round(20% of 10) = 20 + 2 = 22.
	c.Equal(fxp.FromInteger(22), altAbilities.AdjustedPoints(nil))
}

// The script skill-lookup bindings match a skill by its optional specialization as well as its required one. See GitHub
// issue #1062, where entity.findSkills, entity.skillLevel and a skill container's find only checked the required one.
func TestScriptSkillOptionalSpecializationMatch(t *testing.T) {
	c := check.New(t)
	e := NewEntity()

	sk := NewSkill(e, nil, false)
	sk.Name = "Guns"
	sk.Specialization = "Pistol"
	sk.OptionalSpecialization = "Glock"
	sk.Points = fxp.One

	group := NewSkill(e, nil, true)
	group.Name = "Group"
	child := NewSkill(e, group, false)
	child.Name = "Longbow"
	child.Specialization = "Musket"
	child.OptionalSpecialization = "Brown Bess"
	child.Points = fxp.One
	group.Children = []*Skill{child}

	e.Skills = []*Skill{sk, group}
	e.Recalculate()

	entityArg := ScriptArg{Name: entityScriptArgName, Value: func(r *goja.Runtime) any { return newScriptEntity(r, e) }}
	for _, tc := range []struct {
		name   string
		script string
		want   string
	}{
		// findSkills matches by required, optional, or (empty) any specialization.
		{name: "findSkills required", script: `entity.findSkills("Guns", "Pistol", "").length`, want: "1"},
		{name: "findSkills optional", script: `entity.findSkills("Guns", "Glock", "").length`, want: "1"},
		{name: "findSkills mismatch", script: `entity.findSkills("Guns", "Revolver", "").length`, want: "0"},
		{name: "findSkills any", script: `entity.findSkills("Guns", "", "").length`, want: "1"},
		// skillLevel resolves a level when matched by either specialization, and 0 when unmatched.
		{name: "skillLevel required", script: `entity.skillLevel("Guns", "Pistol", false) > 0 ? 1 : 0`, want: "1"},
		{name: "skillLevel optional", script: `entity.skillLevel("Guns", "Glock", false) > 0 ? 1 : 0`, want: "1"},
		{name: "skillLevel mismatch", script: `entity.skillLevel("Guns", "Revolver", false)`, want: "0"},
		// A container's find() matches its children by required or optional specialization.
		{name: "container find required", script: `entity.findSkills("Group", "", "")[0].find("Longbow", "Musket", "").length`, want: "1"},
		{name: "container find optional", script: `entity.findSkills("Group", "", "")[0].find("Longbow", "Brown Bess", "").length`, want: "1"},
		{name: "container find mismatch", script: `entity.findSkills("Group", "", "")[0].find("Longbow", "Flintlock", "").length`, want: "0"},
	} {
		v, err := runScript(0, tc.script, entityArg)
		c.NoError(err, "case %q", tc.name)
		c.Equal(tc.want, v, "case %q", tc.name)
	}
}

// Hammers the package-global script state (the compiled-program cache, the entity-less resolve cache and its discard
// path, and the entity-less recursion-depth map) from several goroutines at once, including with object-valued
// results, which can only be turned into strings by running JavaScript. Run under the race detector, it guards against
// reintroducing unsynchronized access to that shared state, and against converting a result after its runtime has been
// handed back to the pool, where another goroutine may already be using it.
func TestScriptResolutionConcurrency(t *testing.T) {
	DiscardGlobalResolveCache()
	defer DiscardGlobalResolveCache()
	const goroutines = 8
	const iterations = 200
	var wg sync.WaitGroup
	wg.Add(goroutines)
	for g := range goroutines {
		go func() {
			defer wg.Done()
			for i := range iterations {
				// A shared script (a cache hit once warmed) exercises concurrent reads of the same key.
				if got := ResolveScript(nil, ScriptSelfProvider{}, "3 + 4"); got != "7" {
					t.Errorf("shared script = %q, want %q", got, "7")
				}
				// A unique script per (goroutine, iteration) exercises concurrent compile + store.
				_ = ResolveScript(nil, ScriptSelfProvider{}, fmt.Sprintf("%d + %d", g, i))
				// A unique object-valued script per (goroutine, iteration) actually runs rather than being served from
				// the resolve cache, so its result is converted on each resolution.
				want := fmt.Sprintf("g%d-%d", g, i)
				script := fmt.Sprintf("({toString: function() { return %q }})", want)
				if got := ResolveScript(nil, ScriptSelfProvider{}, script); got != want {
					t.Errorf("object result = %q, want %q", got, want)
				}
				if i%25 == 0 {
					DiscardGlobalResolveCache()
				}
			}
		}()
	}
	wg.Wait()
}

// The depth limit on entity-less script resolution measures each goroutine's own recursion, not how many goroutines
// happen to be resolving at once. Both halves matter: the deep search content cache runs a worker per CPU through
// entity-less resolution, so on a machine with more CPUs than maximumAllowedResolvingDepth a shared counter would
// refuse resolutions that were not recursing at all and bake the refusal into the cached search text; and the limit
// must still catch a circular reference on every goroutine at the depth it would if that goroutine were alone.
func TestEntitylessScriptDepthIsPerGoroutine(t *testing.T) {
	c := check.New(t)
	DiscardGlobalResolveCache()
	defer DiscardGlobalResolveCache()
	// Every goroutine in the first half parks inside a script until the others arrive, so the script's timer has to
	// cover however long that takes on a loaded runner.
	previous := scriptExecTimeLimitOverride.Load()
	SetScriptExecTimeLimitForTesting(fxp.FromInteger(60))
	defer scriptExecTimeLimitOverride.Store(previous)

	// Breadth: twice the limit's worth of goroutines, all inside an entity-less resolution at the same moment.
	const goroutines = maximumAllowedResolvingDepth * 2
	var barrier sync.WaitGroup
	barrier.Add(goroutines)
	parked := ScriptSelfProvider{
		ID: "parked",
		Provider: func(_ *goja.Runtime) any {
			return func() int {
				barrier.Done()
				barrier.Wait()
				return 1
			}
		},
	}
	results := make([]string, goroutines)
	var wg sync.WaitGroup
	wg.Add(goroutines)
	for i := range goroutines {
		go func() {
			defer wg.Done()
			results[i] = ResolveScript(nil, parked, "self()")
			if results[i] != "1" {
				// A refused resolution never reached the barrier; stand in for it so a regression fails rather than
				// hangs.
				barrier.Done()
			}
		}()
	}
	wg.Wait()
	for i, got := range results {
		c.Equal("1", got, "goroutine %d must not be refused for depth that other goroutines hold", i)
	}

	// Depth: several goroutines each chase a circular reference at once. Each must be allowed exactly
	// maximumAllowedResolvingDepth levels of its own recursion, whatever the others are doing, and then be refused.
	const chasers = 4
	levels := make([]int, chasers)
	final := make([]string, chasers)
	wg.Add(chasers)
	for i := range chasers {
		go func() {
			defer wg.Done()
			var circular ScriptSelfProvider
			circular = ScriptSelfProvider{
				ID: fmt.Sprintf("circular-%d", i),
				Provider: func(_ *goja.Runtime) any {
					return func() string {
						levels[i]++
						return ResolveScript(nil, circular, "self()")
					}
				},
			}
			final[i] = ResolveScript(nil, circular, "self()")
		}()
	}
	wg.Wait()
	for i := range chasers {
		c.Equal("script resolution exceeded maximum depth (possible circular reference)", final[i],
			"chaser %d must be refused once its own recursion exceeds the limit", i)
		c.Equal(maximumAllowedResolvingDepth, levels[i],
			"chaser %d must be allowed exactly the limit's worth of its own levels first", i)
	}

	entitylessResolvingDepthsMutex.Lock()
	remaining := len(entitylessResolvingDepths)
	entitylessResolvingDepthsMutex.Unlock()
	c.Equal(0, remaining, "no depth entry may outlive its goroutine's resolution")
}

// The compiled-program cache cannot grow without bound, yet keeps the programs actually in use. The item editors
// re-resolve the script being typed after every keystroke, so every syntactically valid intermediate text becomes a
// distinct cache key; an unbounded cache would hold a compiled program for each until the process exited. A script that
// keeps being resolved must survive the turnover that discards those transients.
func TestScriptCacheIsBounded(t *testing.T) {
	c := check.New(t)
	discardScriptCache()
	defer discardScriptCache()

	// "hot" stands in for a script a document really does recalculate with; "cold" is resolved once and abandoned, the
	// way a half-typed script in an editor is.
	const hot = "1 + 1"
	const cold = "2 + 2"
	hotProgram, err := compiledProgram(hot)
	c.NoError(err)
	c.NotNil(hotProgram)
	coldProgram, err := compiledProgram(cold)
	c.NoError(err)
	c.NotNil(coldProgram)

	// Push far more distinct scripts through the cache than it is permitted to hold, resolving the hot script alongside
	// each of them and never touching the cold one again.
	const distinct = maximumCachedScriptPrograms * 5
	for i := range distinct {
		_, err = compiledProgram(strconv.Itoa(i) + " + 0")
		c.NoError(err, "iteration %d", i)
		_, err = compiledProgram(hot)
		c.NoError(err, "iteration %d", i)
	}

	scriptCacheMutex.Lock()
	held := len(scriptCache) + len(oldScriptCache)
	scriptCacheMutex.Unlock()
	c.True(held <= 2*maximumCachedScriptPrograms, "the cache holds %d programs after %d distinct scripts; at most %d "+
		"are allowed", held, distinct+2, 2*maximumCachedScriptPrograms)

	// The hot script was never recompiled: the same program instance is still cached for it.
	again, err := compiledProgram(hot)
	c.NoError(err)
	c.True(again == hotProgram, "the repeatedly resolved script must survive in the cache")

	// The cold one was evicted, so resolving it again yields a freshly compiled program rather than the original.
	again, err = compiledProgram(cold)
	c.NoError(err)
	c.False(again == coldProgram, "the abandoned script must have been evicted from the cache")
}

// TestResolveScriptCachedErrorStaysFailed verifies that a script error is still reported as a failure when the result
// comes from the cache, rather than being taken for the script's own result.
func TestResolveScriptCachedErrorStaysFailed(t *testing.T) {
	c := check.New(t)
	entity := NewEntity()
	text := `throw new Error("boom")`
	first, failed := resolveScript(entity, ScriptSelfProvider{}, text)
	c.True(failed, "a thrown error is a failure")
	c.True(entity.scriptCache[scriptResolveKey{text: text}].err, "the failure must be cached")
	second, failed := resolveScript(entity, ScriptSelfProvider{}, text)
	c.True(failed, "a cached error is still a failure")
	c.Equal(first, second)
	c.Equal(first, ResolveScript(entity, ScriptSelfProvider{}, text), "ResolveScript returns the same text")
	result, failed := resolveScript(entity, ScriptSelfProvider{}, "1 + 1")
	c.False(failed, "a result is not a failure")
	c.Equal("2", result)
	_, failed = resolveScript(entity, ScriptSelfProvider{}, "1 + 1")
	c.False(failed, "a cached result is not a failure")
}

// TestResolveScriptSyntaxErrorNamedOnce verifies that a script that won't compile is reported as a SyntaxError once.
func TestResolveScriptSyntaxErrorNamedOnce(t *testing.T) {
	c := check.New(t)
	result, failed := resolveScript(NewEntity(), ScriptSelfProvider{}, "nope(")
	c.True(failed)
	c.True(strings.HasPrefix(result, "SyntaxError: ") && !strings.Contains(result, "SyntaxError: SyntaxError:"), result)
}

// TestResolveTextReportsErrorPositionsInTheWholeText verifies that an error in a script section gives its message as
// the script raised it and its position in the whole text as a text field shows it, where only "\n" ends a line and
// each character is one column, whichever form the section runs in, and that a section starting with a hashbang still
// runs. Checked without an entity, which compiles the sections without running them, a section that won't compile
// gives exactly what running it does, one line per section, and one that compiles gives nothing, whatever running it
// would raise.
func TestResolveTextReportsErrorPositionsInTheWholeText(t *testing.T) {
	c := check.New(t)
	for _, one := range []struct{ text, want, syntax string }{
		{
			text:   "Notes\n\n<script>foo(;</script>",
			want:   "Notes\n\nSyntaxError: Unexpected token ; at 3:13",
			syntax: "SyntaxError: Unexpected token ; at 3:13",
		},
		{
			text:   "<script>1 +\n1</script>\n<script>foo(;</script>",
			want:   "2\nSyntaxError: Unexpected token ; at 3:13",
			syntax: "SyntaxError: Unexpected token ; at 3:13",
		},
		{
			text:   "Costs <script>foo(;</script> points",
			want:   "Costs SyntaxError: Unexpected token ; at 1:19 points",
			syntax: "SyntaxError: Unexpected token ; at 1:19",
		},
		{
			text:   "<script>\"é\"; foo(;</script>",
			want:   "SyntaxError: Unexpected token ; at 1:18",
			syntax: "SyntaxError: Unexpected token ; at 1:18",
		},
		{
			text:   "<script>foo(;</script> and <script>bar)</script>",
			want:   "SyntaxError: Unexpected token ; at 1:13 and SyntaxError: Unexpected token ) at 1:39",
			syntax: "SyntaxError: Unexpected token ; at 1:13\nSyntaxError: Unexpected token ) at 1:39",
		},
		{
			text:   "Notes\n<script>if (x) return 1\nfoo(;</script>",
			want:   "Notes\nSyntaxError: Unexpected token ; at 3:5",
			syntax: "SyntaxError: Unexpected token ; at 3:5",
		},
		{text: "Notes\n<script>throw new Error(\"Error: x\")</script>", want: "Notes\nError: x at 2:15"},
		{text: "Notes\n\n<script>throw 'x <eval>: y'</script>", want: "Notes\n\nx <eval>: y at 3:9"},
		{text: "Notes\n\n<script>eval('foo(;')</script>", want: "Notes\n\nSyntaxError: Unexpected token ; at 3:13"},
		{text: "Notes\n\n<script>new Function('foo(;')</script>", want: "Notes\n\nSyntaxError: Unexpected token ; at 3:9"},
		{
			text: "Notes\n\n<script>throw new Error('x at <eval>:1:5')</script>",
			want: "Notes\n\nError: x at <eval>:1:5 at 3:15",
		},
		{text: "<script>'a\u2028b'\nfoo()</script>", want: "ReferenceError: foo is not defined at 2:4"},
		{text: "<script>'a'\rfoo()</script>", want: "ReferenceError: foo is not defined at 1:15"},
		{text: "<script>if (true) return foo()</script>", want: "ReferenceError: foo is not defined at 1:29"},
		{text: "Notes\n<script>#!x\n1</script>", want: "Notes\n1"},
		{text: "Notes\n\n<script>#!x\nfoo()</script>", want: "Notes\n\nReferenceError: foo is not defined at 4:4"},
		{
			text:   "<script>function total(){ return 1 }\nvar total = total();\ntotal</script>",
			want:   "SyntaxError: Identifier 'total' has already been declared at 2:5",
			syntax: "SyntaxError: Identifier 'total' has already been declared at 2:5",
		},
		{
			text:   "<script>#!x\nasync function f(){} async function f(){} 1</script>",
			want:   "SyntaxError: Identifier 'f' has already been declared at 2:38",
			syntax: "SyntaxError: Identifier 'f' has already been declared at 2:38",
		},
		{
			text:   "<script>--> x\nfoo(;</script>",
			want:   "SyntaxError: Unexpected token ; at 2:5",
			syntax: "SyntaxError: Unexpected token ; at 2:5",
		},
		{text: "<script>new.target</script>", want: "undefined"},
		{text: "<script>function f(){ foo() }\nf()</script>", want: "ReferenceError: foo is not defined at 1:26"},
		{text: "<script>eval('1;\\n2;\\nfoo()')</script>", want: "ReferenceError: foo is not defined at 1:13"},
		{text: "<script>(0, eval)('1;\\n2;\\nfoo()')</script>", want: "ReferenceError: foo is not defined at 1:18"},
		{text: "<script>new Function('foo()')()</script>", want: "ReferenceError: foo is not defined at 1:30"},
	} {
		c.Equal(one.want, ResolveText(NewEntity(), ScriptSelfProvider{}, one.text), one.text)
		c.Equal(one.syntax, textScriptError(nil, ScriptSelfProvider{}, one.text, nil), "syntax check of %q", one.text)
	}
}

// TestScriptFieldErrorsPositionInShownText verifies that the check of a script field, and the text it resolves to,
// give an error's position in the text the field shows, not in the text the substitutions made of it that the scripts
// run in, whether the script is only compiled or is run, and for a modifier's notes, through its owner's replacements
// and links.
func TestScriptFieldErrorsPositionInShownText(t *testing.T) {
	c := check.New(t)
	sword := map[string]string{"w": "Broadsword\nand shield"}
	for _, one := range []struct {
		name  string
		want  string
		check func() string
	}{
		{name: "trait notes, compiled", want: "SyntaxError: Unexpected end of input at 1:16", check: func() string {
			trait := NewTrait(nil, nil, false)
			trait.LocalNotes = "@w@ <script>1 +</script>"
			trait.Replacements = sword
			return trait.LocalNotesScriptError()
		}},
		{name: "trait notes, run", want: "ReferenceError: foo is not defined at 1:16", check: func() string {
			trait := addTraitWithFeatures(NewEntity(), "Gadget")
			trait.LocalNotes = "@w@ <script>foo()</script>"
			trait.Replacements = sword
			return trait.LocalNotesScriptError()
		}},
		{
			name: "trait notes, resolved", want: "Broadsword\nand shield ReferenceError: foo is not defined at 1:16",
			check: func() string {
				trait := addTraitWithFeatures(NewEntity(), "Gadget")
				trait.LocalNotes = "@w@ <script>foo()</script>"
				trait.Replacements = sword
				return trait.ResolveLocalNotes()
			},
		},
		{name: "linked modifier notes", want: "SyntaxError: Unexpected end of input at 1:20", check: func() string {
			trait, mod := linkedTrait()
			mod.LocalNotes = "@focus@ <script>1 +</script>"
			trait.Replacements = map[string]string{"style": "Judo\nKarate"}
			return mod.LocalNotesScriptError()
		}},
		{
			name: "linked modifier notes, resolved", want: "Judo\nKarate SyntaxError: Unexpected end of input at 1:20",
			check: func() string {
				trait, mod := linkedTrait()
				mod.LocalNotes = "@focus@ <script>1 +</script>"
				trait.Replacements = map[string]string{"style": "Judo\nKarate"}
				return mod.ResolveLocalNotes()
			},
		},
		{name: "equipment value", want: "SyntaxError: Unexpected end of input at 1:10", check: func() string {
			eqp := NewEquipment(nil, nil, false)
			eqp.BaseValue = "@n@ + 1 +"
			eqp.Replacements = map[string]string{"n": "10\n"}
			return eqp.BaseValueScriptError()
		}},
	} {
		c.Equal(one.want, one.check(), one.name)
	}
}

// SuppressScriptResolveErrorLogging silences the error logging a failed script resolution would otherwise produce only
// while the supplied function runs, and nests correctly.
func TestSuppressScriptResolveErrorLogging(t *testing.T) {
	c := check.New(t)
	count := countLogs(t, slog.LevelError)

	// The script resolved below produces a non-numeric string, so ResolveToNumber fails to parse it and would log an
	// error.
	resolve := func() {
		count.Store(0)
		DiscardGlobalResolveCache()
		c.Equal(fxp.Int(0), ResolveToNumber(nil, ScriptSelfProvider{}, "'not a number'"))
	}

	// Baseline: without suppression, the failed resolution logs exactly one error.
	resolve()
	c.Equal(int32(1), count.Load(), "an error should be logged when not suppressed")

	// Within SuppressScriptResolveErrorLogging, the identical failure logs nothing.
	count.Store(0)
	DiscardGlobalResolveCache()
	SuppressScriptResolveErrorLogging(func() {
		c.Equal(fxp.Int(0), ResolveToNumber(nil, ScriptSelfProvider{}, "'not a number'"))
	})
	c.Equal(int32(0), count.Load(), "no error should be logged while suppressed")

	// Nested suppression stays suppressed until the outermost scope exits.
	count.Store(0)
	DiscardGlobalResolveCache()
	SuppressScriptResolveErrorLogging(func() {
		SuppressScriptResolveErrorLogging(func() {
			c.Equal(fxp.Int(0), ResolveToNumber(nil, ScriptSelfProvider{}, "'not a number'"))
		})
		// Still within the outer scope, so logging remains suppressed.
		c.Equal(fxp.Int(0), ResolveToNumber(nil, ScriptSelfProvider{}, "'not a number'"))
	})
	c.Equal(int32(0), count.Load(), "no error should be logged within nested suppression")

	// Once suppression returns, logging resumes.
	resolve()
	c.Equal(int32(1), count.Load(), "error logging should resume after suppression returns")
}

// Converting what a script hands back to text, its result or a value it throws, can run the script's own code: an
// object's toString, or a getter for an error's name or message. That happens while the runtime is still checked out
// and the timeout still armed, so code that never returns is cut short and reported as a timeout, and a value whose
// conversion throws is reported as such, rather than hanging or crashing the caller.
func TestScriptValueConversionIsGuarded(t *testing.T) {
	c := check.New(t)
	prev := scriptExecTimeLimitOverride.Load()
	SetScriptExecTimeLimitForTesting(fxp.Tenth)
	defer scriptExecTimeLimitOverride.Store(prev)
	DiscardGlobalResolveCache()
	defer DiscardGlobalResolveCache()
	const timedOut = "script execution timed out (limited to 0.1 seconds)"
	for _, one := range []struct{ script, want string }{
		{script: "({toString: function() { return 'converted' }})", want: "converted"},
		{script: "({toString: function() { for (;;); }})", want: timedOut},
		{script: "throw {toString() { for (;;); }}", want: timedOut},
		{script: "throw {get name() { for (;;); }, message: 'x'}", want: timedOut},
		{script: "throw Object.create(null)", want: "script threw a value that cannot be shown as text at 1:1"},
		{script: "throw {toString() { throw 1 }}", want: "script threw a value that cannot be shown as text at 1:1"},
		{
			script: "({toString() { throw Object.create(null) }})",
			want:   "script threw a value that cannot be shown as text at 1:16",
		},
	} {
		done := make(chan string, 1)
		go func() {
			defer func() {
				if r := recover(); r != nil {
					done <- fmt.Sprintf("panic: %T", r)
				}
			}()
			done <- ResolveScript(nil, ScriptSelfProvider{}, one.script)
		}()
		select {
		case result := <-done:
			c.Equal(one.want, result, one.script)
		case <-time.After(30 * time.Second):
			t.Errorf("%s: converting the script's value was not interrupted by the timeout", one.script)
		}
	}
}

// TestScriptStoppedForPrereqsLeavesSheetResult verifies that a script stopped before it could answer while run as the
// prerequisites of an item carrying a grant see the sheet, without what the grant put there, does not stand in for the
// result the rest of the sheet gets from it.
func TestScriptStoppedForPrereqsLeavesSheetResult(t *testing.T) {
	c := check.New(t)
	e := NewEntity()
	e.SheetSettings.Attributes.Set["will"].Base = `$st < 12 ? (() => { for (;;); })() : 10`
	strong := newGrantLeveledTrait("Strong", fxp.One)
	bonus := NewAttributeBonus(StrengthID)
	bonus.Amount = fxp.Five
	strong.Features = Features{bonus}
	training := addTraitWithFeatures(e, "Training", newTraitGrant(strong, fxp.One, grantmerge.Ignore))
	training.Prereq = newPrereqListForTrait("Ready", true)
	training.Prereq.All = false
	addTraitWithFeatures(e, "Ready")
	e.Recalculate()
	c.Equal(fxp.Ten, e.ResolveAttributeCurrent("will"), "ST is 15 with the grant, so Will's base is 10")

	// The prerequisites see ST without the grant's bonus, so reading Will for them stops the script. The time limit is
	// lowered for that alone, the only script it runs, since a legitimate script has run out of so short a limit on a
	// slow runner.
	will := NewAttributePrereq(e)
	will.Parent = training.Prereq
	will.Which = "will"
	will.QualifierCriteria.Qualifier = fxp.Five
	training.Prereq.Prereqs = append(training.Prereq.Prereqs, will)
	func() {
		prev := scriptExecTimeLimitOverride.Load()
		SetScriptExecTimeLimitForTesting(fxp.FromStringForced("0.01"))
		defer scriptExecTimeLimitOverride.Store(prev)
		stopped := abandonedScripts(e)
		SuppressScriptResolveErrorLogging(func() { training.Prereq.Evaluate(e, training, nil) })
		c.True(abandonedScripts(e) > stopped, "the script is stopped as the prerequisites see the sheet")
	}()
	c.Equal(fxp.Ten, e.ResolveAttributeCurrent("will"), "but the sheet still gets Will's base from it")
}

// TestResolveApartKeepsResultsApart verifies that the scripts of a copy of an item holding other data, which shares the
// item's ID and so the keys of its results, resolve inside ResolveApart to what the copy's data gives, whether the item
// has a result recorded or not, and leave the item's results as its own data gives them, with an entity and without
// one.
func TestResolveApartKeepsResultsApart(t *testing.T) {
	for _, one := range []struct {
		name   string
		entity *Entity
	}{{name: "with an entity", entity: NewEntity()}, {name: "without one"}} {
		t.Run(one.name, func(t *testing.T) {
			c := check.New(t)
			discard := func() {
				if one.entity != nil {
					one.entity.DiscardCaches()
				} else {
					DiscardGlobalResolveCache()
				}
			}
			discard()
			defer discard()
			trait := NewTrait(one.entity, nil, false)
			trait.LocalNotes = "<script>self.tags.join('+')</script>"
			trait.Tags = []string{"a"}
			edited := trait.Clone(LibraryFile{}, trait.DataOwner(), nil, Copy)
			edited.Tags = []string{"a", "b"}
			c.Equal("a", trait.Notes(), "precondition: the item's result is recorded")
			c.Equal("a+b", ResolveApart(one.entity, edited.Notes), "the copy's result, not the one recorded for the item")
			c.Equal("a", trait.Notes(), "the item's result is left in place")
			discard()
			c.Equal("a+b", ResolveApart(one.entity, edited.Notes), "the copy's result, with none recorded")
			c.Equal("a", trait.Notes(), "the copy's result doesn't stand in for the item's")
		})
	}
}

// TestResolveApartIsPerGoroutine verifies that the results ResolveApart keeps apart without an entity are those of the
// calling goroutine alone: another goroutine resolving the item's script meanwhile gets the item's result.
func TestResolveApartIsPerGoroutine(t *testing.T) {
	c := check.New(t)
	DiscardGlobalResolveCache()
	defer DiscardGlobalResolveCache()
	trait := NewTrait(nil, nil, false)
	trait.LocalNotes = "<script>self.tags.join('+')</script>"
	trait.Tags = []string{"a"}
	edited := trait.Clone(LibraryFile{}, nil, nil, Copy)
	edited.Tags = []string{"a", "b"}
	var elsewhere string
	c.Equal("a+b", ResolveApart(nil, func() string {
		result := edited.Notes()
		done := make(chan struct{})
		go func() {
			elsewhere = trait.Notes()
			close(done)
		}()
		<-done
		return result
	}), "precondition: the copy's result")
	c.Equal("a", elsewhere, "another goroutine gets the item's result")
}

// TestResolveApartFindsAbandonedResults verifies that a script stopped before it could produce a result outside of
// ResolveApart is not run again inside it, with an entity and without one: the result found inside gives the time
// limit the script was stopped at outside.
func TestResolveApartFindsAbandonedResults(t *testing.T) {
	prev := scriptExecTimeLimitOverride.Load()
	defer scriptExecTimeLimitOverride.Store(prev)
	const script = "(function() { for (;;); })()"
	for _, one := range []struct {
		name   string
		entity *Entity
	}{{name: "with an entity", entity: NewEntity()}, {name: "without one"}} {
		t.Run(one.name, func(t *testing.T) {
			c := check.New(t)
			DiscardGlobalResolveCache()
			defer DiscardGlobalResolveCache()
			resolve := func() string { return ResolveScript(one.entity, ScriptSelfProvider{}, script) }
			SetScriptExecTimeLimitForTesting(fxp.FromStringForced("0.01"))
			stopped := "script execution timed out (limited to 0.01 seconds)"
			c.Equal(stopped, resolve(), "precondition: the script is stopped")
			SetScriptExecTimeLimitForTesting(fxp.FromStringForced("0.02"))
			c.Equal(stopped, ResolveApart(one.entity, resolve), "the stopped script is not run again")
		})
	}
}

// The per-script execution time limit the tests run with is the override SetScriptExecTimeLimitForTesting installs
// rather than the one in the general settings. The override exists so CI can run with a limit beyond what users may
// configure, so it has to be honored as given -- outside the permitted range and untouched by settings validation --
// has to be what actually cuts a script short, and has to fall away when cleared.
func TestScriptExecTimeLimitOverride(t *testing.T) {
	c := check.New(t)
	prev := scriptExecTimeLimitOverride.Load()
	defer scriptExecTimeLimitOverride.Store(prev)
	DiscardGlobalResolveCache()
	defer DiscardGlobalResolveCache()

	settings := GlobalSettings().General
	SetScriptExecTimeLimitForTesting(0)
	c.Equal(settings.PermittedPerScriptExecTime, scriptExecTimeLimit(), "without an override, the settings limit applies")

	beyondMax := PermittedScriptExecTimeMax + fxp.One
	SetScriptExecTimeLimitForTesting(beyondMax)
	c.Equal(beyondMax, scriptExecTimeLimit(), "the override is honored beyond the permitted range")
	settings.EnsureValidity()
	c.Equal(beyondMax, scriptExecTimeLimit(), "settings validation leaves the override alone")

	SetScriptExecTimeLimitForTesting(fxp.FromStringForced("0.01"))
	c.Equal("script execution timed out (limited to 0.01 seconds)",
		ResolveScript(nil, ScriptSelfProvider{}, "(function() { for (;;); })()"),
		"the override is the limit a runaway script is cut short at")
}

// A script cannot alter the shared state of a pooled runtime for the scripts that follow it. Strict mode alone does not
// provide this: it only rejects assignment to undeclared names, so adding globals through globalThis, replacing the
// predefined bindings, and mutating the built-ins all have to be prevented or undone explicitly.
func TestScriptGlobalPollutionDoesNotLeak(t *testing.T) {
	c := check.New(t)
	for _, tc := range []struct {
		name    string
		script  string
		rejects bool   // whether the script itself is expected to fail
		probe   string // evaluated afterwards; must yield want, proving nothing leaked
		want    string
	}{
		{
			name:  "added global",
			probe: "typeof gcsLeakedGlobal",
			want:  "undefined",
			// A plain assignment would be rejected by strict mode, but going through globalThis is allowed.
			script: "globalThis.gcsLeakedGlobal = 1; 'ok'",
		},
		{
			name:   "added non-configurable global",
			script: "Object.defineProperty(globalThis, 'gcsPinnedGlobal', {value: 1}); 'ok'",
			probe:  "typeof gcsPinnedGlobal",
			want:   "undefined",
		},
		{
			name:   "added symbol-keyed global",
			script: "globalThis[Symbol.for('gcsLeakedSymbol')] = 1; 'ok'",
			probe:  "typeof globalThis[Symbol.for('gcsLeakedSymbol')]",
			want:   "undefined",
		},
		{
			// Object.defineProperty leaves the property non-enumerable unless told otherwise, and goja's
			// Object.Symbols() reports only the enumerable symbols, so this is the shape of symbol global that a
			// cleanup written in terms of it cannot see at all.
			name:   "added hidden symbol-keyed global",
			script: "Object.defineProperty(globalThis, Symbol.for('gcsHiddenSymbol'), {value: 1, configurable: true}); 'ok'",
			probe:  "typeof globalThis[Symbol.for('gcsHiddenSymbol')]",
			want:   "undefined",
		},
		{
			// The same, but refusing to be deleted, so the runtime has to be discarded rather than cleaned.
			name:   "added hidden non-configurable symbol-keyed global",
			script: "Object.defineProperty(globalThis, Symbol.for('gcsPinnedSymbol'), {value: 1}); 'ok'",
			probe:  "typeof globalThis[Symbol.for('gcsPinnedSymbol')]",
			want:   "undefined",
		},
		{
			name:    "replaced predefined global",
			script:  "dice = null; 'ok'",
			rejects: true,
			probe:   "typeof dice",
			want:    "object",
		},
		{
			// Freezing the Math object doesn't protect the global binding that names it, which goja creates as a
			// writable property of the global object. Note that `typeof` is useless as a probe here, since `typeof
			// null` is also "object".
			name:    "replaced built-in global",
			script:  "Math = null; 'ok'",
			rejects: true,
			probe:   "String(Math.exp2(3))",
			want:    "8",
		},
		{
			name:    "replaced built-in global through globalThis",
			script:  "globalThis.JSON = 42; 'ok'",
			rejects: true,
			probe:   "typeof JSON.stringify",
			want:    "function",
		},
		{
			name:    "redefined built-in global",
			script:  "Object.defineProperty(globalThis, 'Date', {value: 42}); 'ok'",
			rejects: true,
			probe:   "typeof Date.now",
			want:    "function",
		},
		{
			name:    "deleted built-in global",
			script:  "delete globalThis.JSON; 'ok'",
			rejects: true,
			probe:   "typeof JSON",
			want:    "object",
		},
		{
			name:    "deleted predefined global",
			script:  "delete globalThis.measure; 'ok'",
			rejects: true,
			probe:   "typeof measure",
			want:    "object",
		},
		{
			name:    "replaced built-in member",
			script:  "Math.exp2 = null; 'ok'",
			rejects: true,
			probe:   "Math.exp2(3)",
			want:    "8",
		},
		{
			name:    "replaced built-in prototype member",
			script:  "Object.prototype.toString = null; 'ok'",
			rejects: true,
			probe:   "({}).toString()",
			want:    "[object Object]",
		},
		{
			name:    "added built-in prototype member",
			script:  "Array.prototype.gcsLeakedMember = 1; 'ok'",
			rejects: true,
			probe:   "typeof [].gcsLeakedMember",
			want:    "undefined",
		},
	} {
		_, err := runScript(0, tc.script)
		if tc.rejects {
			c.HasError(err, "case %q should have been rejected", tc.name)
		} else {
			c.NoError(err, "case %q", tc.name)
		}
		// Probe repeatedly: a runtime that was polluted rather than restored or discarded is likely, but not certain,
		// to be the one handed out for the very next run.
		for range 3 {
			v, probeErr := runScript(0, tc.probe)
			c.NoError(probeErr, "case %q probe", tc.name)
			c.Equal(tc.want, v, "case %q probe", tc.name)
		}
	}

	// The arguments a run is given are bound as globals too, and must likewise be gone by the time a script that was
	// given none is run.
	entityArg := ScriptArg{Name: entityScriptArgName, Value: func(r *goja.Runtime) any { return newScriptEntity(r, nil) }}
	v, err := runScript(0, "typeof "+entityScriptArgName, entityArg)
	c.NoError(err)
	c.Equal("object", v)
	for range 3 {
		v, err = runScript(0, "typeof "+entityScriptArgName)
		c.NoError(err)
		c.Equal("undefined", v)
	}
}

// The bindings naming the built-ins are locked down, not merely the objects they name. goja creates Math, JSON, Date
// and the rest as writable, configurable properties of the global object, so freezing the objects alone left the
// bindings open to being replaced or deleted outright.
func TestScriptBaselineGlobalsArePinned(t *testing.T) {
	c := check.New(t)
	vm := newScriptVM()
	c.True(len(vm.baselineNames) > 0, "the baseline should not be empty")
	for name := range vm.baselineNames {
		v, err := vm.runtime.RunString(
			"(function() { var d = Object.getOwnPropertyDescriptor(globalThis, " + strconv.Quote(name) +
				"); return ('value' in d ? d.writable : false) || d.configurable; })()",
		)
		c.NoError(err, "global %q", name)
		c.False(v.ToBoolean(), "global %q must be neither writable nor configurable", name)
	}
}

// The recorded baseline covers the symbol globals that are not enumerable, which is how the standard Symbol.toStringTag
// binding is defined. goja's Object.Symbols() reports only the enumerable symbols, so a baseline built from it comes up
// empty here, and the cleanup consulting it would take Symbol.toStringTag for something the script added and delete it.
func TestScriptBaselineIncludesHiddenSymbolGlobals(t *testing.T) {
	c := check.New(t)
	vm := newScriptVM()
	symbols, err := vm.symbolGlobals()
	c.NoError(err)
	c.Equal(len(symbols), len(vm.baselineSymbols), "every symbol global is part of the baseline")
	c.True(len(vm.baselineSymbols) > 0, "the baseline should hold the non-enumerable Symbol.toStringTag")
	v, err := vm.runtime.RunString("Object.getOwnPropertySymbols(globalThis).length === 0")
	c.NoError(err)
	c.False(v.ToBoolean(), "the runtime really does have a symbol global to account for")

	// The binding must still be there for scripts run after one that had its globals restored.
	_, err = runScript(0, "globalThis.gcsSomeGlobal = 1; 'ok'")
	c.NoError(err)
	for range 3 {
		var s string
		s, err = runScript(0, "String(globalThis[Symbol.toStringTag])")
		c.NoError(err)
		c.Equal("global", s)
	}
}

// restoreGlobals reports a runtime whose baseline globals were replaced or deleted as unrestorable, so the caller
// discards it instead of returning it to the pool. Removing what a script added says nothing about what it destroyed,
// and a runtime whose JSON is missing or whose Math is no longer the built-in would break every later script.
//
// The pinning applied by freezeBuiltInsProgram means a real script can no longer inflict this damage, so the runtimes
// used here are built without it; otherwise the runtime would reject the attempt first and leave this detection
// untested.
func TestScriptRestoreGlobalsDetectsBaselineDamage(t *testing.T) {
	c := check.New(t)

	// restoreGlobals logs a warning for each problem it finds; counting only the errors silences those.
	countLogs(t, slog.LevelError)

	for _, tc := range []struct {
		name   string
		script string
	}{
		{name: "deleted global", script: "delete globalThis.JSON"},
		{name: "replaced global", script: "Math = null"},
		{name: "replaced global through globalThis", script: "globalThis.Date = 42"},
		{name: "redefined global", script: "Object.defineProperty(globalThis, 'Array', {value: 42})"},
		{name: "deleted symbol global", script: "delete globalThis[Symbol.toStringTag]"},
	} {
		s := newUnpinnedScriptVM()
		_, err := s.runtime.RunString(tc.script)
		c.NoError(err, "case %q", tc.name)
		c.False(s.restoreGlobals(), "case %q must be reported as unrestorable", tc.name)
	}

	// An untouched runtime is restorable, and so is one that a script merely added a global to, which is removed.
	s := newUnpinnedScriptVM()
	c.True(s.restoreGlobals(), "an untouched runtime must be restorable")
	_, err := s.runtime.RunString("globalThis.gcsAddedGlobal = 1")
	c.NoError(err)
	c.True(s.restoreGlobals(), "a runtime that only gained a global must be restorable")
	v, err := s.runtime.RunString("typeof gcsAddedGlobal")
	c.NoError(err)
	c.Equal("undefined", v.String())
}

// newUnpinnedScriptVM builds a scriptVM the way newScriptVM records its baseline, but over a bare runtime that has not
// had freezeBuiltInsProgram applied to it, so that a script can still damage that baseline.
func newUnpinnedScriptVM() *scriptVM {
	vm := goja.New()
	globals := vm.GlobalObject()
	listSymbols, ok := goja.AssertFunction(globals.Get("Object").ToObject(vm).Get("getOwnPropertySymbols"))
	if !ok {
		panic("failed to obtain Object.getOwnPropertySymbols")
	}
	s := &scriptVM{
		runtime:         vm,
		listSymbols:     listSymbols,
		baselineNames:   make(map[string]goja.Value),
		baselineSymbols: make(map[*goja.Symbol]bool),
	}
	for _, name := range globals.GetOwnPropertyNames() {
		s.baselineNames[name] = globals.Get(name)
	}
	symbols, err := s.symbolGlobals()
	if err != nil {
		panic(err)
	}
	for _, sym := range symbols {
		s.baselineSymbols[sym] = true
	}
	return s
}

// A script's timeout cannot interrupt a later, unrelated script. Stopping the timer is not enough on its own, because
// time.Timer.Stop does not wait for a timeout that has already begun firing; that timeout would otherwise land on the
// runtime after the next script had picked it up. The window is microseconds wide in practice, so it is reproduced here
// by invoking the timeout's interrupt directly, exactly as a timer goroutine that had already started would.
func TestScriptTimeoutDoesNotAffectNextRun(t *testing.T) {
	c := check.New(t)
	vm := goja.New()

	// An hour, so only the explicit calls below can fire the timeout.
	timeout := newScriptTimeout(vm, time.Hour)
	timeout.release()
	timeout.interrupt() // The timer goroutine, already running when release stopped it, fires late.
	v, err := vm.RunString("1 + 1")
	c.NoError(err, "a released timeout must not interrupt the runtime")
	c.Equal(int64(2), v.ToInteger())

	// A timeout that fires while its own run is still in progress does interrupt, and releasing it afterwards leaves
	// the runtime usable again rather than carrying the interrupt into the next run.
	timeout = newScriptTimeout(vm, time.Hour)
	timeout.interrupt()
	_, err = vm.RunString("1 + 1")
	c.HasError(err, "a timeout that fires during its own run must interrupt the runtime")
	var interruptedErr *goja.InterruptedError
	c.True(errors.As(err, &interruptedErr), "expected an interrupt, got %v", err)
	timeout.release()
	v, err = vm.RunString("1 + 1")
	c.NoError(err, "releasing a timeout must clear the interrupt it delivered")
	c.Equal(int64(2), v.ToInteger())

	// End to end: a script that really does time out must not poison the run that follows it.
	_, err = runScript(10*time.Millisecond, "(function() { for (;;); })()")
	c.HasError(err, "the script should have timed out")
	result, err := runScript(0, "1 + 1")
	c.NoError(err)
	c.Equal("2", result)
}

// Pins down the contract runScript implements: the text is evaluated as an expression or sequence of statements whose
// value is that of its last expression, or, when it uses a top-level return, as a function body whose value is what it
// returns. Either way, declarations within it do not escape into the runtime.
func TestScriptEvalSemantics(t *testing.T) {
	c := check.New(t)

	v, err := runScript(0, "6 * 7")
	c.NoError(err)
	c.Equal("42", v)

	v, err = runScript(0, "var gcsScoped = 6; gcsScoped * 7")
	c.NoError(err)
	c.Equal("42", v)

	// The declaration above must not have become a global.
	v, err = runScript(0, "typeof gcsScoped")
	c.NoError(err)
	c.Equal("undefined", v)

	v, err = runScript(0, "return 6 * 7;")
	c.NoError(err)
	c.Equal("42", v)

	v, err = runScript(0, "var gcsReturned = 6;\nreturn gcsReturned * 7;")
	c.NoError(err)
	c.Equal("42", v)

	v, err = runScript(0, "typeof gcsReturned")
	c.NoError(err)
	c.Equal("undefined", v)

	// A hashbang may start a text with a top-level return, as it may any other.
	v, err = runScript(0, "#!x\nreturn 6 * 7")
	c.NoError(err)
	c.Equal("42", v)

	// A return inside a nested function leaves the text a script, whose value is still that of its last expression.
	v, err = runScript(0, "function gcsSix() { return 6 }\ngcsSix() * 7")
	c.NoError(err)
	c.Equal("42", v)

	// A function body has no completion value, so running off its end yields undefined rather than the last expression.
	v, err = runScript(0, "if (false) return 1; 2")
	c.NoError(err)
	c.Equal("undefined", v)

	// Strict mode applies to a function body as it does to a script.
	_, err = runScript(0, "gcsUndeclared = 1; return gcsUndeclared")
	c.HasError(err)
	c.Contains(err.Error(), "gcsUndeclared is not defined")

	// Another syntax error in a text with a top-level return is reported rather than the return, at its position in the
	// text.
	_, err = runScript(0, "return 1;\nfoo(;")
	c.HasError(err)
	c.Equal("SyntaxError: Unexpected token ; at 2:5", err.Error())
}

// Covers the shared resolution path: text the parser accepts is returned as it stands, anything else is run as a script
// and its result parsed, and empty text or an unparseable result yields zero. The checks of the same text report
// nothing for text that needs no script, which is never compiled; without an entity, only a script that won't compile;
// and with one, a result that can't be parsed or what stopped the script.
func TestResolveToNumberAndWeight(t *testing.T) {
	c := check.New(t)
	e := NewEntity()
	for _, one := range []struct {
		text   string
		entity *Entity
		number string
		weight string
	}{
		{text: " 3 lb ", number: "SyntaxError: Unexpected identifier at 1:4"},
		{text: "  "},
		{text: "'many'"},
		{
			text: "'many'", entity: e, number: `The script's result, "many", is not a number`,
			weight: `The script's result, "many", is not a weight`,
		},
		{text: "1 + 2", entity: e},
		{text: `throw new Error("boom")`, entity: e, number: "Error: boom at 1:7", weight: "Error: boom at 1:7"},
	} {
		c.Equal(one.number, NumberScriptError(one.entity, ScriptSelfProvider{}, one.text), "number check of %q",
			one.text)
		c.Equal(one.weight, weightScriptError(one.entity, ScriptSelfProvider{}, one.text, fxp.Pound, nil),
			"weight check of %q", one.text)
	}
	SuppressScriptResolveErrorLogging(func() {
		c.Equal(fxp.FromInteger(42), ResolveToNumber(nil, ScriptSelfProvider{}, " 42 "), "a plain number")
		c.Equal(fxp.FromInteger(42), ResolveToNumber(nil, ScriptSelfProvider{}, "6 * 7"), "a script result")
		c.Equal(fxp.Int(0), ResolveToNumber(nil, ScriptSelfProvider{}, "  "), "empty text")
		c.Equal(fxp.Int(0), ResolveToNumber(nil, ScriptSelfProvider{}, "'not a number'"), "an unparseable result")

		threeLb, err := fxp.WeightFromString("3 lb", fxp.Pound)
		c.NoError(err)
		c.Equal(threeLb, ResolveToWeight(nil, ScriptSelfProvider{}, " 3 lb ", fxp.Pound), "a plain weight")
		c.Equal(threeLb, ResolveToWeight(nil, ScriptSelfProvider{}, "1 + 2", fxp.Pound), "a script result")
		c.Equal(fxp.Weight(0), ResolveToWeight(nil, ScriptSelfProvider{}, "", fxp.Pound), "empty text")
		c.Equal(fxp.Weight(0), ResolveToWeight(nil, ScriptSelfProvider{}, "'not a weight'", fxp.Pound),
			"an unparseable result")
	})
}

// An attribute's maximum, current value and valueOf all resolve through the entity, and an attribute with no entity
// reports undefined for each.
func TestScriptAttributeMaximumAndCurrent(t *testing.T) {
	c := check.New(t)
	e := NewEntity()
	hp := e.Attributes.Find("hp")
	c.NotNil(hp)
	hp.Damage = fxp.Three
	e.Recalculate()

	c.Equal(hp.Maximum().String(), ResolveScript(e, ScriptSelfProvider{}, `entity.attribute("hp").maximum`))
	c.Equal(hp.Current().String(), ResolveScript(e, ScriptSelfProvider{}, `entity.attribute("hp").current`))
	c.Equal(hp.Maximum().String(), ResolveScript(e, ScriptSelfProvider{}, `entity.attribute("hp") + 0`),
		"valueOf reports the maximum")
	c.Equal("true", ResolveScript(e, ScriptSelfProvider{},
		`entity.attribute("hp").maximum - entity.attribute("hp").current === 3`))

	// An attribute that isn't a pool has a current value of its own once a threshold alters it.
	tired := poolThreshold(e, FatiguePointsID, "Tired")
	tired.Features = append(tired.Features, newMultiplier(DexterityID, fxp.Half))
	e.Attributes.Set[FatiguePointsID].Damage = fxp.Seven
	e.Recalculate()
	c.Equal("10", ResolveScript(e, ScriptSelfProvider{}, `$dx + 0`), "valueOf reports the maximum")
	c.Equal("10", ResolveScript(e, ScriptSelfProvider{}, `$dx.maximum`))
	c.Equal("5", ResolveScript(e, ScriptSelfProvider{}, `$dx.current`), "current carries the threshold's multiplier")

	orphan := deferredNewScriptAttribute(&Attribute{AttrID: "hp"})
	c.Equal("undefined", ResolveScript(nil, orphan, "typeof self.maximum"))
	c.Equal("undefined", ResolveScript(nil, orphan, "typeof self.current"))
	c.Equal("undefined", ResolveScript(nil, orphan, "typeof self.valueOf()"))
}

// TestScriptSeparatorsAreNotAttributes verifies that a script has no $ binding for a separator in the attribute list,
// which only lays out the sheet, and finds one neither among entity.attributes nor by its ID with entity.attribute.
func TestScriptSeparatorsAreNotAttributes(t *testing.T) {
	c := check.New(t)
	e := NewEntity()
	e.SheetSettings.Attributes.Set["sep"] = &AttributeDef{DefID: "sep", Type: attribute.PrimarySeparator}
	e.Attributes.Set["sep"] = NewAttribute(e, "sep", 0)
	e.Recalculate()
	c.Equal("undefined", ResolveScript(e, ScriptSelfProvider{}, "typeof $sep"))
	c.Equal("object", ResolveScript(e, ScriptSelfProvider{}, "typeof $st"))
	c.Equal("false", ResolveScript(e, ScriptSelfProvider{}, `entity.attributes.some(a => a.id === "sep")`))
	c.Equal("true", ResolveScript(e, ScriptSelfProvider{}, `entity.attributes.some(a => a.id === "st")`))
	c.Equal("undefined", ResolveScript(e, ScriptSelfProvider{}, `typeof entity.attribute("sep")`))
}

// findActiveModifier on both traits and equipment ignores the case of and surrounding whitespace in the name, as the
// entity's own name lookups do, answers null for a modifier that is not present, and activeModifiers omits disabled
// modifiers. The weapons of a trait or piece of equipment include those of its enabled modifiers, and a modifier lists
// its own.
func TestScriptFindActiveModifier(t *testing.T) {
	c := check.New(t)
	e := NewEntity()
	weaponWith := func(usage string) []*Weapon {
		w := NewWeapon(nil, true)
		w.Usage = usage
		return []*Weapon{w}
	}

	trait := NewTrait(e, nil, false)
	trait.Name = "Trait"
	traitMod := NewTraitModifier(e, nil, false)
	traitMod.Name = "Trait Mod"
	traitMod.Weapons = weaponWith("Swipe")
	disabledTraitMod := NewTraitModifier(e, nil, false)
	disabledTraitMod.Name = "Off"
	disabledTraitMod.Weapons = weaponWith("Bash")
	disabledTraitMod.SetDisabled(true)
	trait.Modifiers = []*TraitModifier{traitMod, disabledTraitMod}
	e.Traits = []*Trait{trait}

	item := NewEquipment(e, nil, false)
	item.Name = "Gear"
	itemMod := NewEquipmentModifier(e, nil, false)
	itemMod.Name = "Gear Mod"
	itemMod.Weapons = weaponWith("Swipe")
	disabledItemMod := NewEquipmentModifier(e, nil, false)
	disabledItemMod.Name = "Off"
	disabledItemMod.Weapons = weaponWith("Bash")
	disabledItemMod.SetDisabled(true)
	item.Modifiers = []*EquipmentModifier{itemMod, disabledItemMod}
	e.CarriedEquipment = []*Equipment{item}
	e.Recalculate()

	resolve := func(expr string) string { return ResolveScript(e, ScriptSelfProvider{}, expr) }
	const scriptTrait = `entity.findTraits("Trait", "")[0]`
	const scriptItem = `entity.findEquipment("Gear", "")[0]`
	c.Equal(string(traitMod.TID), resolve(scriptTrait+`.findActiveModifier(" trait MOD ").id`))
	c.Equal(string(itemMod.TID), resolve(scriptItem+`.findActiveModifier(" gear MOD ").id`))
	c.Equal("null", resolve(scriptTrait+`.findActiveModifier("Off")`))
	c.Equal("null", resolve(scriptItem+`.findActiveModifier("Off")`))
	c.Equal("null", resolve(scriptTrait+`.findActiveModifier("Missing")`))
	c.Equal("Trait Mod", resolve(scriptTrait+`.activeModifiers.map(m => m.name).join()`))
	c.Equal("Gear Mod", resolve(scriptItem+`.activeModifiers.map(m => m.name).join()`))
	c.Equal("Swipe", resolve(scriptTrait+`.weapons.map(w => w.usage).join()`),
		"a trait's weapons include those of its enabled modifiers, not those of its disabled ones")
	c.Equal("Swipe", resolve(scriptItem+`.weapons.map(w => w.usage).join()`), "and so do a piece of equipment's")
	c.Equal("Swipe", resolve(scriptTrait+`.findActiveModifier("Trait Mod").weapons[0].usage`),
		"a trait modifier lists its own weapons")
	c.Equal("Swipe", resolve(scriptItem+`.findActiveModifier("Gear Mod").weapons[0].usage`),
		"as does an equipment modifier")
}

// TestScriptExecTimeLimitSyncIsConcurrencySafe verifies that scriptExecTimeLimit can be called from a background
// goroutine while the UI thread rewrites the general settings and republishes the limit, the pattern the deep search
// content cache produces. The reader must observe only published values, never the struct field being written.
func TestScriptExecTimeLimitSyncIsConcurrencySafe(t *testing.T) {
	c := check.New(t)
	prevOverride := scriptExecTimeLimitOverride.Load()
	scriptExecTimeLimitOverride.Store(0)
	defer scriptExecTimeLimitOverride.Store(prevOverride)
	general := GlobalSettings().General
	prevLimit := general.PermittedPerScriptExecTime
	defer func() {
		general.PermittedPerScriptExecTime = prevLimit
		SyncScriptExecTimeLimit()
	}()

	// The published values all lie within the permitted range, so the settings dialog's validation would leave each of
	// them alone rather than collapsing it to the default, and none is the default, so a sync that published nothing
	// could not pass by coincidence.
	published := []fxp.Int{
		PermittedScriptExecTimeMin,
		fxp.FromStringForced("0.1"),
		fxp.FromStringForced("0.2"),
		fxp.FromStringForced("0.3"),
		PermittedScriptExecTimeMax,
	}
	for _, limit := range published {
		c.Equal(limit, fxp.ResetIfOutOfRange(limit, PermittedScriptExecTimeMin, PermittedScriptExecTimeMax,
			PermittedScriptExecTimeDef), "%v must be a value the user could configure", limit)
		c.NotEqual(PermittedScriptExecTimeDef, limit, "%v must not be the default", limit)
	}
	general.PermittedPerScriptExecTime = published[0]
	SyncScriptExecTimeLimit()
	c.Equal(published[0], scriptExecTimeLimit(), "the sync must publish the value it was given")

	// The reader records what it sees rather than asserting as it goes: the checker's assertions lock the test's
	// mutex, which would establish an ordering between the two goroutines that could hide a race from the detector.
	var strays []fxp.Int
	var wg sync.WaitGroup
	start := make(chan struct{})
	wg.Go(func() {
		<-start
		for range 200 {
			if limit := scriptExecTimeLimit(); !slices.Contains(published, limit) {
				strays = append(strays, limit)
			}
		}
	})
	const writes = 200
	wg.Go(func() {
		<-start
		for i := range writes {
			general.PermittedPerScriptExecTime = published[i%len(published)]
			SyncScriptExecTimeLimit()
		}
	})
	close(start)
	wg.Wait()
	c.Equal(0, len(strays), "the reader must see only published limits, but saw %v", strays[:min(len(strays), 5)])
	c.Equal(published[(writes-1)%len(published)], scriptExecTimeLimit(),
		"the last limit published must be the one in effect")
}

// A value that fails to resolve fails every time it is asked for, which for an equipment weight is once per draw of
// the sheet, so the failure is reported once per edit rather than once per frame. The record of reported failures is
// bounded.
func TestScriptResolveFailureLoggedOnce(t *testing.T) {
	c := check.New(t)
	count := countLogs(t, slog.LevelError)
	DiscardGlobalResolveCache()
	for range 5 {
		c.Equal(fxp.Int(0), ResolveToNumber(nil, ScriptSelfProvider{}, "'not a number'"))
	}
	c.Equal(int32(1), count.Load(), "the same failure is reported once")
	c.Equal(fxp.Weight(0), ResolveToWeight(nil, ScriptSelfProvider{}, "'not a number'", fxp.Pound))
	c.Equal(int32(2), count.Load(), "a failure to resolve to another kind of value is a different failure")
	DiscardGlobalResolveCache()
	c.Equal(fxp.Int(0), ResolveToNumber(nil, ScriptSelfProvider{}, "'not a number'"))
	c.Equal(int32(3), count.Load(), "an edit discards the cache, after which a failure that persists is reported again")

	// A new failure once the record is full starts it over, so one reported before is reported again.
	count.Store(0)
	DiscardGlobalResolveCache()
	for i := range maximumLoggedScriptResolveFailures + 1 {
		logScriptResolveFailure("number", "x", strconv.Itoa(i))
	}
	logScriptResolveFailure("number", "x", "0")
	c.Equal(int32(maximumLoggedScriptResolveFailures+2), count.Load(), "the record of reported failures is bounded")
}

// The record of reported failures is shared by every goroutine that resolves scripts.
func TestScriptResolveFailureLogConcurrency(t *testing.T) {
	c := check.New(t)
	count := countLogs(t, slog.LevelError)
	DiscardGlobalResolveCache()
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			for range 20 {
				ResolveToNumber(nil, ScriptSelfProvider{}, "'not a number'")
			}
		})
	}
	wg.Wait()
	c.Equal(int32(1), count.Load(), "the failure is reported once, however many goroutines hit it")
}
