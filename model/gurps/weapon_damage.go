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
	"cmp"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"fmt"
	"hash"
	"slices"
	"strings"

	"github.com/richardwilkes/gcs/v5/model/fxp"
	"github.com/richardwilkes/gcs/v5/model/gurps/attack"
	"github.com/richardwilkes/gcs/v5/model/gurps/enums/feature"
	"github.com/richardwilkes/gcs/v5/model/gurps/enums/progression"
	"github.com/richardwilkes/gcs/v5/model/gurps/enums/selector"
	"github.com/richardwilkes/gcs/v5/model/gurps/enums/stdmg"
	"github.com/richardwilkes/rpgtools/dice"
	"github.com/richardwilkes/toolbox/v2/i18n"
	"github.com/richardwilkes/toolbox/v2/xbytes"
	"github.com/richardwilkes/toolbox/v2/xhash"
)

// WeaponDamage holds the damage information for a weapon.
type WeaponDamage struct {
	attack.DamageData
	Owner *Weapon
}

// Hash writes this object's contents into the hasher.
func (w *WeaponDamage) Hash(h hash.Hash) {
	if w == nil {
		xhash.Num8(h, uint8(255))
		return
	}
	xhash.StringWithLen(h, w.Type)
	xhash.Num8(h, w.StrengthType)
	xhash.Bool(h, w.Leveled)
	xhash.Num64(h, w.StrengthMultiplier)
	xhash.StringWithLen(h, w.Base)
	xhash.StringWithLen(h, w.BaseLeveled)
	xhash.Num64(h, w.ArmorDivisor)
	xhash.StringWithLen(h, w.Fragmentation)
	xhash.Num64(h, w.FragmentationArmorDivisor)
	xhash.StringWithLen(h, w.FragmentationType)
	xhash.Num64(h, w.ModifierPerDie)
}

// Clone creates a normalized copy of this data.
func (w *WeaponDamage) Clone(owner *Weapon) *WeaponDamage {
	other := *w
	other.Owner = owner
	other.Normalize()
	return &other
}

// MarshalJSONTo implements json.MarshalerTo.
func (w *WeaponDamage) MarshalJSONTo(enc *jsontext.Encoder) error {
	// Marshal a copy so that suppressing "default" values for output doesn't mutate the receiver.
	data := w.DamageData
	data.Normalize()
	// A ST multiplier or armor divisor of 1 is very common, so suppress its output.
	if data.StrengthMultiplier == fxp.One {
		data.StrengthMultiplier = 0
	}
	if data.ArmorDivisor == fxp.One {
		data.ArmorDivisor = 0
	}
	if data.FragmentationArmorDivisor == fxp.One {
		data.FragmentationArmorDivisor = 0
	}
	return json.MarshalEncode(enc, &data)
}

// UnmarshalJSONFrom implements json.UnmarshalerFrom.
func (w *WeaponDamage) UnmarshalJSONFrom(dec *jsontext.Decoder) error {
	if err := json.UnmarshalDecode(dec, &w.DamageData); err != nil {
		return err
	}
	switch w.StrengthType {
	case stdmg.OldLeveledThrust:
		w.StrengthType = stdmg.Thrust
		w.Leveled = true
	case stdmg.OldLeveledSwing:
		w.StrengthType = stdmg.Swing
		w.Leveled = true
	}
	w.Normalize()
	return nil
}

