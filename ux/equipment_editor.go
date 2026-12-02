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
	"strconv"

	"github.com/richardwilkes/gcs/v5/model/fxp"
	"github.com/richardwilkes/gcs/v5/model/gurps"
	"github.com/richardwilkes/gcs/v5/model/gurps/enums/prereq"
	"github.com/richardwilkes/gcs/v5/model/nameable"
	"github.com/richardwilkes/gcs/v5/ux/svg"
	"github.com/richardwilkes/toolbox/v2/i18n"
	"github.com/richardwilkes/unison"
)

// EditEquipment displays the editor for equipment.
func EditEquipment(owner Rebuildable, equipment *gurps.Equipment, carried bool) *editor[*gurps.Equipment, *gurps.EquipmentEditData] {
	return displayEditor(owner, equipment, svg.GCSEquipment,
		"md:User%20Guide/Equipment", nil, initEquipmentEditor(carried), nil)
}

// initEquipmentEditor returns the function that fills in the content of an equipment editor. Unlike the other editors,
// it is parameterized: only carried equipment can be equipped, so only it gets the "Equipped" checkbox.
func initEquipmentEditor(carried bool) func(e *editor[*gurps.Equipment, *gurps.EquipmentEditData], content *unison.Panel) func() {
	return func(e *editor[*gurps.Equipment, *gurps.EquipmentEditData], content *unison.Panel) func() {
		switch {
		case gurps.IsTemplateChoiceContainer(e.target):
			initEquipmentChoiceEditor(e, content)
			return nil
		case e.target.IsGroup():
			initEquipmentGroupEditor(e, content, carried)
			return nil
		default:
			return initEquipmentItemEditor(e, content, carried)
		}
	}
}

