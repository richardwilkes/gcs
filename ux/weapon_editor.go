// Copyright (c) 1998-2026 by Richard A. Wilkes. All rights reserved.
//
// This Source Code Form is subject to the terms of the Mozilla Public
// License, version 2.0. If a copy of the MPL was not distributed with
// this file, You can obtain one at http://mozilla.org/MPL/2.0/.
//
// This Source Code Form is "Incompatible With Secondary Licenses", as
// defined by the Mozilla Public License, version 2.0.

package ux

import (
	"strings"

	"github.com/richardwilkes/gcs/v5/model/fxp"
	"github.com/richardwilkes/gcs/v5/model/gurps"
	"github.com/richardwilkes/gcs/v5/model/gurps/attack"
	"github.com/richardwilkes/gcs/v5/model/gurps/enums/stdmg"
	"github.com/richardwilkes/gcs/v5/model/nameable"
	"github.com/richardwilkes/toolbox/v2/i18n"
	"github.com/richardwilkes/unison"
	"github.com/richardwilkes/unison/enums/align"
	"github.com/richardwilkes/unison/enums/check"
)

type weaponEditor struct {
	jetCheckBox           *CheckBox
	panelsControlledByJet []unison.Paneler
}

// EditWeapon displays the editor for a weapon.
func EditWeapon(owner Rebuildable, w *gurps.Weapon) {
	var we weaponEditor
	displayEditor(owner, w, weaponSVG(w.IsMelee()), "md:User%20Guide/Melee%20and%20Ranged%20Weapons", nil,
		we.initWeaponEditor, we.preApply)
}

func (we *weaponEditor) initWeaponEditor(e *editor[*gurps.Weapon, *gurps.Weapon], content *unison.Panel) func() {
	w := e.editorData
	empty := unison.NewLabel()
	empty.SetTitle(" ")
	content.AddChild(empty)
	addCheckBox(content, i18n.Text("Hide"), &w.Hide)
	we.addUsageBlock(w, content)
	if w.IsMelee() {
		we.addParryBlock(w, content)
		we.addBlockBlock(w, content)
		we.addDamageBlock(w, content)
		we.addReachBlock(w, content)
	} else {
		we.addAccuracyBlock(w, content)
		we.addDamageBlock(w, content)
		we.addRangeBlock(w, content)
		we.addRateOfFireBlock(w, content)
		we.addShotsBlock(w, content)
		we.addBulkBlock(w, content)
		we.addRecoilBlock(w, content)
	}
	we.addStrengthBlock(w, content)
	// A weapon edited from its item's editor, or from that of the item's modifier holding it, takes the substitutions
	// the item's editor holds, which may not be applied yet.
	var names nameable.Accesser = w
	if parent, ok := e.owner.(interface{ pendingNameables() nameable.Accesser }); ok {
		if pending := parent.pendingNameables(); pending != nil {
			names = pending
		}
	}
	// A spell's attack may default to a spell of the same power source as that spell.
	sp, ownerIsSpell := w.Owner.(*gurps.Spell)
	content.AddChild(newDefaultsPanel(gurps.EntityFromNode(w), names, &w.Defaults, ownerIsSpell && sp != nil))
	if w.IsRanged() {
		we.jetCheckBox.OnSet = func() {
			state := we.jetCheckBox.State == check.Off
			for _, p := range we.panelsControlledByJet {
				p.AsPanel().SetEnabled(state)
			}
		}
		we.jetCheckBox.OnSet()
	}
	return nil
}

func (we *weaponEditor) addUsageBlock(w *gurps.Weapon, content *unison.Panel) {
	addLabelAndStringField(content, i18n.Text("Usage"), "", &w.Usage)
	addNotesLabelAndField(content, &w.UsageNotes,
		func() string { return readApart(w, (*gurps.Weapon).UsageNotesScriptError) })
}

