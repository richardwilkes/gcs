// Copyright (c) 1998-2026 by Richard A. Wilkes. All rights reserved.
//
// This Source Code Form is subject to the terms of the Mozilla Public
// License, version 2.0. If a copy of the MPL was not distributed with
// this file, You can obtain one at http://mozilla.org/MPL/2.0/.
//
// This Source Code Form is "Incompatible With Secondary Licenses", as
// defined by the Mozilla Public License, version 2.0.

package gurps_test

import (
	"strings"
	"testing"

	"github.com/richardwilkes/gcs/v5/model/criteria"
	"github.com/richardwilkes/gcs/v5/model/fxp"
	"github.com/richardwilkes/gcs/v5/model/gurps"
	"github.com/richardwilkes/gcs/v5/model/gurps/attack"
	"github.com/richardwilkes/gcs/v5/model/gurps/enums/feature"
	"github.com/richardwilkes/gcs/v5/model/gurps/enums/progression"
	"github.com/richardwilkes/gcs/v5/model/gurps/enums/selector"
	"github.com/richardwilkes/gcs/v5/model/gurps/enums/stdmg"
	"github.com/richardwilkes/gcs/v5/model/gurps/enums/stlimit"
	"github.com/richardwilkes/gcs/v5/model/gurps/enums/wsel"
	"github.com/richardwilkes/gcs/v5/model/jio"
	"github.com/richardwilkes/toolbox/v2/check"
	"github.com/richardwilkes/toolbox/v2/xbytes"
)

// TestWeaponDRDivisorBonus verifies that a DR divisor bonus adjusts the armor divisor. A percentage bonus must add a
// percentage of the divisor rather than replacing the divisor with that percentage of itself, which is what the
// tooltip ("+10% to armor divisor") describes.
func TestWeaponDRDivisorBonus(t *testing.T) {
	c := check.New(t)
	for i, one := range []struct {
		amount   fxp.Int
		percent  bool
		divisor  fxp.Int
		expected string
	}{
		{amount: fxp.One, divisor: fxp.Two, expected: "1d(3) cr"},
		{amount: fxp.NegOne, divisor: fxp.Two, expected: "1d cr"}, // A divisor of 1 isn't shown
		{amount: fxp.FromInteger(10), percent: true, divisor: fxp.Two, expected: "1d(2.2) cr"},
		{amount: fxp.Hundred, percent: true, divisor: fxp.Two, expected: "1d(4) cr"},
		{amount: fxp.FromInteger(-50), percent: true, divisor: fxp.Two, expected: "1d cr"},
		{amount: fxp.Hundred, percent: true, divisor: fxp.Half, expected: "1d cr"},
		{amount: fxp.FromInteger(10), percent: true, divisor: fxp.Half, expected: "1d(0.55) cr"},
	} {
		bonus := gurps.NewWeaponBonus(feature.WeaponDRDivisorBonus)
		bonus.Amount = one.amount
		bonus.Percent = one.percent
		w := newWeaponWithBonuses(false, bonus)
		w.Damage.ArmorDivisor = one.divisor
		c.Equal(one.expected, w.Damage.ResolvedDamage(nil), "test %d", i)
	}
}

// TestWeaponPerLevelBaseDamageWithDiceMultiplier verifies that a per-level base damage specification carrying a dice
// multiplier is scaled by the level count exactly once. Dice evaluate as ((sum of Count dice) + Modifier) * Multiplier,
// so scaling Count and Multiplier both would apply the level count twice, turning a 3-level "1dx2" into "3dx6".
func TestWeaponPerLevelBaseDamageWithDiceMultiplier(t *testing.T) {
	c := check.New(t)
	for i, one := range []struct {
		baseLeveled string
		levels      int
		expected    string
	}{
		{baseLeveled: "1dx2", levels: 1, expected: "1dx2 cr"},
		{baseLeveled: "1dx2", levels: 3, expected: "3dx2 cr"},
		{baseLeveled: "1d+1", levels: 3, expected: "3d+3 cr"},
		{baseLeveled: "2x2", levels: 3, expected: "6x2 cr"}, // 3 * (2 * 2) == 12 == 6 * 2
	} {
		w := newLeveledWeapon(one.levels)
		w.Damage.BaseLeveled = one.baseLeveled
		c.Equal(one.expected, w.Damage.ResolvedDamage(nil), "test %d (%s at %d levels)", i, one.baseLeveled, one.levels)
	}
}