func (w *WeaponDamage) String() string {
	var buffer strings.Builder
	if w.StrengthType != stdmg.None {
		buffer.WriteString(w.StrengthType.String())
		if w.Leveled {
			buffer.WriteString(i18n.Text(" (Leveled)"))
		}
	}
	convertMods := false
	if w.Owner != nil {
		convertMods = SheetSettingsFor(EntityFromNode(w.Owner)).UseModifyingDicePlusAdds
	}
	if w.Base != "" {
		buffer.WriteString(w.formatDiceWithSub(w.Base, convertMods, buffer.Len() != 0))
	}
	if w.BaseLeveled != "" {
		if s := w.formatDiceWithSub(w.BaseLeveled, convertMods, buffer.Len() != 0); s != "" {
			buffer.WriteString(s)
			buffer.WriteByte(' ')
			buffer.WriteString(i18n.Text("per level"))
			buffer.WriteByte(' ')
		}
	}
	if w.ArmorDivisor != fxp.One {
		buffer.WriteByte('(')
		buffer.WriteString(w.ArmorDivisor.String())
		buffer.WriteByte(')')
	}
	if w.ModifierPerDie != 0 {
		if buffer.Len() != 0 {
			buffer.WriteByte(' ')
		}
		buffer.WriteByte('(')
		buffer.WriteString(w.ModifierPerDie.StringWithSign())
		buffer.WriteString(i18n.Text(" per die)"))
	}
	if t := strings.TrimSpace(w.Type); t != "" {
		buffer.WriteByte(' ')
		buffer.WriteString(t)
	}
	if w.Fragmentation != "" {
		if s := w.formatDiceWithSub(w.Fragmentation, convertMods, false); s != "" {
			buffer.WriteString(" [")
			buffer.WriteString(s)
			if w.FragmentationArmorDivisor != fxp.One {
				buffer.WriteByte('(')
				buffer.WriteString(w.FragmentationArmorDivisor.String())
				buffer.WriteByte(')')
			}
			if t := strings.TrimSpace(w.FragmentationType); t != "" {
				buffer.WriteByte(' ')
				buffer.WriteString(t)
			}
			buffer.WriteByte(']')
		}
	}
	return strings.TrimSpace(buffer.String())
}

// DamageTooltip returns a formatted tooltip for the damage.
func (w *WeaponDamage) DamageTooltip() string {
	var tooltip xbytes.InsertBuffer
	w.ResolvedDamage(&tooltip)
	if tooltip.Len() == 0 {
		return NoAdditionalModifiers()
	}
	return IncludesModifiersFrom() + tooltip.String()
}

// resolvedStrengthType returns the strength basis after applying any matching selector override. Passing a tooltip
// records the contest; BaseDamageDice resolves with a nil tooltip for the computed dice, so the entry is written once.
func (w *WeaponDamage) resolvedStrengthType(tooltip *xbytes.InsertBuffer) stdmg.Option {
	if w.Owner == nil {
		return w.StrengthType
	}
	return stdmg.ExtractOption(w.Owner.resolveSelectorFor(w, selector.WeaponDamageStrengthBasis, w.StrengthType.Key(),
		tooltip))
}

// resolvedType returns the damage type after applying any matching selector override.
func (w *WeaponDamage) resolvedType(tooltip *xbytes.InsertBuffer) string {
	return strings.TrimSpace(w.resolvedDamageString(selector.WeaponDamageType, w.Type, tooltip))
}

// typeForOverride returns the damage type that an override of the given field matches its damage type criterion
// against: the type as the overrides resolve it, except for an override of the damage type itself, which matches the
// damage's own type, since resolving the type would consult that very override.
func (w *WeaponDamage) typeForOverride(field selector.Field) string {
	if field == selector.WeaponDamageType {
		return strings.TrimSpace(w.Type)
	}
	return w.resolvedType(nil)
}

// resolvedDamageString returns a string-valued damage field after applying any matching selector override.
func (w *WeaponDamage) resolvedDamageString(field selector.Field, base string, tooltip *xbytes.InsertBuffer) string {
	if w.Owner == nil {
		return base
	}
	return w.Owner.resolveSelectorFor(w, field, base, tooltip)
}

// resolvedDamageNumeric returns a numeric damage field after applying any matching selector override. The override
// value is carried as a string; an unparsable winner falls back to the base value.
func (w *WeaponDamage) resolvedDamageNumeric(field selector.Field, base fxp.Int, tooltip *xbytes.InsertBuffer) fxp.Int {
	if w.Owner == nil {
		return base
	}
	if v, err := fxp.FromString(w.Owner.resolveSelectorFor(w, field, base.String(), tooltip)); err == nil {
		return v
	}
	return base
}