func (we *weaponEditor) addParryBlock(w *gurps.Weapon, content *unison.Panel) {
	parry := &w.Parry
	on := addCheckBox(content, i18n.Text("Parry"), &parry.CanParry)
	on.SetLayoutData(&unison.FlexLayoutData{
		HAlign: align.End,
		VAlign: align.Middle,
	})
	wrapper := unison.NewPanel()
	wrapper.SetLayout(&unison.FlexLayout{
		Columns:  3,
		HSpacing: unison.StdHSpacing,
		VSpacing: unison.StdVSpacing,
		VAlign:   align.Middle,
	})
	content.AddChild(wrapper)
	text := i18n.Text("Parry Modifier")
	field := addDecimalField(wrapper, nil, "", text, text, &parry.Modifier, -fxp.Thousand, fxp.Thousand, true)
	fencing := addCheckBox(wrapper, i18n.Text("Fencing"), &parry.Fencing)
	unbalanced := addCheckBox(wrapper, i18n.Text("Unbalanced"), &parry.Unbalanced)
	on.OnSet = func() {
		field.SetEnabled(on.State == check.On)
		fencing.SetEnabled(on.State == check.On)
		unbalanced.SetEnabled(on.State == check.On)
	}
	on.OnSet()
}

func (we *weaponEditor) addBlockBlock(w *gurps.Weapon, content *unison.Panel) {
	block := &w.Block
	on := addCheckBox(content, i18n.Text("Block"), &block.CanBlock)
	on.SetLayoutData(&unison.FlexLayoutData{
		HAlign: align.End,
		VAlign: align.Middle,
	})
	text := i18n.Text("Block Modifier")
	blockField := addDecimalField(content, nil, "", text, text, &block.Modifier, -fxp.Thousand, fxp.Thousand, true)
	on.OnSet = func() {
		blockField.SetEnabled(on.State == check.On)
	}
	on.OnSet()
}

