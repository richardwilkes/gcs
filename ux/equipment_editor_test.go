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
	"slices"
	"testing"

	"github.com/richardwilkes/gcs/v5/model/fxp"
	"github.com/richardwilkes/gcs/v5/model/gurps"
	"github.com/richardwilkes/gcs/v5/model/gurps/enums/emcost"
	"github.com/richardwilkes/gcs/v5/model/gurps/enums/emweight"
	"github.com/richardwilkes/gcs/v5/ux/uxtest"
	"github.com/richardwilkes/toolbox/v2/check"
	"github.com/richardwilkes/toolbox/v2/i18n"
	"github.com/richardwilkes/toolbox/v2/tid"
	"github.com/richardwilkes/unison"
)

// newEditorEquipment creates a piece of equipment carrying a single non-container modifier, then returns both it and
// an editor data overlay copied from it, mirroring what displayEditor() hands to the equipment editor.
func newEditorEquipment(mutate func(e *gurps.Equipment, mod *gurps.EquipmentModifier)) (*gurps.Equipment, *gurps.EquipmentEditData) {
	equipment := gurps.NewEquipment(nil, nil, false)
	equipment.Name = "Test Item"
	equipment.Quantity = fxp.One
	equipment.Level = fxp.One
	mod := gurps.NewEquipmentModifier(nil, nil, false)
	mod.Name = "Test Modifier"
	mutate(equipment, mod)
	equipment.Modifiers = []*gurps.EquipmentModifier{mod}
	var data gurps.EquipmentEditData
	data.CopyFrom(equipment)
	return equipment, &data
}

// TestExtendedPreviewsFollowTheEdits verifies that both previews follow what is typed into the editor -- the level a
// "per level" modifier and the weight a "per pound" one is multiplied by, the quantity, and whether a modifier is
// enabled -- rather than the unedited target, which they leave untouched, and agree with what the sheet shows once the
// edits are applied.
func TestExtendedPreviewsFollowTheEdits(t *testing.T) {
	for _, tc := range []struct {
		name                 string
		setup                func(e *gurps.Equipment, mod *gurps.EquipmentModifier)
		edit                 func(data *gurps.EquipmentEditData)
		value, editedValue   fxp.Int
		weight, editedWeight fxp.Weight
	}{
		{
			name: "per level cost follows the edited level",
			setup: func(e *gurps.Equipment, mod *gurps.EquipmentModifier) {
				e.BaseValue = "100"
				mod.CostType = emcost.Original
				mod.CostAmount = "+10"
				mod.CostIsPerLevel = true
			},
			edit:        func(data *gurps.EquipmentEditData) { data.Level = fxp.FromInteger(3) },
			value:       fxp.FromInteger(110),
			editedValue: fxp.FromInteger(130),
		},
		{
			name: "per pound cost follows the edited weight",
			setup: func(e *gurps.Equipment, mod *gurps.EquipmentModifier) {
				e.BaseValue = "100"
				e.BaseWeight = "2 lb"
				mod.CostType = emcost.Original
				mod.CostAmount = "+10"
				mod.CostIsPerPound = true
			},
			edit:         func(data *gurps.EquipmentEditData) { data.BaseWeight = "5 lb" },
			value:        fxp.FromInteger(120),
			editedValue:  fxp.FromInteger(150),
			weight:       fxp.WeightFromInteger(2, fxp.Pound),
			editedWeight: fxp.WeightFromInteger(5, fxp.Pound),
		},
		{
			name: "per level weight follows the edited level",
			setup: func(e *gurps.Equipment, mod *gurps.EquipmentModifier) {
				e.BaseWeight = "2 lb"
				mod.WeightType = emweight.Original
				mod.WeightAmount = "+1 lb"
				mod.WeightIsPerLevel = true
			},
			edit:         func(data *gurps.EquipmentEditData) { data.Level = fxp.FromInteger(3) },
			weight:       fxp.WeightFromInteger(3, fxp.Pound),
			editedWeight: fxp.WeightFromInteger(5, fxp.Pound),
		},
		{
			name: "a disabled modifier drops out",
			setup: func(e *gurps.Equipment, mod *gurps.EquipmentModifier) {
				e.BaseValue = "100"
				e.BaseWeight = "2 lb"
				mod.CostType = emcost.Original
				mod.CostAmount = "+10"
				mod.CostIsPerPound = true
				mod.WeightType = emweight.Original
				mod.WeightAmount = "+1 lb"
				mod.WeightIsPerLevel = true
			},
			edit: func(data *gurps.EquipmentEditData) { data.Modifiers[0].SetDisabled(true) },
			// The modifier adds a pound, so the per-pound cost multiplier is 3, not 2.
			value:        fxp.FromInteger(130),
			editedValue:  fxp.FromInteger(100),
			weight:       fxp.WeightFromInteger(3, fxp.Pound),
			editedWeight: fxp.WeightFromInteger(2, fxp.Pound),
		},
		{
			name: "a zero quantity yields nothing",
			setup: func(e *gurps.Equipment, mod *gurps.EquipmentModifier) {
				e.BaseValue = "100"
				e.BaseWeight = "2 lb"
				mod.CostType = emcost.Original
				mod.CostAmount = "+10"
			},
			edit:   func(data *gurps.EquipmentEditData) { data.Quantity = 0 },
			value:  fxp.FromInteger(110),
			weight: fxp.WeightFromInteger(2, fxp.Pound),
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := check.New(t)
			equipment, data := newEditorEquipment(tc.setup)
			c.Equal(tc.value, extendedValueForEditor(equipment, data), "value preview matches the unedited state")
			c.Equal(tc.weight, extendedWeightForEditor(equipment, data, fxp.Pound),
				"weight preview matches the unedited state")

			tc.edit(data)
			c.Equal(tc.editedValue, extendedValueForEditor(equipment, data), "value preview follows the edit")
			c.Equal(tc.editedWeight, extendedWeightForEditor(equipment, data, fxp.Pound),
				"weight preview follows the edit")
			c.Equal(tc.value, equipment.ExtendedValue(), "the target's value is left untouched by the preview")
			c.Equal(tc.weight, equipment.ExtendedWeight(false, fxp.Pound),
				"the target's weight is left untouched by the preview")

			data.ApplyTo(equipment)
			c.Equal(tc.editedValue, equipment.ExtendedValue(), "the applied value matches the preview")
			c.Equal(tc.editedWeight, equipment.ExtendedWeight(false, fxp.Pound),
				"the applied weight matches the preview")
		})
	}
}