// surfaceBaseDamageOverrides records, in the tooltip, the contest for every override that BaseDamageDice consumes with
// a nil tooltip, so those entries are written exactly once here rather than on every internal call.
func (w *WeaponDamage) surfaceBaseDamageOverrides(tooltip *xbytes.InsertBuffer) {
	w.resolvedStrengthType(tooltip)
	w.resolvedDamageString(selector.WeaponBaseDamageDice, w.Base, tooltip)
	w.resolvedDamageString(selector.WeaponBaseDamageDicePerLevel, w.BaseLeveled, tooltip)
	w.resolvedDamageNumeric(selector.WeaponDamageStrengthMultiplier, w.StrengthMultiplier, tooltip)
}

// BaseDamageDice returns the base damage dice for this weapon (i.e. the dice before any bonuses are applied). The
// result is kept as Weapon describes.
func (w *WeaponDamage) BaseDamageDice() dice.Dice {
	if w.Owner == nil {
		return dice.Dice{Sides: 6, Multiplier: 1}
	}
	if !w.isOwnersDamage() {
		return w.baseDamageDice()
	}
	return memoize(w.Owner, func(m *weaponMemo) *memoized[dice.Dice] { return &m.baseDice }, nil,
		func(_ *xbytes.InsertBuffer) dice.Dice { return w.baseDamageDice() })
}

// isOwnersDamage reports whether this is the damage of the weapon it names as its owner rather than a copy of it. Only
// that weapon's memo may hold what is resolved from it, since the memo's fingerprint covers that weapon's damage, not
// a copy's.
func (w *WeaponDamage) isOwnersDamage() bool {
	return &w.Owner.Damage == w
}

func (w *WeaponDamage) baseDamageDice() dice.Dice {
	entity := w.Owner.Entity()
	if entity == nil {
		return dice.Dice{Sides: 6, Multiplier: 1}
	}
	strengthType := w.resolvedStrengthType(nil)
	st := w.Owner.effectiveStrength(func(entity *Entity) fxp.Int {
		switch strengthType {
		case stdmg.Thrust, stdmg.Swing:
			return entity.StrikingStrength()
		case stdmg.LiftingThrust, stdmg.LiftingSwing:
			return entity.LiftingStrength()
		case stdmg.TelekineticThrust, stdmg.TelekineticSwing:
			return entity.TelekineticStrength()
		case stdmg.IQThrust, stdmg.IQSwing:
			return entity.resolveAttributeCurrentForPrereqs(IntelligenceID).Max(0).Floor()
		default:
			return entity.ResolveAttributeCurrent(StrengthID).Max(0).Floor()
		}
	}, nil)
	if strengthMultiplier := w.resolvedDamageNumeric(selector.WeaponDamageStrengthMultiplier, w.StrengthMultiplier, nil); strengthMultiplier > 0 { // Just in case it somehow got set to 0
		st = st.Mul(strengthMultiplier)
	}
	base := dice.Dice{
		Sides:      6,
		Multiplier: 1,
	}
	baseSub := false
	if baseSpec := w.resolvedDamageString(selector.WeaponBaseDamageDice, w.Base, nil); baseSpec != "" {
		base, baseSub = w.resolveDiceSpec(baseSpec)
	}
	levels := w.levels()
	if baseLeveledSpec := w.resolvedDamageString(selector.WeaponBaseDamageDicePerLevel, w.BaseLeveled, nil); levels > 0 && baseLeveledSpec != "" {
		leveled, leveledSub := w.resolveDiceSpec(baseLeveledSpec)
		leveled = multiplyDice(levels, leveled)
		base, baseSub = addDice(base, leveled, baseSub, leveledSub)
	}
	intST := st.AsInteger[int]()
	var stDamage dice.Dice
	switch strengthType {
	case stdmg.Thrust, stdmg.LiftingThrust, stdmg.TelekineticThrust, stdmg.IQThrust:
		stDamage = entity.ThrustFor(intST)
	case stdmg.Swing, stdmg.LiftingSwing, stdmg.TelekineticSwing, stdmg.IQSwing:
		stDamage = entity.SwingFor(intST)
	default:
		return base
	}
	if w.Leveled && levels >= 0 {
		stDamage = multiplyDice(levels, stDamage)
	}
	base, baseSub = addDice(base, stDamage, baseSub, false)
	if baseSub {
		// Still negative, so return 0 damage.
		base = dice.Dice{Sides: 6, Multiplier: 1}
	}
	return base
}

