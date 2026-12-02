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
	"github.com/richardwilkes/gcs/v5/model/gurps/enums/container"
	"github.com/richardwilkes/gcs/v5/model/gurps/enums/frequency"
	"github.com/richardwilkes/gcs/v5/model/gurps/enums/prereq"
	"github.com/richardwilkes/gcs/v5/model/gurps/enums/selfctrl"
	"github.com/richardwilkes/gcs/v5/model/nameable"
	"github.com/richardwilkes/gcs/v5/ux/svg"
	"github.com/richardwilkes/toolbox/v2/geom"
	"github.com/richardwilkes/toolbox/v2/i18n"
	"github.com/richardwilkes/unison"
	"github.com/richardwilkes/unison/enums/align"
)

// EditTrait displays the editor for a trait.
func EditTrait(owner Rebuildable, t *gurps.Trait) *editor[*gurps.Trait, *gurps.TraitEditData] {
	return displayEditor(owner, t, svg.GCSTraits, "md:User%20Guide/Traits", nil, initTraitEditor, nil)
}

func initTraitEditor(e *editor[*gurps.Trait, *gurps.TraitEditData], content *unison.Panel) func() {
	// A choice container dissolves into the options chosen from it when the template is applied, so the fields that
	// only matter to a trait that reaches a sheet are left out of its editor.
	choice := gurps.IsTemplateChoiceContainer(e.target)
	// The trait a grant gives is put on the sheet at the grant's level and enabled whenever the grant is in effect, so
	// its editor leaves out the level and the enabled check box, which nothing would read, and shows the cost at the
	// grant's level rather than at the level its copy of the trait holds, which the grant's row never changes, or a
	// cost of 0 when that level is below 1, at which the grant puts no leveled trait on the sheet.
	grantOwner, granted := e.owner.(*grantItemOwner)
	// levels returns the level the cost is shown at, and false when that is a grant's level below 1.
	levels := func() (fxp.Int, bool) {
		if granted {
			if g := grantOwner.grant(); g != nil {
				return g.Amount, g.Amount >= fxp.One
			}
		}
		return e.editorData.Levels, true
	}
	// A user description is the user's own note on a trait of their character sheet, so a trait anywhere else has
	// none, save a grant's copy, which goes to the sheet with whatever the grant gives it.
	entity := gurps.EntityFromNode(e.target)
	addNameLabelAndField(content, &e.editorData.Name)
	addNotesLabelAndField(content, &e.editorData.LocalNotes,
		func() string { return readApart(e.editedInPlace(), (*gurps.Trait).LocalNotesScriptError) })
	if !choice {
		addVTTNotesLabelAndField(content, &e.editorData.VTTNotes)
		if entity != nil || granted {
			addUserDescLabelAndField(content, &e.editorData.UserDesc)
		}
		addTagsLabelAndField(content, &e.editorData.Tags)
		addPreconfigurable(e, content)
		addPickSeparately(content, e.target, &e.editorData.PickSeparately)
		if !granted {
			addEnabledCheckBox(content, e.editorData)
		}
		addSwitchedOnCheckBox(content, &e.editorData.SwitchedOn)
	}
	var perLevelField, levelField *DecimalField
	var maxLevelField *StringField
	if !e.target.Container() {
		wrapper, _ := addFlowWrapper(content, i18n.Text("Point Cost"), 2)
		costField := NewNonEditableField(func(field *NonEditableField) {
			// An open mandatory choice shows the range it may cost. Both it and the settled cost leave out inherited
			// modifiers.
			own := cloneTraitWithOverlay(e.target, e.editorData)
			own.SetParent(nil)
			var placed bool
			own.Levels, placed = levels()
			switch r, open := own.ModifierChoicePointsRange(); {
			case e.editorData.CanLevel && !placed:
				field.SetTitle(fxp.Int(0).String())
			case open:
				field.SetTitle(r.String())
			default:
				field.SetTitle(gurps.AdjustedPoints(entity, e.target, e.editorData.CanLevel, e.editorData.BasePoints,
					own.Levels, e.editorData.PointsPerLevel, e.editorData.SelfControl, e.editorData.Frequency,
					e.editorData.Modifiers, e.editorData.RoundCostDown).String())
			}
			field.MarkForLayoutAndRedraw()
		})
		insets := costField.Border().Insets()
		costField.SetLayoutData(&unison.FlexLayoutData{
			MinSize: geom.NewSize(costField.Font.SimpleWidth((-fxp.MaxBasePoints*2).String())+insets.Left+insets.Right, 0),
		})
		wrapper.AddChild(costField)
		addCheckBox(wrapper, i18n.Text("Round Down"), &e.editorData.RoundCostDown)

		addLabelAndDecimalField(content, nil, "", i18n.Text("Base Cost"), "", &e.editorData.BasePoints,
			-fxp.MaxBasePoints, fxp.MaxBasePoints)

		hasLevelsCheckBox := addCheckBox(content, i18n.Text("Levels"), &e.editorData.CanLevel)
		hasLevelsCheckBox.SetLayoutData(&unison.FlexLayoutData{
			HAlign: align.End,
			VAlign: align.Middle,
		})
		resolvedMaxLevels := func() fxp.Int {
			return readApart(cloneTraitWithOverlay(e.target, e.editorData), (*gurps.Trait).ResolvedMaxLevels)
		}
		wrapper = unison.NewPanel()
		wrapper.SetLayout(&unison.FlexLayout{
			Columns:  3,
			HSpacing: unison.StdHSpacing,
			VSpacing: unison.StdVSpacing,
			VAlign:   align.Middle,
		})
		content.AddChild(wrapper)
		if !granted {
			levelField = addDecimalField(wrapper, nil, "", i18n.Text("Level"), "", &e.editorData.Levels, 0,
				fxp.MaxBasePoints, false)
		}
		perLevelField = addLabelAndDecimalField(wrapper, nil, "", i18n.Text("Cost Per Level"), "",
			&e.editorData.PointsPerLevel, -fxp.MaxBasePoints, fxp.MaxBasePoints)
		maxLevelField = addLabelAndScriptField(content, nil, "", i18n.Text("Maximum Level"),
			i18n.Text("The maximum level allowed for this trait. May be a number or a script expression. Leave blank for no maximum."),
			func() string { return e.editorData.MaxLevels },
			func(value string) {
				e.editorData.MaxLevels = value
				MarkModified(content)
			},
			func() string { return readApart(e.editedInPlace(), (*gurps.Trait).MaxLevelsScriptError) }, false)
		content.AddChild(NewFieldLeadingLabel(i18n.Text("Adjusted Maximum Level"), false))
		adjustedMaxLevelField := NewNonEditableField(func(field *NonEditableField) {
			if maximum := resolvedMaxLevels(); maximum > 0 {
				field.SetTitle(maximum.String())
			} else {
				field.SetTitle("")
			}
			field.MarkForLayoutAndRedraw()
		})
		adjInsets := adjustedMaxLevelField.Border().Insets()
		adjustedMaxLevelField.SetLayoutData(&unison.FlexLayoutData{
			MinSize: geom.NewSize(adjustedMaxLevelField.Font.SimpleWidth("9,999,999")+adjInsets.Left+adjInsets.Right, 0),
		})
		content.AddChild(adjustedMaxLevelField)
		AdjustFieldBlank(perLevelField, !e.editorData.CanLevel)
		if levelField != nil {
			AdjustFieldBlank(levelField, !e.editorData.CanLevel)
		}
		AdjustFieldBlank(maxLevelField, !e.editorData.CanLevel)
	}
	var crAdjPopup *unison.PopupMenu[selfctrl.Adjustment]
	if !choice {
		addLabelAndPopup(content, i18n.Text("Self-Control"), "", selfctrl.Rolls, &e.editorData.SelfControl)
		adjustment := i18n.Text("Self-Control Adjustment")
		crAdjPopup = addLabelAndPopup(content, adjustment, adjustment, selfctrl.Adjustments,
			&e.editorData.SelfControlAdj)
		if e.editorData.SelfControl == selfctrl.None {
			crAdjPopup.SetEnabled(false)
		}
		addLabelAndPopup(content, i18n.Text("Frequency of Appearance"), "", frequency.Rolls, &e.editorData.Frequency)
	}
	var ancestryPopup *unison.PopupMenu[string]
	var slotsField *IntegerField
	if e.target.Container() && !choice {
		addLabelAndPopup(content, i18n.Text("Container Type"), "", container.Types,
			&e.editorData.ContainerType)
		var choices []string
		for _, lib := range gurps.AvailableAncestries(gurps.GlobalSettings().Libraries) {
			for _, one := range lib.List {
				choices = append(choices, one.Name)
			}
		}
		ancestry := e.editorData.Ancestry
		ancestryPopup = addLabelAndPopup(content, i18n.Text("Ancestry"), "", choices, &e.editorData.Ancestry)
		if e.editorData.ContainerType != container.Ancestry {
			// The popup writes its first choice into the data when the ancestry is not among the choices, which is
			// the case for every container that is not an ancestry one, since those hold no ancestry at all. Put the
			// data back, so that an editor which has not been touched does not open already modified. The choice the
			// popup shows does not matter, since it is blanked for such a container.
			e.editorData.Ancestry = ancestry
		}
		AdjustPopupBlank(ancestryPopup, e.editorData.ContainerType != container.Ancestry)
		slotsField = addLabelAndIntegerField(content, nil, "", i18n.Text("Alternative Slots"),
			i18n.Text("How many of this container's children may be active at once; that many of the most expensive children are billed at full cost and the rest at 20%"),
			&e.editorData.AlternativeSlots, 0, maxAlternativeSlots)
		adjustSlotsField(slotsField, e.editorData.ContainerType)
	}
	addChoices(e, content)
	addPageRefLabelsAndFields(content, &e.editorData.PageRef, &e.editorData.PageRefHighlight, e.pageRefHighlight)
	if !choice {
		d := e.editorData
		content.AddChild(newNameablesPanel(&d.Nameables, func() map[string]int {
			return nameableUses([]string{d.Name, d.LocalNotes, d.UserDesc}, d.Prereq, d.Features, d.Weapons)
		}, func() map[string]nameable.Detail { return grantedNameableDefinitions(d.Features) }, &d.NameableLinks,
			func() []nameableModifier { return traitNameableModifiers(d.Modifiers) }, nil))
		content.AddChild(newPrereqPanel(entity, &e.editorData.Prereq, prereq.TypesForNonEquipment, false).
			withReplacementsFrom(e.editorData))
	}
	if e.target.Container() {
		if !choice {
			content.AddChild(newTraitModifiersPanel(e, entity, e.target, &e.editorData.Modifiers, e.editorData))
		}
	} else {
		content.AddChild(newFeaturesPanel(entity, e.target, &e.editorData.Features, false).
			withReplacementsFrom(e.editorData))
		content.AddChild(newTraitModifiersPanel(e, entity, e.target, &e.editorData.Modifiers, e.editorData))
		e.meleeWeapons = newWeaponsPanel(e, e.target, true, &e.editorData.Weapons)
		content.AddChild(e.meleeWeapons)
		e.rangedWeapons = newWeaponsPanel(e, e.target, false, &e.editorData.Weapons)
		content.AddChild(e.rangedWeapons)
		if entity != nil {
			content.AddChild(newStudyPanel(&e.editorData.StudyHoursNeeded, &e.editorData.Study))
		}
	}
	return func() {
		if perLevelField != nil {
			AdjustFieldBlank(perLevelField, !e.editorData.CanLevel)
		}
		if levelField != nil {
			AdjustFieldBlank(levelField, !e.editorData.CanLevel)
		}
		if maxLevelField != nil {
			AdjustFieldBlank(maxLevelField, !e.editorData.CanLevel)
		}
		if crAdjPopup != nil {
			if e.editorData.SelfControl == selfctrl.None {
				// Cleared only as the roll is taken away, so that an adjustment a sync with its source brought in
				// without a roll is kept.
				if crAdjPopup.Enabled() {
					crAdjPopup.SetEnabled(false)
					crAdjPopup.Select(selfctrl.NoAdjustment)
				}
			} else {
				crAdjPopup.SetEnabled(true)
			}
		}
		if ancestryPopup != nil {
			if e.editorData.ContainerType == container.Ancestry {
				if !ancestryPopup.Enabled() {
					AdjustPopupBlank(ancestryPopup, false)
					if ancestryPopup.IndexOfItem(e.editorData.Ancestry) == -1 {
						e.editorData.Ancestry = gurps.DefaultAncestry
					}
					ancestryPopup.Select(e.editorData.Ancestry)
				}
			} else {
				AdjustPopupBlank(ancestryPopup, true)
			}
		}
		if slotsField != nil {
			if e.editorData.ContainerType == container.AlternativeAbilities {
				if !slotsField.Enabled() {
					if e.editorData.AlternativeSlots < 1 {
						e.editorData.AlternativeSlots = 1
					}
					slotsField.SetText(strconv.Itoa(e.editorData.AlternativeSlots))
					adjustSlotsField(slotsField, e.editorData.ContainerType)
				}
			} else {
				adjustSlotsField(slotsField, e.editorData.ContainerType)
			}
		}
	}
}

