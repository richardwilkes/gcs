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
	"testing"

	"github.com/richardwilkes/gcs/v5/model/fxp"
	"github.com/richardwilkes/gcs/v5/model/gurps/enums/attribute"
	"github.com/richardwilkes/gcs/v5/model/gurps/enums/encumbrance"
	"github.com/richardwilkes/gcs/v5/model/gurps/enums/stlimit"
	"github.com/richardwilkes/toolbox/v2/check"
)

// newAttrBonusTrait creates a trait carrying a single bonus to the given attribute with the given amount and
// limitation, and adds it to the entity.
func newAttrBonusTrait(e *Entity, name, attrID string, amount fxp.Int, limitation stlimit.Option) *Trait {
	bonus := NewAttributeBonus(attrID)
	bonus.Amount = amount
	bonus.Limitation = limitation
	return addTraitWithFeatures(e, name, bonus)
}

// TestAttributeBonusTooltipListsSources verifies that the tooltip names each source of an attribute bonus along with
// its amount, in the order the entity processes them, and that it is empty when nothing contributes.
func TestAttributeBonusTooltipListsSources(t *testing.T) {
	c := check.New(t)
	e := NewEntity()
	st := e.Attributes.Set[StrengthID]
	e.Recalculate()
	c.Equal("", st.BonusTooltip(), "no bonuses means no tooltip")

	trait := newAttrBonusTrait(e, "Increased Strength", StrengthID, fxp.Two, stlimit.None)

	// An equipment modifier's bonus is attributed to both the item and the modifier.
	modBonus := NewAttributeBonus(StrengthID)
	modBonus.Amount = fxp.One
	mod := NewEquipmentModifier(e, nil, false)
	mod.Name = "AR software"
	mod.Features = Features{modBonus}
	eqp := addCarriedEquipmentWithFeatures(e, "Smart Gloves")
	eqp.AddModifiers(mod)

	e.Recalculate()
	c.Equal("Includes modifiers from:\nIncreased Strength [+2]\nSmart Gloves (AR software) [+1]", st.BonusTooltip(),
		"each active bonus is listed with its source and amount")
	c.Equal(fxp.Three, st.Bonus, "the tooltip reflects the bonus that was applied")

	trait.SetDisabled(true)
	e.Recalculate()
	c.Equal("Includes modifiers from:\nSmart Gloves (AR software) [+1]", st.BonusTooltip(),
		"a disabled trait's bonus is not listed")

	eqp.Equipped = false
	e.Recalculate()
	c.Equal("", st.BonusTooltip(), "an unequipped item's bonus is not listed")

	trait.SetDisabled(false)
	e.Recalculate()
	c.Equal("Includes modifiers from:\nIncreased Strength [+2]", st.BonusTooltip(),
		"a re-enabled trait's bonus is listed again, while the unequipped item's stays out")
	c.Equal(fxp.Two, st.Bonus, "the tooltip reflects the bonus that was applied")

	// Bonuses for other attributes never leak into the tooltip.
	c.Equal("", e.Attributes.Set[DexterityID].BonusTooltip(), "an unrelated attribute has no tooltip")
}

// TestAttributeBonusTooltipTraitModifierSource verifies that a bonus granted by one of a trait's modifiers names both
// the trait and the modifier as its source, just as an equipment modifier's bonus does, and that disabling the
// modifier takes the bonus away entirely.
func TestAttributeBonusTooltipTraitModifierSource(t *testing.T) {
	c := check.New(t)
	e := NewEntity()
	st := e.Attributes.Set[StrengthID]
	trait := newAttrBonusTrait(e, "Increased Strength", StrengthID, fxp.Two, stlimit.None)

	modBonus := NewAttributeBonus(StrengthID)
	modBonus.Amount = fxp.One
	mod := NewTraitModifier(e, nil, false)
	mod.Name = "Cybernetic"
	mod.Features = Features{modBonus}
	trait.AddModifiers(mod)

	e.Recalculate()
	c.Equal("Includes modifiers from:\nIncreased Strength [+2]\nIncreased Strength (Cybernetic) [+1]",
		st.BonusTooltip(), "a trait modifier's bonus is attributed to both the trait and the modifier")
	c.Equal(fxp.Three, st.Bonus, "the tooltip reflects the bonus that was applied")

	mod.SetDisabled(true)
	e.Recalculate()
	c.Equal("Includes modifiers from:\nIncreased Strength [+2]", st.BonusTooltip(),
		"a disabled modifier's bonus is not listed")
	c.Equal(fxp.Two, st.Bonus, "a disabled modifier's bonus is not applied")
}