// TestWeaponPerLevelBaseDamageUsesTheModifierLevelWhenAsked verifies that the per-level base damage of a weapon a trait
// modifier holds is multiplied by the trait's level unless the modifier says its weapons use its level, and that the
// modifier's level is only used while the modifier has levels of its own. It fails if WeaponDamage.levels ignores the
// holding modifier's setting, or honors it for a modifier that isn't leveled or takes its level from the trait.
func TestWeaponPerLevelBaseDamageUsesTheModifierLevelWhenAsked(t *testing.T) {
	c := check.New(t)
	for _, tc := range []struct {
		name              string
		traitLevels       int
		modifierLevels    int
		weaponsUseLevel   bool
		useLevelFromTrait bool
		expected          string
	}{
		{name: "the trait's level by default", traitLevels: 2, modifierLevels: 3, expected: "2d cr"},
		{
			name:            "the modifier's level when asked",
			traitLevels:     2,
			modifierLevels:  3,
			weaponsUseLevel: true,
			expected:        "3d cr",
		},
		{
			name:            "the trait's level for a modifier without levels",
			traitLevels:     2,
			weaponsUseLevel: true,
			expected:        "2d cr",
		},
		{
			// At level 0 the trait's level differs from such a modifier's, which CurrentLevel raises to at least 1.
			name:              "the trait's level for a modifier taking its level from the trait",
			modifierLevels:    3,
			weaponsUseLevel:   true,
			useLevelFromTrait: true,
			expected:          "cr",
		},
	} {
		e := gurps.NewEntity()
		trait := gurps.NewTrait(e, nil, false)
		trait.Name = "Striker"
		trait.CanLevel = true
		trait.Levels = fxp.FromInteger(tc.traitLevels)
		mod := gurps.NewTraitModifier(e, nil, false)
		mod.Name = "Long"
		mod.Levels = fxp.FromInteger(tc.modifierLevels)
		mod.WeaponsUseLevel = tc.weaponsUseLevel
		mod.UseLevelFromTrait = tc.useLevelFromTrait
		w := gurps.NewWeapon(nil, false)
		w.Damage.Base = "" // Leave only the per-level portion contributing to the damage
		w.Damage.BaseLeveled = "1d"
		mod.Weapons = []*gurps.Weapon{w}
		trait.AddModifiers(mod)
		e.Traits = append(e.Traits, trait)
		e.Recalculate()
		c.Equal(tc.expected, w.Damage.ResolvedDamage(nil), tc.name)
	}
}

// newLeveledWeapon builds an entity with a leveled trait at the given level that owns a single ranged weapon, so that
// the weapon's per-level base damage is the only thing contributing to its damage.
func newLeveledWeapon(levels int) *gurps.Weapon {
	e := gurps.NewEntity()
	owner := gurps.NewTrait(e, nil, false)
	owner.Name = "Gadget"
	owner.CanLevel = true
	owner.Levels = fxp.FromInteger(levels)
	w := gurps.NewWeapon(owner, false)
	w.Damage.Base = "" // Leave only the per-level portion contributing to the damage
	owner.Weapons = []*gurps.Weapon{w}
	e.Traits = append(e.Traits, owner)
	e.Recalculate()
	return w
}

// TestWeaponDamageSpecIsScriptOrCompleteDice verifies that a damage field is only treated as a plain dice
// specification when the dice grammar consumes all of it. The dice parser stops at the first character it cannot use
// and silently discards the remainder, so a script expression written without spaces (which is how anyone writing
// arithmetic naturally writes it) must not be truncated to the dice specification it happens to start with. The
// field's check reports nothing for either, but reports a script that won't run or whose result isn't dice.
func TestWeaponDamageSpecIsScriptOrCompleteDice(t *testing.T) {
	c := check.New(t)
	for i, one := range []struct {
		base     string
		expected string
		problem  string
	}{
		// Script expressions that start with something the dice parser would happily consume. Truncating instead of
		// evaluating these would yield "2 cr", "9 cr", "4 cr" and "3 cr", respectively.
		{base: "2*3", expected: "6 cr"},
		{base: "10-1-1", expected: "8 cr"},
		{base: "4/2", expected: "2 cr"},
		{base: "1+2*3", expected: "7 cr"},
		// Complete dice specifications must still be taken as dice rather than handed to the script engine, which
		// would fail to parse them.
		{base: "1d", expected: "1d cr"},
		{base: "1d6", expected: "1d cr"},
		{base: "2d6+1", expected: "2d+1 cr"},
		{base: "1d4-1", expected: "1d4-1 cr"},
		{base: "2x3", expected: "2x3 cr"},
		{base: "1d+", expected: "1d cr"}, // A dangling sign is an empty modifier to the dice parser
		{base: "+1d6", expected: "1d cr"},
		{base: "3", expected: "3 cr"},
		{base: "-2", expected: "-2 cr"},
		{base: "0", expected: "cr"},
		// A script that can't produce dice leaves no base dice, and its check says why.
		{base: "2*(", expected: "cr", problem: "SyntaxError: Unexpected end of input at 1:4"},
		{base: "'abc'", expected: "cr", problem: `The script's result, "abc", is not dice`},
	} {
		w := newWeaponWithBonuses(false)
		w.Damage.Base = one.base
		c.Equal(one.expected, w.Damage.ResolvedDamage(nil), "test %d (%s)", i, one.base)
		c.Equal(one.problem, w.Damage.DiceScriptError(one.base), "test %d (%s)", i, one.base)
	}
}

