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
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/richardwilkes/gcs/v5/model/criteria"
	"github.com/richardwilkes/gcs/v5/model/fxp"
	"github.com/richardwilkes/gcs/v5/model/gurps"
	"github.com/richardwilkes/gcs/v5/model/gurps/enums/container"
	"github.com/richardwilkes/gcs/v5/model/gurps/enums/eqcontainer"
	"github.com/richardwilkes/gcs/v5/model/gurps/enums/picker"
	"github.com/richardwilkes/gcs/v5/model/gurps/enums/study"
	"github.com/richardwilkes/gcs/v5/model/nameable"
	"github.com/richardwilkes/gcs/v5/ux/uxtest"
	"github.com/richardwilkes/toolbox/v2/check"
	"github.com/richardwilkes/unison"
	"github.com/richardwilkes/unison/enums/mod"
)

// newChoiceTrait returns a trait container carrying template choices, holding a child for each of the given names.
func newChoiceTrait(name string, optionNames ...string) *gurps.Trait {
	choices := gurps.NewTrait(nil, nil, true)
	choices.Name = name
	choices.TemplatePicker.Type = picker.Count
	choices.TemplatePicker.Qualifier.Compare = criteria.EqualsNumber
	choices.TemplatePicker.Qualifier.Qualifier = fxp.One
	for _, optionName := range optionNames {
		option := gurps.NewTrait(nil, choices, false)
		option.Name = optionName
		choices.Children = append(choices.Children, option)
	}
	return choices
}

// newTestTemplateWithTraits returns a template dockable holding the given traits, all of them selected.
func newTestTemplateWithTraits(traits ...*gurps.Trait) *Template {
	data := gurps.NewTemplate()
	data.Traits = traits
	template := newTestTemplateDockable("Source", data)
	template.Traits.Table.SelectAll()
	return template
}

// pickFirstOption substitutes a non-interactive picker prompt that settles each top-level trait carrying template
// choices by taking its first option in its place, just as the real prompt dissolves the container into the options
// chosen. The count of times the prompt was used is returned.
func pickFirstOption(t *testing.T) *int {
	t.Helper()
	calls := 0
	uxtest.SwapForTest(t, &promptForPickers, func(_ promptOperation, parts *applyParts, _ bool) bool {
		calls++
		var revised []*gurps.Trait
		for _, row := range parts.traits.rows {
			if row.Container() && !row.TemplatePicker.IsZero() {
				option := row.Children[0]
				option.SetParent(row.Parent())
				revised = append(revised, option)
			} else {
				revised = append(revised, row)
			}
		}
		parts.traits.rows = revised
		return true
	})
	return &calls
}

// TestNewApplyPartsHoldsEachRowTypeInItsOwnPart verifies that newApplyParts holds the part it is given as the part for
// its row type, the one that places the rows in their table, whichever of the five types that is.
func TestNewApplyPartsHoldsEachRowTypeInItsOwnPart(t *testing.T) {
	c := check.New(t)
	// held returns how many rows each part holds, in the order traits, skills, spells, equipment and notes.
	held := func(parts *applyParts) []int {
		return []int{
			len(parts.traits.rows), len(parts.skills.rows), len(parts.spells.rows), len(parts.equipment.rows),
			len(parts.notes.rows),
		}
	}
	for _, tc := range []struct {
		name  string
		parts *applyParts
		want  []int
	}{
		{
			name:  "traits",
			parts: newApplyParts(applyPart[*gurps.Trait]{rows: []*gurps.Trait{gurps.NewTrait(nil, nil, false)}}),
			want:  []int{1, 0, 0, 0, 0},
		},
		{
			name:  "skills",
			parts: newApplyParts(applyPart[*gurps.Skill]{rows: []*gurps.Skill{gurps.NewSkill(nil, nil, false)}}),
			want:  []int{0, 1, 0, 0, 0},
		},
		{
			name:  "spells",
			parts: newApplyParts(applyPart[*gurps.Spell]{rows: []*gurps.Spell{gurps.NewSpell(nil, nil, false)}}),
			want:  []int{0, 0, 1, 0, 0},
		},
		{
			name: "equipment",
			parts: newApplyParts(applyPart[*gurps.Equipment]{
				rows: []*gurps.Equipment{gurps.NewEquipment(nil, nil, false)},
			}),
			want: []int{0, 0, 0, 1, 0},
		},
		{
			name:  "notes",
			parts: newApplyParts(applyPart[*gurps.Note]{rows: []*gurps.Note{gurps.NewNote(nil, nil, false)}}),
			want:  []int{0, 0, 0, 0, 1},
		},
	} {
		c.Equal(tc.want, held(tc.parts), "%s must be held as their own part", tc.name)
	}
}

// TestCopyFromTemplateToSheetResolvesPickers verifies that rows copied from a template onto a sheet have their
// template choices settled on the way, since only a template may hold them: the choice container dissolves into the
// options chosen.
func TestCopyFromTemplateToSheetResolvesPickers(t *testing.T) {
	c := check.New(t)
	sheet := newTestSheetForTemplate(t)
	entity := sheet.Entity()
	originalTraits := len(entity.Traits)
	template := newTestTemplateWithTraits(newChoiceTrait("Pick One", "First", "Second"))
	calls := pickFirstOption(t)

	copySelectionTo(template.Traits.Table, []*Sheet{sheet})

	c.Equal(1, *calls, "the choices must have been put to the user")
	c.Equal(originalTraits+1, len(entity.Traits), "only the chosen option must arrive")
	c.Equal("First", entity.Traits[len(entity.Traits)-1].Name, "the chosen option must take the container's place")
	c.False(gurps.HasTemplatePickerData(entity.Traits...), "no template choices may reach the sheet")
}

// TestCopyToTemplateNormalizesChoices verifies that a choice container copied into a template keeps its choices without
// any being put to the user, nor any prompt for the modifiers of its options, and arrives stripped of everything a
// choice container doesn't use, just as it would have been had the template loaded it, while the rows being copied are
// left alone.
func TestCopyToTemplateNormalizesChoices(t *testing.T) {
	c := check.New(t)
	choices := newChoiceTrait("Pick One", "First", "Second")
	choices.Modifiers = []*gurps.TraitModifier{newSwitchableTraitModifier("Retractable")}
	choices.Tags = []string{"Advantage"}
	choices.VTTNotes = "vtt"
	choices.Source = gurps.Source{Library: "lib", Path: "choices.adq", TID: choices.ID()}
	choices.Children[0].Modifiers = []*gurps.TraitModifier{newSwitchableTraitModifier("Retractable")}
	source := newTestTemplateWithTraits(choices)
	destinationData := gurps.NewTemplate()
	destination := newTestTemplateDockable("Destination", destinationData)
	calls := pickFirstOption(t)
	prompts := captureModifierPrompts(t)

	copySelectionTo(source.Traits.Table, []*Template{destination})

	c.Equal(0, *calls, "a template may hold choices, so none must be put to the user")
	c.Equal(0, len(*prompts), "a copy between templates must not prompt for modifiers")
	c.Equal(1, len(destinationData.Traits))
	arrived := destinationData.Traits[0]
	c.True(gurps.IsTemplateChoiceContainer(arrived), "the choices must have been kept")
	c.Equal(0, len(arrived.Modifiers), "the choice must arrive without modifiers")
	c.Equal(0, len(arrived.Tags), "the choice must arrive without tags")
	c.Equal("", arrived.VTTNotes, "the choice must arrive without VTT notes")
	c.True(arrived.Source.IsZero(), "the choice must arrive without a source")
	c.Equal(1, len(choices.Modifiers), "the rows copied from must be left alone")
	c.Equal(1, len(choices.Tags), "the rows copied from must be left alone")
}

// TestCopyFromSheetToSheetIsAPlainCopy verifies that rows copied from one sheet to another aren't applied again: their
// modifiers were settled when they arrived on the first sheet.
func TestCopyFromSheetToSheetIsAPlainCopy(t *testing.T) {
	c := check.New(t)
	source := newTestSheetForTemplate(t)
	trait := gurps.NewTrait(source.Entity(), nil, false)
	trait.Name = "Claws"
	trait.Modifiers = []*gurps.TraitModifier{newSwitchableTraitModifier("Retractable")}
	source.Entity().Traits = []*gurps.Trait{trait}
	source.Rebuild(true)
	source.Traits.Table.SelectAll()
	destination := newTestSheetForTemplate(t)
	originalTraits := len(destination.Entity().Traits)
	prompts := captureModifierPrompts(t)
	uxtest.SwapForTest(t, &promptForPickers, func(op promptOperation, parts *applyParts, promptChoices bool) bool {
		c.False(promptChoices, "no modifier prompt follows")
		return processPickers(op, parts, promptChoices)
	})

	copySelectionTo(source.Traits.Table, []*Sheet{destination})

	c.Equal(0, len(*prompts), "a copy between sheets must not prompt for modifiers")
	c.Equal(originalTraits+1, len(destination.Entity().Traits), "the trait must have been copied")
}