// TestAttributeBonusTooltipNonStrengthLimitation verifies that a limitation left over on a bonus to something other
// than ST is ignored. The feature editor doesn't clear the limitation when the attribute is switched away from ST, so
// such a bonus must still be applied and listed under the plain heading, not under a section only ST has.
func TestAttributeBonusTooltipNonStrengthLimitation(t *testing.T) {
	c := check.New(t)
	e := NewEntity()
	dx := e.Attributes.Set[DexterityID]
	newAttrBonusTrait(e, "Nimble Fingers", DexterityID, fxp.Two, stlimit.LiftingOnly)
	e.Recalculate()
	c.Equal("Includes modifiers from:\nNimble Fingers [+2]", dx.BonusTooltip(),
		"a limitation on a non-ST bonus doesn't move it into a section of its own")
	c.Equal(fxp.Twelve, dx.Maximum(), "a limitation on a non-ST bonus doesn't stop it from being applied")
}

// TestAttributeBonusTooltipLimitedStrength verifies that ST bonuses limited to striking, lifting or throwing are listed
// in sections of their own, in that order, since they do not contribute to the attribute's value.
func TestAttributeBonusTooltipLimitedStrength(t *testing.T) {
	c := check.New(t)
	e := NewEntity()
	st := e.Attributes.Set[StrengthID]
	newAttrBonusTrait(e, "Increased Strength", StrengthID, fxp.Two, stlimit.None)
	newAttrBonusTrait(e, "Lifting Harness", StrengthID, fxp.Three, stlimit.LiftingOnly)
	e.Recalculate()
	c.Equal("Includes modifiers from:\nIncreased Strength [+2]\nFor lifting only:\nLifting Harness [+3]",
		st.BonusTooltip(), "a limited bonus is listed under its own heading")
	c.Equal(fxp.Twelve, st.Maximum(), "a limited bonus does not change the attribute's value")

	// Sections follow the limitation order, not the order the traits were added in.
	e = NewEntity()
	st = e.Attributes.Set[StrengthID]
	newAttrBonusTrait(e, "Throwing Arm", StrengthID, fxp.One, stlimit.ThrowingOnly)
	newAttrBonusTrait(e, "Lifting Harness", StrengthID, fxp.Two, stlimit.LiftingOnly)
	newAttrBonusTrait(e, "Striking Power", StrengthID, fxp.Three, stlimit.StrikingOnly)
	e.Recalculate()
	c.Equal("Includes modifiers from:\nFor striking only:\nStriking Power [+3]\nFor lifting only:\nLifting Harness [+2]\nFor throwing only:\nThrowing Arm [+1]",
		st.BonusTooltip(), "limited bonuses are grouped by limitation in a fixed order")
	c.Equal(fxp.Ten, st.Maximum(), "limited bonuses do not change the attribute's value")
}

// TestAttributeBonusTooltipPerLevel verifies that a per-level bonus shows both the total and the per-level amount, and
// that the leveled trait is named with its level.
func TestAttributeBonusTooltipPerLevel(t *testing.T) {
	c := check.New(t)
	e := NewEntity()
	bonus := NewAttributeBonus(StrengthID)
	bonus.Amount = fxp.One
	bonus.PerLevel = true
	trait := addTraitWithFeatures(e, "Visual Enhancement", bonus)
	trait.CanLevel = true
	trait.Levels = fxp.Three
	e.Recalculate()
	c.Equal("Includes modifiers from:\nVisual Enhancement 3 [+3 (+1 per level)]",
		e.Attributes.Set[StrengthID].BonusTooltip(), "a per-level bonus shows its total and its rate")
}

// TestAttributeBonusTooltipWithoutEntity verifies that an attribute that is not attached to an entity reports no
// bonuses rather than failing.
func TestAttributeBonusTooltipWithoutEntity(t *testing.T) {
	c := check.New(t)
	c.Equal("", NewAttribute(nil, StrengthID, 0).BonusTooltip(), "a detached attribute has no tooltip")
}