// TestResolveDamageMatchesResolvedDamage verifies that the resolved damage structure and the formatted damage string
// stay in step: ResolvedDamage is nothing more than ResolveDamage formatted, so the two must agree for a weapon that
// exercises every piece of the formatting -- a damage bonus, an armor divisor, an explosive damage type and
// fragmentation with an armor divisor and type of its own. A weapon with no owner has nothing to resolve against, so
// ResolveDamage answers nil and ResolvedDamage falls back on the unresolved form.
func TestResolveDamageMatchesResolvedDamage(t *testing.T) {
	c := check.New(t)
	bonus := gurps.NewWeaponBonus(feature.WeaponBonus)
	bonus.Amount = fxp.Two
	w := newWeaponWithBonuses(false, bonus)
	w.Damage.Type = "cr ex"
	w.Damage.ArmorDivisor = fxp.Two
	w.Damage.Fragmentation = "2d"
	w.Damage.FragmentationArmorDivisor = fxp.Three
	w.Damage.FragmentationType = "cut"

	resolved := w.Damage.ResolveDamage(nil)
	c.NotNil(resolved, "a weapon with an entity resolves")
	c.Equal("1d+2(2) cr ex [2d(3) cut]", resolved.String(), "the resolved damage formats as it always has")
	c.Equal(w.Damage.ResolvedDamage(nil), resolved.String(), "ResolvedDamage is ResolveDamage formatted")
	c.Equal(2, resolved.Dice.Modifier, "the damage bonus landed on the dice")
	c.Equal(fxp.Two, resolved.ArmorDivisor, "the armor divisor came through")
	c.Equal(2, resolved.Fragmentation.Count, "the fragmentation dice came through")
	c.Equal(fxp.Three, resolved.FragmentationArmorDivisor, "the fragmentation armor divisor came through")
	c.Equal("cut", resolved.FragmentationType, "the fragmentation type came through")
	c.True(resolved.HasFragmentation, "a weapon that throws fragments has fragmentation")

	unowned := &gurps.WeaponDamage{}
	c.Nil(unowned.ResolveDamage(nil), "a weapon damage with no owner cannot be resolved")
	c.Equal(unowned.String(), unowned.ResolvedDamage(nil), "and its damage falls back on the unresolved form")
}

// TestIsExplosiveDamageType verifies that the Explosion modifier (B104) is recognized in every form the data libraries
// write it in -- decorated with an asterisk, a comma or a slashed suffix, and in any position among the other damage
// modifiers -- while a longer word that merely starts with the same two letters is not mistaken for it.
func TestIsExplosiveDamageType(t *testing.T) {
	c := check.New(t)
	for _, tc := range []struct {
		name       string
		damageType string
		want       bool
	}{
		{name: "a plain grenade", damageType: "cr ex", want: true},
		{name: "decorated and buried among other modifiers", damageType: "burn ex* rad sur", want: true},
		{name: "following another modifier", damageType: "cr dkb ex", want: true},
		{name: "with a divisor suffix", damageType: "cr ex/2", want: true},
		{name: "with a per-point suffix", damageType: "cr ex/point", want: true},
		{name: "trailing punctuation", damageType: "ex,", want: true},
		{name: "on its own", damageType: "ex", want: true},
		{name: "upper case", damageType: "CR EX", want: true},
		{name: "not explosive", damageType: "cut", want: false},
		{name: "a longer word starting with ex", damageType: "exp", want: false},
		{name: "ex is only part of a word", damageType: "cr exotic", want: false},
		{name: "empty", damageType: "", want: false},
	} {
		c.Equal(tc.want, gurps.IsExplosiveDamageType(tc.damageType), tc.name)
	}
}

// TestResolvedWeaponDamageIsExplosive verifies that damage counts as an explosion (BX414) when its type carries the
// Explosion modifier or when it throws fragments, and not otherwise.
func TestResolvedWeaponDamageIsExplosive(t *testing.T) {
	c := check.New(t)
	for _, tc := range []struct {
		name          string
		damageType    string
		fragmentation string
		want          bool
	}{
		{name: "an explosive damage type", damageType: "cr ex", want: true},
		{name: "fragmentation without the explosion modifier", damageType: "cr", fragmentation: "2d", want: true},
		{name: "both", damageType: "cr ex", fragmentation: "2d", want: true},
		{name: "neither", damageType: "cut", want: false},
		{name: "fragmentation that formats as nothing", damageType: "cut", fragmentation: "0", want: false},
		{name: "negative fragmentation, which is ignored", damageType: "cut", fragmentation: "-2d", want: false},
	} {
		w := newWeaponWithBonuses(false)
		w.Damage.Type = tc.damageType
		w.Damage.Fragmentation = tc.fragmentation
		resolved := w.Damage.ResolveDamage(nil)
		c.NotNil(resolved, tc.name)
		c.Equal(tc.want, resolved.IsExplosive(), tc.name)
	}
}

