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
	"encoding/json/jsontext"
	"encoding/json/v2"
	"fmt"
	"hash"
	"strings"

	"github.com/richardwilkes/gcs/v5/model/criteria"
	"github.com/richardwilkes/gcs/v5/model/fxp"
	"github.com/richardwilkes/gcs/v5/model/gurps/enums/feature"
	"github.com/richardwilkes/gcs/v5/model/gurps/enums/progression"
	"github.com/richardwilkes/gcs/v5/model/gurps/enums/wsel"
	"github.com/richardwilkes/gcs/v5/model/gurps/enums/wswitch"
	"github.com/richardwilkes/gcs/v5/model/nameable"
	"github.com/richardwilkes/toolbox/v2/i18n"
	"github.com/richardwilkes/toolbox/v2/xbytes"
	"github.com/richardwilkes/toolbox/v2/xhash"
)

var _ Bonus = &WeaponBonus{}

// extremeDamageBonusDice is the most dice a per-die damage bonus of the Brawling or Karate skill, or of the Sport form
// of either, counts under the Extreme Damage progression, which caps them at the +7 and +14 its article suggests
// (PY34:24).
var extremeDamageBonusDice = fxp.Seven

// addWeaponPercentBonus returns value increased by the given percentage of itself, with the increment floored (i.e.
// rounded toward negative infinity, so a -1.5 increment becomes -2). A percent of 0 returns value unchanged. This is
// the standard way weapon stat percentage bonuses are applied.
func addWeaponPercentBonus(value, percent fxp.Int) fxp.Int {
	if percent == 0 {
		return value
	}
	return value + value.Mul(percent).Div(fxp.Hundred).Floor()
}

// weaponAdjustment accumulates the weapon bonuses of one feature type, keeping the flat amounts apart from the
// percentages so that they can be applied in the standard order: the flat amounts first, then the percentage of the
// adjusted value. The zero value is no adjustment.
type weaponAdjustment struct {
	flat    fxp.Int
	percent fxp.Int
}

// applyTo returns value with this adjustment applied.
func (a weaponAdjustment) applyTo(value fxp.Int) fxp.Int {
	return addWeaponPercentBonus(value+a.flat, a.percent)
}

// weaponAdjustments collects the weapon bonuses of the given feature types in a single pass and accumulates them into
// one weaponAdjustment per type. A type with no matching bonus is absent from the map, which reads as the zero
// weaponAdjustment and so applies no change.
func (w *Weapon) weaponAdjustments(dieCount dieCountFunc, tooltip *xbytes.InsertBuffer, types ...feature.Type) map[feature.Type]weaponAdjustment {
	adjustments := make(map[feature.Type]weaponAdjustment, len(types))
	for _, bonus := range w.collectWeaponBonuses(dieCount, tooltip, types...) {
		amt := bonus.AdjustedAmountForWeapon(w)
		adj := adjustments[bonus.Type]
		if bonus.Percent {
			adj.percent += amt
		} else {
			adj.flat += amt
		}
		adjustments[bonus.Type] = adj
	}
	return adjustments
}

// weaponAdjustment is weaponAdjustments for a single feature type.
func (w *Weapon) weaponAdjustment(dieCount dieCountFunc, tooltip *xbytes.InsertBuffer, featureType feature.Type) weaponAdjustment {
	return w.weaponAdjustments(dieCount, tooltip, featureType)[featureType]
}

// WeaponBonus holds the data for an adjustment to weapon stats.
type WeaponBonus struct {
	WeaponBonusData
}

