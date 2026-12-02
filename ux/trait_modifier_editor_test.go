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

	"github.com/richardwilkes/gcs/v5/model/gurps"
	"github.com/richardwilkes/gcs/v5/model/gurps/enums/affects"
	"github.com/richardwilkes/gcs/v5/ux/uxtest"
	"github.com/richardwilkes/toolbox/v2/check"
	"github.com/richardwilkes/unison"
	uncheck "github.com/richardwilkes/unison/enums/check"
)

// TestTraitModifierEditorMultiplierCostAffectsTheTotal verifies that a cost entered as a multiplier, which can only
// apply to the whole cost, has the cost affect the total and locks that choice, while any other cost leaves it open.
func TestTraitModifierEditorMultiplierCostAffectsTheTotal(t *testing.T) {
	c := check.New(t)
	e, content := buildEditorContent(nil, gurps.NewTraitModifier(nil, nil, false), initTraitModifierEditor)
	row := panelBesideLabel(content, "Cost")
	if row == nil || len(row.Children()) < 2 {
		t.Fatal("the trait modifier editor must have a Cost row holding the cost and what it affects")
	}
	cost, ok := row.Children()[0].Self.(*StringField)
	if !ok {
		t.Fatal("the Cost row must start with the cost field")
	}
	popup, ok := row.Children()[1].Self.(*unison.PopupMenu[affects.Option])
	if !ok {
		t.Fatal("the cost field must be followed by what the cost affects")
	}
	selectPopupIndex(popup, slices.Index(affects.Options, affects.LevelsOnly))
	c.Equal(affects.LevelsOnly, e.editorData.Affects, "precondition: the popup sets what the cost affects")

	cost.SetText("x2")
	c.Equal("x2", e.editorData.CostAdj, "the field sets the cost")
	c.Equal(affects.Total, e.editorData.Affects, "a multiplier affects the total cost")
	c.False(popup.Enabled(), "and can't be made to affect anything else")

	cost.SetText("+5")
	c.True(popup.Enabled(), "any other cost can be made to affect part of the cost again")
}

// modifierShowTitles are the titles of the checkboxes that say where a modifier is shown, in the order they appear: the
// first goes with the name, the other two with the notes.
var modifierShowTitles = []string{"Show in title notes", "Show notes in owner's notes", "Show notes in attack usage"}

// checkModifierShowCheckBoxes checks that the content has the modifier's show checkboxes in order, that "Show notes in
// owner's notes" starts checked and clearing it hides the notes until it is checked again, and that the other two set
// their flags.
func checkModifierShowCheckBoxes(c check.Checker, content *unison.Panel, showInTitle, hideNotes, showOnWeapon *bool) {
	c.Helper()
	var titles []string
	for _, box := range uxtest.PanelsOfType[*CheckBox](content) {
		for _, want := range modifierShowTitles {
			if box.Text.String() == want {
				titles = append(titles, want)
			}
		}
	}
	c.Equal(modifierShowTitles, titles, "the show checkboxes appear once each, in order")

	c.False(*showInTitle, "precondition: the modifier starts out in the notes")
	c.False(*hideNotes, "precondition: the notes start out shown")
	c.False(*showOnWeapon, "precondition: the notes start out off attack usage")
	title := findCheckBoxTitled(content, modifierShowTitles[0])
	owner := findCheckBoxTitled(content, modifierShowTitles[1])
	attack := findCheckBoxTitled(content, modifierShowTitles[2])
	if title == nil || owner == nil || attack == nil {
		return
	}
	c.Equal(uncheck.Off, title.State, "the title notes box starts clear")
	c.Equal(uncheck.On, owner.State, "the owner's notes box starts checked")
	c.Equal(uncheck.Off, attack.State, "the attack usage box starts clear")
	clickCheckBox(title, true)
	c.True(*showInTitle, "checking the title notes box shows the modifier in the title")
	clickCheckBox(owner, false)
	c.True(*hideNotes, "clearing the owner's notes box hides the notes")
	clickCheckBox(owner, true)
	c.False(*hideNotes, "checking the owner's notes box again shows the notes")
	clickCheckBox(attack, true)
	c.True(*showOnWeapon, "checking the attack usage box shows the notes in attack usage")
}

// TestModifierEditorsShowCheckBoxes checks the show checkboxes of the trait and equipment modifier editors.
func TestModifierEditorsShowCheckBoxes(t *testing.T) {
	c := check.New(t)
	trait, content := buildEditorContent(nil, gurps.NewTraitModifier(nil, nil, false), initTraitModifierEditor)
	checkModifierShowCheckBoxes(c, content, &trait.editorData.ShowInTitle, &trait.editorData.HideNotes,
		&trait.editorData.ShowNotesOnWeapon)
	eqp, content := buildEditorContent(nil, gurps.NewEquipmentModifier(nil, nil, false), initEquipmentModifierEditor)
	checkModifierShowCheckBoxes(c, content, &eqp.editorData.ShowInTitle, &eqp.editorData.HideNotes,
		&eqp.editorData.ShowNotesOnWeapon)
}

// TestModifierNotesAreScriptFields verifies that the notes of a trait modifier, an equipment modifier and a modifier
// container, which may hold scripts, are edited in a script field, which checks them as the modifier attached to its
// item runs them, so that a script that reads self.attachedTo has nothing to report.
func TestModifierNotesAreScriptFields(t *testing.T) {
	const notes = "<script>self.attachedTo.name</script>"
	for _, one := range []struct {
		name    string
		content func(entity *gurps.Entity) *unison.Panel
	}{
		{
			name: "trait modifier",
			content: func(entity *gurps.Entity) *unison.Panel {
				m := gurps.NewTraitModifier(entity, nil, false)
				m.LocalNotes = notes
				gurps.NewTrait(entity, nil, false).AddModifiers(m)
				_, content := buildEditorContent(nil, m, initTraitModifierEditor)
				return content
			},
		},
		{
			name: "equipment modifier",
			content: func(entity *gurps.Entity) *unison.Panel {
				m := gurps.NewEquipmentModifier(entity, nil, false)
				m.LocalNotes = notes
				gurps.NewEquipment(entity, nil, false).AddModifiers(m)
				_, content := buildEditorContent(nil, m, initEquipmentModifierEditor)
				return content
			},
		},
		{
			name: "modifier container",
			content: func(entity *gurps.Entity) *unison.Panel {
				m := gurps.NewTraitModifier(entity, nil, true)
				m.LocalNotes = notes
				gurps.NewTrait(entity, nil, false).AddModifiers(m)
				_, content := buildEditorContent(nil, m, initTraitModifierEditor)
				return content
			},
		},
	} {
		t.Run(one.name, func(t *testing.T) {
			row := panelBesideLabel(one.content(gurps.NewEntity()), "Notes")
			if row == nil {
				t.Fatal("the editor must have a Notes field")
			}
			c := check.New(t)
			scriptRow, ok := row.Self.(*scriptFieldRow)
			c.True(ok, "the notes are edited in a script field")
			if ok {
				c.Equal("", scriptRow.message, "the script finds the item the modifier is attached to")
			}
		})
	}
}