// TestWeaponDamageBonusDice verifies that a damage bonus given as dice is folded into the weapon's damage the way a
// base damage specification is: dice add to the dice, a modifier and multiplier come along, dice with other sides are
// averaged in, taking away every die leaves no damage, and a percentage bonus cannot carry dice.
func TestWeaponDamageBonusDice(t *testing.T) {
	c := check.New(t)
	for _, tc := range []struct {
		name    string
		base    string
		dice    string
		percent bool
		want    string
	}{
		{name: "adds a die", base: "1d", dice: "+1d", want: "2d cr"},
		{name: "adds dice and a modifier", base: "1d", dice: "1d+2", want: "2d+2 cr"},
		{name: "adds dice with a multiplier", base: "1d", dice: "2dx3", want: "3dx3 cr"},
		{name: "adds dice, a modifier and a multiplier", base: "1d", dice: "2d+1x3", want: "3d+1x3 cr"},
		{name: "takes a die away", base: "2d+1", dice: "-1d", want: "1d+1 cr"},
		{name: "takes every die away", base: "1d", dice: "-1d", want: "cr"},
		{name: "takes more dice away than there are", base: "1d+3", dice: "-2d", want: "cr"},
		{name: "averages in dice with other sides", base: "1d", dice: "+1d3", want: "2d3+2 cr"},
		{name: "ignores dice on a percentage bonus", base: "1d", dice: "+1d", percent: true, want: "1d cr"},
	} {
		bonus := gurps.NewWeaponBonus(feature.WeaponBonus)
		bonus.Amount = 0
		bonus.Percent = tc.percent
		var ok bool
		bonus.Dice, ok = gurps.ParseBonusDice(tc.dice)
		c.True(ok, "%s: %q parses", tc.name, tc.dice)
		w := newWeaponWithBonuses(false, bonus)
		w.Damage.Base = tc.base
		c.Equal(tc.want, w.Damage.ResolvedDamage(nil), tc.name)
	}
}

// TestWeaponDamageBonusDiceScaled verifies that dice on a per-level or per-die damage bonus are multiplied the way a
// flat amount is, that several dice bonuses add up, and that the tooltip reports the dice before and after scaling.
func TestWeaponDamageBonusDiceScaled(t *testing.T) {
	c := check.New(t)

	perLevel := gurps.NewWeaponBonus(feature.WeaponBonus)
	perLevel.Amount = 0
	perLevel.Dice, _ = gurps.ParseBonusDice("1d+2")
	perLevel.PerLevel = true
	w := newWeaponWithBonuses(false, perLevel)
	owner, ok := w.Owner.(*gurps.Trait)
	c.True(ok)
	owner.CanLevel = true
	owner.Levels = fxp.Three
	c.Equal("4d+6 cr", w.Damage.ResolvedDamage(nil), "a per-level dice bonus scales with the level")
	tooltip := w.Damage.DamageTooltip()
	c.True(strings.Contains(tooltip, "Gadget 3 [+3d+6 (+1d+2 per level) to damage]"),
		"the tooltip reports the scaled and the per-level dice: %s", tooltip)

	perDie := gurps.NewWeaponBonus(feature.WeaponBonus)
	perDie.Amount = 0
	perDie.Dice, _ = gurps.ParseBonusDice("1d")
	perDie.PerDie = true
	flat := gurps.NewWeaponBonus(feature.WeaponBonus)
	flat.Amount = fxp.One
	w = newWeaponWithBonuses(false, perDie, flat)
	w.Damage.Base = "2d"
	c.Equal("4d+1 cr", w.Damage.ResolvedDamage(nil),
		"a per-die dice bonus adds a die for each base die, and a flat bonus still adds to the modifier")
	tooltip = w.Damage.DamageTooltip()
	c.True(strings.Contains(tooltip, "Gadget [+2d (+1d per die) to damage]"),
		"the tooltip reports the scaled and the per-die dice: %s", tooltip)
	c.True(strings.Contains(tooltip, "Gadget [+1 to damage]"), "the flat bonus reports as it always has: %s", tooltip)
}

// TestWeaponDamageBonusDiceAddedInBestOrder verifies that several dice bonuses are folded into the damage in the order
// that rounds least: the dice with the base's sides first, so they add exactly, and the rest grouped by their sides and
// summed before being averaged in, whatever order the bonuses were collected in.
func TestWeaponDamageBonusDiceAddedInBestOrder(t *testing.T) {
	c := check.New(t)
	newDiceBonus := func(spec string) *gurps.WeaponBonus {
		bonus := gurps.NewWeaponBonus(feature.WeaponBonus)
		bonus.Amount = 0
		var ok bool
		bonus.Dice, ok = gurps.ParseBonusDice(spec)
		c.True(ok, "%q parses", spec)
		return bonus
	}
	for _, tc := range []struct {
		name string
		base string
		dice []string
		want string
	}{
		// 2d6+1d3 averages 9, which 4d3+1 is exactly; averaging the d3 in first would give 3d3+4, averaging 10.
		{name: "matching dice first", base: "1d", dice: []string{"+1d3", "+1d"}, want: "4d3+1 cr"},
		{name: "matching dice first, collected the other way round", base: "1d", dice: []string{"+1d", "+1d3"}, want: "4d3+1 cr"},
		// 1d3+2d6 averages 9, which 4d3+1 is exactly; averaging the d6s in one at a time would give 4d3+2.
		{name: "same-sided dice summed before averaging", base: "1d3", dice: []string{"+1d", "+1d"}, want: "4d3+1 cr"},
		{name: "same-sided dice cancel before averaging", base: "1d3", dice: []string{"+1d", "-1d"}, want: "1d3 cr"},
		{name: "matching dice taken away first", base: "2d", dice: []string{"+1d3", "-1d"}, want: "2d3+2 cr"},
	} {
		bonuses := make([]*gurps.WeaponBonus, 0, len(tc.dice))
		for _, spec := range tc.dice {
			bonuses = append(bonuses, newDiceBonus(spec))
		}
		w := newWeaponWithBonuses(false, bonuses...)
		w.Damage.Base = tc.base
		c.Equal(tc.want, w.Damage.ResolvedDamage(nil), tc.name)
	}
}

