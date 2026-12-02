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
	"github.com/richardwilkes/gcs/v5/model/gurps"
	"github.com/richardwilkes/gcs/v5/model/gurps/enums/emcost"
	"github.com/richardwilkes/gcs/v5/model/gurps/enums/emweight"
	"github.com/richardwilkes/gcs/v5/model/nameable"
	"github.com/richardwilkes/gcs/v5/ux/svg"
	"github.com/richardwilkes/toolbox/v2/i18n"
	"github.com/richardwilkes/unison"
	"github.com/richardwilkes/unison/enums/check"
)

const equipmentCostAndWeightPrototype = "-99.99 CF"

// EditEquipmentModifier displays the editor for an equipment modifier.
func EditEquipmentModifier(owner Rebuildable, modifier *gurps.EquipmentModifier) *editor[*gurps.EquipmentModifier, *gurps.EquipmentModifierEditData] {
	return displayEditor(owner, modifier, svg.GCSEquipmentModifiers, "md:User%20Guide/Equipment%20Modifiers", nil,
		initEquipmentModifierEditor, nil)
}

func initEquipmentModifierEditor(e *editor[*gurps.EquipmentModifier, *gurps.EquipmentModifierEditData], content *unison.Panel) func() {
	notesCheck := func() string {
		return readApart(equipmentModifierWithOverlay(e.target, e.editorData),
			(*gurps.EquipmentModifier).LocalNotesScriptError)
	}
	if e.target.Container() {
		initModifierContainerEditor(content, &e.editorData.EquipmentModifierSyncData,
			&e.editorData.ModifierContainerSyncData, e.pageRefHighlight, notesCheck)
		return nil
	}
	addNameLabelAndField(content, &e.editorData.Name)
	addModifierShowInTitleCheckBox(content, &e.editorData.ShowInTitle)
	addLabelAndStringField(content, i18n.Text("Tech Level"), gurps.TechLevelInfo(), &e.editorData.TechLevel)
	addNotesLabelAndField(content, &e.editorData.LocalNotes, notesCheck)
	addModifierNotesCheckBoxes(content, &e.editorData.HideNotes, &e.editorData.ShowNotesOnWeapon)
	addVTTNotesLabelAndField(content, &e.editorData.VTTNotes)
	content.AddChild(unison.NewPanel())
	addModifierEnabledCheckBox(content, e.target, e.editorData)
	addEquipmentCostFields(content, e)
	addEquipmentWeightFields(content, e)
	addTagsLabelAndField(content, &e.editorData.Tags)
	addPageRefLabelsAndFields(content, &e.editorData.PageRef, &e.editorData.PageRefHighlight, e.pageRefHighlight)
	content.AddChild(newNameablesPanel(&e.editorData.Nameables, func() map[string]int {
		return nameableUses([]string{e.editorData.Name, e.editorData.LocalNotes}, nil, e.editorData.Features,
			e.editorData.Weapons)
	}, func() map[string]nameable.Detail { return grantedNameableDefinitions(e.editorData.Features) }, nil, nil,
		func() *nameableOwner { return equipmentModifierOwnerNameables(e.owner, e.target) }))
	features := newFeaturesPanel(gurps.EntityFromNode(e.target), e.target, &e.editorData.Features, true)
	// Edited from its item's editor, the features show the substitutions that editor holds, which may not be applied.
	if pending := e.pendingNameables(); pending != nil {
		features.withReplacementsFrom(pending)
	}
	content.AddChild(features)
	e.meleeWeapons = newWeaponsPanel(e, e.target, true, &e.editorData.Weapons)
	content.AddChild(e.meleeWeapons)
	e.rangedWeapons = newWeaponsPanel(e, e.target, false, &e.editorData.Weapons)
	content.AddChild(e.rangedWeapons)
	return nil
}

// equipmentModifierWithOverlay returns a copy of the modifier with the editor's working data applied. Unlike a Clone,
// the copy keeps the modifier's link to its equipment, which its scripts reach as self.attachedTo. It keeps the
// modifier's ID too, so whatever runs its scripts reads it through readApart.
func equipmentModifierWithOverlay(e *gurps.EquipmentModifier, overlay *gurps.EquipmentModifierEditData) *gurps.EquipmentModifier {
	clone := *e
	clone.EquipmentModifierEditData = *overlay
	return &clone
}