// initEquipmentItemEditor fills in the content of the editor for a piece of equipment or a physical container.
func initEquipmentItemEditor(e *editor[*gurps.Equipment, *gurps.EquipmentEditData], content *unison.Panel, carried bool) func() {
	addNameLabelAndField(content, &e.editorData.Name)
	addNotesLabelAndField(content, &e.editorData.LocalNotes,
		func() string { return readApart(e.editedInPlace(), (*gurps.Equipment).LocalNotesScriptError) })
	addVTTNotesLabelAndField(content, &e.editorData.VTTNotes)
	addLabelAndStringField(content, i18n.Text("Tech Level"), gurps.TechLevelInfo(), &e.editorData.TechLevel)
	addLabelAndStringField(content, i18n.Text("Legality Class"),
		i18n.Text("LC0: Banned\nLC1: Military\nLC2: Restricted\nLC3: Licensed\nLC4: Open"),
		&e.editorData.LegalityClass)
	qtyLabel := i18n.Text("Quantity")
	if carried {
		wrapper, _ := addFlowWrapper(content, qtyLabel, 2)
		addDecimalField(wrapper, nil, "", qtyLabel, "", &e.editorData.Quantity, 0, fxp.Max-1, false)
		addCheckBox(wrapper, i18n.Text("Equipped"), &e.editorData.Equipped)
	} else {
		addLabelAndDecimalField(content, nil, "", qtyLabel, "", &e.editorData.Quantity, 0, fxp.Max-1)
	}
	addLabelAndScriptField(content, nil, "", i18n.Text("Value"),
		i18n.Text("The value, which may be a number or a script expression"),
		func() string { return e.editorData.BaseValue },
		func(value string) {
			e.editorData.BaseValue = value
			MarkModified(content)
		},
		func() string { return readApart(e.editedInPlace(), (*gurps.Equipment).BaseValueScriptError) }, false)
	entity := gurps.EntityFromNode(e.target)
	extendedValueLabel := i18n.Text("Extended Value")
	content.AddChild(NewFieldLeadingLabel(extendedValueLabel, false))
	content.AddChild(NewNonEditableField(func(field *NonEditableField) {
		field.SetTitle(extendedValueTextForEditor(e.target, e.editorData))
		field.MarkForLayoutAndRedraw()
	}))
	addLabelAndScriptField(content, nil, "", i18n.Text("Weight"),
		i18n.Text("The weight, which may be a number with optional units or a script expression"),
		func() string { return e.editorData.BaseWeight },
		func(value string) {
			e.editorData.BaseWeight = value
			MarkModified(content)
		},
		func() string { return readApart(e.editedInPlace(), (*gurps.Equipment).BaseWeightScriptError) }, false)
	extendedWeightLabel := i18n.Text("Extended Weight")
	content.AddChild(NewFieldLeadingLabel(extendedWeightLabel, false))
	content.AddChild(NewNonEditableField(func(field *NonEditableField) {
		defUnits := gurps.SheetSettingsFor(entity).DefaultWeightUnits
		field.SetTitle(extendedWeightTextForEditor(e.target, e.editorData, defUnits))
		field.MarkForLayoutAndRedraw()
	}))
	content.AddChild(unison.NewPanel())
	addCheckBox(content, i18n.Text("Ignore weight for skills"), &e.editorData.WeightIgnoredForSkills)
	addSwitchedOnCheckBox(content, &e.editorData.SwitchedOn)
	addPreconfigurable(e, content)
	resolvedMaxUses := func() int { return cloneEquipmentWithOverlay(e.target, e.editorData).ResolvedMaxUses() }
	usesLabel := i18n.Text("Uses Left")
	wrapper, _ := addFlowWrapper(content, usesLabel, 5)
	usesField := addIntegerField(wrapper, nil, "", usesLabel, "", &e.editorData.Uses, 0,
		gurps.MaxEquipmentMaxUses)
	maxUsesLabel := i18n.Text("Maximum Uses")
	wrapper.AddChild(NewFieldInteriorLeadingLabel(maxUsesLabel, false))
	addIntegerField(wrapper, nil, "", maxUsesLabel, "", &e.editorData.MaxUses, 0, gurps.MaxEquipmentMaxUses)
	wrapper.AddChild(NewFieldInteriorLeadingLabel(i18n.Text("Adjusted Maximum Uses"), false))
	wrapper.AddChild(NewNonEditableField(func(field *NonEditableField) {
		field.SetTitle(strconv.Itoa(resolvedMaxUses()))
		field.MarkForLayoutAndRedraw()
	}))
	addLabelAndDecimalField(content, nil, "", i18n.Text("Rated ST"), i18n.Text("Equipment with a rated ST use this value instead of the user's ST"), &e.editorData.RatedST, 0, fxp.Max)
	addLabelAndDecimalField(content, nil, "", i18n.Text("Level"), i18n.Text("Level can be used with features and modifiers that have per-level effects"), &e.editorData.Level, 0, fxp.Max)
	addTagsLabelAndField(content, &e.editorData.Tags)
	addPageRefLabelsAndFields(content, &e.editorData.PageRef, &e.editorData.PageRefHighlight, e.pageRefHighlight)
	AdjustFieldBlank(usesField, resolvedMaxUses() <= 0)
	d := e.editorData
	content.AddChild(newNameablesPanel(&d.Nameables, func() map[string]int {
		return nameableUses([]string{d.Name, d.LocalNotes, d.BaseValue, d.BaseWeight}, d.Prereq, d.Features, d.Weapons)
	}, func() map[string]nameable.Detail { return grantedNameableDefinitions(d.Features) }, &d.NameableLinks,
		func() []nameableModifier { return equipmentNameableModifiers(d.Modifiers) }, nil))
	content.AddChild(newPrereqPanel(entity, &e.editorData.Prereq, prereq.TypesForEquipment, false).
		withReplacementsFrom(e.editorData))
	content.AddChild(newFeaturesPanel(entity, e.target, &e.editorData.Features, false).
		withReplacementsFrom(e.editorData))
	content.AddChild(newEquipmentModifiersPanel(e, entity, e.target, &e.editorData.Modifiers, e.editorData))
	e.meleeWeapons = newWeaponsPanel(e, e.target, true, &e.editorData.Weapons)
	content.AddChild(e.meleeWeapons)
	e.rangedWeapons = newWeaponsPanel(e, e.target, false, &e.editorData.Weapons)
	content.AddChild(e.rangedWeapons)
	// The sheet may move the maximum across 0, but unlike an edit, a change to it leaves the uses left as they are.
	e.sheetChangedCallback = func() { AdjustFieldBlank(usesField, resolvedMaxUses() <= 0) }
	return func() {
		maxUses := resolvedMaxUses()
		if e.editorData.Uses > maxUses {
			usesField.SetText(strconv.Itoa(maxUses))
		}
		AdjustFieldBlank(usesField, maxUses <= 0)
	}
}