func (we *weaponEditor) addDamageBlock(w *gurps.Weapon, content *unison.Panel) {
	damage := &w.Damage
	diceScriptError := func(spec *string) func() string {
		return func() string {
			return readApart(w, func(edited *gurps.Weapon) string { return edited.Damage.DiceScriptError(*spec) })
		}
	}
	wrapper, _ := addFillWrapper(content, i18n.Text("Damage"), 4)
	strengthBasis := addPopup(wrapper, filteredDamageOptions(), &damage.StrengthType)
	strengthBasis.Accessibility.Name = i18n.Text("Damage Strength Basis")
	addCheckBox(wrapper, i18n.Text("Leveled"), &damage.Leveled)

	wrapper, _ = addFillWrapper(content, "", 2)
	addLabelAndDecimalField(wrapper, nil, "", i18n.Text("Multiply ST used for sw or thr damage calculation by"), "",
		&damage.StrengthMultiplier, fxp.Tenth, fxp.BillionMinusOne)

	// The damage modifiers' labels have no text, so a script error's mark stands alone in the label column.
	wrapper, label := addFillWrapper(content, "", 2)
	text := i18n.Text("Non-Leveled Damage Modifier")
	base := addScriptField(wrapper, label, nil, "", text, text,
		func() string { return damage.Base },
		func(s string) { damage.Base = strings.TrimSpace(s) },
		diceScriptError(&damage.Base), false)
	wrapper.AddChild(NewFieldTrailingHint(base, i18n.Text("(unaffected by levels)"), false))

	wrapper, label = addFillWrapper(content, "", 2)
	text = i18n.Text("Leveled Damage Modifier")
	leveled := addScriptField(wrapper, label, nil, "", text, text,
		func() string { return damage.BaseLeveled },
		func(s string) { damage.BaseLeveled = strings.TrimSpace(s) },
		diceScriptError(&damage.BaseLeveled), false)
	wrapper.AddChild(NewFieldTrailingHint(leveled, i18n.Text("per level"), false))

	wrapper, _ = addFillWrapper(content, "", 2)
	text = i18n.Text("Damage Modifier Per Die")
	perDie := addDecimalField(wrapper, nil, "", text, text, &damage.ModifierPerDie, -fxp.BillionMinusOne,
		fxp.BillionMinusOne, true)
	wrapper.AddChild(NewFieldTrailingHint(perDie, i18n.Text("per die"), false))

	wrapper, _ = addFillWrapper(content, "", 4)
	armorDivisor := i18n.Text("Armor Divisor")
	addLabelAndDecimalField(wrapper, nil, "", armorDivisor, armorDivisor, &damage.ArmorDivisor, 0, fxp.MillionMinusOne)
	typeText := i18n.Text("Type")
	text = i18n.Text("Damage Type")
	wrapper.AddChild(NewFieldTrailingLabel(typeText, false))
	addStringField(wrapper, text, text, &damage.Type)

	wrapper, label = addFillWrapper(content, i18n.Text("Fragmentation"), 5)
	text = i18n.Text("Fragmentation Base Damage")
	var fragArmorDivisor *DecimalField
	var fragType *StringField
	// A fragmentation armor divisor and type apply only to fragmentation dice of the weapon's own and are dropped
	// without them (see attack.DamageData.Normalize), so their fields are only usable once there are some.
	adjustFragFields := func() {
		enabled := damage.Fragmentation != ""
		fragArmorDivisor.SetEnabled(enabled)
		fragType.SetEnabled(enabled)
	}
	addScriptField(wrapper, label, nil, "", text, text,
		func() string { return damage.Fragmentation },
		func(s string) {
			damage.Fragmentation = strings.TrimSpace(s)
			adjustFragFields()
		},
		diceScriptError(&damage.Fragmentation), false)
	wrapper.AddChild(NewFieldTrailingLabel(armorDivisor, false))
	// The fragmentation fields follow the same "Armor Divisor" and "Type" labels the damage fields do, which would
	// leave a screen reader with two of each, so they are named in full.
	text = i18n.Text("Fragmentation Armor Divisor")
	fragArmorDivisor = addDecimalField(wrapper, nil, "", text, text, &damage.FragmentationArmorDivisor, 0,
		fxp.MillionMinusOne, false)
	fragArmorDivisor.Accessibility.Name = text
	wrapper.AddChild(NewFieldTrailingLabel(typeText, false))
	text = i18n.Text("Fragmentation Type")
	fragType = addStringField(wrapper, text, text, &damage.FragmentationType)
	fragType.Accessibility.Name = text
	adjustFragFields()
}

func filteredDamageOptions() []stdmg.Option {
	options := stdmg.Options
	filtered := make([]stdmg.Option, 0, len(options))
	for _, opt := range options {
		if opt != stdmg.OldLeveledThrust && opt != stdmg.OldLeveledSwing {
			filtered = append(filtered, opt)
		}
	}
	return filtered
}

func (we *weaponEditor) addReachBlock(w *gurps.Weapon, content *unison.Panel) {
	reach := &w.Reach
	wrapper, _ := addFlowWrapper(content, i18n.Text("Reach"), 3)
	text := i18n.Text("Maximum Reach")
	addDecimalField(wrapper, nil, "", text, text, &reach.Max, 0, fxp.Thousand, false)
	wrapper.AddChild(NewFieldInteriorLeadingLabel(i18n.Text("Minimum"), false))
	text = i18n.Text("Minimum Reach")
	addDecimalField(wrapper, nil, "", text, text, &reach.Min, 0, fxp.Thousand, false)
	wrapper, _ = addFlowWrapper(content, "", 2)
	addCheckBox(wrapper, i18n.Text("Close Combat"), &reach.CloseCombat)
	addCheckBox(wrapper, i18n.Text("Reach Change Requires Ready"), &reach.ChangeRequiresReady)
}