// WeaponBonusData holds the persisted data for an adjustment to weapon stats.
type WeaponBonusData struct { //nolint:govet // The field alignment here is poor, but kept to reduce diffs in the data
	Type feature.Type `json:"type"`
	FeatureSwitch
	Percent                        bool            `json:"percent,omitzero"`
	SelectionType                  wsel.Type       `json:"selection_type"`
	SwitchType                     wswitch.Type    `json:"switch_type,omitzero"`
	SwitchTypeValue                bool            `json:"switch_type_value,omitzero"`
	NameCriteria                   criteria.Text   `json:"name,omitzero"`
	SpecializationCriteria         criteria.Text   `json:"specialization,omitzero"`
	OptionalSpecializationCriteria criteria.Text   `json:"optional_specialization,omitzero"`
	RelativeLevelCriteria          criteria.Number `json:"level,omitzero"`
	UsageCriteria                  criteria.Text   `json:"usage,omitzero"`
	DamageTypeCriteria             criteria.Text   `json:"damage_type,omitzero"`
	TagsCriteria                   criteria.Text   `json:"tags,omitzero"`
	LeveledOwner                   LeveledOwner    `json:"-"`
	DieCount                       fxp.Int         `json:"-"`
	Amount                         fxp.Int         `json:"amount"`
	// Dice is the dice of a damage bonus, added to the weapon's damage dice alongside the flat Amount. Only a bonus of
	// type feature.WeaponBonus may carry dice; it is cleared for every other type when loaded.
	Dice       BonusDice `json:"dice,omitzero"`
	PerLevel   bool      `json:"leveled,omitzero"`
	PerDie     bool      `json:"per_die,omitzero"`
	BonusOwner `json:"-"`
	WeaponOwnerCriteria
}

// NewWeaponBonus creates a new weapon bonus of the given type, which must satisfy feature.Type.IsWeaponBonus.
func NewWeaponBonus(t feature.Type) *WeaponBonus {
	var w WeaponBonus
	w.Type = t
	w.SelectionType = wsel.WithRequiredSkill
	w.NameCriteria.Compare = criteria.IsText
	w.SpecializationCriteria.Compare = criteria.AnyText
	w.OptionalSpecializationCriteria.Compare = criteria.AnyText
	w.UsageCriteria.Compare = criteria.AnyText
	w.DamageTypeCriteria.Compare = criteria.AnyText
	w.TagsCriteria.Compare = criteria.AnyText
	w.Amount = fxp.One
	return &w
}

// FeatureType implements Feature.
func (w *WeaponBonus) FeatureType() feature.Type {
	return w.Type
}

// Clone implements Feature.
func (w *WeaponBonus) Clone() Feature {
	return clonePtr(w)
}

// AdjustedAmountForWeapon returns the adjusted amount for the given weapon. As a side effect, it records the weapon's
// die count, so AdjustedAmount reports the amount for the same weapon afterwards.
func (w *WeaponBonus) AdjustedAmountForWeapon(wpn *Weapon) fxp.Int {
	_, amt := w.AdjustedForWeapon(wpn)
	return amt
}

// AdjustedForWeapon returns the dice and the amount, both adjusted for the given weapon: multiplied by its die count
// when the bonus is per-die and by the level when it is per-level. As a side effect, it records the weapon's die count,
// so AdjustedAmount reports the amount for the same weapon afterwards.
func (w *WeaponBonus) AdjustedForWeapon(wpn *Weapon) (d BonusDice, amount fxp.Int) {
	if w.Type == feature.WeaponMinSTBonus || w.Type == feature.WeaponEffectiveSTBonus {
		// Can't call BaseDamageDice() here because that would cause an infinite loop, so we just don't permit use of
		// the per-die feature for this bonus.
		w.DieCount = fxp.One
	} else {
		w.DieCount = fxp.FromInteger(wpn.Damage.BaseDamageDice().Count)
	}
	return w.adjusted(w.DieCount, w.LeveledOwner)
}

// adjustedForDieCount is AdjustedForWeapon for base damage of the given number of dice.
func (w *WeaponBonus) adjustedForDieCount(dieCount fxp.Int) (d BonusDice, amount fxp.Int) {
	w.DieCount = dieCount
	return w.adjusted(dieCount, w.LeveledOwner)
}