// newAncestryTrait returns an enabled ancestry container for the named built-in ancestry.
func newAncestryTrait(name string) *gurps.Trait {
	trait := gurps.NewTrait(nil, nil, true)
	trait.Name = name
	trait.ContainerType = container.Ancestry
	trait.Ancestry = name
	return trait
}

// TestAncestryQuestionOnlyForChosenAncestry verifies that the question of disabling the character's existing ancestry,
// and that of randomizing again, are only put when an ancestry actually arrives: one that is an option of a template
// choice and isn't chosen doesn't bring either.
func TestAncestryQuestionOnlyForChosenAncestry(t *testing.T) {
	c := check.New(t)
	for _, chooseAncestry := range []bool{false, true} {
		sheet := newTestSheetForTemplate(t)
		entity := sheet.Entity()
		existing := newAncestryTrait("Human")
		existing.SetDataOwner(entity)
		entity.Traits = append(entity.Traits, existing)
		sheet.Rebuild(true)
		choices := newChoiceTrait("Pick One", "Plain Option")
		ancestry := newAncestryTrait("Human")
		ancestry.SetParent(choices)
		if chooseAncestry {
			choices.Children = append([]*gurps.Trait{ancestry}, choices.Children...)
		} else {
			choices.Children = append(choices.Children, ancestry)
		}
		template := newTestTemplateWithTraits(choices)
		pickFirstOption(t)
		asked := 0
		uxtest.SwapForTest(t, &askToDisableExistingAncestry, func(_ promptOperation, _, _ []string) bool {
			asked++
			return false
		})
		randomizeAsked := 0
		uxtest.SwapForTest(t, &askToRandomizeAgain, func(_ promptOperation) bool {
			randomizeAsked++
			return false
		})

		copySelectionTo(template.Traits.Table, []*Sheet{sheet})

		if chooseAncestry {
			c.Equal(1, asked, "a chosen ancestry must bring the question")
		} else {
			c.Equal(0, asked, "an ancestry that wasn't chosen must not bring the question")
			c.Equal(0, randomizeAsked, "an ancestry that wasn't chosen must not bring randomization")
		}
	}
}

// TestAncestryQuestionNamesTheContainers verifies that the question of disabling the character's existing ancestry
// names the ancestry containers, not the ancestry they link to, since many containers may link to the same one, and
// that the name of the arriving container is the one its nameables settled on.
func TestAncestryQuestionNamesTheContainers(t *testing.T) {
	c := check.New(t)
	sheet := newTestSheetForTemplate(t)
	entity := sheet.Entity()
	existing := newAncestryTrait("Human")
	existing.Name = "Northern Human"
	existing.SetDataOwner(entity)
	entity.Traits = append(entity.Traits, existing)
	sheet.Rebuild(true)
	arriving := newAncestryTrait("Human")
	arriving.Name = "Desert Human (@Tribe@)"
	template := newTestTemplateWithTraits(arriving)
	uxtest.SwapForTest(t, &promptForNameables, func(_ promptOperation, sections []nameablesSection) bool {
		for _, section := range sections {
			for k := range section.Nameables {
				section.Nameables[k] = "Sand"
			}
		}
		return true
	})
	var incomingNames, existingNames []string
	uxtest.SwapForTest(t, &askToDisableExistingAncestry, func(_ promptOperation, incoming, existing []string) bool {
		incomingNames = incoming
		existingNames = existing
		return false
	})
	uxtest.SwapForTest(t, &askToRandomizeAgain, func(_ promptOperation) bool { return false })

	copySelectionTo(template.Traits.Table, []*Sheet{sheet})

	c.Equal([]string{"Desert Human (Sand)"}, incomingNames, "the arriving container must be named, with its nameables settled")
	c.Equal([]string{"Northern Human"}, existingNames, "the existing container must be named")
}

// TestCopyOfAncestryBetweenSheetsOffersRandomization verifies that an ancestry copied from one sheet to another brings
// the offer to randomize the profile again, just as one arriving from a template or library does.
func TestCopyOfAncestryBetweenSheetsOffersRandomization(t *testing.T) {
	c := check.New(t)
	source := newTestSheetForTemplate(t)
	ancestry := newAncestryTrait("Human")
	ancestry.SetDataOwner(source.Entity())
	source.Entity().Traits = []*gurps.Trait{ancestry}
	source.Rebuild(true)
	source.Traits.Table.SelectAll()
	destination := newTestSheetForTemplate(t)
	offered := 0
	uxtest.SwapForTest(t, &askToRandomizeAgain, func(_ promptOperation) bool {
		offered++
		return false
	})

	copySelectionTo(source.Traits.Table, []*Sheet{destination})

	c.Equal(1, offered, "copying an ancestry between sheets must offer to randomize the profile again")
}

// TestRandomizationSeesTheArrivingTraits verifies that the profile is randomized against the character as it is once
// the rows have arrived. The Human ancestry derives height from ST, and a template raising ST by 10 moves the range of
// heights it can give from 63-73 inches to 83-93, so a height drawn against the ST the character had beforehand is
// told apart from one drawn against the ST it has now. Undo puts back the profile the randomization replaced, and redo
// the one it drew.
func TestRandomizationSeesTheArrivingTraits(t *testing.T) {
	c := check.New(t)
	sheet := newTestSheetForTemplate(t)
	entity := sheet.Entity()
	before := entity.Profile.ProfileRandom
	strong := gurps.NewTrait(nil, nil, false)
	strong.Name = "Increased Strength"
	bonus := gurps.NewAttributeBonus(gurps.StrengthID)
	bonus.Amount = fxp.FromInteger(10)
	strong.Features = gurps.Features{bonus}
	data := gurps.NewTemplate()
	data.Traits = []*gurps.Trait{newAncestryTrait("Human"), strong}
	template := newTestTemplateDockable("Strong", data)

	c.True(template.applyTemplateToSheet(sheet, promptOperation{}, true), "the template must be applied")

	c.Equal(fxp.FromInteger(20), entity.ResolveAttributeCurrent(gurps.StrengthID), "the template must raise ST to 20")
	height := fxp.Int(entity.Profile.Height)
	c.True(height >= fxp.FromInteger(83) && height <= fxp.FromInteger(93),
		"the height must have been drawn for ST 20, not ST 10, got "+height.String()+" inches")
	randomized := entity.Profile.ProfileRandom
	sheet.undoMgr.Undo()
	c.Equal(before, entity.Profile.ProfileRandom, "undo must put back the profile the randomization replaced")
	sheet.undoMgr.Redo()
	c.Equal(randomized, entity.Profile.ProfileRandom, "redo must put back the profile the randomization drew")
}

// TestCanceledModifierPromptLeavesSheetUntouched verifies that canceling the modifier prompt of a copy onto a sheet
// abandons the copy, leaving the sheet exactly as it was and nothing to undo.
func TestCanceledModifierPromptLeavesSheetUntouched(t *testing.T) {
	c := check.New(t)
	sheet := newTestSheetForTemplate(t)
	entity := sheet.Entity()
	originalTraits := len(entity.Traits)
	trait := gurps.NewTrait(nil, nil, false)
	trait.Name = "Claws"
	trait.Modifiers = []*gurps.TraitModifier{newSwitchableTraitModifier("Retractable")}
	source := newLibraryStyleTraitsTable(trait)
	source.SelectAll()
	uxtest.SwapForTest(t, &promptForTraitModifiers, func(_ *modifierPromptInfo, _ []*gurps.TraitModifier) (changed, canceled bool) {
		return false, true
	})

	copySelectionTo(source, []*Sheet{sheet})

	c.Equal(originalTraits, len(entity.Traits), "nothing may have been added to the sheet")
	c.Equal(originalTraits, len(sheet.Traits.Table.RootRows()), "the traits list must show the original rows")
	c.False(sheet.Modified(), "the sheet must not be left marked as modified")
	c.False(sheet.undoMgr.CanUndo(), "nothing was changed, so there must be nothing to undo")
}

// dragged returns the table's rows as the data a drag of all of them hands over.
func dragged(table *unison.Table[*Node[*gurps.Trait]]) *unison.TableDragData[*Node[*gurps.Trait]] {
	return &unison.TableDragData[*Node[*gurps.Trait]]{Table: table, Rows: table.RootRows()}
}