// ResolvedWeaponDamage is a weapon's damage with the wielder's ST, the applicable bonuses and any selector overrides
// folded in. ResolvedDamage formats it; callers that need the pieces, such as the explosion calculator, use this rather
// than parsing the formatted string.
type ResolvedWeaponDamage struct {
	Type                      string    // The damage type, e.g. "cr ex".
	FragmentationType         string    // The damage type of the fragments, e.g. "cut".
	Dice                      dice.Dice // The damage dice.
	Fragmentation             dice.Dice // The fragmentation dice; only meaningful when HasFragmentation is true.
	ArmorDivisor              fxp.Int   // The armor divisor; 1 means none.
	FragmentationArmorDivisor fxp.Int   // The armor divisor for the fragments; 1 means none.
	HasFragmentation          bool      // Whether a fragmentation bracket would be printed for this damage.
	// useModifyingDicePlusAdds is captured from the entity's sheet settings so that String() cannot format the dice
	// differently than the entity the damage was resolved against would.
	useModifyingDicePlusAdds bool
}

// ResolveDamage returns the damage, fully resolved for the user's sw or thr, or nil if there is no owning weapon or no
// entity to resolve it against. If 'tooltip' isn't nil, it is updated with the details of every bonus and selector
// override that was consulted. The result is kept as Weapon describes.
func (w *WeaponDamage) ResolveDamage(tooltip *xbytes.InsertBuffer) *ResolvedWeaponDamage {
	if w.Owner == nil {
		return nil
	}
	if !w.isOwnersDamage() {
		return w.resolveDamage(tooltip)
	}
	resolved := memoize(w.Owner, func(m *weaponMemo) *memoized[*ResolvedWeaponDamage] { return &m.damage }, tooltip,
		w.resolveDamage)
	if resolved == nil {
		return nil
	}
	// A copy, so that a caller altering what it gets can't alter what the next caller gets.
	result := *resolved
	return &result
}

func (w *WeaponDamage) resolveDamage(tooltip *xbytes.InsertBuffer) *ResolvedWeaponDamage {
	entity := w.Owner.Entity()
	if entity == nil {
		return nil
	}
	base := w.BaseDamageDice()
	w.surfaceBaseDamageOverrides(tooltip)
	adjustForPhoenixFlame := entity.SheetSettings.DamageProgression == progression.PhoenixFlameD3 && base.Sides == 3
	var percentDamageBonus, percentDRDivisorBonus fxp.Int
	var bonusDice []BonusDice
	armorDivisor := w.resolvedDamageNumeric(selector.WeaponArmorDivisor, w.ArmorDivisor, tooltip)
	// Already resolved here, so handed over rather than resolved again. It is this damage's own count, which for a copy
	// may differ from that of the weapon AdjustedForWeapon would consult.
	dieCount := fxp.FromInteger(base.Count)
	// Which bonuses apply depends on the damage type, so a copy, whose type may differ from the weapon's, finds its own
	// rather than taking those the weapon's memo holds.
	var bonuses []*WeaponBonus
	if w.isOwnersDamage() {
		bonuses = w.Owner.applicableWeaponBonuses(entity)
	} else {
		bonuses = w.Owner.findWeaponBonuses(entity, w.resolvedType(nil))
	}
	for _, bonus := range collectWeaponBonusesFrom(bonuses, func() fxp.Int { return dieCount }, tooltip,
		feature.WeaponBonus, feature.WeaponDRDivisorBonus) {
		switch bonus.Type {
		case feature.WeaponBonus:
			d, amt := bonus.adjustedForDieCount(dieCount)
			if bonus.Percent {
				percentDamageBonus += amt
			} else {
				if adjustForPhoenixFlame {
					amt = halveForPhoenixFlame(bonus, amt)
					d.Modifier = halveForPhoenixFlame(bonus, fxp.FromInteger(d.Modifier)).AsInteger[int]()
				}
				base.Modifier += amt.AsInteger[int]()
				if !d.IsZero() {
					bonusDice = append(bonusDice, d)
				}
			}
		case feature.WeaponDRDivisorBonus:
			_, amt := bonus.adjustedForDieCount(dieCount)
			if bonus.Percent {
				percentDRDivisorBonus += amt
			} else {
				armorDivisor += amt
			}
		default:
		}
	}
	if modifierPerDie := w.resolvedDamageNumeric(selector.WeaponDamagePerDieModifier, w.ModifierPerDie, tooltip); modifierPerDie != 0 {
		amt := modifierPerDie.Mul(fxp.FromInteger(base.Count))
		if adjustForPhoenixFlame {
			amt = amt.Div(fxp.Two)
		}
		base.Modifier += amt.AsInteger[int]()
	}
	base = addBonusDice(base, bonusDice)
	if percentDamageBonus != 0 {
		base = adjustDiceForPercentBonus(base, percentDamageBonus)
	}
	if percentDRDivisorBonus != 0 {
		armorDivisor += armorDivisor.Mul(percentDRDivisorBonus).Div(fxp.Hundred)
	}
	resolved := ResolvedWeaponDamage{
		Dice:                     base,
		ArmorDivisor:             armorDivisor,
		useModifyingDicePlusAdds: entity.SheetSettings.UseModifyingDicePlusAdds,
	}
	resolved.Type = w.resolvedType(tooltip)
	if fragSpec := w.resolvedDamageString(selector.WeaponFragmentationDice, w.Fragmentation, tooltip); fragSpec != "" {
		d, sub := w.resolveDiceSpec(fragSpec)
		if sub {
			// Negative fragmentation doesn't make sense, so ignore it.
			d = dice.Dice{Sides: 6, Multiplier: 1}
		}
		// Dice that format as "0" print no bracket, so the formatted form decides whether there is any fragmentation.
		if FormatDice(d, resolved.useModifyingDicePlusAdds) != "0" {
			resolved.HasFragmentation = true
			resolved.Fragmentation = d
			resolved.FragmentationArmorDivisor = w.resolvedDamageNumeric(selector.WeaponFragmentationArmorDivisor,
				w.FragmentationArmorDivisor, tooltip)
			resolved.FragmentationType = strings.TrimSpace(w.Owner.resolveSelectorFor(w, selector.WeaponFragmentationType,
				w.FragmentationType, tooltip))
		}
	}
	return &resolved
}