// TestAttributeCurrentCarriesThresholdEffects verifies that the bonuses of a pool's current threshold, and multipliers
// wherever they come from, alter an attribute's current value alone: its maximum, which scripts read as "$id" and the
// attributes derived from it rest on, stays as it is, the result is rounded to whole unless the attribute allows
// decimals, a pool is left alone, and nothing changes while the pool is at another threshold.
func TestAttributeCurrentCarriesThresholdEffects(t *testing.T) {
	c := check.New(t)
	for _, one := range []struct {
		name     string
		attrID   string
		features Features
		fromItem bool
		damage   fxp.Int
		maximum  fxp.Int
		current  fxp.Int
	}{
		{"amount added", DexterityID, Features{NewAttributeBonus(DexterityID)}, false, fxp.Seven, fxp.Ten, fxp.Eleven},
		{"product rounded for a whole attribute", DexterityID, Features{newMultiplier(DexterityID, fxp.Half)}, false, fxp.Seven, fxp.Ten, fxp.Five},
		{"fraction kept for a decimal attribute", BasicSpeedID, Features{newMultiplier(BasicSpeedID, fxp.Half)}, false, fxp.Seven, fxp.Five, fxp.TwoAndAHalf},
		{"multiplier from an item", StrengthID, Features{newMultiplier(StrengthID, fxp.Two)}, true, 0, fxp.Ten, fxp.FromInteger(20)},
		{"pool left alone", HitPointsID, Features{newMultiplier(HitPointsID, fxp.Half), NewAttributeBonus(HitPointsID)}, false, fxp.Seven, fxp.Ten, fxp.Ten},
		{"not at the threshold", DexterityID, Features{newMultiplier(DexterityID, fxp.Half)}, false, fxp.Six, fxp.Ten, fxp.Ten},
		{"derived from another's maximum", "will", Features{newMultiplier(IntelligenceID, fxp.Half)}, false, fxp.Seven, fxp.Ten, fxp.Ten},
	} {
		e := NewEntity()
		if one.fromItem {
			addTraitWithFeatures(e, "Item", one.features...)
		} else {
			tired := poolThreshold(e, FatiguePointsID, "Tired")
			tired.Features = append(tired.Features, one.features...)
		}
		e.Attributes.Set[FatiguePointsID].Damage = one.damage
		e.Recalculate()
		attr := e.Attributes.Set[one.attrID]
		c.Equal(one.maximum, attr.Maximum(), "%s: maximum", one.name)
		c.Equal(one.current, attr.Current(), "%s: current", one.name)
		c.Equal(one.maximum.String(), e.ResolveVariable(one.attrID), "%s: $%s", one.name, one.attrID)
		c.Equal(one.current.String(), e.ResolveVariable(one.attrID+".current"), "%s: $%s.current", one.name, one.attrID)
	}
}

// TestAttributePoolCountsDownOrUp verifies that a pool's current value is its value less its damage, at the first
// threshold it lies at or below, while that of one that counts up is its value plus its damage, at the last threshold it
// lies at or above, with none below the first, and that "$id" gives a threshold the pool's value either way.
func TestAttributePoolCountsDownOrUp(t *testing.T) {
	c := check.New(t)
	for _, one := range []struct {
		state      string
		base       string
		damage     fxp.Int
		current    fxp.Int
		increasing bool
	}{
		{"High", "10", 0, fxp.Ten, false},
		{"Mid", "10", fxp.Four, fxp.Six, false},
		{"Low", "10", fxp.Nine, fxp.One, false},
		{"", "1", 0, fxp.One, true},
		{"Low", "1", fxp.Two, fxp.Three, true},
		{"Low", "1", fxp.Four, fxp.Five, true},
		{"Mid", "1", fxp.Five, fxp.Six, true},
		{"High", "1", fxp.Six, fxp.Seven, true},
		{"High", "1", fxp.FromInteger(20), fxp.FromInteger(21), true},
	} {
		e := NewEntity()
		def := &AttributeDef{
			DefID:      "pool",
			Type:       attribute.Pool,
			Name:       "Pool",
			Base:       one.base,
			Increasing: one.increasing,
		}
		for _, threshold := range [][2]string{{"Low", "3"}, {"Mid", "6"}, {"High", "$pool + 6"}} {
			t := NewPoolThreshold()
			t.State, t.Value = threshold[0], threshold[1]
			def.Thresholds = append(def.Thresholds, t)
		}
		e.SheetSettings.Attributes.Set[def.DefID] = def
		attr := NewAttribute(e, def.DefID, len(e.Attributes.Set))
		attr.Damage = one.damage
		e.Attributes.Set[def.DefID] = attr
		e.Recalculate()
		var state string
		if threshold := attr.CurrentThreshold(); threshold != nil {
			state = threshold.State
		}
		c.Equal(one.current, attr.Current(), "increasing %t, damage %v: current", one.increasing, one.damage)
		c.Equal(one.state, state, "increasing %t, damage %v: state", one.increasing, one.damage)
	}
}