// TestEquipmentEditorPreviewLeavesTheSheetAlone verifies that the Extended Value preview of equipment on a sheet runs
// its value script on the equipment as edited, as the edit is made and as the editor rebuilds, which discards the
// sheet's results first, while the sheet still gets the value the equipment's applied data gives.
func TestEquipmentEditorPreviewLeavesTheSheetAlone(t *testing.T) {
	c := check.New(t)
	entity := gurps.NewEntity()
	equipment := gurps.NewEquipment(entity, nil, false)
	equipment.Quantity = fxp.One
	equipment.Level = fxp.One
	equipment.BaseValue = "self.level * 100"
	entity.CarriedEquipment = append(entity.CarriedEquipment, equipment)
	applied := fxp.FromInteger(100)
	c.Equal(applied, equipment.ExtendedValue(), "precondition: the sheet's value")
	e, content := buildEditorContent(nil, equipment, initEquipmentEditor(true))
	// Extended Value is the first of the editor's non-editable fields.
	shown := uxtest.PanelsOfType[*NonEditableField](content)
	if len(shown) == 0 {
		t.Fatal("the equipment editor has no Extended Value field")
	}
	e.editorData.Level = fxp.FromInteger(3)
	e.MarkModified(nil)
	c.Equal("300", shown[0].String(), "the preview follows the edited level")
	e.Rebuild(false) // As deleting one of the editor's weapons does
	c.Equal("300", shown[0].String(), "and still does once the editor rebuilds")
	c.Equal(applied, equipment.ExtendedValue(), "the sheet's value is still that of the applied level")
}