// initEquipmentGroupEditor fills in the content of the editor for a group, which only organizes the equipment it holds,
// so it has none of the fields that would make it a piece of equipment in its own right.
func initEquipmentGroupEditor(e *editor[*gurps.Equipment, *gurps.EquipmentEditData], content *unison.Panel, carried bool) {
	addNameLabelAndField(content, &e.editorData.Name)
	addNotesLabelAndField(content, &e.editorData.LocalNotes,
		func() string { return readApart(e.editedInPlace(), (*gurps.Equipment).LocalNotesScriptError) })
	addVTTNotesLabelAndField(content, &e.editorData.VTTNotes)
	if carried {
		content.AddChild(unison.NewPanel())
		addCheckBox(content, i18n.Text("Equipped"), &e.editorData.Equipped)
	}
	addTagsLabelAndField(content, &e.editorData.Tags)
	addPickSeparately(content, e.target, &e.editorData.PickSeparately)
	addPageRefLabelsAndFields(content, &e.editorData.PageRef, &e.editorData.PageRefHighlight, e.pageRefHighlight)
}

// initEquipmentChoiceEditor fills in the content of the editor for a template choice container. It dissolves into the
// options chosen from it when the template is applied, so it has nothing but what describes the choice.
func initEquipmentChoiceEditor(e *editor[*gurps.Equipment, *gurps.EquipmentEditData], content *unison.Panel) {
	addNameLabelAndField(content, &e.editorData.Name)
	addNotesLabelAndField(content, &e.editorData.LocalNotes,
		func() string { return readApart(e.editedInPlace(), (*gurps.Equipment).LocalNotesScriptError) })
	addChoices(e, content)
	addPageRefLabelsAndFields(content, &e.editorData.PageRef, &e.editorData.PageRefHighlight, e.pageRefHighlight)
}

// extendedValueForEditor computes the Extended Value preview for the equipment editor. The overlaid clone is used as
// the modifier context, not the unedited target, so that cost modifiers whose multiplier depends on the equipment
// itself (per level, per pound) see the editor's pending values.
func extendedValueForEditor(target *gurps.Equipment, overlay *gurps.EquipmentEditData) fxp.Int {
	return readApart(cloneEquipmentWithOverlay(target, overlay), (*gurps.Equipment).ExtendedValue)
}

// extendedWeightForEditor computes the Extended Weight preview for the equipment editor. As with
// extendedValueForEditor, the overlaid clone is the modifier context so that per-level weight modifiers see the
// editor's pending values.
func extendedWeightForEditor(target *gurps.Equipment, overlay *gurps.EquipmentEditData, defUnits fxp.WeightUnit) fxp.Weight {
	return readApart(cloneEquipmentWithOverlay(target, overlay),
		func(edited *gurps.Equipment) fxp.Weight { return edited.ExtendedWeight(false, defUnits) })
}

// extendedValueTextForEditor renders the Extended Value preview for the equipment editor. A container holding a choice
// or a mandatory modifier choice yet to be made shows the range of values it may come to, as the list does.
func extendedValueTextForEditor(target *gurps.Equipment, overlay *gurps.EquipmentEditData) string {
	if overlay.Quantity > 0 {
		if r := readApart(cloneEquipmentWithOverlay(target, overlay), (*gurps.Equipment).ExtendedValueRange); !r.IsSettled() {
			return gurps.FormatValueRange(r, fxp.Int.Comma)
		}
	}
	return extendedValueForEditor(target, overlay).Comma()
}

// extendedWeightTextForEditor renders the Extended Weight preview for the equipment editor. A container holding a
// choice or a mandatory modifier choice yet to be made shows the range of weights it may come to, as the list does.
func extendedWeightTextForEditor(target *gurps.Equipment, overlay *gurps.EquipmentEditData, defUnits fxp.WeightUnit) string {
	if overlay.Quantity > 0 {
		if r := readApart(cloneEquipmentWithOverlay(target, overlay),
			func(edited *gurps.Equipment) gurps.NumericRange { return edited.ExtendedWeightRange(defUnits) }); !r.IsSettled() {
			return gurps.FormatWeightRange(r, defUnits.Format)
		}
	}
	return defUnits.Format(extendedWeightForEditor(target, overlay, defUnits))
}

// cloneEquipmentWithOverlay returns a throwaway copy of the equipment holding the editor's pending data. ApplyTo gives
// the copy modifiers of its own, since costing points them at it and the editor's must stay on the edited equipment.
// The copy keeps the equipment's ID, so whatever runs its scripts reads it through readApart.
func cloneEquipmentWithOverlay(e *gurps.Equipment, overlay *gurps.EquipmentEditData) *gurps.Equipment {
	return cloneWithEdits(e, overlay, e.Parent())
}