// AdjustedAmount returns the amount, adjusted for the die count and level when the bonus is per-die or per-level.
func (w *WeaponBonus) AdjustedAmount() fxp.Int {
	_, amt := w.adjusted(w.DieCount, w.LeveledOwner)
	return amt
}

// resolveDieCount returns the die count to use for this bonus, only asking the supplier for it when the bonus actually
// scales per die, since resolving it means computing the weapon's base damage dice.
func (w *WeaponBonus) resolveDieCount(dieCount dieCountFunc) fxp.Int {
	if !w.PerDie {
		return fxp.One
	}
	return dieCount()
}

// countedDice returns how many of the given dice a per-die bonus counts: all of them, except that under the Extreme
// Damage progression a damage bonus of the Brawling or Karate skill, or of the Sport form of either, counts no more
// than extremeDamageBonusDice.
func (w *WeaponBonus) countedDice(dieCount fxp.Int) fxp.Int {
	if dieCount <= extremeDamageBonusDice || w.Type != feature.WeaponBonus {
		return dieCount
	}
	sk, ok := w.Owner().(*Skill)
	if !ok || sk == nil || SheetSettingsFor(EntityFromNode(sk)).DamageProgression != progression.ExtremeDamage {
		return dieCount
	}
	switch strings.ToLower(sk.NameWithReplacements()) {
	case "brawling", "brawling sport", "karate", "karate sport":
		return extremeDamageBonusDice
	default:
		return dieCount
	}
}

// adjusted returns the dice and the amount adjusted for the given die count and leveled owner, both scaled by the one
// factor those produce. Taking them as parameters rather than reading the DieCount/LeveledOwner scratch fields lets
// callers compute the adjusted values without mutating the shared bonus, which is not safe when the bonus may be read
// concurrently.
func (w *WeaponBonus) adjusted(dieCount fxp.Int, leveledOwner LeveledOwner) (d BonusDice, amount fxp.Int) {
	factor, ok := w.scaleFactor(dieCount, leveledOwner)
	if !ok {
		return BonusDice{}, 0
	}
	return w.Dice.scaled(factor), w.Amount.Mul(factor)
}

// scaleFactor returns the factor the bonus is multiplied by: the dice it counts (see countedDice) when the bonus is
// per-die and the leveled owner's level when it is per-level. It reports false when the die count or the level is
// negative, in which case the bonus contributes nothing.
func (w *WeaponBonus) scaleFactor(dieCount fxp.Int, leveledOwner LeveledOwner) (fxp.Int, bool) {
	factor := fxp.One
	if w.PerDie {
		if dieCount < 0 {
			return 0, false
		}
		factor = factor.Mul(w.countedDice(dieCount))
	}
	if w.PerLevel {
		if leveledOwner == nil {
			leveledOwner = w.DerivedLeveledOwner()
		}
		level := leveledOwner.CurrentLevel()
		if level < 0 {
			return 0, false
		}
		factor = factor.Mul(level)
	}
	return factor, true
}

// FillWithNameableKeys implements Feature. Only the criteria the selection consults contribute keys: the specialization
// criterion holds the usage except when selecting by required skill, where the usage criterion does, and the optional
// specialization is never consulted.
func (w *WeaponBonus) FillWithNameableKeys(m, existing map[string]string) {
	nameable.Extract(m, existing, w.SpecializationCriteria.Qualifier, w.DamageTypeCriteria.Qualifier)
	if w.SelectionType != wsel.ThisWeapon {
		nameable.Extract(m, existing, w.NameCriteria.Qualifier, w.TagsCriteria.Qualifier)
	}
	if w.SelectionType == wsel.WithRequiredSkill {
		nameable.Extract(m, existing, w.UsageCriteria.Qualifier)
	}
	if w.SelectionType == wsel.WithName {
		w.fillWithNameableKeys(m, existing)
	}
}

// SetLeveledOwner implements Bonus.
func (w *WeaponBonus) SetLeveledOwner(owner LeveledOwner) {
	w.LeveledOwner = owner
}