// TestWeaponDamageBonusDicePhoenixFlame verifies that, under the Phoenix Flame D3 progression, the modifier of a
// per-level or per-die dice bonus is halved the same way a flat per-level or per-die amount is, while its dice are
// added in full.
func TestWeaponDamageBonusDicePhoenixFlame(t *testing.T) {
	c := check.New(t)
	for _, tc := range []struct {
		name     string
		dice     string
		amount   fxp.Int
		perLevel bool
		perDie   bool
		want     string
	}{
		{name: "flat per-level amount is halved", amount: fxp.Two, perLevel: true, want: "2d3+3 cr"},
		{name: "per-level dice keep their dice and halve their modifier", dice: "1d+2", perLevel: true, want: "7d3+4 cr"},
		{name: "flat per-die amount is halved", amount: fxp.Two, perDie: true, want: "2d3+2 cr"},
		{name: "per-die dice keep their dice and halve their modifier", dice: "1d+2", perDie: true, want: "5d3+3 cr"},
		{name: "a plain dice bonus is untouched", dice: "1d+2", want: "3d3+4 cr"},
	} {
		bonus := gurps.NewWeaponBonus(feature.WeaponBonus)
		bonus.Amount = tc.amount
		bonus.PerLevel = tc.perLevel
		bonus.PerDie = tc.perDie
		if tc.dice != "" {
			var ok bool
			bonus.Dice, ok = gurps.ParseBonusDice(tc.dice)
			c.True(ok, "%s: %q parses", tc.name, tc.dice)
		}
		w := newWeaponWithBonuses(false, bonus)
		w.Damage.Base = "2d3"
		owner, ok := w.Owner.(*gurps.Trait)
		c.True(ok)
		owner.CanLevel = true
		owner.Levels = fxp.Three
		w.Entity().SheetSettings.DamageProgression = progression.PhoenixFlameD3
		c.Equal(tc.want, w.Damage.ResolvedDamage(nil), tc.name)
	}
}

// TestWeaponDamageNormalize verifies that normalizing weapon damage puts it into the form a file gives it: a ST
// multiplier or armor divisor of 0 becomes 1, the fragmentation is trimmed, and a fragmentation armor divisor and type
// are kept only when there is fragmentation for them to apply to. Hashing that form is what lets a weapon that has
// never been saved match the same weapon read back from a file.
func TestWeaponDamageNormalize(t *testing.T) {
	c := check.New(t)
	plain := attack.DamageData{
		StrengthMultiplier:        fxp.One,
		ArmorDivisor:              fxp.One,
		FragmentationArmorDivisor: fxp.One,
	}
	withFragmentation := attack.DamageData{
		Type:                      "cr ex",
		StrengthMultiplier:        fxp.Two,
		ArmorDivisor:              fxp.Three,
		Fragmentation:             "2d",
		FragmentationArmorDivisor: fxp.Two,
		FragmentationType:         "cut",
	}
	withDefaultedDivisor := withFragmentation
	withDefaultedDivisor.FragmentationArmorDivisor = fxp.One
	for _, tc := range []struct {
		name string
		in   attack.DamageData
		want attack.DamageData
	}{
		{name: "nothing set", want: plain},
		{name: "already normalized", in: plain, want: plain},
		{
			name: "an armor divisor and type left behind by fragmentation that was removed",
			in: attack.DamageData{
				StrengthMultiplier:        fxp.One,
				ArmorDivisor:              fxp.One,
				FragmentationArmorDivisor: fxp.Two,
				FragmentationType:         "cut",
			},
			want: plain,
		},
		{
			name: "blank fragmentation",
			in:   attack.DamageData{Fragmentation: " \t", FragmentationArmorDivisor: fxp.Two, FragmentationType: "cut"},
			want: plain,
		},
		{name: "fragmentation keeps its armor divisor and type", in: withFragmentation, want: withFragmentation},
		{
			name: "fragmentation is trimmed and given an armor divisor when it has none",
			in: attack.DamageData{
				Type:               "cr ex",
				StrengthMultiplier: fxp.Two,
				ArmorDivisor:       fxp.Three,
				Fragmentation:      " 2d ",
				FragmentationType:  "cut",
			},
			want: withDefaultedDivisor,
		},
	} {
		got := tc.in
		got.Normalize()
		c.Equal(tc.want, got, tc.name)
	}
	for _, melee := range []bool{true, false} {
		w := gurps.NewWeapon(nil, melee)
		want := w.Damage.DamageData
		w.Damage.Normalize()
		c.Equal(want, w.Damage.DamageData, "a new weapon's damage is already normalized")
	}
}