// TestDropOnSheetIsAppliedWhereItLanded verifies that a drop onto a sheet goes through the same application as a copy,
// with the rows ending up where they were dropped -- here, inside a closed container, ahead of the row already there,
// the container being opened to show them selected -- and that the whole of it, the opening included, can be undone in
// one step and redone.
func TestDropOnSheetIsAppliedWhereItLanded(t *testing.T) {
	c := check.New(t)
	sheet := newTestSheetForTemplate(t)
	entity := sheet.Entity()
	group := gurps.NewTrait(entity, nil, true)
	group.Name = "Group"
	group.SetOpen(false)
	existing := gurps.NewTrait(entity, group, false)
	existing.Name = "Existing"
	group.Children = []*gurps.Trait{existing}
	entity.Traits = append(entity.Traits, group)
	sheet.Rebuild(true)
	roots := sheet.Traits.Table.RootRows()
	groupRow := roots[len(roots)-1]
	trait := gurps.NewTrait(nil, nil, false)
	trait.Name = "Claws"
	trait.Modifiers = []*gurps.TraitModifier{newSwitchableTraitModifier("Retractable")}
	from := newLibraryStyleTraitsTable(trait)
	var childrenWhenPrompted int
	uxtest.SwapForTest(t, &promptForTraitModifiers, func(_ *modifierPromptInfo, modifiers []*gurps.TraitModifier) (changed, canceled bool) {
		childrenWhenPrompted = len(group.Children)
		modifiers[0].SetDisabled(false)
		return true, false
	})

	c.True(applyDrop(dragged(from), sheet.Traits.Table, groupRow, 0), "the drop must go through")

	c.Equal(1, childrenWhenPrompted, "nothing may be added to the sheet while the user is being asked")
	c.Equal(2, len(group.Children), "the dropped row must have been placed once")
	c.Equal("Claws", group.Children[0].Name, "the dropped row must be where it was dropped")
	c.Equal(group, group.Children[0].Parent(), "the dropped row must belong to the container it was dropped into")
	c.False(group.Children[0].Modifiers[0].IsDisabled(), "the answer to the modifier prompt must have been kept")
	c.True(group.IsOpen(), "the container dropped into must be opened to show the dropped row")
	rows := sheet.Traits.Table.SelectedRows(false)
	selected := make([]string, 0, len(rows))
	for _, row := range rows {
		selected = append(selected, row.Data().Name)
	}
	c.Equal([]string{"Claws"}, selected, "the dropped row must be left selected")
	c.True(sheet.undoMgr.CanUndo(), "the drop must be undoable")

	sheet.undoMgr.Undo()
	group = entity.Traits[len(entity.Traits)-1]
	c.Equal(1, len(group.Children), "undo must take the dropped row back out")
	c.Equal("Existing", group.Children[0].Name)
	c.False(group.IsOpen(), "undo must close the container the drop opened")

	sheet.undoMgr.Redo()
	group = entity.Traits[len(entity.Traits)-1]
	c.Equal(2, len(group.Children), "redo must put the dropped row back")
	c.True(group.IsOpen(), "redo must open the container again so that the dropped row is showing")
}

// TestDropOnSheetWithCanceledPickerLeavesSheetUntouched verifies that canceling the template choices of rows dropped
// onto a sheet refuses the drop, leaving the sheet as it was.
func TestDropOnSheetWithCanceledPickerLeavesSheetUntouched(t *testing.T) {
	c := check.New(t)
	sheet := newTestSheetForTemplate(t)
	entity := sheet.Entity()
	originalTraits := len(entity.Traits)
	source := newTestTemplateWithTraits(newChoiceTrait("Pick One", "First", "Second"))
	calls := 0
	uxtest.SwapForTest(t, &promptForPickers, func(_ promptOperation, _ *applyParts, _ bool) bool {
		calls++
		return false
	})

	c.False(applyDrop(dragged(source.Traits.Table), sheet.Traits.Table, nil, -1), "the drop must be refused")

	c.Equal(1, calls, "the choices must have been put to the user")
	c.Equal(originalTraits, len(entity.Traits), "nothing may have been added")
	c.False(sheet.Modified(), "the sheet must not be marked as modified")
	c.False(sheet.undoMgr.CanUndo(), "nothing was changed, so there must be nothing to undo")
}

// TestDropOnLibraryAsksBeforeRemovingPickers verifies that rows carrying template choices dropped onto a library are
// only let in once the user agrees to the choices being removed, and that the choice containers then also lose their
// source, since only a template may hold choices and a template is never a source.
func TestDropOnLibraryAsksBeforeRemovingPickers(t *testing.T) {
	c := check.New(t)
	choices := newChoiceTrait("Pick One", "First", "Second")
	choices.Source = gurps.Source{Library: "lib", Path: "x.adq", TID: choices.ID()}
	source := newTestTemplateWithTraits(choices)

	for _, accept := range []bool{false, true} {
		to := newLibraryStyleTraitsTable()
		provider, ok := to.ClientData()[TableProviderClientKey].(TableProvider[*gurps.Trait])
		c.True(ok)
		asked := 0
		uxtest.SwapForTest(t, &confirmTemplatePickerDataRemoval, func(_ promptOperation, _ []string) bool {
			asked++
			return accept
		})

		c.Equal(accept, applyDrop(dragged(source.Traits.Table), to, nil, -1))

		c.Equal(1, asked, "the user must have been asked")
		if accept {
			c.Equal(1, len(provider.RootData()), "an accepted drop must be let in")
			dropped := provider.RootData()[0]
			c.False(gurps.HasTemplatePickerData(dropped), "the choices must have been removed")
			c.Equal(gurps.Source{}, dropped.Source, "the container that lost its choices must lose its source too")
			c.Equal(2, len(dropped.Children), "the options must be kept")
		} else {
			c.Equal(0, len(provider.RootData()), "a refused drop must leave the list alone")
		}
		c.True(gurps.HasTemplatePickerData(choices), "the template's own row must keep its choices")
	}
}

// TestCopyOutOfATemplateClearsPickSeparately verifies that only a template keeps a group's flag to be picked from
// separately, even with no choice around it.
func TestCopyOutOfATemplateClearsPickSeparately(t *testing.T) {
	c := check.New(t)
	group := gurps.NewTrait(nil, nil, true)
	group.PickSeparately = true
	source := newTestTemplateWithTraits(group)

	library := newLibraryStyleTraitsTable()
	c.True(applyDrop(dragged(source.Traits.Table), library, nil, -1))
	provider, ok := library.ClientData()[TableProviderClientKey].(TableProvider[*gurps.Trait])
	c.True(ok)
	c.False(provider.RootData()[0].PickSeparately, "a library doesn't keep it")

	sheet := newTestSheetForTemplate(t)
	copySelectionTo(source.Traits.Table, []*Sheet{sheet})
	traits := sheet.Entity().Traits
	c.False(traits[len(traits)-1].PickSeparately, "a sheet doesn't keep it")
	c.True(group.PickSeparately, "the template keeps it")
}

// TestCopyOffASheetClearsUserDesc verifies that a trait's user description, the user's own note on a trait of their
// character sheet, is removed from a copy of the trait arriving in a library or a template, child included, while a
// copy arriving on another sheet keeps it and the trait copied from is left alone.
func TestCopyOffASheetClearsUserDesc(t *testing.T) {
	c := check.New(t)
	source := newTestSheetForTemplate(t)
	group := gurps.NewTrait(source.Entity(), nil, true)
	group.Name = "Quirks"
	group.UserDesc = "Mine"
	child := gurps.NewTrait(source.Entity(), group, false)
	child.Name = "Hums"
	child.UserDesc = "Also mine"
	group.Children = []*gurps.Trait{child}
	source.Entity().Traits = []*gurps.Trait{group}
	source.Rebuild(true)
	source.Traits.Table.SelectAll()
	descs := func(root *gurps.Trait) []string { return []string{root.UserDesc, root.Children[0].UserDesc} }

	library := newLibraryStyleTraitsTable()
	c.True(applyDrop(dragged(source.Traits.Table), library, nil, -1))
	provider, ok := library.ClientData()[TableProviderClientKey].(TableProvider[*gurps.Trait])
	c.True(ok)
	c.Equal([]string{"", ""}, descs(provider.RootData()[0]), "a library doesn't keep them")

	templateData := gurps.NewTemplate()
	copySelectionTo(source.Traits.Table, []*Template{newTestTemplateDockable("Destination", templateData)})
	c.Equal([]string{"", ""}, descs(templateData.Traits[0]), "a template doesn't keep them")

	destination := newTestSheetForTemplate(t)
	copySelectionTo(source.Traits.Table, []*Sheet{destination})
	traits := destination.Entity().Traits
	c.Equal([]string{"Mine", "Also mine"}, descs(traits[len(traits)-1]), "a sheet keeps them")
	c.Equal([]string{"Mine", "Also mine"}, descs(group), "the trait copied from is left alone")
}