func (we *weaponEditor) addAccuracyBlock(w *gurps.Weapon, content *unison.Panel) {
	accuracy := &w.Accuracy
	wrapper, _ := addFlowWrapper(content, i18n.Text("Accuracy"), 4)
	text := i18n.Text("Weapon Accuracy")
	base := addDecimalField(wrapper, nil, "", text, text, &accuracy.Base, 0, fxp.MillionMinusOne, false)
	wrapper.AddChild(NewFieldInteriorLeadingLabel(i18n.Text("Scope"), false))
	text = i18n.Text("Scope Accuracy")
	scope := addDecimalField(wrapper, nil, "", text, text, &accuracy.Scope, 0, fxp.MillionMinusOne, false)
	we.jetCheckBox = addCheckBox(wrapper, i18n.Text("Jet"), &accuracy.Jet)
	we.panelsControlledByJet = append(we.panelsControlledByJet, base, scope)
}

func (we *weaponEditor) addRangeBlock(w *gurps.Weapon, content *unison.Panel) {
	weaponRange := &w.Range
	wrapper, _ := addFlowWrapper(content, i18n.Text("Range"), 5)
	text := i18n.Text("Maximum Range")
	addDecimalField(wrapper, nil, "", text, text, &weaponRange.Max, 0, fxp.BillionMinusOne, false)
	wrapper.AddChild(NewFieldInteriorLeadingLabel(i18n.Text("½ Damage"), false))
	text = i18n.Text("½ Damage Range")
	addDecimalField(wrapper, nil, "", text, text, &weaponRange.HalfDamage, 0, fxp.BillionMinusOne, false)
	text = i18n.Text("Minimum Range")
	wrapper.AddChild(NewFieldInteriorLeadingLabel(i18n.Text("Minimum"), false))
	addDecimalField(wrapper, nil, "", text, text, &weaponRange.Min, 0, fxp.BillionMinusOne, false)
	wrapper, _ = addFlowWrapper(content, "", 2)
	addCheckBox(wrapper, i18n.Text("Muscle-powered"), &weaponRange.MusclePowered)
	addCheckBox(wrapper, i18n.Text("Ranges are in miles"), &weaponRange.InMiles)
}

func (we *weaponEditor) addRateOfFireBlock(w *gurps.Weapon, content *unison.Panel) {
	rof := &w.RateOfFire
	we.addRateOfFireModeBlock(content, &rof.Mode1, 1)
	we.addRateOfFireModeBlock(content, &rof.Mode2, 2)
}

func (we *weaponEditor) addRateOfFireModeBlock(content *unison.Panel, mode *attack.RoFMode, modeNum int) {
	var wrapper *unison.Panel
	if modeNum == 1 {
		wrapper, _ = addFlowWrapper(content, i18n.Text("Rate of Fire"), 5)
	} else {
		wrapper, _ = addFlowWrapper(content, "", 5)
	}
	wrapper.AddChild(NewFieldLeadingLabel(i18n.Text("Mode %d", modeNum), false))
	// The row reads as a sentence, so the labels around the fields are not their names: the first would be called
	// "Mode 1" and the second "per attack with".
	text := i18n.Text("Shots Per Attack")
	spa := addDecimalField(wrapper, nil, "", text, text, &mode.ShotsPerAttack, 0, fxp.MillionMinusOne, false)
	spa.Accessibility.Name = i18n.Text("Mode %d Shots Per Attack", modeNum)
	wrapper.AddChild(NewFieldTrailingHint(spa, i18n.Text("per attack with"), false))
	text = i18n.Text("Secondary Projectiles")
	sp := addDecimalField(wrapper, nil, "", text, text, &mode.SecondaryProjectiles, 0, fxp.MillionMinusOne, false)
	sp.Accessibility.Name = i18n.Text("Mode %d Secondary Projectiles", modeNum)
	wrapper.AddChild(NewFieldTrailingHint(sp, i18n.Text("secondary projectiles"), false))
	wrapper, _ = addFlowWrapper(content, "", 2)
	auto := addCheckBox(wrapper, i18n.Text("Fully Automatic Only"), &mode.FullAutoOnly)
	hccb := addCheckBox(wrapper, i18n.Text("High-cyclic Controlled Bursts"), &mode.HighCyclicControlledBursts)
	we.panelsControlledByJet = append(we.panelsControlledByJet, spa, auto, sp, hccb)
}