// AddToTooltip implements Bonus.
func (w *WeaponBonus) AddToTooltip(buffer *xbytes.InsertBuffer) {
	w.addToTooltip(w.DieCount, w.LeveledOwner, buffer)
}

// addToTooltip writes the tooltip using the given die count and leveled owner, so it has no dependence on the mutable
// DieCount/LeveledOwner scratch fields.
func (w *WeaponBonus) addToTooltip(dieCount fxp.Int, leveledOwner LeveledOwner, buffer *xbytes.InsertBuffer) {
	if buffer != nil {
		var buf strings.Builder
		buf.WriteByte('\n')
		buf.WriteString(w.parentName())
		buf.WriteString(" [")
		if w.Type == feature.WeaponSwitch {
			fmt.Fprintf(&buf, i18n.Text("%v set to %v"), w.SwitchType, w.SwitchTypeValue)
		} else {
			amt := FormatWeaponDamageBonus(w.Dice, w.Amount)
			adjustedAmt := FormatWeaponDamageBonus(w.adjusted(dieCount, leveledOwner))
			if w.Percent {
				amt += "%"
				adjustedAmt += "%"
			}
			counted := w.countedDice(dieCount)
			limited := w.PerDie && counted != dieCount
			switch {
			case limited && w.PerLevel:
				fmt.Fprintf(&buf, i18n.Text("%s (%s per die for at most %s dice, per level)"), adjustedAmt, amt, counted)
			case limited:
				fmt.Fprintf(&buf, i18n.Text("%s (%s per die for at most %s dice)"), adjustedAmt, amt, counted)
			case w.PerDie && w.PerLevel:
				fmt.Fprintf(&buf, i18n.Text("%s (%s per die, per level)"), adjustedAmt, amt)
			case w.PerDie:
				fmt.Fprintf(&buf, i18n.Text("%s (%s per die)"), adjustedAmt, amt)
			case w.PerLevel:
				fmt.Fprintf(&buf, i18n.Text("%s (%s per level)"), adjustedAmt, amt)
			default:
				buf.WriteString(amt)
			}
			buf.WriteString(i18n.Text(" to "))
			buf.WriteString(weaponBonusNoun(w.Type))
		}
		buf.WriteByte(']')
		buffer.WriteString(buf.String())
	}
}

// weaponBonusNoun returns what a weapon bonus of the type changes, such as "accuracy".
func weaponBonusNoun(featureType feature.Type) string {
	switch featureType {
	case feature.WeaponBonus:
		return i18n.Text("damage")
	case feature.WeaponAccBonus:
		return i18n.Text("accuracy")
	case feature.WeaponScopeAccBonus:
		return i18n.Text("scope accuracy")
	case feature.WeaponDRDivisorBonus:
		return i18n.Text("armor divisor")
	case feature.WeaponEffectiveSTBonus:
		return i18n.Text("effective ST")
	case feature.WeaponMinSTBonus:
		return i18n.Text("minimum ST")
	case feature.WeaponMinReachBonus:
		return i18n.Text("minimum reach")
	case feature.WeaponMaxReachBonus:
		return i18n.Text("maximum reach")
	case feature.WeaponHalfDamageRangeBonus:
		return i18n.Text("half-damage range")
	case feature.WeaponMinRangeBonus:
		return i18n.Text("minimum range")
	case feature.WeaponMaxRangeBonus:
		return i18n.Text("maximum range")
	case feature.WeaponBulkBonus:
		return i18n.Text("bulk")
	case feature.WeaponRecoilBonus:
		return i18n.Text("recoil")
	case feature.WeaponParryBonus:
		return i18n.Text("parry")
	case feature.WeaponBlockBonus:
		return i18n.Text("block")
	case feature.WeaponRofMode1ShotsBonus:
		return i18n.Text("shots per attack (mode 1)")
	case feature.WeaponRofMode1SecondaryBonus:
		return i18n.Text("secondary projectiles (mode 1)")
	case feature.WeaponRofMode2ShotsBonus:
		return i18n.Text("shots per attack (mode 2)")
	case feature.WeaponRofMode2SecondaryBonus:
		return i18n.Text("secondary projectiles (mode 2)")
	case feature.WeaponNonChamberShotsBonus:
		return i18n.Text("non-chamber shots")
	case feature.WeaponChamberShotsBonus:
		return i18n.Text("chamber shots")
	case feature.WeaponShotDurationBonus:
		return i18n.Text("shot duration")
	case feature.WeaponReloadTimeBonus:
		return i18n.Text("reload time")
	default:
		return ""
	}
}