// maxAlternativeSlots is the most children an alternative abilities container may bill at full cost. The value is
// mostly arbitrary, since alternative abilities are usually a small set of mutually exclusive options. It is enforced
// in the editor but not in the model, so that a character file with a higher value can still be loaded.
const maxAlternativeSlots = 20

// adjustSlotsField enables the alternative slots field when the container holds alternative abilities and blanks it
// otherwise. The field's minimum follows the container type: only an alternative abilities container needs at least one
// slot, while every other type holds zero, which must not be flagged as invalid. Since the blanking overlay covers just
// the field's content, an invalid field would otherwise leave its error color showing through the border insets.
func adjustSlotsField(field *IntegerField, containerType container.Type) {
	minSlots := 0
	if containerType == container.AlternativeAbilities {
		minSlots = 1
	}
	field.SetMinMax(minSlots, maxAlternativeSlots)
	field.Validate()
	AdjustFieldBlank(field, containerType != container.AlternativeAbilities)
}

// cloneTraitWithOverlay returns a throwaway copy of the trait holding the editor's pending data. The copy keeps the
// trait's ID, so whatever runs its scripts reads it through readApart.
func cloneTraitWithOverlay(t *gurps.Trait, overlay *gurps.TraitEditData) *gurps.Trait {
	clone := t.Clone(t.Source.LibraryFile, t.DataOwner(), t.Parent(), gurps.Copy)
	clone.TraitEditData = *overlay
	return clone
}