func (we *weaponEditor) addShotsBlock(w *gurps.Weapon, content *unison.Panel) {
	shots := &w.Shots
	text := i18n.Text("Shots")
	wrapper, _ := addFlowWrapper(content, text, 5)
	addDecimalField(wrapper, nil, "", text, text, &shots.Count, 0, fxp.MillionMinusOne, false)
	text = i18n.Text("In Chamber")
	wrapper.AddChild(NewFieldInteriorLeadingLabel(text, false))
	addDecimalField(wrapper, nil, "", text, text, &shots.InChamber, 0, fxp.Thousand, false)
	wrapper.AddChild(NewFieldInteriorLeadingLabel(i18n.Text("Duration"), false))
	text = i18n.Text("Shot Duration")
	addDecimalField(wrapper, nil, "", text, text, &shots.Duration, 0, fxp.Thousand, false)
	wrapper, _ = addFlowWrapper(content, "", 4)
	text = i18n.Text("Reload Time")
	addLabelAndDecimalField(wrapper, nil, "", text, text, &shots.ReloadTime, 0, fxp.Thousand)
	addCheckBox(wrapper, i18n.Text("Per Shot"), &shots.ReloadTimeIsPerShot)
	addCheckBox(wrapper, i18n.Text("Thrown Weapon"), &shots.Thrown)
}

func (we *weaponEditor) addBulkBlock(w *gurps.Weapon, content *unison.Panel) {
	bulk := &w.Bulk
	wrapper, _ := addFlowWrapper(content, i18n.Text("Bulk"), 4)
	text := i18n.Text("Normal Bulk")
	addDecimalField(wrapper, nil, "", text, text, &bulk.Normal, -fxp.Thousand, 0, false)
	wrapper.AddChild(NewFieldInteriorLeadingLabel(i18n.Text("For Giants"), false))
	text = i18n.Text("Giant Bulk")
	addDecimalField(wrapper, nil, "", text, text, &bulk.Giant, -fxp.Thousand, 0, false)
	addCheckBox(wrapper, i18n.Text("Retracting Stock"), &bulk.RetractingStock)
}

func (we *weaponEditor) addRecoilBlock(w *gurps.Weapon, content *unison.Panel) {
	recoil := &w.Recoil
	wrapper, _ := addFlowWrapper(content, i18n.Text("Recoil"), 3)
	text := i18n.Text("Shot Recoil")
	addDecimalField(wrapper, nil, "", text, text, &recoil.Shot, 0, fxp.Thousand, false)
	wrapper.AddChild(NewFieldInteriorLeadingLabel(i18n.Text("For Slugs"), false))
	text = i18n.Text("Slug Recoil")
	addDecimalField(wrapper, nil, "", text, text, &recoil.Slug, 0, fxp.Thousand, false)
}

func (we *weaponEditor) addStrengthBlock(w *gurps.Weapon, content *unison.Panel) {
	strength := &w.Strength
	text := i18n.Text("Minimum ST")
	wrapper, _ := addFlowWrapper(content, text, 3)
	addDecimalField(wrapper, nil, "", text, text, &strength.Min, 0, fxp.MillionMinusOne, false)
	addCheckBox(wrapper, i18n.Text("Two-handed"), &strength.TwoHanded)
	addCheckBox(wrapper, i18n.Text("Two-handed & unready"), &strength.TwoHandedUnready)
	if w.IsRanged() {
		wrapper, _ = addFlowWrapper(content, "", 3)
		addCheckBox(wrapper, i18n.Text("Has bipod"), &strength.Bipod)
		addCheckBox(wrapper, i18n.Text("Mounted"), &strength.Mounted)
		addCheckBox(wrapper, i18n.Text("Uses a musket rest"), &strength.MusketRest)
	}
}

func (we *weaponEditor) preApply(w *gurps.Weapon) {
	w.RateOfFire.Jet = w.Accuracy.Jet
	w.Validate()
}