// TestWeaponCopyNormalizesDamage verifies that copying a weapon, which is how an edit is applied, normalizes its
// damage, so that what the editor left behind in fields that no longer apply neither shows nor counts toward the hash.
func TestWeaponCopyNormalizesDamage(t *testing.T) {
	c := check.New(t)
	plain := gurps.NewWeapon(nil, true)
	edited := gurps.NewWeapon(nil, true)
	edited.Damage.ArmorDivisor = 0
	edited.Damage.StrengthMultiplier = 0
	edited.Damage.FragmentationArmorDivisor = fxp.Two
	edited.Damage.FragmentationType = "cut"
	c.NotEqual(gurps.Hash64(plain), gurps.Hash64(edited), "precondition: the leftovers count toward the hash")
	c.Equal("thr(0) cr", edited.Damage.String(), "precondition: an armor divisor of 0 shows")

	clone := edited.Clone(gurps.LibraryFile{}, nil, nil, gurps.Copy)
	c.Equal(plain.Damage.DamageData, clone.Damage.DamageData, "the copy's damage is normalized")
	c.Equal(gurps.Hash64(plain), gurps.Hash64(clone), "so the copy hashes the same as a weapon without the leftovers")
	c.Equal("thr cr", clone.Damage.String(), "and shows no armor divisor")
	c.Equal(fxp.Two, edited.Damage.FragmentationArmorDivisor, "the weapon copied from is left alone")
}

// TestWeaponDamageString verifies the unresolved form of a melee weapon's damage: base dice signed after the ST basis,
// the leveled flag, a per-die modifier, and fragmentation, whose armor divisor is shown only when it isn't 1 and whose
// type, trimmed, only when it has one, as in the resolved form.
func TestWeaponDamageString(t *testing.T) {
	c := check.New(t)
	gurps.GlobalSettings() // Initializes the dice rollers; with no owner, nothing on the String() path does so
	for _, tc := range []struct {
		name string
		set  func(d *gurps.WeaponDamage)
		want string
	}{
		{name: "base dice added to the ST", set: func(d *gurps.WeaponDamage) { d.Base = "1d" }, want: "thr+1d cr"},
		{name: "base dice taken from the ST", set: func(d *gurps.WeaponDamage) { d.Base = "-1d" }, want: "thr-1d cr"},
		{name: "leveled ST", set: func(d *gurps.WeaponDamage) { d.Leveled = true }, want: "thr (Leveled) cr"},
		{
			name: "a per-die modifier",
			set: func(d *gurps.WeaponDamage) {
				d.StrengthType = stdmg.None
				d.Base = "2d"
				d.ModifierPerDie = fxp.One
			},
			want: "2d (+1 per die) cr",
		},
		{
			name: "fragmentation without an armor divisor or type",
			set:  func(d *gurps.WeaponDamage) { d.Fragmentation = "2d" },
			want: "thr cr [2d]",
		},
		{
			name: "fragmentation with a type",
			set: func(d *gurps.WeaponDamage) {
				d.Fragmentation = "2d"
				d.FragmentationType = "cut"
			},
			want: "thr cr [2d cut]",
		},
		{
			name: "fragmentation with an armor divisor and a type",
			set: func(d *gurps.WeaponDamage) {
				d.Fragmentation = "2d"
				d.FragmentationArmorDivisor = fxp.Two
				d.FragmentationType = "cut"
			},
			want: "thr cr [2d(2) cut]",
		},
		{
			name: "fragmentation with a type that is trimmed, as the damage type is",
			set: func(d *gurps.WeaponDamage) {
				d.Fragmentation = "2d"
				d.FragmentationArmorDivisor = fxp.Two
				d.FragmentationType = " cut "
			},
			want: "thr cr [2d(2) cut]",
		},
		{
			name: "fragmentation with a blank type, which is no type",
			set: func(d *gurps.WeaponDamage) {
				d.Fragmentation = "2d"
				d.FragmentationType = " "
			},
			want: "thr cr [2d]",
		},
	} {
		w := gurps.NewWeapon(nil, true)
		tc.set(&w.Damage)
		c.Equal(tc.want, w.Damage.String(), tc.name)
	}
}

// TestWeaponDamageLoadsLegacyLeveledStrength verifies that damage written with the retired leveled ST bases loads as
// the plain ST basis with the leveled flag set.
func TestWeaponDamageLoadsLegacyLeveledStrength(t *testing.T) {
	c := check.New(t)
	for _, tc := range []struct {
		key  string
		want stdmg.Option
	}{
		{key: "thr_leveled", want: stdmg.Thrust},
		{key: "sw_leveled", want: stdmg.Swing},
	} {
		var d gurps.WeaponDamage
		c.NoError(jio.Unmarshal([]byte(`{"type":"cr","st":"`+tc.key+`"}`), &d), tc.key)
		c.Equal(tc.want, d.StrengthType, "%s: the ST basis", tc.key)
		c.True(d.Leveled, "%s: the leveled flag", tc.key)
	}
}