// transferPrompt records one prompt a transfer put up: which prompt it was, the operation it was told it is part of
// and, for a modifier prompt, the row it asked about and its place in the count.
type transferPrompt struct {
	prompt      string
	name        string
	description string
	row         string
	location    string
	step        int
	steps       int
}

// TestApplyTemplatePromptSequence verifies the prompts applying a template puts up, in order, and that each is told the
// operation it is part of: the template choices, one modifier prompt per row with modifiers counted across the traits
// and the equipment as a single run, the substitutions, the ancestry question naming both ancestries, and the offer to
// randomize again.
func TestApplyTemplatePromptSequence(t *testing.T) {
	c := check.New(t)
	sheet := newTestSheetForTemplate(t)
	entity := sheet.Entity()
	existing := newAncestryTrait("Human")
	existing.SetDataOwner(entity)
	entity.Traits = append(entity.Traits, existing)
	sheet.Rebuild(true)

	// Named for what the test is about but linked to an ancestry that exists without a library, as only an ancestry
	// that can be found counts as arriving.
	elf := newAncestryTrait("Human")
	elf.Name = "Elf"
	keenSenses := gurps.NewTrait(nil, elf, false)
	keenSenses.Name = "Keen Senses"
	keenSenses.AddModifiers(gurps.NewTraitModifier(nil, nil, false))
	elf.Children = []*gurps.Trait{keenSenses}
	talent := gurps.NewTrait(nil, nil, false)
	talent.Name = "Talent (@Subject@)"
	talent.AddModifiers(gurps.NewTraitModifier(nil, nil, false))
	sword := gurps.NewEquipment(nil, nil, false)
	sword.Name = "Sword"
	sword.AddModifiers(gurps.NewEquipmentModifier(nil, nil, false))
	data := gurps.NewTemplate()
	data.Traits = []*gurps.Trait{elf, talent}
	data.Equipment = []*gurps.Equipment{sword}
	template := newTestTemplateDockable("Source", data)

	var prompts []transferPrompt
	record := func(prompt string, op promptOperation) {
		prompts = append(prompts, transferPrompt{prompt: prompt, name: op.name, description: op.description})
	}
	recordModifiers := func(info *modifierPromptInfo) {
		prompts = append(prompts, transferPrompt{
			prompt:      "modifiers",
			name:        info.op.name,
			description: info.op.description,
			row:         info.name,
			location:    info.location,
			step:        info.step,
			steps:       info.steps,
		})
	}
	uxtest.SwapForTest(t, &promptForPickers, func(op promptOperation, _ *applyParts, promptChoices bool) bool {
		c.True(promptChoices, "the modifier prompt follows, so the picker must cost rows as it will see them")
		record("choices", op)
		return true
	})
	uxtest.SwapForTest(t, &promptForTraitModifiers, func(info *modifierPromptInfo, _ []*gurps.TraitModifier) (changed, canceled bool) {
		recordModifiers(info)
		return false, false
	})
	uxtest.SwapForTest(t, &promptForEquipmentModifiers, func(info *modifierPromptInfo, _ []*gurps.EquipmentModifier) (changed, canceled bool) {
		recordModifiers(info)
		return false, false
	})
	uxtest.SwapForTest(t, &promptForNameables, func(op promptOperation, sections []nameablesSection) bool {
		record("substitutions", op)
		c.Equal(1, len(sections), "only the talent carries a nameable")
		c.Equal("Talent (@Subject@)", sections[0].Title)
		return true
	})
	uxtest.SwapForTest(t, &askToDisableExistingAncestry, func(op promptOperation, incoming, existing []string) bool {
		record("ancestry", op)
		c.Equal([]string{"Elf"}, incoming)
		c.Equal([]string{"Human"}, existing)
		return false
	})
	uxtest.SwapForTest(t, &askToRandomizeAgain, func(op promptOperation) bool {
		record("randomize", op)
		return false
	})

	op := promptOperation{name: "Apply Template", description: "Applying template Source to test"}
	c.True(template.applyTemplateToSheet(sheet, op, false))

	plain := func(prompt string) transferPrompt {
		return transferPrompt{prompt: prompt, name: op.name, description: op.description}
	}
	modifiers := func(row, location string, step int) transferPrompt {
		return transferPrompt{
			prompt:      "modifiers",
			name:        op.name,
			description: op.description,
			row:         row,
			location:    location,
			step:        step,
			steps:       3,
		}
	}
	c.Equal([]transferPrompt{
		plain("choices"),
		modifiers("Keen Senses", "Trait in Elf", 1),
		modifiers("Talent (@Subject@)", "", 2),
		modifiers("Sword", "", 3),
		plain("substitutions"),
		plain("ancestry"),
		plain("randomize"),
	}, prompts)
}

// TestApplyTemplateCountsModifierPromptsBeforeAskingThem verifies that the modifier prompts of a transfer are numbered
// from a count made before any is answered: a preconfigured trait is only asked about while a mandatory choice of its
// has no pick, so answering its prompt takes it out of any count made afterward.
func TestApplyTemplateCountsModifierPromptsBeforeAskingThem(t *testing.T) {
	c := check.New(t)
	sheet := newTestSheetForTemplate(t)
	trait := gurps.NewTrait(nil, nil, false)
	trait.Name = "Talent"
	trait.Preconfigured = true
	trait.AddModifiers(newTraitModifierChoiceFor(nil, true, []string{"A", "B"}))
	sword := gurps.NewEquipment(nil, nil, false)
	sword.Name = "Sword"
	sword.AddModifiers(gurps.NewEquipmentModifier(nil, nil, false))
	data := gurps.NewTemplate()
	data.Traits = []*gurps.Trait{trait}
	data.Equipment = []*gurps.Equipment{sword}
	template := newTestTemplateDockable("Source", data)

	type step struct {
		row         string
		step, steps int
	}
	var steps []step
	uxtest.SwapForTest(t, &promptForTraitModifiers, func(info *modifierPromptInfo, modifiers []*gurps.TraitModifier) (changed, canceled bool) {
		steps = append(steps, step{row: info.name, step: info.step, steps: info.steps})
		// Answer as the user must, by making the choice.
		gurps.ModifierChoiceOptions(modifiers[0])[0].SetDisabled(false)
		return true, false
	})
	uxtest.SwapForTest(t, &promptForEquipmentModifiers, func(info *modifierPromptInfo, _ []*gurps.EquipmentModifier) (changed, canceled bool) {
		steps = append(steps, step{row: info.name, step: info.step, steps: info.steps})
		return false, false
	})
	uxtest.SwapForTest(t, &promptForNameables, func(_ promptOperation, _ []nameablesSection) bool { return true })
	uxtest.SwapForTest(t, &askToRandomizeAgain, func(_ promptOperation) bool { return false })

	c.True(template.applyTemplateToSheet(sheet, promptOperation{}, false))
	c.Equal([]step{{row: "Talent", step: 1, steps: 2}, {row: "Sword", step: 2, steps: 2}}, steps)
}

// TestCopyToSheetListOffThePageIsAppliedAsToASheet verifies that rows copied onto a sheet whose layout leaves their list
// off the page are still applied as to a sheet, with the ancestry question put, and recorded for undo, although the list
// is attached to neither the sheet nor its undo manager.
func TestCopyToSheetListOffThePageIsAppliedAsToASheet(t *testing.T) {
	c := check.New(t)
	sheet := newTestSheetForTemplate(t)
	entity := sheet.Entity()
	existing := newAncestryTrait("Human")
	existing.SetDataOwner(entity)
	entity.Traits = append(entity.Traits, existing)
	sheet.hideLayoutBlock(gurps.BlockTraitsKey)
	sheet.undoMgr.Clear()
	c.Nil(sheet.Traits.Parent(), "the traits list must be off the page")
	before := len(entity.Traits)
	// The arriving container links to the embedded Human ancestry, the one ancestry sure to resolve with no library
	// installed, as in CI, under a name of its own.
	elf := newAncestryTrait("Human")
	elf.Name = "Elf"
	source := newLibraryStyleTraitsTable(elf)
	source.SelectAll()
	asked := 0
	uxtest.SwapForTest(t, &askToDisableExistingAncestry, func(_ promptOperation, _, _ []string) bool {
		asked++
		return true
	})
	uxtest.SwapForTest(t, &askToRandomizeAgain, func(_ promptOperation) bool { return false })
	// Undo puts back copies of the rows, so the existing ancestry is found again by name.
	humanDisabled := func() bool {
		for _, trait := range entity.Traits {
			if trait.Name == "Human" {
				return trait.Disabled
			}
		}
		t.Fatal("the existing ancestry must still be on the sheet")
		return false
	}

	copySelectionTo(source, []*Sheet{sheet})

	c.Equal(1, asked, "the ancestry question must be put, as it is for a list on the page")
	c.True(humanDisabled(), "the answer must be acted on")
	c.Equal(before+1, len(entity.Traits), "the ancestry must have been copied")
	c.True(sheet.undoMgr.CanUndo(), "the copy must be recorded for undo")
	c.Equal("Undo Insert Trait Container", sheet.undoMgr.UndoTitle())
	sheet.undoMgr.Undo()
	c.Equal(before, len(entity.Traits), "undo must take the copy back")
	c.False(humanDisabled(), "undo must enable the existing ancestry again")
}