// String returns the resolved damage formatted the way it appears on a sheet: the dice, the armor divisor in
// parentheses if it isn't 1, the damage type, and the fragmentation in brackets.
func (r *ResolvedWeaponDamage) String() string {
	var buffer strings.Builder
	if r.Dice.Count != 0 || r.Dice.Modifier != 0 {
		buffer.WriteString(FormatDice(r.Dice, r.useModifyingDicePlusAdds))
	}
	if r.ArmorDivisor != fxp.One {
		buffer.WriteByte('(')
		buffer.WriteString(r.ArmorDivisor.String())
		buffer.WriteByte(')')
	}
	if r.Type != "" {
		if buffer.Len() != 0 {
			buffer.WriteByte(' ')
		}
		buffer.WriteString(r.Type)
	}
	if r.HasFragmentation {
		if buffer.Len() != 0 {
			buffer.WriteByte(' ')
		}
		buffer.WriteByte('[')
		buffer.WriteString(FormatDice(r.Fragmentation, r.useModifyingDicePlusAdds))
		if r.FragmentationArmorDivisor != fxp.One {
			buffer.WriteByte('(')
			buffer.WriteString(r.FragmentationArmorDivisor.String())
			buffer.WriteByte(')')
		}
		if r.FragmentationType != "" {
			buffer.WriteByte(' ')
			buffer.WriteString(r.FragmentationType)
		}
		buffer.WriteByte(']')
	}
	return buffer.String()
}

// IsExplosiveDamageType reports whether a damage type carries the Explosion modifier (B104), i.e. an "ex" token, as in
// the "cr ex" of a grenade (BX414).
//
// Each whitespace-separated token is matched on its leading letters alone, because the damage types in the data
// libraries decorate the token in several ways -- "burn ex* rad sur", "cr ex/2", "ex," -- and every one of those is
// still an explosion. Matching only the leading letters keeps a longer word that merely starts with them, such as
// "exp", from counting.
func IsExplosiveDamageType(damageType string) bool {
	for token := range strings.FieldsSeq(strings.ToLower(damageType)) {
		i := 0
		for i < len(token) && token[i] >= 'a' && token[i] <= 'z' {
			i++
		}
		if token[:i] == "ex" {
			return true
		}
	}
	return false
}