// TestAttributeCurrentOfStandInReadsCurrents verifies that the current value of an attribute standing in for Striking
// ST, Lifting ST, Throwing ST, Dodge or Move rests on the current values of the attributes its base reads as "$id",
// other than a pool's, which is what it has left, but not on those that their own bases read, and, for one standing in
// for a limited ST, takes the bonuses ST is given under its limitation, such as the factory Tired threshold's
// lifting-only ×0.5, so that the sheet gets from it what it gets without it, even for a Dodge or Move allowing decimals,
// whose halving still rounds up, while its maximum, which scripts read as "$id", rests on their maximums.
func TestAttributeCurrentOfStandInReadsCurrents(t *testing.T) {
	c := check.New(t)
	limited := func(amount fxp.Int, limitation stlimit.Option) Features {
		bonus := newAttrBonus(StrengthID, amount)
		bonus.Limitation = limitation
		return Features{bonus}
	}
	for _, one := range []struct {
		name    string
		attrID  string
		base    string
		source  string
		items   Features
		value   func(e *Entity) int
		maximum fxp.Int
		current fxp.Int
		typ     attribute.Type
	}{
		{
			"striking ST", StrikingStrengthID, "$st", StrengthID, limited(fxp.Two, stlimit.StrikingOnly),
			func(e *Entity) int { return e.StrikingStrength().AsInteger[int]() }, fxp.Ten, fxp.Seven, attribute.Integer,
		},
		{
			"lifting ST", LiftingStrengthID, "$st", StrengthID, limited(fxp.Three, stlimit.LiftingOnly),
			func(e *Entity) int { return e.LiftingStrength().AsInteger[int]() }, fxp.Ten, fxp.Four, attribute.Integer,
		},
		{
			"lifting ST for throwing", LiftingStrengthID, "$st", StrengthID, limited(fxp.Three, stlimit.LiftingOnly),
			func(e *Entity) int { return e.LiftingStrengthForThrowing().AsInteger[int]() }, fxp.Ten, fxp.Four,
			attribute.Integer,
		},
		{
			"throwing ST", ThrowingStrengthID, "$st", StrengthID, limited(fxp.One, stlimit.ThrowingOnly),
			func(e *Entity) int { return e.ThrowingStrength().AsInteger[int]() }, fxp.Ten, fxp.Six, attribute.Integer,
		},
		{
			"dodge", DodgeID, "Math.floor($basic_speed) + 3", BasicSpeedID, nil,
			func(e *Entity) int { return e.Dodge(encumbrance.No) }, fxp.Eight, fxp.Three, attribute.Integer,
		},
		{
			"dodge allowing decimals", DodgeID, "Math.floor($basic_speed) + 3", BasicSpeedID, nil,
			func(e *Entity) int { return e.Dodge(encumbrance.No) }, fxp.Eight, fxp.Three, attribute.Decimal,
		},
		{
			"dodge, from a pool's maximum", DodgeID, "Math.floor($fp / 2) + 3", DexterityID, nil,
			func(e *Entity) int { return e.Dodge(encumbrance.No) }, fxp.Eight, fxp.Four, attribute.Integer,
		},
		{
			"dodge, from a Basic Speed derived from DX's maximum", DodgeID, "Math.floor($basic_speed) + 3", DexterityID,
			nil, func(e *Entity) int { return e.Dodge(encumbrance.No) }, fxp.Eight, fxp.Four, attribute.Integer,
		},
		{
			"move", MoveID, "$basic_move", BasicMoveID, nil,
			func(e *Entity) int { return e.Move(encumbrance.No) }, fxp.Five, fxp.Two, attribute.Integer,
		},
		{
			"move allowing decimals", MoveID, "$basic_move", BasicMoveID, nil,
			func(e *Entity) int { return e.Move(encumbrance.No) }, fxp.Five, fxp.Two, attribute.Decimal,
		},
	} {
		e := NewEntity()
		if one.items != nil {
			addTraitWithFeatures(e, "Item", one.items...)
		}
		tired := poolThreshold(e, FatiguePointsID, "Tired")
		tired.Features = append(tired.Features, newMultiplier(one.source, fxp.Half))
		e.Attributes.Set[FatiguePointsID].Damage = fxp.Seven
		e.Recalculate()
		want := one.value(e)
		e.SheetSettings.Attributes.Set[one.attrID] = &AttributeDef{
			DefID: one.attrID,
			Type:  one.typ,
			Name:  one.name,
			Base:  one.base,
		}
		e.Attributes.Set[one.attrID] = NewAttribute(e, one.attrID, len(e.Attributes.Set))
		e.Recalculate()
		attr := e.Attributes.Set[one.attrID]
		c.Equal(one.maximum, attr.Maximum(), "%s: maximum", one.name)
		c.Equal(one.current, attr.Current(), "%s: current", one.name)
		c.Equal(want, one.value(e), "%s: as without the attribute", one.name)
		c.Equal(one.maximum.String(), e.ResolveVariable(one.attrID), "%s: $%s", one.name, one.attrID)
		c.Equal(one.current.String(), e.ResolveVariable(one.attrID+".current"), "%s: $%s.current", one.name, one.attrID)
	}
}