// TestCopyToTemplateNormalizesEquipmentChoices verifies that an equipment choice copied into a template arrives
// normalized, as if the template had loaded it: a physical container carrying template choices becomes a group, loses
// its VTT notes, tags and source, and arrives equipped. The rows being copied are left alone.
func TestCopyToTemplateNormalizesEquipmentChoices(t *testing.T) {
	c := check.New(t)
	choices := gurps.NewEquipment(nil, nil, true)
	choices.Name = "Pick One"
	choices.TemplatePicker.Type = picker.Count
	choices.TemplatePicker.Qualifier.Qualifier = fxp.One
	choices.VTTNotes = "vtt"
	choices.Tags = []string{"Gear"}
	choices.Source = gurps.Source{Library: "lib", Path: "choices.eqp", TID: choices.ID()}
	choices.Equipped = false
	option := gurps.NewEquipment(nil, choices, false)
	option.Name = "Rope"
	choices.Children = []*gurps.Equipment{option}
	source := newTestTemplateWithEquipment(choices)
	source.Equipment.Table.SelectAll()
	destinationData := gurps.NewTemplate()
	destination := newTestTemplateDockable("Destination", destinationData)

	copySelectionTo(source.Equipment.Table, []*Template{destination})

	c.Equal(1, len(destinationData.Equipment))
	arrived := destinationData.Equipment[0]
	c.True(gurps.IsTemplateChoiceContainer(arrived), "the choices must have been kept")
	c.Equal(eqcontainer.Group, arrived.ContainerType, "the choice must arrive as a group")
	c.Equal("", arrived.VTTNotes, "the choice must arrive without VTT notes")
	c.Equal(0, len(arrived.Tags), "the choice must arrive without tags")
	c.True(arrived.Source.IsZero(), "the choice must arrive without a source")
	c.True(arrived.Equipped, "the choice must arrive equipped")
	c.Equal(1, len(arrived.Children), "the options must have been kept")
	c.Equal(eqcontainer.Container, choices.ContainerType, "the rows copied from must be left alone")
	c.Equal(1, len(choices.Tags), "the rows copied from must be left alone")
}

// TestAllRemainingCarriesAcrossPartsAndIntoModifierPrompts verifies that asking for the picks still to come to be made
// at random, in the first picker of a transfer, also answers the pickers of its other lists and each modifier prompt
// that asks for a pick, before the prompts left are counted.
func TestAllRemainingCarriesAcrossPartsAndIntoModifierPrompts(t *testing.T) {
	c := check.New(t)
	screen, wnd := uxtest.StartHeadlessWorkspace(t, c)
	needsPick := func(trait *gurps.Trait) *gurps.Trait {
		trait.Modifiers = []*gurps.TraitModifier{newTraitModifierChoiceFor(nil, true, []string{"Low", "High"})}
		return trait
	}
	traitChoice := newChoiceTrait("Pick One", "First", "Second")
	for _, option := range traitChoice.Children {
		needsPick(option)
	}
	alone := gurps.NewTrait(nil, nil, false)
	alone.Name = "Alone"
	needsPick(alone)
	optional := gurps.NewTrait(nil, nil, false)
	optional.Name = "Optional"
	optional.Modifiers = []*gurps.TraitModifier{gurps.NewTraitModifier(nil, nil, false)}
	skillChoice := gurps.NewSkillChoiceContainer(nil, nil)
	skillChoice.Children = []*gurps.Skill{newTestSkill("Brawling", fxp.Two, nil), newTestSkill("Karate", fxp.Two, nil)}
	SetParents(skillChoice.Children, skillChoice)
	var asked []string
	uxtest.SwapForTest(t, &promptForTraitModifiers, func(info *modifierPromptInfo, _ []*gurps.TraitModifier) (changed, canceled bool) {
		asked = append(asked, fmt.Sprintf("%s (%d of %d)", info.name, info.step, info.steps))
		return false, false
	})
	var sheet *Sheet
	screen.Do(func() { sheet = newTestSheetForTemplate(t) })
	parts := &applyParts{
		traits: applyPart[*gurps.Trait]{
			table: sheet.Traits.Table,
			rows:  []*gurps.Trait{traitChoice, alone, optional},
			index: -1,
		},
		skills: applyPart[*gurps.Skill]{table: sheet.Skills.Table, rows: []*gurps.Skill{skillChoice}, index: -1},
	}
	done, ok := false, false
	c.True(screen.Post(func() {
		ok = promptForTransfer(parts, applyOptions{resolvePickers: true, promptForChoices: true}, promptOperation{})
		done = true
	}))
	screen.Sync()
	dialogWnd, _ := modalDialog(t, screen, wnd)
	var button *unison.Button
	screen.Do(func() { button = buttonWithTitle(dialogWnd.Content(), "Auto Pick All") })
	if button == nil {
		t.Fatal("the picker has no button to make the remaining picks at random")
	}
	screen.Click(screen.PanelCenter(button))
	// A dialog that shouldn't have followed is dismissed, so that it fails the test rather than hanging it.
	for range 5 {
		if done {
			break
		}
		screen.KeyPress(unison.KeyEscape, mod.None)
	}
	c.True(ok, "no other dialog follows")
	c.Equal([]string{"Optional (1 of 1)"}, asked, "only the prompt that asks for no pick is left to put up")
	c.Equal(3, len(parts.traits.rows))
	for _, row := range parts.traits.rows[:2] {
		c.True(gurps.ModifierChoiceIsResolved(row.Modifiers[0]), "%s has its pick", row.Name)
	}
	c.Equal(1, len(parts.skills.rows), "the skill choice was made too")
}

// TestApplyOptionsFor verifies what rows arriving in each kind of document go through, depending on where they came
// from. A template counts as a source of rows to be applied, just as a library does; a prior refactor once collapsed the
// source and destination checks into a single predicate that answered true for a template on either side, so a copy
// from a template onto a sheet was mistaken for one arriving from a sheet and silently skipped its prompts.
func TestApplyOptionsFor(t *testing.T) {
	c := check.New(t)
	sheet := newTestSheetForTemplate(t)
	loot := newTestLootSheet(t)
	template := newTestTemplateWithBodyType("")
	library := newLibraryStyleTraitsTable()

	c.Equal(transferSheet, transferKindOf(sheet.Traits.Table))
	c.Equal(transferSheet, transferKindOf(loot.Equipment.Table), "a loot sheet is a sheet")
	c.Equal(transferTemplate, transferKindOf(template.Traits.Table))
	c.Equal(transferLibrary, transferKindOf(library))
	sheet.Skills.AsPanel().RemoveFromParent()
	c.Equal(transferSheet, transferKindOf(sheet.Skills.Table), "a list the layout leaves off the page is still the sheet's")

	full := applyOptions{
		resolvePickers:     true,
		askAncestry:        true,
		promptForChoices:   true,
		randomize:          true,
		clearPreconfigured: true,
		clearTemplateOnly:  true,
		merge:              true,
	}
	c.Equal(full, applyOptionsFor(library, sheet.Traits.Table), "a library to a sheet")
	c.Equal(full, applyOptionsFor(template.Traits.Table, sheet.Traits.Table), "a template to a sheet")
	c.Equal(full, applyOptionsFor(library, loot.Equipment.Table), "a library to a loot sheet")
	sheetToSheet := full
	sheetToSheet.promptForChoices = false
	c.Equal(sheetToSheet, applyOptionsFor(loot.Equipment.Table, sheet.CarriedEquipment.Table),
		"a sheet to a sheet is a plain copy, save for what a sheet can't hold and the ancestry questions")
	c.Equal(applyOptions{normalizeChoices: true, promptForChoices: true, clearSheetOnly: true},
		applyOptionsFor(library, template.Traits.Table),
		"a library to a template normalizes choice containers, clears what only a sheet holds and prompts for "+
			"modifiers and nameables only")
	c.Equal(applyOptions{normalizeChoices: true, clearSheetOnly: true},
		applyOptionsFor(template.Traits.Table, template.Traits.Table),
		"a template to a template is a plain copy, save for normalizing choice containers and clearing what only a "+
			"sheet holds")
	c.Equal(applyOptions{normalizeChoices: true, clearSheetOnly: true},
		applyOptionsFor(sheet.Traits.Table, template.Traits.Table),
		"a sheet to a template is a plain copy, save for normalizing choice containers and clearing what only a "+
			"sheet holds")
	c.Equal(applyOptions{clearTemplateOnly: true, clearSheetOnly: true},
		applyOptionsFor(template.Traits.Table, library),
		"anything to a library is a plain copy, Preconfigured flag included, save for what only a sheet holds and the "+
			"choices only a template can hold")
}