// Describe implements Feature. A weapon switch describes the flag it sets, and any other weapon bonus the amount it
// gives. A relative skill level criterion that is "is anything", the default, is left out.
func (w *WeaponBonus) Describe(_ *Entity, replacements map[string]string, em func(string) string) string {
	if w.Type == feature.WeaponSwitch {
		flag := i18n.Text("%s flag", em(w.SwitchType.String()))
		value := i18n.Text("false")
		if w.SwitchTypeValue {
			value = i18n.Text("true")
		}
		return describeSwitchable(w.Switchable, i18n.Text("Sets %s to %s",
			w.describeWeapons(flag, replacements, em), em(value)))
	}
	var amount string
	if w.Type == feature.WeaponBonus {
		amount = FormatWeaponDamageBonus(w.Dice, w.Amount)
	} else {
		amount = w.Amount.StringWithSign()
	}
	if w.Percent && w.Dice.IsZero() {
		amount += "%"
	}
	text := em(amount)
	if w.PerDie && w.Type != feature.WeaponMinSTBonus && w.Type != feature.WeaponEffectiveSTBonus {
		text += i18n.Text(" per die")
	}
	if w.PerLevel {
		text += i18n.Text(" per level")
	}
	return describeSwitchable(w.Switchable, text+i18n.Text(" to ")+
		w.describeWeapons(weaponBonusNoun(w.Type), replacements, em))
}

// describeWeapons returns what the bonus changes on the weapons it selects, such as "this weapon's damage" or "the
// damage of weapons using Broadsword", followed by the criteria that narrow those weapons.
func (w *WeaponBonus) describeWeapons(noun string, replacements map[string]string, em func(string) string) string {
	switch w.SelectionType {
	case wsel.ThisWeapon:
		return describeThisWeapon(noun, w.SpecializationCriteria, w.DamageTypeCriteria, replacements, em)
	case wsel.WithName:
		return i18n.Text("the %s of %s", noun,
			describeNamedWeapons(w.NameCriteria, w.SpecializationCriteria, w.DamageTypeCriteria, w.TagsCriteria,
				&w.WeaponOwnerCriteria, replacements, em))
	default:
		return i18n.Text("the %s of %s", noun, describeSkillSelectedWeapons(w.NameCriteria, w.SpecializationCriteria,
			w.UsageCriteria, w.DamageTypeCriteria, w.TagsCriteria, w.RelativeLevelCriteria, replacements, em))
	}
}

// describeSkillSelectedWeapons returns how a feature names the weapons it selects by their required skill: the skill,
// with its specialization, followed by the usage, damage type, tags and relative skill level that narrow them, each
// left out when anything will do.
func describeSkillSelectedWeapons(name, specialization, usage, damageType, tags criteria.Text, level criteria.Number, replacements map[string]string, em func(string) string) string {
	text := describeTarget(i18n.Text("weapons using %s"), i18n.Text("weapons"), i18n.Text("whose skill name"), name,
		replacements, em) +
		describeSpecialization(specialization, criteria.Text{Compare: criteria.AnyText}, replacements, em) +
		describeWhose(i18n.Text("whose usage"), usage, replacements, em) +
		describeWhoseList(i18n.Text("whose damage type"), damageType, replacements, em) +
		describeTags(tags, replacements, em)
	if level.Compare != criteria.AnyNumber {
		text += i18n.Text(" whose relative skill level ") + level.String()
	}
	return text
}