// newAttrBonus returns an attribute bonus adding the given amount to the given attribute.
func newAttrBonus(attrID string, amount fxp.Int) *AttributeBonus {
	bonus := NewAttributeBonus(attrID)
	bonus.Amount = amount
	return bonus
}

// TestAttributeBonusTooltipThresholdSources verifies that the bonuses of a pool's current threshold are listed after
// the items' in each section, named for the threshold, even one with no state, and its pool, that a pool lists none,
// that a bonus the threshold ignores, such as one per level, is not listed, and that the tooltip of a value figured
// from the current values of attributes, such as lifting ST, Move, Dodge, an attribute standing in for one or one whose
// base reads them as "$id.current", lists after its own bonuses those altering only the current value of each such
// attribute, under its name, and names none whose maximum alone it reads, nor a pool, which they leave alone.
func TestAttributeBonusTooltipThresholdSources(t *testing.T) {
	c := check.New(t)
	e := NewEntity()
	st := e.Attributes.Set[StrengthID]
	newAttrBonusTrait(e, "Lifting Harness", StrengthID, fxp.Three, stlimit.LiftingOnly)
	newAttrBonusTrait(e, "Power Gauntlets", StrengthID, fxp.One, stlimit.StrikingOnly)
	newAttrBonusTrait(e, "Fleet", MoveID, fxp.Two, stlimit.None)
	addTraitWithFeatures(e, "Tough", newMultiplier(HitPointsID, fxp.Two))
	tired := poolThreshold(e, FatiguePointsID, "Tired")
	tired.Features = append(tired.Features, newAttrBonus(StrengthID, -fxp.One), newMultiplier(BasicMoveID, fxp.Half),
		newMultiplier(BasicSpeedID, fxp.Half))
	hp := NewAttributeBonus(HitPointsID)
	hp.Amount = -fxp.Two
	perLevel := newAttrBonus(StrengthID, fxp.Two)
	perLevel.PerLevel = true
	tired.Features = append(tired.Features, hp, perLevel)
	e.SheetSettings.Attributes.Set[StrikingStrengthID] = &AttributeDef{
		DefID: StrikingStrengthID,
		Type:  attribute.Integer,
		Name:  "Striking ST",
		Base:  "$st",
	}
	e.Attributes.Set[StrikingStrengthID] = NewAttribute(e, StrikingStrengthID, len(e.Attributes.Set))
	e.SheetSettings.Attributes.Set["might"] = &AttributeDef{
		DefID: "might",
		Type:  attribute.Integer,
		Name:  "Might",
		Base:  "$st.current",
	}
	e.Attributes.Set["might"] = NewAttribute(e, "might", len(e.Attributes.Set))
	e.Attributes.Set[FatiguePointsID].Damage = fxp.Seven
	e.Recalculate()
	c.Equal("Includes modifiers from:\nTired (FP) [-1]\nFor striking only:\nPower Gauntlets [+1]\nFor lifting only:\nLifting Harness [+3]\nTired (FP) [×0.5]",
		st.BonusTooltip(), "the threshold's bonuses follow the items' in each section")
	c.Equal("", e.Attributes.Set[HitPointsID].BonusTooltip(), "a pool lists no threshold bonus, which doesn't alter it")
	c.Equal("Includes modifiers from:\nPower Gauntlets [+1]\nST:\nTired (FP) [-1]",
		e.Attributes.Set[StrikingStrengthID].BonusTooltip(),
		"a stand-in names the ST bonuses under its limitation and what alters the current value of the attribute its base reads")
	c.Equal("Lifting Harness [+3]\nTired (FP) [×0.5]\nST:\nTired (FP) [-1]",
		e.CurrentAdjustmentTooltip(StrengthID, stlimit.LiftingOnly))
	c.Equal("Fleet [+2]\nTired (FP) [×0.5]\nBasic Move:\nTired (FP) [×0.5]",
		e.CurrentAdjustmentTooltip(MoveID, stlimit.None))
	c.Equal("Tired (FP) [×0.5]\nBasic Speed:\nTired (FP) [×0.5]", e.CurrentAdjustmentTooltip(DodgeID, stlimit.None))
	c.Equal("", e.CurrentAdjustmentTooltip(DexterityID, stlimit.None))
	c.Equal("Includes modifiers from:\nST:\nTired (FP) [-1]", e.Attributes.Set["might"].BonusTooltip(),
		"an attribute whose base reads another's current value names what alters it")
	for _, one := range []struct {
		base string
		want string
	}{
		{`entity.attribute("st")`, "Includes modifiers from:\nPower Gauntlets [+1]\nST:\nTired (FP) [-1]"},
		{`entity.attribute('Strength')`, "Includes modifiers from:\nPower Gauntlets [+1]\nST:\nTired (FP) [-1]"},
		{`$st.maximum`, "Includes modifiers from:\nPower Gauntlets [+1]"},
		{`entity.attribute("st").maximum`, "Includes modifiers from:\nPower Gauntlets [+1]"},
		{`$hp.current`, "Includes modifiers from:\nPower Gauntlets [+1]"},
	} {
		e.SheetSettings.Attributes.Set[StrikingStrengthID].Base = one.base
		e.Recalculate()
		c.Equal(one.want, e.Attributes.Set[StrikingStrengthID].BonusTooltip(), "a stand-in whose base reads ST as %s",
			one.base)
	}
	tired.State = ""
	e.Recalculate()
	c.Equal("Includes modifiers from:\nUnnamed Threshold (FP) [-1]\nFor striking only:\nPower Gauntlets [+1]\nFor lifting only:\nLifting Harness [+3]\nUnnamed Threshold (FP) [×0.5]",
		st.BonusTooltip(), "a threshold with no state is named nonetheless")
}