// IsExplosive reports whether this damage is an explosion for the purposes of the explosion rules (BX414): its damage
// type carries the Explosion modifier, or it throws fragments.
func (r *ResolvedWeaponDamage) IsExplosive() bool {
	return IsExplosiveDamageType(r.Type) || r.HasFragmentation
}

// levels returns the number of levels the per-level base damage is multiplied by: those of the trait modifier holding
// the weapon when it says its weapons use its level and it has levels of its own, otherwise those of the weapon's
// owner, which is 0 for one that isn't leveled.
func (w *WeaponDamage) levels() int {
	if mod, ok := w.Owner.holdingModifier.(*TraitModifier); ok && mod.WeaponsUseLevel && !mod.UseLevelFromTrait && mod.IsLeveled() {
		return mod.CurrentLevel().AsInteger[int]()
	}
	switch t := w.Owner.Owner.(type) {
	case *Trait:
		if t.IsLeveled() {
			return t.CurrentLevel().AsInteger[int]()
		}
	case *Equipment:
		if t.IsLeveled() {
			return t.Level.AsInteger[int]()
		}
	}
	return 0
}

// ResolvedDamage returns the damage, fully resolved for the user's sw or thr, if possible. The result is kept as Weapon
// describes.
func (w *WeaponDamage) ResolvedDamage(tooltip *xbytes.InsertBuffer) string {
	if r := w.ResolveDamage(tooltip); r != nil {
		return r.String()
	}
	return w.String()
}

// multiplyDice returns the dice scaled by the given multiplier. Dice evaluate as ((sum of Count dice) + Modifier) *
// Multiplier, so scaling just Count and Modifier scales the whole result; scaling Multiplier as well would apply the
// multiplier a second time.
func multiplyDice(multiplier int, d dice.Dice) dice.Dice {
	d.Count *= multiplier
	d.Modifier *= multiplier
	return d
}

// halveForPhoenixFlame halves a damage bonus amount once for each of its per-level and per-die options, since the
// Phoenix Flame D3 progression's base damage has twice as many dice as the standard one. For a dice bonus only the
// modifier is halved, keeping "1d+2 per level" in step with "+2 per level"; a die is a die whatever the progression.
func halveForPhoenixFlame(bonus *WeaponBonus, amt fxp.Int) fxp.Int {
	if bonus.PerLevel {
		amt = amt.Div(fxp.Two)
	}
	if bonus.PerDie {
		amt = amt.Div(fxp.Two)
	}
	return amt
}

// addBonusDice folds the dice contributed by the damage bonuses into the base dice. Adding dice whose sides differ
// averages the two together, which rounds, so the dice are added in the order that averages as late and as rarely as
// possible: those with the base's sides come first, since adding them is exact, and the rest are grouped by their
// sides, each group summed exactly before it is averaged into the total. The order is fixed, so the result does not
// depend on the order the bonuses were collected in. Dice that take the total below zero leave no damage at all, as
// they do for the base damage itself.
func addBonusDice(base dice.Dice, bonusDice []BonusDice) dice.Dice {
	for i := range bonusDice {
		bonusDice[i].Dice = Roller.Normalize(bonusDice[i].Dice)
	}
	slices.SortFunc(bonusDice, func(a, b BonusDice) int {
		return cmp.Or(
			cmp.Compare(boolToInt(a.Sides != base.Sides), boolToInt(b.Sides != base.Sides)),
			compareBonusDice(a, b),
		)
	})
	var sub bool
	for i := 0; i < len(bonusDice); {
		group := dice.Dice{Sides: bonusDice[i].Sides, Multiplier: 1}
		var groupSub bool
		for ; i < len(bonusDice) && bonusDice[i].Sides == group.Sides; i++ {
			group, groupSub = addDice(group, bonusDice[i].Dice, groupSub, bonusDice[i].Sub)
		}
		base, sub = addDice(base, group, sub, groupSub)
	}
	if sub {
		return dice.Dice{Sides: 6, Multiplier: 1}
	}
	return base
}