// TestExtendedPreviewsShowAChoicesRange verifies that the editor of a container holding a choice yet to be made, or of
// equipment whose mandatory modifier choice is yet to be made, previews the range the choice may come to, as the list
// does, while one holding no choice, or whose options all come to the same, previews the single value and weight the
// list counts.
func TestExtendedPreviewsShowAChoicesRange(t *testing.T) {
	newBackpack := func(withChoice bool) (*gurps.Equipment, *gurps.EquipmentEditData) {
		backpack := gurps.NewEquipment(nil, nil, true)
		backpack.BaseValue = "5"
		backpack.BaseWeight = "2 lb"
		if withChoice {
			choice := gurps.NewEquipmentChoiceContainer(nil, backpack)
			for _, one := range []struct{ value, weight string }{{"10", "1 lb"}, {"30", "3 lb"}} {
				option := gurps.NewEquipment(nil, choice, false)
				option.BaseValue = one.value
				option.BaseWeight = one.weight
				choice.Children = append(choice.Children, option)
			}
			backpack.Children = []*gurps.Equipment{choice}
		}
		var data gurps.EquipmentEditData
		data.CopyFrom(backpack)
		return backpack, &data
	}
	for _, tc := range []struct {
		name          string
		build         func() (*gurps.Equipment, *gurps.EquipmentEditData)
		value, weight string
	}{
		{
			name:   "a container holding an equipment choice",
			build:  func() (*gurps.Equipment, *gurps.EquipmentEditData) { return newBackpack(true) },
			value:  "15~35",
			weight: "3~5 lb",
		},
		{
			name:   "a container holding no choice",
			build:  func() (*gurps.Equipment, *gurps.EquipmentEditData) { return newBackpack(false) },
			value:  "5",
			weight: "2 lb",
		},
		{
			name: "a modifier choice whose options agree",
			build: func() (*gurps.Equipment, *gurps.EquipmentEditData) {
				return newEditorEquipmentWithChoice([2]string{"+10", "+1 lb"}, [2]string{"+10", "+1 lb"})
			},
			value:  "110",
			weight: "3 lb",
		},
		{
			name: "a modifier choice whose options differ",
			build: func() (*gurps.Equipment, *gurps.EquipmentEditData) {
				return newEditorEquipmentWithChoice([2]string{"+10", "+1 lb"}, [2]string{"+30", "+3 lb"})
			},
			value:  "110~130",
			weight: "3~5 lb",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := check.New(t)
			equipment, data := tc.build()
			c.Equal(tc.value, extendedValueTextForEditor(equipment, data))
			c.Equal(tc.weight, extendedWeightTextForEditor(equipment, data, fxp.Pound))
			if _, settled := equipment.ExtendedValueRange().Settled(); settled {
				c.Equal(tc.value, equipment.ExtendedValue().Comma(), "the list counts the same value")
				c.Equal(tc.weight, fxp.Pound.Format(equipment.ExtendedWeight(false, fxp.Pound)),
					"the list weighs the same weight")
			}
		})
	}
}

// newEditorEquipmentWithChoice creates a $100, 2 lb piece of equipment outside a sheet whose only modifier is a
// mandatory choice yet to be made, with an option for each of the given cost and weight pairs, then returns both it and
// an editor data overlay copied from it.
func newEditorEquipmentWithChoice(options ...[2]string) (*gurps.Equipment, *gurps.EquipmentEditData) {
	equipment := gurps.NewEquipment(nil, nil, false)
	equipment.Quantity = fxp.One
	equipment.BaseValue = "100"
	equipment.BaseWeight = "2 lb"
	choice := gurps.NewEquipmentModifierChoice(nil, nil)
	for _, one := range options {
		option := gurps.NewEquipmentModifier(nil, choice, false)
		option.CostType = emcost.Original
		option.CostAmount = one[0]
		option.WeightType = emweight.Original
		option.WeightAmount = one[1]
		option.SetDisabled(true)
		choice.Children = append(choice.Children, option)
	}
	equipment.Modifiers = []*gurps.EquipmentModifier{choice}
	var data gurps.EquipmentEditData
	data.CopyFrom(equipment)
	return equipment, &data
}

// TestExtendedPreviewsLeaveTheModifiersOnTheEditedItem verifies that working out the editor's previews, which cost a
// throwaway copy of the item, leaves the editor's modifiers, the pick of a choice among them included, modifying the
// item being edited.
func TestExtendedPreviewsLeaveTheModifiersOnTheEditedItem(t *testing.T) {
	c := check.New(t)
	equipment, _ := newEditorEquipmentWithChoice([2]string{"", "+1 lb"}, [2]string{"", "+1 lb"})
	equipment.Modifiers[0].Children[0].SetDisabled(false)
	mod := gurps.NewEquipmentModifier(nil, nil, false)
	mod.CostType = emcost.Original
	mod.CostAmount = "+10"
	equipment.Modifiers = append([]*gurps.EquipmentModifier{mod}, equipment.Modifiers...)
	e, _ := buildEditorContent(nil, equipment, initEquipmentEditor(true))
	c.Equal(fxp.FromInteger(110), extendedValueForEditor(e.target, e.editorData))
	c.Equal(fxp.WeightFromInteger(3, fxp.Pound), extendedWeightForEditor(e.target, e.editorData, fxp.Pound))
	var count int
	gurps.Traverse(func(mod *gurps.EquipmentModifier) bool {
		count++
		c.True(mod.Target() == equipment, "%s still modifies the edited item", mod.Name)
		return false
	}, false, false, e.editorData.Modifiers...)
	c.Equal(4, count)
}