// TestCopyOffASheetDropsStudy verifies that a row copied from a character sheet into a template or a library loses its
// study, which only a character sheet can show or edit, while a copy onto another sheet keeps it.
func TestCopyOffASheetDropsStudy(t *testing.T) {
	c := check.New(t)
	sheet := newTestSheetForTemplate(t)
	entity := sheet.Entity()
	trait := gurps.NewTrait(entity, nil, false)
	trait.Name = "Language"
	trait.Study = []*gurps.Study{{Type: study.Teacher, Hours: fxp.Ten}}
	trait.StudyHoursNeeded = study.Level2
	entity.Traits = []*gurps.Trait{trait}
	sheet.Rebuild(true)
	source := sheet.Traits.Table
	source.SelectAll()

	templateData := gurps.NewTemplate()
	copySelectionTo(source, []*Template{newTestTemplateDockable("Destination", templateData)})
	c.Equal(1, len(templateData.TraitList()), "the trait must have been copied onto the template")
	c.Equal(0, len(templateData.TraitList()[0].Study), "a copy onto a template must lose its study")
	c.Equal(study.Standard, templateData.TraitList()[0].StudyHoursNeeded,
		"a copy onto a template must lose its study hours needed")

	library := newLibraryStyleTraitsTable()
	c.True(applyTransfer(library, newApplyParts(newAppendPart(library, source.SelectedRows(true))),
		applyOptionsFor(source, library), promptOperation{}, "Copy"))
	c.Equal(1, len(library.RootRows()), "the trait must have been copied into the library")
	c.Equal(0, len(library.RootRows()[0].Data().Study), "a copy into a library must lose its study")
	c.Equal(study.Standard, library.RootRows()[0].Data().StudyHoursNeeded,
		"a copy into a library must lose its study hours needed")

	other := newTestSheetForTemplate(t)
	copySelectionTo(source, []*Sheet{other})
	copied := other.Entity().Traits[len(other.Entity().Traits)-1]
	c.Equal("Language", copied.Name, "the trait must have been copied onto the other sheet")
	c.Equal(1, len(copied.Study), "a copy onto another sheet must keep its study")
	c.Equal(study.Level2, copied.StudyHoursNeeded, "a copy onto another sheet must keep its study hours needed")
	c.Equal(1, len(trait.Study), "the source row must keep its study")
}

// The organizing groups kept with what was picked from them reach the table, where one goes only once all of that
// merged into rows already there.
func TestPickerGroupsReachTheTable(t *testing.T) {
	c := check.New(t)
	screen, wnd := uxtest.StartHeadlessWorkspace(t, c)
	brawling, karate := newTestSkill("Brawling", fxp.Four, nil), newTestSkill("Karate", fxp.Four, nil)
	group := func(name string, children ...*gurps.Skill) *gurps.Skill {
		one := gurps.NewSkill(nil, nil, true)
		one.Name = name
		one.PickSeparately = true
		one.Children = children
		SetParents(children, one)
		return one
	}
	unarmed := group("Unarmed", newTestSkill("Brawling", fxp.Two, nil), newTestSkill("Judo", fxp.Two, nil))
	striking := group("Striking", newTestSkill("Karate", fxp.Two, nil))
	choice := gurps.NewSkillChoiceContainer(nil, nil)
	choice.TemplatePicker.Qualifier.Compare = criteria.EqualsNumber
	choice.TemplatePicker.Qualifier.Qualifier = fxp.Three
	choice.Children = []*gurps.Skill{unarmed, striking}
	SetParents(choice.Children, choice)
	var sheet *Sheet
	screen.Do(func() {
		sheet = newTestSheetForTemplate(t)
		sheet.Entity().Skills = []*gurps.Skill{brawling, karate}
		sheet.Rebuild(true)
	})
	parts := newApplyParts(applyPart[*gurps.Skill]{table: sheet.Skills.Table, rows: []*gurps.Skill{choice}, index: -1})
	part := &parts.skills
	resolved := false
	c.True(screen.Post(func() { resolved = processPickers(promptOperation{}, parts, false) }))
	screen.Sync()
	dialogWnd, dialog := modalDialog(t, screen, wnd)
	var boxes []*unison.CheckBox
	screen.Do(func() { boxes = uxtest.PanelsOfType[*unison.CheckBox](dialogWnd.Content()) })
	for _, box := range boxes {
		screen.Click(screen.PanelCenter(box))
	}
	screen.Click(screen.PanelCenter(dialogButton(t, screen, dialog, unison.ModalResponseOK)))
	c.True(resolved, "every option is picked")
	c.Equal([]*gurps.Skill{unarmed, striking}, part.groups, "the groups kept are handed on")
	screen.Do(func() { part.place(true) })
	c.Equal(fxp.FromInteger(6), brawling.Points)
	c.Equal(fxp.FromInteger(6), karate.Points)
	c.Equal([]*gurps.Skill{brawling, karate, unarmed}, sheet.Entity().Skills,
		"a group with a pick left is kept, one with none left goes")
	c.Equal("Judo", unarmed.Children[0].Name)
}

// TestPromptRequiresPicksOnlyForSheets verifies that rows headed for a template are asked about their modifiers
// without a pick being required, and rows headed for a loot sheet with one.
func TestPromptRequiresPicksOnlyForSheets(t *testing.T) {
	c := check.New(t)
	var traitAsked, equipmentAsked []bool
	uxtest.SwapForTest(t, &promptForTraitModifiers,
		func(info *modifierPromptInfo, _ []*gurps.TraitModifier) (changed, canceled bool) {
			traitAsked = append(traitAsked, info.requirePicks)
			return false, false
		})
	uxtest.SwapForTest(t, &promptForEquipmentModifiers,
		func(info *modifierPromptInfo, _ []*gurps.EquipmentModifier) (changed, canceled bool) {
			equipmentAsked = append(equipmentAsked, info.requirePicks)
			return false, false
		})
	trait := gurps.NewTrait(nil, nil, false)
	trait.Modifiers = []*gurps.TraitModifier{newTraitModifierChoiceFor(nil, true, []string{"A"})}
	template := newTestTemplateWithTraits()
	toTemplate := &applyPart[*gurps.Trait]{table: template.Traits.Table, rows: []*gurps.Trait{trait}}
	c.True(toTemplate.promptForModifiers(promptOperation{}, &modifierPromptCount{total: 1}, nil))
	c.Equal([]bool{false}, traitAsked, "a template doesn't require the pick")

	loot := newTestLootSheet(t)
	equipment := gurps.NewEquipment(nil, nil, false)
	equipment.Modifiers = []*gurps.EquipmentModifier{gurps.NewEquipmentModifierChoice(nil, nil)}
	toLoot := &applyPart[*gurps.Equipment]{table: loot.Equipment.Table, rows: []*gurps.Equipment{equipment}}
	c.True(toLoot.promptForModifiers(promptOperation{}, &modifierPromptCount{total: 1}, nil))
	c.Equal([]bool{true}, equipmentAsked, "a loot sheet requires it")
}

// scriptModifierPrompts has the script stand in for the trait modifier prompts, each named for its row, its place in
// the count and the modifiers it asks about, as in "Talent (1 of 2): Fast". One closed with Back keeps what its turn
// set, as the prompt does, and one closed with Auto Pick All makes its picks and every pick still to come at random.
func scriptModifierPrompts(t *testing.T, p *pickerScript) {
	t.Helper()
	uxtest.SwapForTest(t, &promptForTraitModifiers, func(info *modifierPromptInfo, mods []*gurps.TraitModifier) (changed, canceled bool) {
		names := make([]string, len(mods))
		for i, one := range mods {
			names[i] = one.Name
		}
		switch p.take(fmt.Sprintf("%s (%d of %d): %s", info.name, info.step, info.steps, strings.Join(names, ", "))) {
		case unison.ModalResponseOK:
			return false, false
		case autoPickAllResponse:
			info.random.rest = true
			return gurps.PickUnresolvedModifierChoices(info.random.intn, mods...), false
		case backResponse:
			info.op.run.goBack()
		default:
		}
		return false, true
	})
}