func addDice(left, right dice.Dice, leftSub, rightSub bool) (d dice.Dice, sub bool) {
	if leftSub {
		left.Count = -left.Count
	}
	if rightSub {
		right.Count = -right.Count
	}
	if left.Sides > 1 && right.Sides > 1 && left.Sides != right.Sides {
		sides := min(left.Sides, right.Sides)
		average := fxp.FromInteger(sides + 1).Div(fxp.Two)
		averageLeft := fxp.FromInteger(left.Count * (left.Sides + 1)).Div(fxp.Two).Mul(fxp.FromInteger(left.Multiplier))
		averageRight := fxp.FromInteger(right.Count * (right.Sides + 1)).Div(fxp.Two).Mul(fxp.FromInteger(right.Multiplier))
		averageBoth := averageLeft + averageRight
		d = dice.Dice{
			Count:      averageBoth.Div(average).AsInteger[int](),
			Sides:      sides,
			Modifier:   averageBoth.Mod(average).Round().AsInteger[int]() + left.Modifier + right.Modifier,
			Multiplier: 1,
		}
	} else {
		d = dice.Dice{
			Count:      left.Count + right.Count,
			Sides:      max(left.Sides, right.Sides),
			Modifier:   left.Modifier + right.Modifier,
			Multiplier: left.Multiplier + right.Multiplier - 1,
		}
	}
	if d.Count < 0 {
		d.Count = -d.Count
		sub = true
	}
	return d, sub
}

func adjustDiceForPercentBonus(d dice.Dice, percent fxp.Int) dice.Dice {
	count := fxp.FromInteger(d.Count)
	modifier := fxp.FromInteger(d.Modifier)
	averagePerDie := fxp.FromInteger(d.Sides + 1).Div(fxp.Two)
	average := averagePerDie.Mul(count) + modifier
	modifier = modifier.Mul(fxp.Hundred + percent).Div(fxp.Hundred)
	if average < 0 {
		count = count.Mul(fxp.Hundred + percent).Div(fxp.Hundred).Max(0)
	} else {
		average = average.Mul(fxp.Hundred+percent).Div(fxp.Hundred) - modifier
		count = average.Div(averagePerDie).Floor().Max(0)
		modifier += (average - count.Mul(averagePerDie)).Round()
	}
	return dice.Dice{
		Count:      count.AsInteger[int](),
		Sides:      d.Sides,
		Modifier:   modifier.AsInteger[int](),
		Multiplier: d.Multiplier,
	}
}

func (w *WeaponDamage) formatDiceWithSub(s string, convertMods, following bool) string {
	d, sub := w.resolveDiceSpec(s)
	if base := FormatDice(d, convertMods); base != "0" {
		if sub {
			return "-" + base
		}
		if following && base[0] != '+' && base[0] != '-' {
			return "+" + base
		}
		return base
	}
	return ""
}

func (w *WeaponDamage) resolveDiceSpec(s string) (d dice.Dice, sub bool) {
	var ok bool
	if d, sub, ok = parsePotentialDiceSpec(s); ok {
		return d, sub
	}
	entity, self := w.scriptContext()
	var spec string
	spec, sub = diceSpecOfResult(ResolveScript(entity, self, s))
	return Roller.Parse(spec), sub
}

// DiceScriptError returns what stops the dice spec, one of the damage's own or one a selector override gives it, from
// resolving to dice, or "" when nothing does or it needs no script. Without an entity, only syntax errors are reported.
// A script's result is reported unless all of it is dice, although the damage uses whatever dice it starts with, since
// the rest, such as the ".5" of "3.5" or the " cut" of "2d+1 cut", is dropped without a word.
func (w *WeaponDamage) DiceScriptError(spec string) string {
	if strings.TrimSpace(spec) == "" {
		return ""
	}
	if _, _, ok := parsePotentialDiceSpec(spec); ok {
		return ""
	}
	entity, self := w.scriptContext()
	result, problem := scriptProblem(entity, self, "", spec, nil)
	if problem != "" || entity == nil {
		return problem
	}
	if diceSpec, _ := diceSpecOfResult(result); !isCompleteDiceSpec(diceSpec) {
		return fmt.Sprintf(i18n.Text("The script's result, %q, is not dice"), result)
	}
	return ""
}