// TestWeaponDamageWithNilOwner verifies that formatting and marshaling a weapon whose damage has no back-reference to
// its owning weapon, as happens transiently on the table undo/redo deserialize path before owners are wired up, does
// not panic. The script damage base takes the scripting path, which dereferenced the nil owner. See issue #1015.
func TestWeaponDamageWithNilOwner(t *testing.T) {
	c := check.New(t)

	w := gurps.NewWeapon(nil, true)
	w.Damage.Base = "$self.skillLevel" // A non-dice base forces resolution through the scripting path.
	w.Damage.Owner = nil               // Explicit: no back-reference to the owning weapon.

	c.NotPanics(func() {
		_ = w.Damage.String()
	})
	c.NotPanics(func() {
		_, err := jio.Marshal(w)
		c.NoError(err)
	})
}

// TestWeaponDamageCopyScalesPerDieBonusesByItsOwnDice verifies that a copy of a weapon's damage scales its per-die
// bonuses by its own dice, as its tooltip reports, rather than by the dice of the damage it was copied from.
func TestWeaponDamageCopyScalesPerDieBonusesByItsOwnDice(t *testing.T) {
	c := check.New(t)
	damageBonus := gurps.NewWeaponBonus(feature.WeaponBonus)
	damageBonus.PerDie = true
	divisorBonus := gurps.NewWeaponBonus(feature.WeaponDRDivisorBonus)
	divisorBonus.PerDie = true
	w := newWeaponWithBonuses(true, damageBonus, divisorBonus)
	w.Damage.StrengthType = stdmg.None
	w.Damage.Base = "1d"
	w.Damage.ArmorDivisor = fxp.One
	c.Equal("1d+1(2) cr", w.Damage.ResolvedDamage(nil), "each bonus counts once for the weapon's single die")

	cp := w.Damage
	cp.Base = "3d"
	var tooltip xbytes.InsertBuffer
	c.Equal("3d+3(4) cr", cp.ResolvedDamage(&tooltip), "each bonus counts three times for the copy's three dice")
	c.Contains(tooltip.String(), "+3 (+1 per die)", "the tooltip reports the amount applied")
	c.Equal("1d+1(2) cr", w.Damage.ResolvedDamage(nil), "the weapon's own damage is unchanged")
}

// TestWeaponDamageCopySelectsByItsOwnType verifies that a copy of a weapon's damage is given the bonuses and selector
// overrides whose damage type criterion matches its own type, rather than those selected by the type of the damage it
// was copied from.
func TestWeaponDamageCopySelectsByItsOwnType(t *testing.T) {
	c := check.New(t)
	isImp := criteria.Text{Compare: criteria.IsText, Qualifier: "imp"}
	bonus := gurps.NewWeaponBonus(feature.WeaponBonus)
	bonus.DamageTypeCriteria = isImp
	w := newWeaponWithBonuses(true, bonus)
	divisor := gurps.NewSelectorOverride(selector.WeaponArmorDivisor)
	divisor.SelectionType = wsel.ThisWeapon
	divisor.Value = "2"
	divisor.DamageTypeCriteria = isImp
	owner, ok := w.Owner.(*gurps.Trait)
	c.True(ok, "the weapon belongs to the trait carrying its bonuses")
	if !ok {
		return
	}
	owner.Features = append(owner.Features, divisor)
	w.Damage.StrengthType = stdmg.None
	w.Damage.Base = "1d"
	c.Equal("1d cr", w.Damage.ResolvedDamage(nil),
		"the bonus and override for impaling damage pass over the weapon's crushing damage")

	cp := w.Damage
	cp.Type = "imp"
	c.Equal("1d+1(2) imp", cp.ResolvedDamage(nil), "and apply to a copy whose type they match")
	c.Equal("1d cr", w.Damage.ResolvedDamage(nil), "the weapon's own damage is unchanged")
}