// scriptNameablesPrompt has the script stand in for the substitutions prompt, named for each section's title and the
// keys it asks about, as in "substitutions Talent (@Subject@): Subject". The sections are put in shown for the turns to
// read and fill in.
func scriptNameablesPrompt(t *testing.T, p *pickerScript, shown *[]nameablesSection) {
	t.Helper()
	uxtest.SwapForTest(t, &promptForNameables, func(op promptOperation, sections []nameablesSection) bool {
		titles := make([]string, len(sections))
		for i, section := range sections {
			keys := slices.Clone(section.VisibleKeys)
			if keys == nil {
				keys = slices.Collect(maps.Keys(section.Nameables))
			}
			slices.Sort(keys)
			titles[i] = section.Title + ": " + strings.Join(keys, " ")
		}
		*shown = sections
		switch p.take("substitutions " + strings.Join(titles, "; ")) {
		case unison.ModalResponseOK:
			return true
		case backResponse:
			op.run.goBack()
		default:
		}
		return false
	})
}

// newNamedTraitModifier returns a trait modifier with the name, enabled or not.
func newNamedTraitModifier(name string, enabled bool) *gurps.TraitModifier {
	modifier := gurps.NewTraitModifier(nil, nil, false)
	modifier.Name = name
	modifier.SetDisabled(!enabled)
	return modifier
}

// newTraitWithModifiers returns a trait with the name, holding the modifiers.
func newTraitWithModifiers(name string, mods ...*gurps.TraitModifier) *gurps.Trait {
	trait := gurps.NewTrait(nil, nil, false)
	trait.Name = name
	trait.AddModifiers(mods...)
	return trait
}

// TestBackReturnsToTheModifierPromptBeforeAsLeft verifies that Back in a modifier prompt puts the one before back up as
// it was left, asking about the same modifiers, a preconfigured row's included, with the answers given showing and its
// place in the count, and that what was set in the prompt left is set again when that prompt comes up again.
func TestBackReturnsToTheModifierPromptBeforeAsLeft(t *testing.T) {
	c := check.New(t)
	power := newTraitModifierChoiceFor(nil, true, []string{"Low", "High"})
	power.Name = "Power"
	low, high := power.Children[0], power.Children[1]
	plain, fast, extra := newNamedTraitModifier("Plain", true), newNamedTraitModifier("Fast", false),
		newNamedTraitModifier("Extra", false)
	blast := newTraitWithModifiers("Blast", plain, power)
	blast.Preconfigured = true
	rows := []*gurps.Trait{blast, newTraitWithModifiers("Talent", fast), newTraitWithModifiers("Luck", extra)}
	script := &pickerScript{c: c}
	scriptModifierPrompts(t, script)
	script.turns = []pickerTurn{
		{"Blast (1 of 3): Power", func() { high.SetDisabled(false) }, unison.ModalResponseOK},
		{"Talent (2 of 3): Fast", func() { fast.SetDisabled(false) }, backResponse},
		{"Blast (1 of 3): Power", func() {
			c.True(high.Enabled(), "the answer given is showing")
			c.False(fast.Enabled(), "what was set in the prompt left is held back while it isn't up")
			high.SetDisabled(true)
			low.SetDisabled(false)
		}, unison.ModalResponseOK},
		{
			"Talent (2 of 3): Fast", func() { c.True(fast.Enabled(), "what was set before Back is set again") },
			unison.ModalResponseOK,
		},
		{"Luck (3 of 3): Extra", nil, unison.ModalResponseOK},
	}
	parts := newApplyParts(applyPart[*gurps.Trait]{table: newTestSheetForTemplate(t).Traits.Table, rows: rows})
	c.True(promptForTransfer(parts, applyOptions{promptForChoices: true}, promptOperation{}))
	c.Equal(0, len(script.turns), "every prompt expected came up")
	c.Equal([]string{"Plain", "Low"}, enabledModifierNames(blast))
	c.True(fast.Enabled())
	c.False(extra.Enabled())
}

// TestBackFromModifiersFollowsChangedPicks verifies that Back from the first modifier prompt returns to the last choice
// dialog, which finds its options in place, and that once a pick is changed there, the modifier prompts that follow and
// their count are those of the picks as they now stand, and the rows come to what going straight through with the
// final answers does: the rows placed and their parents, the organizing groups kept and the modifiers enabled, with
// nothing left on a row no longer picked.
func TestBackFromModifiersFollowsChangedPicks(t *testing.T) {
	c := check.New(t)
	ok, back := unison.ModalResponseOK, backResponse
	type turns = func(parts *applyParts, n map[string]*gurps.Trait, mods map[string]*gurps.TraitModifier) []pickerTurn
	for _, run := range []struct {
		name  string
		turns turns
	}{
		{
			name: "with Back",
			turns: func(parts *applyParts, n map[string]*gurps.Trait, mods map[string]*gurps.TraitModifier) []pickerTurn {
				chosen := func() map[*gurps.Trait]bool { return parts.traits.pickers.chosen }
				return []pickerTurn{
					{"Pick One 0", func() { chosen()[n["First"]] = true }, ok},
					{"First (1 of 2): A", func() { mods["A"].SetDisabled(false) }, back},
					{"Pick One 0", func() {
						c.True(chosen()[n["First"]], "the choice dialog is as it was left")
						chosen()[n["First"]], chosen()[n["Second"]] = false, true
					}, ok},
					{"Second (1 of 2): B", func() { mods["B"].SetDisabled(false) }, ok},
					{"Luck (2 of 2): D", nil, ok},
				}
			},
		},
		{
			name: "straight through",
			turns: func(parts *applyParts, n map[string]*gurps.Trait, mods map[string]*gurps.TraitModifier) []pickerTurn {
				return []pickerTurn{
					{"Pick One 0", func() { parts.traits.pickers.chosen[n["Second"]] = true }, ok},
					{"Second (1 of 2): B", func() { mods["B"].SetDisabled(false) }, ok},
					{"Luck (2 of 2): D", nil, ok},
				}
			},
		},
	} {
		n := make(map[string]*gurps.Trait)
		mods := make(map[string]*gurps.TraitModifier)
		option := func(name, modName string) *gurps.Trait {
			mods[modName] = newNamedTraitModifier(modName, false)
			n[name] = newTraitWithModifiers(name, mods[modName])
			return n[name]
		}
		group := gurps.NewTrait(nil, nil, true)
		group.Name = "Group"
		group.PickSeparately = true
		group.Children = []*gurps.Trait{option("First", "A"), option("Second", "B")}
		SetParents(group.Children, group)
		choice := newChoiceTrait("Pick One")
		choice.Children = []*gurps.Trait{group, option("Third", "C")}
		SetParents(choice.Children, choice)
		parts := newApplyParts(applyPart[*gurps.Trait]{rows: []*gurps.Trait{choice, option("Luck", "D")}})
		script := &pickerScript{c: c, turns: run.turns(parts, n, mods)}
		uxtest.SwapForTest(t, &promptForPickers, func(op promptOperation, parts *applyParts, promptChoices bool) bool {
			parts.startPickers(op, promptChoices)
			followScript(script, parts.traits.pickers)
			return processPickers(op, parts, promptChoices)
		})
		scriptModifierPrompts(t, script)
		c.True(promptForTransfer(parts, applyOptions{resolvePickers: true, promptForChoices: true}, promptOperation{}),
			run.name)
		c.Equal(0, len(script.turns), "%s: every prompt expected came up", run.name)
		groups := make([]string, len(parts.traits.groups))
		for i, one := range parts.traits.groups {
			groups[i] = one.Name
		}
		names := []string{"First", "Second", "Third", "Luck"}
		enabled := make([]string, 0, len(names))
		for _, name := range names {
			enabled = append(enabled, name+"["+strings.Join(enabledModifierNames(n[name]), " ")+"]")
		}
		c.Equal("Group[Second] Luck; groups Group; enabled First[] Second[B] Third[] Luck[]",
			fmt.Sprintf("%s; groups %s; enabled %s", rowTree(parts.traits.rows), strings.Join(groups, " "),
				strings.Join(enabled, " ")), run.name)
		c.True(parentsHold(parts.traits.rows, nil), "%s: each row's parent is the row it is in", run.name)
	}
}