// describeThisWeapon returns the noun as it applies to the weapon a feature belongs to, with the usage and damage type
// it requires.
func describeThisWeapon(noun string, usage, damageType criteria.Text, replacements map[string]string, em func(string) string) string {
	return i18n.Text("this weapon's %s", noun) + describeThisWeaponClauses(usage, damageType, replacements, em)
}

// describeThisWeaponClauses returns the clauses narrowing the weapon a feature belongs to by its usage and damage type,
// such as " when its usage is Thrown and its damage type is cut", or nothing when anything will do for both.
func describeThisWeaponClauses(usage, damageType criteria.Text, replacements map[string]string, em func(string) string) string {
	text := describeWhose(i18n.Text("when its usage"), usage, replacements, em)
	whose := i18n.Text("when its damage type")
	if text != "" {
		whose = i18n.Text("and its damage type")
	}
	return text + describeWhoseList(whose, damageType, replacements, em)
}

// describeNamedWeapons returns how a feature names the weapons it selects by name, usage, damage type, tags and owner
// criteria.
func describeNamedWeapons(name, usage, damageType, tags criteria.Text, owner *WeaponOwnerCriteria, replacements map[string]string, em func(string) string) string {
	return describeTarget(i18n.Text("weapons named %s"), i18n.Text("weapons"), i18n.Text("whose name"), name,
		replacements, em) + describeWhose(i18n.Text("whose usage"), usage, replacements, em) +
		describeWhoseList(i18n.Text("whose damage type"), damageType, replacements, em) +
		describeTags(tags, replacements, em) + owner.describe(replacements, em)
}

// Hash writes this object's contents into the hasher.
func (w *WeaponBonus) Hash(h hash.Hash) {
	if w == nil {
		xhash.Num8(h, uint8(255))
		return
	}
	xhash.Num8(h, w.Type)
	xhash.Bool(h, w.Switchable)
	xhash.Bool(h, w.Percent)
	xhash.Num8(h, w.SelectionType)
	xhash.Num8(h, w.SwitchType)
	xhash.Bool(h, w.SwitchTypeValue)
	w.NameCriteria.Hash(h)
	w.SpecializationCriteria.Hash(h)
	w.OptionalSpecializationCriteria.Hash(h)
	w.RelativeLevelCriteria.Hash(h)
	w.UsageCriteria.Hash(h)
	w.DamageTypeCriteria.Hash(h)
	w.TagsCriteria.Hash(h)
	w.WeaponOwnerCriteria.Hash(h)
	xhash.Num64(h, w.Amount)
	w.Dice.Hash(h)
	xhash.Bool(h, w.PerLevel)
	xhash.Bool(h, w.PerDie)
}

// MarshalJSONTo implements json.MarshalerTo.
func (w *WeaponBonus) MarshalJSONTo(enc *jsontext.Encoder) error {
	return json.MarshalEncode(enc, &w.WeaponBonusData)
}

// UnmarshalJSONFrom implements json.UnmarshalerFrom.
func (w *WeaponBonus) UnmarshalJSONFrom(dec *jsontext.Decoder) error {
	var content struct {
		WeaponBonusData
		OldPerDie bool `json:"per_level"`
	}
	if err := unmarshalWithLegacyTags(dec, &content, &content.TagsCriteria); err != nil {
		return err
	}
	w.WeaponBonusData = content.WeaponBonusData
	if !w.PerDie && content.OldPerDie {
		w.PerDie = true
	}
	if w.Type != feature.WeaponBonus {
		w.Dice = BonusDice{}
	} else if !w.Dice.IsZero() {
		// A percentage of the damage cannot be expressed in dice, so a hand-edited bonus carrying both is not a
		// percentage, just as entering dice in the editor turns the percentage option off. Left set, the flag would be
		// ignored when the damage is resolved but still shown in the tooltip and the editor.
		w.Percent = false
	}
	return nil
}