// TestAttributeScriptErrorNamesEachField verifies that an attribute reports what stops the script of its base value and
// those of the value and explanation of each of its pool's thresholds, as each field's own check reports it, led by the
// field's name, and that the checks resolve the scripts as the sheet does: once the sheet has resolved them, checking
// them runs nothing again, even while the features of the pool's current threshold, which a pool's base and thresholds
// are found without, are in effect.
func TestAttributeScriptErrorNamesEachField(t *testing.T) {
	c := check.New(t)
	for _, one := range []struct {
		name  string
		field string
		// set breaks one of the fields, returning its own check.
		set func(def *AttributeDef, tired *PoolThreshold, fp *Attribute) func() string
	}{
		{
			name: "base", field: "Base Value",
			set: func(def *AttributeDef, _ *PoolThreshold, fp *Attribute) func() string {
				def.Base = "'lots'"
				return func() string { return def.BaseScriptError(fp) }
			},
		},
		{
			name: "threshold value", field: "Tired threshold",
			set: func(_ *AttributeDef, tired *PoolThreshold, fp *Attribute) func() string {
				tired.Value = "'low'"
				return func() string { return tired.ThresholdScriptError(fp) }
			},
		},
		{
			name: "threshold explanation", field: "Tired explanation",
			set: func(_ *AttributeDef, tired *PoolThreshold, fp *Attribute) func() string {
				tired.Explanation = `<script>throw new Error("boom")</script>`
				return func() string { return tired.ExplanationScriptError(fp) }
			},
		},
		{
			name: "unnamed threshold value", field: "Unnamed Threshold threshold",
			set: func(_ *AttributeDef, tired *PoolThreshold, fp *Attribute) func() string {
				tired.State = ""
				tired.Value = "'low'"
				return func() string { return tired.ThresholdScriptError(fp) }
			},
		},
		{
			name: "unnamed threshold explanation", field: "Unnamed Threshold explanation",
			set: func(_ *AttributeDef, tired *PoolThreshold, fp *Attribute) func() string {
				tired.State = ""
				tired.Explanation = `<script>throw new Error("boom")</script>`
				return func() string { return tired.ExplanationScriptError(fp) }
			},
		},
	} {
		e := NewEntity()
		fp := e.Attributes.Set[FatiguePointsID]
		def := fp.AttributeDef()
		fieldCheck := one.set(def, poolThreshold(e, FatiguePointsID, "Tired"), fp)
		fp.Damage = fxp.Ten
		var current *PoolThreshold
		SuppressScriptResolveErrorLogging(func() {
			e.Recalculate()
			current = fp.CurrentThreshold()
			def.BaseValue(fp)
			for _, threshold := range def.Thresholds {
				threshold.Threshold(fp)
				threshold.ResolveExplanation(fp)
			}
		})
		c.NotEqual(0, len(current.Features), "%s: the pool is at a threshold with features", one.name)
		resolved := len(e.scriptCache)
		got := fp.ScriptError()
		c.Equal(resolved, len(e.scriptCache), "%s: checking ran nothing the sheet had not resolved", one.name)
		problem := fieldCheck()
		c.NotEqual("", problem, "%s: the field's own check finds the problem", one.name)
		c.Equal(one.field+": "+problem, got, one.name)
	}
}