// TestWeaponStrengthDamage verifies the ST-based part of a weapon's damage: the thrust or swing for the ST its basis
// names, multiplied by the owner's level when the damage is leveled, with base dice taken from it, and no damage at all
// when they take it below zero.
func TestWeaponStrengthDamage(t *testing.T) {
	c := check.New(t)
	for _, tc := range []struct {
		name     string
		basis    stdmg.Option
		leveled  bool
		levels   int
		base     string
		expected string
	}{
		{name: "striking ST 10", basis: stdmg.Thrust, expected: "1d-2 cr"},
		{name: "lifting ST 14", basis: stdmg.LiftingThrust, expected: "1d cr"},
		{name: "TK 5", basis: stdmg.TelekineticThrust, expected: "1d-4 cr"},
		{name: "IQ 12", basis: stdmg.IQThrust, expected: "1d-1 cr"},
		{name: "striking ST 10 swing", basis: stdmg.Swing, expected: "1d cr"},
		{name: "lifting ST 14 swing", basis: stdmg.LiftingSwing, expected: "2d cr"},
		{name: "TK 5 swing", basis: stdmg.TelekineticSwing, expected: "1d-3 cr"},
		{name: "IQ 12 swing", basis: stdmg.IQSwing, expected: "1d+2 cr"},
		{name: "leveled at level 3", basis: stdmg.Thrust, leveled: true, levels: 3, expected: "3d-6 cr"},
		{name: "leveled at level 0", basis: stdmg.Thrust, leveled: true, expected: "cr"},
		{name: "a die taken away", basis: stdmg.LiftingSwing, base: "-1d", expected: "1d cr"},
		{name: "more dice taken away than there are", basis: stdmg.Thrust, base: "-3d", expected: "cr"},
	} {
		e := gurps.NewEntity()
		e.Attributes.Set[gurps.IntelligenceID].Adjustment = fxp.Two
		lifting := gurps.NewAttributeBonus(gurps.StrengthID)
		lifting.Amount = fxp.Four
		lifting.Limitation = stlimit.LiftingOnly
		lifter := gurps.NewTrait(e, nil, false)
		lifter.Name = "Lifting ST"
		lifter.Features = gurps.Features{lifting}
		tk := gurps.NewTrait(e, nil, false)
		tk.Name = "Telekinesis"
		tk.CanLevel = true
		tk.Levels = fxp.Five
		owner := gurps.NewTrait(e, nil, false)
		owner.Name = "Strike"
		owner.CanLevel = true
		owner.Levels = fxp.FromInteger(tc.levels)
		w := gurps.NewWeapon(owner, true)
		w.Damage.StrengthType = tc.basis
		w.Damage.Leveled = tc.leveled
		w.Damage.Base = tc.base
		owner.Weapons = []*gurps.Weapon{w}
		e.Traits = append(e.Traits, lifter, tk, owner)
		e.Recalculate()
		c.Equal(tc.expected, w.Damage.ResolvedDamage(nil), tc.name)
	}
}

// TestWeaponDamagePercentBonus verifies that a percentage damage bonus scales the average of the damage, modifier
// included, and expresses the result in dice of the same sides, rounding what is left over into the modifier.
func TestWeaponDamagePercentBonus(t *testing.T) {
	c := check.New(t)
	for _, tc := range []struct {
		base     string
		percent  int
		expected string
	}{
		{base: "2d", percent: 50, expected: "3d cr"},
		{base: "1d+2", percent: 100, expected: "2d+4 cr"},
		{base: "3d", percent: -50, expected: "1d+2 cr"},
		{base: "1d-5", percent: 50, expected: "1d-7 cr"}, // An average below zero scales the dice and modifier apart
	} {
		bonus := gurps.NewWeaponBonus(feature.WeaponBonus)
		bonus.Percent = true
		bonus.Amount = fxp.FromInteger(tc.percent)
		w := newWeaponWithBonuses(false, bonus)
		w.Damage.Base = tc.base
		c.Equal(tc.expected, w.Damage.ResolvedDamage(nil), "%s %+d%%", tc.base, tc.percent)
	}
}

// TestWeaponDamageModifierPerDie verifies that a per-die damage modifier adds its amount for each die of the base
// damage, halved under the Phoenix Flame D3 progression, whose base damage has twice as many dice.
func TestWeaponDamageModifierPerDie(t *testing.T) {
	c := check.New(t)
	for _, tc := range []struct {
		prog     progression.Option
		base     string
		expected string
	}{
		{prog: progression.BasicSet, base: "2d", expected: "2d+2 cr"},
		{prog: progression.PhoenixFlameD3, base: "4d3", expected: "4d3+2 cr"},
	} {
		w := newWeaponWithBonuses(false)
		w.Entity().SheetSettings.DamageProgression = tc.prog
		w.Damage.Base = tc.base
		w.Damage.ModifierPerDie = fxp.One
		c.Equal(tc.expected, w.Damage.ResolvedDamage(nil), tc.prog.Key())
	}
}

// TestWeaponDamageOverrideOfANumberKeepsTheBaseWhenUnparsable verifies that a selector override of a numeric damage
// field whose value isn't a number leaves the field as it was.
func TestWeaponDamageOverrideOfANumberKeepsTheBaseWhenUnparsable(t *testing.T) {
	c := check.New(t)
	w := newWeaponWithBonuses(false)
	override := gurps.NewSelectorOverride(selector.WeaponArmorDivisor)
	override.SelectionType = wsel.ThisWeapon
	override.Value = "lots"
	owner, ok := w.Owner.(*gurps.Trait)
	c.True(ok, "the weapon belongs to a trait")
	if !ok {
		return
	}
	owner.Features = append(owner.Features, override)
	w.Damage.ArmorDivisor = fxp.Two
	w.Entity().DiscardCaches()
	c.Equal("1d(2) cr", w.Damage.ResolvedDamage(nil))
}

// TestWeaponDamageTooltipWithoutModifiers verifies that the damage tooltip of a weapon nothing modifies says so.
func TestWeaponDamageTooltipWithoutModifiers(t *testing.T) {
	c := check.New(t)
	c.Equal(gurps.NoAdditionalModifiers(), newWeaponWithBonuses(false).Damage.DamageTooltip())
}