// equipmentModifierOwnerNameables returns the equipment the modifier belongs to, as the nameables panel of the
// modifier's editor shows it, or nil when it belongs to none. When the modifier is being edited from within that
// equipment's own editor, the equipment is taken as it currently stands there.
func equipmentModifierOwnerNameables(owner Rebuildable, modifier *gurps.EquipmentModifier) *nameableOwner {
	eqp := modifier.Target()
	if eqp == nil {
		return nil
	}
	d := &eqp.EquipmentEditData
	if eqpEditor, ok := owner.(*editor[*gurps.Equipment, *gurps.EquipmentEditData]); ok && eqpEditor.target == eqp {
		d = eqpEditor.editorData
	}
	return &nameableOwner{
		defs:      d.Nameables,
		granted:   grantedNameableDefinitions(d.Features),
		links:     d.NameableLinks,
		modifiers: equipmentNameableModifiers(d.Modifiers),
		self:      modifier.TID,
	}
}

func addEquipmentCostFields(parent *unison.Panel, e *editor[*gurps.EquipmentModifier, *gurps.EquipmentModifierEditData]) {
	label := i18n.Text("Cost Modifier")
	wrapper, _ := addFlowWrapper(parent, label, 4)
	field := NewStringField(nil, "", label,
		func() string { return e.editorData.CostType.Format(e.editorData.CostAmount) },
		func(value string) {
			e.editorData.CostAmount = e.editorData.CostType.Format(value)
			MarkModified(parent)
		})
	field.SetMinimumTextWidthUsing(equipmentCostAndWeightPrototype)
	wrapper.AddChild(field)
	popup := unison.NewPopupMenu[string]()
	for _, one := range emcost.Types {
		popup.AddItem(one.StringWithExample())
	}
	popup.SelectIndex(int(e.editorData.CostType))
	popup.Accessibility.Name = i18n.Text("Cost Modifier Type")
	wrapper.AddChild(popup)
	popup.SelectionChangedCallback = func(p *unison.PopupMenu[string]) {
		e.editorData.CostType = emcost.Types[p.SelectedIndex()]
		field.SetText(e.editorData.CostType.Format(field.Text()))
		MarkModified(wrapper)
	}
	wrapper.AddChild(NewCheckBox(nil, "", i18n.Text("Per Level"),
		func() check.Enum { return check.FromBool(e.editorData.CostIsPerLevel) },
		func(in check.Enum) { e.editorData.CostIsPerLevel = in == check.On }))
	wrapper.AddChild(NewCheckBox(nil, "", i18n.Text("Per Pound"),
		func() check.Enum { return check.FromBool(e.editorData.CostIsPerPound) },
		func(in check.Enum) { e.editorData.CostIsPerPound = in == check.On }))
}

func addEquipmentWeightFields(parent *unison.Panel, e *editor[*gurps.EquipmentModifier, *gurps.EquipmentModifierEditData]) {
	units := gurps.SheetSettingsFor(gurps.EntityFromNode(e.target)).DefaultWeightUnits
	label := i18n.Text("Weight Modifier")
	wrapper, _ := addFlowWrapper(parent, label, 3)
	field := NewStringField(nil, "", label,
		func() string { return e.editorData.WeightType.Format(e.editorData.WeightAmount, units) },
		func(value string) {
			e.editorData.WeightAmount = e.editorData.WeightType.Format(value, units)
			MarkModified(parent)
		})
	field.SetMinimumTextWidthUsing(equipmentCostAndWeightPrototype)
	wrapper.AddChild(field)
	popup := unison.NewPopupMenu[string]()
	for _, one := range emweight.Types {
		popup.AddItem(one.StringWithExample())
	}
	popup.SelectIndex(int(e.editorData.WeightType))
	popup.Accessibility.Name = i18n.Text("Weight Modifier Type")
	wrapper.AddChild(popup)
	popup.SelectionChangedCallback = func(p *unison.PopupMenu[string]) {
		e.editorData.WeightType = emweight.Types[p.SelectedIndex()]
		field.SetText(e.editorData.WeightType.Format(field.Text(), units))
		MarkModified(wrapper)
	}
	wrapper.AddChild(NewCheckBox(nil, "", i18n.Text("Per Level"),
		func() check.Enum { return check.FromBool(e.editorData.WeightIsPerLevel) },
		func(in check.Enum) { e.editorData.WeightIsPerLevel = in == check.On }))
}