// TestBackTakesBackRandomModifierAnswers verifies that Back from a modifier prompt that followed one closed with Auto
// Pick All returns to that one with its own random picks showing, and takes back both the picks made at random in
// place of the prompts between them, and the picks still to come being made at random, putting those prompts back in
// the count.
func TestBackTakesBackRandomModifierAnswers(t *testing.T) {
	c := check.New(t)
	choices := func(name, first, second string) (choice, firstOption, secondOption *gurps.TraitModifier) {
		choice = newTraitModifierChoiceFor(nil, true, []string{first, second})
		choice.Name = name
		return choice, choice.Children[0], choice.Children[1]
	}
	power, low, high := choices("Power", "Low", "High")
	reach, near, far := choices("Reach", "Near", "Far")
	blast, beam := newTraitWithModifiers("Blast", power), newTraitWithModifiers("Beam", reach)
	rows := []*gurps.Trait{blast, beam, newTraitWithModifiers("Luck", newNamedTraitModifier("Extra", false))}
	parts := newApplyParts(applyPart[*gurps.Trait]{table: newTestSheetForTemplate(t).Traits.Table, rows: rows})
	parts.random.rnd = firstPick{}
	script := &pickerScript{c: c}
	scriptModifierPrompts(t, script)
	script.turns = []pickerTurn{
		{"Blast (1 of 3): Power", nil, autoPickAllResponse},
		{"Luck (2 of 2): Extra", func() { c.True(near.Enabled(), "Beam was answered at random") }, backResponse},
		{"Blast (1 of 3): Power", func() {
			c.True(low.Enabled(), "the pick Auto Pick All made is showing")
			c.False(parts.random.rest, "the picks still to come are no longer made at random")
			c.False(near.Enabled(), "the pick made at random since is taken back")
			low.SetDisabled(true)
			high.SetDisabled(false)
		}, unison.ModalResponseOK},
		{"Beam (2 of 3): Reach", func() { far.SetDisabled(false) }, unison.ModalResponseOK},
		{"Luck (3 of 3): Extra", nil, unison.ModalResponseOK},
	}
	c.True(promptForTransfer(parts, applyOptions{promptForChoices: true}, promptOperation{}))
	c.Equal(0, len(script.turns), "every prompt expected came up")
	c.Equal([]string{"High"}, enabledModifierNames(blast))
	c.Equal([]string{"Far"}, enabledModifierNames(beam))
	c.False(parts.traits.asked[beam], "Beam was answered by the user")
}

// TestBackReturnsToTheSubstitutionsPromptBeforeAsLeft verifies that Back in a substitutions prompt puts the one before
// back up as it was left, with the same fields, a preconfigured row's included and one left «not set» too, holding
// what was entered, and that what was entered in the prompt left is there again when that prompt comes up again.
func TestBackReturnsToTheSubstitutionsPromptBeforeAsLeft(t *testing.T) {
	c := check.New(t)
	talent := gurps.NewTrait(nil, nil, false)
	talent.Name = "Talent (@Subject@)"
	enemy := gurps.NewTrait(nil, nil, false)
	enemy.Name = "Enemy (@Who@, @Where@)"
	enemy.Preconfigured = true
	enemy.Replacements = map[string]string{"Where": "Home"}
	luck := gurps.NewTrait(nil, nil, false)
	luck.Name = "Luck (@Kind@)"
	luck.Replacements = map[string]string{"Kind": "Good"}
	sword := gurps.NewEquipment(nil, nil, false)
	sword.Name = "Sword of @Name@"
	parts := newApplyParts(applyPart[*gurps.Trait]{rows: []*gurps.Trait{talent, enemy, luck}})
	parts.equipment = applyPart[*gurps.Equipment]{rows: []*gurps.Equipment{sword}}
	var shown []nameablesSection
	script := &pickerScript{c: c}
	scriptNameablesPrompt(t, script, &shown)
	traits := "substitutions Talent (@Subject@): Subject; Enemy (@Who@, Home): Who; Luck (Good): Kind"
	script.turns = []pickerTurn{
		{traits, func() {
			shown[0].Nameables["Subject"], shown[1].Nameables["Who"] = "Math", "Orcs"
			// As setting the field to «not set» does.
			delete(shown[2].Nameables, "Kind")
		}, unison.ModalResponseOK},
		{"substitutions Sword of @Name@: Name", func() { shown[0].Nameables["Name"] = "Doom" }, backResponse},
		{traits, func() {
			c.Equal("Math", shown[0].Nameables["Subject"], "what was entered is showing")
			c.Equal("Orcs", shown[1].Nameables["Who"], "for the preconfigured row too")
			c.Equal(nameable.Unset, shown[2].Nameables["Kind"], "a field left «not set» is still not set")
			shown[0].Nameables["Subject"] = "Art"
		}, unison.ModalResponseOK},
		{"substitutions Sword of @Name@: Name", func() {
			c.Equal("Doom", shown[0].Nameables["Name"], "what was entered before Back is there again")
		}, unison.ModalResponseOK},
	}
	c.True(promptForTransfer(parts, applyOptions{promptForChoices: true}, promptOperation{}))
	c.Equal(0, len(script.turns), "every prompt expected came up")
	c.Equal(map[string]string{"Subject": "Art"}, talent.Replacements)
	c.Equal(map[string]string{"Where": "Home", "Who": "Orcs"}, enemy.Replacements)
	c.Nil(luck.Replacements)
	c.Equal(map[string]string{"Name": "Doom"}, sword.Replacements)
}

// TestBackToAModifierPromptChangesTheSubstitutionsAsked verifies that once Back has led from the substitutions prompts
// to a modifier prompt and a modifier is turned off there, the substitutions prompt that follows asks only about what
// the modifiers now in use need, keeping what was entered for the fields it still has, and that the rows come to what
// going straight through with the final answers does, with no answer left for the modifier turned off.
func TestBackToAModifierPromptChangesTheSubstitutionsAsked(t *testing.T) {
	c := check.New(t)
	ok, back := unison.ModalResponseOK, backResponse
	type turns = func(focus *gurps.TraitModifier, shown *[]nameablesSection) []pickerTurn
	set := func(shown *[]nameablesSection, values ...string) func() {
		return func() {
			for i := 0; i < len(values); i += 2 {
				(*shown)[0].Nameables[values[i]] = values[i+1]
			}
		}
	}
	for _, run := range []struct {
		name  string
		turns turns
	}{
		{
			name: "with Back",
			turns: func(focus *gurps.TraitModifier, shown *[]nameablesSection) []pickerTurn {
				return []pickerTurn{
					{"Talent (@Subject@) (1 of 1): Focus (@Focus@)", func() { focus.SetDisabled(false) }, ok},
					{"substitutions Talent (@Subject@): Focus Subject", set(shown, "Subject", "Math", "Focus", "Fire"), ok},
					{"substitutions Sword of @Name@: Name", nil, back},
					{"substitutions Talent (@Subject@): Focus Subject", nil, back},
					{"Talent (@Subject@) (1 of 1): Focus (@Focus@)", func() { focus.SetDisabled(true) }, ok},
					{"substitutions Talent (@Subject@): Subject", func() {
						c.Equal("Math", (*shown)[0].Nameables["Subject"], "what was entered for a field still asked is kept")
					}, ok},
					{"substitutions Sword of @Name@: Name", set(shown, "Name", "Doom"), ok},
				}
			},
		},
		{
			name: "straight through",
			turns: func(_ *gurps.TraitModifier, shown *[]nameablesSection) []pickerTurn {
				return []pickerTurn{
					{"Talent (@Subject@) (1 of 1): Focus (@Focus@)", nil, ok},
					{"substitutions Talent (@Subject@): Subject", set(shown, "Subject", "Math"), ok},
					{"substitutions Sword of @Name@: Name", set(shown, "Name", "Doom"), ok},
				}
			},
		},
	} {
		focus := newNamedTraitModifier("Focus (@Focus@)", false)
		talent := newTraitWithModifiers("Talent (@Subject@)", focus)
		sword := gurps.NewEquipment(nil, nil, false)
		sword.Name = "Sword of @Name@"
		parts := newApplyParts(applyPart[*gurps.Trait]{rows: []*gurps.Trait{talent}})
		parts.equipment = applyPart[*gurps.Equipment]{rows: []*gurps.Equipment{sword}}
		var shown []nameablesSection
		script := &pickerScript{c: c, turns: run.turns(focus, &shown)}
		scriptModifierPrompts(t, script)
		scriptNameablesPrompt(t, script, &shown)
		c.True(promptForTransfer(parts, applyOptions{promptForChoices: true}, promptOperation{}), run.name)
		c.Equal(0, len(script.turns), "%s: every prompt expected came up", run.name)
		c.False(focus.Enabled(), run.name)
		c.Equal(map[string]string{"Subject": "Math"}, talent.Replacements, run.name)
		c.Equal(map[string]string{"Name": "Doom"}, sword.Replacements, run.name)
	}
}