// TestAttributeSetMaximum verifies that setting an attribute's maximum sets its adjustment to what the maximum lacks
// once the base and the bonus the attribute has are counted, and that an attribute that holds whole numbers takes no
// fraction of one, which its maximum would hide while its point cost counted it, nor a fraction of a level when its
// base holds one.
func TestAttributeSetMaximum(t *testing.T) {
	c := check.New(t)
	e := NewEntity()
	newAttrBonusTrait(e, "Increased Strength", StrengthID, fxp.Two, stlimit.None)
	e.Recalculate()
	st := e.Attributes.Set[StrengthID]
	st.SetMaximum(fxp.Fifteen)
	c.Equal(fxp.Three, st.Adjustment)
	e.Recalculate()
	c.Equal(fxp.Fifteen, st.Maximum())

	hp := e.Attributes.Set[HitPointsID]
	hp.SetMaximum(hp.Maximum() + fxp.Half)
	c.Equal(fxp.Int(0), hp.Adjustment, "a pool holds whole numbers")
	c.Equal(fxp.Int(0), hp.PointCost(), "so it costs nothing")

	e.SheetSettings.Attributes.Set[HitPointsID].Base = "$st / 2" // 7.5, which shows as 7
	e.Recalculate()
	hp.SetMaximum(fxp.Nine)
	c.Equal(fxp.Two, hp.Adjustment, "a pool whose base holds a fraction takes whole levels")
	e.Recalculate()
	c.Equal(fxp.Nine, hp.Maximum(), "which give it the maximum asked for")

	e.SheetSettings.Attributes.Set["will"].Base = "10.5"
	e.Recalculate()
	will := e.Attributes.Set["will"]
	will.SetMaximum(fxp.Twelve)
	c.Equal(fxp.Two, will.Adjustment, "as does an integer attribute whose base holds a fraction")
	e.Recalculate()
	c.Equal(fxp.Twelve, will.Maximum(), "which give it the maximum asked for too")
}