// newEquipmentModifierChoiceFor returns a mandatory equipment modifier choice owned by owner, holding an option for
// each name, each enabled only if its name is among those given as enabled.
func newEquipmentModifierChoiceFor(owner gurps.DataOwner, names []string, enabled ...string) *gurps.EquipmentModifier {
	choice := gurps.NewEquipmentModifierChoice(owner, nil)
	for _, name := range names {
		option := gurps.NewEquipmentModifier(owner, choice, false)
		option.Name = name
		option.SetDisabled(!slices.Contains(enabled, name))
		choice.Children = append(choice.Children, option)
	}
	return choice
}

// TestEquipmentEditorOnALootSheet verifies the choice rules in an equipment editor on a loot sheet, as on a character
// sheet: turning an option on turns the pick off, and the new pick can't be turned off. A duplicate is on the loot
// sheet as its original is, and the modifiers a structural undo gives back keep the loot as their owner, so the pick
// stays locked.
func TestEquipmentEditorOnALootSheet(t *testing.T) {
	c := check.New(t)
	sheet := newTestLootSheet(t)
	equipment := gurps.NewEquipment(sheet.loot, nil, false)
	equipment.Modifiers = []*gurps.EquipmentModifier{newEquipmentModifierChoiceFor(sheet.loot, []string{"A", "B"}, "A")}
	e, content := buildEditorContent(sheet, equipment, initEquipmentEditor(true))
	panel, ok := uxtest.FirstPanelOfType[*equipmentModifiersPanel](content)
	c.True(ok)
	table := panel.table
	options := e.editorData.Modifiers[0].Children
	table.SetSelectionMap(map[tid.TID]bool{options[1].ID(): true})
	table.PerformCmd(nil, ToggleStateItemID)
	c.False(options[0].Enabled(), "turning B on turns A off")
	c.True(options[1].Enabled())
	c.False(table.CanPerformCmd(nil, ToggleStateItemID), "the new pick can't be turned off on a sheet")

	DuplicateSelection(table)
	options = e.editorData.Modifiers[0].Children
	c.Equal(3, len(options))
	c.True(gurps.IsOnSheet(options[2]), "the duplicate is on the loot sheet as its original is")
	unison.UndoManagerFor(table).Undo()
	table = liveTable(table)
	pick := table.RootRows()[0].Data().Children[1]
	c.True(pick.Enabled())
	c.True(gurps.IsOnSheet(pick), "the restored modifiers keep the loot as their owner")
	table.SetSelectionMap(map[tid.TID]bool{pick.ID(): true})
	c.False(table.CanPerformCmd(nil, ToggleStateItemID), "the pick is still locked")
}

// Both container and non-container equipment offer the "Switched On" checkbox -- a container holds features of its own
// as well as modifiers that can contribute switchable ones -- and it must sit with the editor's other checkbox rather
// than being stranded in the middle of the numeric fields.
func TestEquipmentEditorHasSwitchedOnCheckBox(t *testing.T) {
	for _, isContainer := range []bool{false, true} {
		name := "equipment"
		if isContainer {
			name = "equipment container"
		}
		t.Run(name, func(t *testing.T) {
			c := check.New(t)
			sheet := newTestSheetForTemplate(t)
			equipment := gurps.NewEquipment(sheet.Entity(), nil, isContainer)
			e, content := buildEditorContent(sheet, equipment, initEquipmentEditor(true))
			box := findCheckBoxTitled(content, i18n.Text("Switched On"))
			c.NotNil(box, "expected a Switched On checkbox in the editor")
			c.False(e.editorData.SwitchedOn, "the switch starts out off")

			clickCheckBox(box, true)
			c.True(e.editorData.SwitchedOn, "checking the box must turn the switch on in the editor's data")
			c.False(equipment.SwitchedOn, "the target must not be touched until the edit is applied")

			clickCheckBox(box, false)
			c.False(e.editorData.SwitchedOn, "clearing the box must turn the switch back off")

			// The checkbox and the empty panel that keeps it in the field column are added as a pair, so the widget two
			// places ahead of it is the editor's other checkbox.
			weightBox := findCheckBoxTitled(content, i18n.Text("Ignore weight for skills"))
			c.NotNil(weightBox, "expected an Ignore weight for skills checkbox in the editor")
			children := content.Children()
			i := slices.Index(children, box.AsPanel())
			c.True(i >= 2 && children[i-2] == weightBox.AsPanel(),
				"the Switched On checkbox must sit with the editor's other checkbox")
		})
	}
}
