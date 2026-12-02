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
	"testing"

	"github.com/richardwilkes/gcs/v5/model/gurps"
	"github.com/richardwilkes/gcs/v5/ux/uxtest"
	"github.com/richardwilkes/toolbox/v2/check"
)

// TestWeaponEditorFragmentationFieldsFollowTheDice verifies that the fragmentation armor divisor and type fields, whose
// values are dropped unless the weapon has fragmentation dice of its own, can only be used while it has some.
func TestWeaponEditorFragmentationFieldsFollowTheDice(t *testing.T) {
	for _, melee := range []bool{true, false} {
		c := check.New(t)
		sheet := newTestSheetForTemplate(t)
		trait := gurps.NewTrait(sheet.Entity(), nil, false)
		weapon := gurps.NewWeapon(trait, melee)
		trait.Weapons = []*gurps.Weapon{weapon}
		var we weaponEditor
		e, content := buildEditorContent(sheet, weapon, we.initWeaponEditor)
		var dice, fragType *StringField
		for _, field := range uxtest.PanelsOfType[*StringField](content) {
			switch field.undoTitle {
			case "Fragmentation Base Damage":
				dice = field
			case "Fragmentation Type":
				fragType = field
			}
		}
		var divisor *DecimalField
		for _, field := range uxtest.PanelsOfType[*DecimalField](content) {
			if field.undoTitle == "Fragmentation Armor Divisor" {
				divisor = field
			}
		}
		if dice == nil || fragType == nil || divisor == nil {
			t.Fatal("the weapon editor is missing one of its fragmentation fields")
		}
		c.False(divisor.Enabled(), "without fragmentation dice, there is nothing for an armor divisor to apply to")
		c.False(fragType.Enabled(), "nor a type")

		dice.SetText("2d")
		c.Equal("2d", e.editorData.Damage.Fragmentation, "precondition: the field edits the fragmentation dice")
		c.True(divisor.Enabled(), "fragmentation dice can have an armor divisor")
		c.True(fragType.Enabled(), "and a type")
		divisor.SetText("2")
		fragType.SetText("cut")
		c.Equal("cut", e.editorData.Damage.FragmentationType, "precondition: the type field edits the type")
		c.True(e.isModified())

		dice.SetText(" ")
		c.Equal("", e.editorData.Damage.Fragmentation, "blank fragmentation dice are none at all")
		c.False(divisor.Enabled(), "taking the dice away takes away the use of the armor divisor")
		c.False(fragType.Enabled(), "and the type")
		c.False(e.isModified(), "and leaves the weapon as it started")
	}
}

// TestWeaponEditorChecksTheScriptsAsEdited verifies that the weapon editor checks the scripts of its fields on the
// weapon as edited, rather than finding what a check made before another of its fields was edited got from them.
func TestWeaponEditorChecksTheScriptsAsEdited(t *testing.T) {
	const script = `self.usage.length > 5 ? nosuch : "1d"`
	for _, tc := range []struct {
		field string
		set   func(w *gurps.Weapon)
	}{
		{field: "Notes", set: func(w *gurps.Weapon) { w.UsageNotes = "<script>" + script + "</script>" }},
		{field: "Non-Leveled Damage Modifier", set: func(w *gurps.Weapon) { w.Damage.Base = script }},
		{field: "Leveled Damage Modifier", set: func(w *gurps.Weapon) { w.Damage.BaseLeveled = script }},
		{field: "Fragmentation Base Damage", set: func(w *gurps.Weapon) { w.Damage.Fragmentation = script }},
	} {
		c := check.New(t)
		sheet := newTestSheetForTemplate(t)
		trait := gurps.NewTrait(sheet.Entity(), nil, false)
		weapon := gurps.NewWeapon(trait, true)
		weapon.Usage = "Swing"
		tc.set(weapon)
		trait.Weapons = []*gurps.Weapon{weapon}
		var we weaponEditor
		e, content := buildEditorContent(sheet, weapon, we.initWeaponEditor)
		var row *scriptFieldRow
		for _, field := range uxtest.PanelsOfType[*StringField](content) {
			if field.undoTitle != tc.field {
				continue
			}
			if r, ok := field.Parent().Self.(*scriptFieldRow); ok {
				row = r
			}
		}
		if row == nil {
			t.Fatalf("%s: the weapon editor must check the field in a script field row", tc.field)
		}
		c.Equal("", row.message, "%s: precondition: the script resolves for a usage of five letters", tc.field)
		e.editorData.Usage = "Thrusting"
		row.refresh()
		c.True(strings.HasPrefix(row.message, "ReferenceError"), "%s: the check reads the usage as edited: %q",
			tc.field, row.message)
	}
}

// TestWeaponEditorJetSetsRateOfFire verifies that applying a ranged weapon's editor gives its rate of fire the state of
// the Jet check box, which edits its accuracy, so that clearing the box leaves the weapon no longer a jet.
func TestWeaponEditorJetSetsRateOfFire(t *testing.T) {
	c := check.New(t)
	w := gurps.NewWeapon(gurps.NewTrait(nil, nil, false), false)
	w.RateOfFire.Jet = true
	w.Accuracy.Jet = false // As clearing the check box leaves it.
	var we weaponEditor
	we.preApply(w)
	c.False(w.Accuracy.Jet, "the check box stays clear")
	c.False(w.RateOfFire.Jet, "and the rate of fire follows it")
}

// TestWeaponEditorDefaultsOfASpellsAttack verifies that the defaults of an attack belong to a spell, which a spell
// default can then select by the power source of, only when the attack is a spell's.
func TestWeaponEditorDefaultsOfASpellsAttack(t *testing.T) {
	sheet := newTestSheetForTemplate(t)
	entity := sheet.Entity()
	for _, tc := range []struct {
		name  string
		owner gurps.WeaponOwner
		spell bool
	}{
		{name: "trait", owner: gurps.NewTrait(entity, nil, false)},
		{name: "spell", owner: gurps.NewSpell(entity, nil, false), spell: true},
	} {
		c := check.New(t)
		var we weaponEditor
		_, content := buildEditorContent(sheet, gurps.NewWeapon(tc.owner, true), we.initWeaponEditor)
		p, ok := uxtest.FirstPanelOfType[*defaultsPanel](content)
		c.True(ok, "%s: the attack's editor has defaults", tc.name)
		if ok {
			c.Equal(tc.spell, p.ownerIsSpell, "%s: which belong to a spell only for a spell's attack", tc.name)
		}
	}
}