// scriptContext returns the entity and self the scripts of the damage's dice specs run with.
func (w *WeaponDamage) scriptContext() (entity *Entity, self ScriptSelfProvider) {
	if w.Owner != nil {
		entity = w.Owner.Entity()
	}
	return entity, deferredNewScriptWeapon(w.Owner)
}

// diceSpecOfResult returns the dice spec a dice script's result gives, without its sign, and whether the dice are
// subtracted.
func diceSpecOfResult(value string) (spec string, sub bool) {
	spec = strings.TrimPrefix(strings.TrimSpace(value), "+")
	if sub = isDiceSubtraction(spec); sub {
		spec = spec[1:]
	}
	return spec, sub
}

// scriptError returns what stops the scripts of the damage's dice specs, as the selector overrides resolve them, from
// resolving to dice, one per line, each led by the name of its field: the base damage, the per-level damage, which is
// left out where baseDamageDice leaves it out but not without an entity, where the unresolved form String gives
// consults it, and the fragmentation. It isn't kept in the weapon's memo, since looking the memo up, which hashes the
// weapon, costs more than finding it afresh.
func (w *WeaponDamage) scriptError() string {
	var lines []string
	base := w.resolvedDamageString(selector.WeaponBaseDamageDice, w.Base, nil)
	if problem := w.DiceScriptError(base); problem != "" {
		lines = appendScriptError(lines, i18n.Text("Non-Leveled Damage Modifier"), problem)
	}
	if w.Owner == nil || w.Owner.Entity() == nil || w.levels() > 0 {
		perLevel := w.resolvedDamageString(selector.WeaponBaseDamageDicePerLevel, w.BaseLeveled, nil)
		if problem := w.DiceScriptError(perLevel); problem != "" {
			lines = appendScriptError(lines, i18n.Text("Leveled Damage Modifier"), problem)
		}
	}
	fragmentation := w.resolvedDamageString(selector.WeaponFragmentationDice, w.Fragmentation, nil)
	if problem := w.DiceScriptError(fragmentation); problem != "" {
		lines = appendScriptError(lines, i18n.Text("Fragmentation Base Damage"), problem)
	}
	return strings.Join(lines, "\n")
}

func parsePotentialDiceSpec(s string) (d dice.Dice, sub, ok bool) {
	spec := strings.TrimLeft(strings.TrimSpace(s), "+")
	if sub = isDiceSubtraction(spec); sub {
		spec = spec[1:]
	}
	if !isCompleteDiceSpec(spec) {
		return dice.Dice{}, false, false
	}
	d = Roller.Parse(spec)
	if spec == "0" || spec == "-0" {
		return d, false, true
	}
	empty := Roller.Normalize(dice.Dice{})
	if d != empty {
		return d, sub, true
	}
	return dice.Dice{}, false, false
}

// isCompleteDiceSpec reports whether the entire string is consumed by the dice grammar, i.e. an optional count,
// followed by an optional die marker and number of sides, followed by an optional signed modifier, followed by an
// optional multiplier. The dice parser stops at the first character it can't use and silently discards the remainder,
// so anything with leftover text has to be treated as a script expression instead: without this check, "2*self.level"
// would become a flat +2 and "1d+self.level" would become 1d, with the script never evaluated.
func isCompleteDiceSpec(s string) bool {
	i := skipDiceDigits(s, 0)
	if i < len(s) && (s[i] == 'd' || s[i] == 'D') {
		i = skipDiceDigits(s, i+1)
	}
	if i < len(s) && (s[i] == '+' || s[i] == '-') {
		i = skipDiceDigits(s, i+1)
	}
	if i < len(s) && (s[i] == 'x' || s[i] == 'X') {
		i = skipDiceDigits(s, i+1)
	}
	return i == len(s)
}

func skipDiceDigits(s string, i int) int {
	for i < len(s) && s[i] >= '0' && s[i] <= '9' {
		i++
	}
	return i
}

func isDiceSubtraction(s string) bool {
	if strings.HasPrefix(s, "-") {
		i := 1
		for i < len(s) && (s[i] >= '0' && s[i] <= '9') {
			i++
		}
		if i < len(s) && (s[i] == 'd' || s[i] == 'D') {
			return true
		}
	}
	return false
}
