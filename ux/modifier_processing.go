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
	"maps"
	"slices"
	"strings"

	"github.com/richardwilkes/gcs/v5/model/fonts"
	"github.com/richardwilkes/gcs/v5/model/gurps"
	"github.com/richardwilkes/gcs/v5/model/gurps/enums/promptstep"
	"github.com/richardwilkes/gcs/v5/model/nameable"
	"github.com/richardwilkes/toolbox/v2/errs"
	"github.com/richardwilkes/toolbox/v2/geom"
	"github.com/richardwilkes/toolbox/v2/i18n"
	"github.com/richardwilkes/toolbox/v2/xmath"
	"github.com/richardwilkes/toolbox/v2/xreflect"
	"github.com/richardwilkes/unison"
	"github.com/richardwilkes/unison/enums/align"
	"github.com/richardwilkes/unison/enums/check"
	"github.com/richardwilkes/unison/enums/mod"
)

// The modifier prompts are held in variables so that tests can substitute non-interactive implementations. Each reports
// whether any modifier was changed and whether the prompt was canceled or closed with Back, which keeps what was set in
// it and tells the run (see promptRun.goBack).
var (
	promptForTraitModifiers     = showModifiersDialog[*gurps.TraitModifier]
	promptForEquipmentModifiers = showModifiersDialog[*gurps.EquipmentModifier]
)

// modifierPromptInfo is what the modifier prompt shows about the row whose modifiers it asks about.
type modifierPromptInfo struct {
	// op is the operation the prompt is part of (see promptOperation).
	op promptOperation
	// name is the row's name.
	name string
	// locked holds the names of the row's enabled modifiers the prompt doesn't ask about, shown after its name.
	locked []string
	// location is the row's kind and the containers above it (see rowLocation). It is empty for a top-level row.
	location string
	// step is the prompt's place among the rows being asked about, counting from 1, and steps is how many rows there
	// are. A steps of 1 or less shows no count.
	step, steps int
	// requirePicks is true when the rows are headed for a character or loot sheet, where a mandatory modifier choice
	// must have its pick made; elsewhere one may be left without.
	requirePicks bool
	// early is set when the prompt is put up from the template picker, ahead of the others.
	early *earlyModifierPrompt
	// random makes the picks the user asks to have made at random, and is shared by the prompts of one run, which may
	// then be asked to make the rest that way too. It may be nil.
	random *randomPicks
}

// earlyModifierPrompt is what the modifier prompt shows when put up from the template picker: what the row costs as
// the answers stand, and Clear and Override buttons, the latter keeping a partial answer.
type earlyModifierPrompt struct {
	// cost returns what the row costs, with the modifiers enabled as the answers stand.
	cost func() string
	// preconfigured is true when the row is preconfigured, so only its missing picks are asked about.
	preconfigured bool
	// backedOut is set by the prompt when Override changed nothing, which leaves the row to be asked later.
	backedOut bool
}

// modifierTargets returns the rows the modifier prompt asks about: each of the given rows, and every row below them,
// that has modifiers to ask about (see modifierPromptOf). Those in asked have been answered already.
func modifierTargets[T gurps.Node[T]](rows []T, requirePicks bool, asked map[T]bool) []T {
	var targets []T
	for _, row := range rows {
		gurps.Traverse(func(row T) bool {
			if modifierPromptOf(row, requirePicks, asked[row]) != nil {
				targets = append(targets, row)
			}
			return false
		}, false, false, row)
	}
	return targets
}

// modifierPromptCount numbers the modifier prompts of one run, which may ask about the rows of several lists.
type modifierPromptCount struct {
	// shown is how many prompts have been put up so far, and total how many the run puts up.
	shown, total int
	// answerRest answers at random, in their place, the prompts still to come that ask for a pick (see
	// answerModifiersRandomly), returning how many it answered. It may be nil.
	answerRest func() int
}

// randomRest has the prompts still to come that ask for a pick answered at random, so that they aren't counted.
func (c *modifierPromptCount) randomRest() {
	if c.answerRest != nil {
		c.total -= c.answerRest()
	}
}

// promptForModifierTargets puts up the modifier prompt for each of the targets (see modifierTargets) that still has
// something to ask and that answers doesn't hold as answered, numbered as count says, since one transfer may ask about
// the rows of several lists. Once a prompt asks random (which may be nil) to make the remaining picks, those of the
// prompts still to come are made at once (see modifierPromptCount.randomRest). Each prompt answered is recorded with
// the operation's run, so that Back to it takes back its answer and its place in the count. What was set in a prompt
// when Back left it or took it back is set again when it is put up again (see modifierAnswers). Returns false if the
// user canceled a prompt or closed it with Back, in which case no further prompts are shown.
func promptForModifierTargets[T gurps.Node[T]](op promptOperation, targets []T, count *modifierPromptCount, requirePicks bool, asked map[T]bool, random *randomPicks, answers *modifierAnswers[T]) bool {
	for _, row := range targets {
		if answers.answered[row] {
			continue
		}
		// A row answered at random since the targets were found has nothing left to ask.
		wasAsked := asked[row]
		ask := modifierPromptOf(row, requirePicks, wasAsked)
		if ask == nil {
			continue
		}
		before := modifierStates(row)
		answers.restore(row, before, wasAsked)
		shown, total, rest := count.shown, count.total, random.remaining()
		count.shown++
		if ask(&modifierPromptInfo{
			op:           op,
			name:         row.String(),
			location:     rowLocation(row),
			step:         count.shown,
			steps:        count.total,
			requirePicks: requirePicks,
			random:       random,
		}) {
			if op.run.wentBack() {
				answers.keep(row, before, wasAsked)
			}
			return false
		}
		answers.answer(row)
		op.run.answered(func() {
			answers.keep(row, before, wasAsked)
			delete(answers.answered, row)
			count.shown, count.total = shown, total
			if random != nil {
				random.rest = rest
			}
		})
		if !rest && random.remaining() {
			count.randomRest()
		}
	}
	return true
}

// modifierAnswers holds what the modifier prompts of a run have been answered with for the rows of one list (see
// promptForModifierTargets). The zero value is ready to use.
type modifierAnswers[T gurps.Node[T]] struct {
	// answered holds the rows whose prompt was answered, until Back takes that back.
	answered map[T]bool
	// drafts holds, for each row whose prompt Back left or took back, what was set in it then (see keep).
	drafts map[T]modifierDraft
}

// modifierDraft is what was set in a row's modifier prompt, to be put back when the prompt is put up again.
type modifierDraft struct {
	// base holds whether each of the row's modifiers was enabled before the prompt, and set whether each was as left.
	base, set map[gurps.GeneralModifier]bool
	// asked is whether the row counted as asked about already, which decides what the prompt asks about.
	asked bool
}

func (a *modifierAnswers[T]) answer(row T) {
	if a.answered == nil {
		a.answered = make(map[T]bool)
	}
	a.answered[row] = true
}

// keep takes back what is set on the row's modifiers, putting back the states they had before its prompt, and keeps it
// for restore. asked is whether the row counted as asked about already when its prompt was put up.
func (a *modifierAnswers[T]) keep(row T, before map[gurps.GeneralModifier]bool, asked bool) {
	if a.drafts == nil {
		a.drafts = make(map[T]modifierDraft)
	}
	a.drafts[row] = modifierDraft{base: before, set: modifierStates(row), asked: asked}
	setModifierStates(before)
}

// restore sets the row's modifiers as keep found them, provided they, and whether the row counts as asked about, are
// still as they were before its prompt then, so that it asks about the same modifiers and changes no others. Anything
// kept is dropped either way, being of no use once the prompt is up.
func (a *modifierAnswers[T]) restore(row T, now map[gurps.GeneralModifier]bool, asked bool) {
	draft, ok := a.drafts[row]
	if !ok {
		return
	}
	delete(a.drafts, row)
	if draft.asked == asked && maps.Equal(draft.base, now) {
		setModifierStates(draft.set)
	}
}

// modifierStates returns whether each of the row's modifiers, however deep, is enabled.
func modifierStates[T gurps.Node[T]](row T) map[gurps.GeneralModifier]bool {
	states := make(map[gurps.GeneralModifier]bool)
	switch item := any(row).(type) {
	case *gurps.Trait:
		addModifierStates(states, item.Modifiers)
	case *gurps.Equipment:
		addModifierStates(states, item.Modifiers)
	}
	return states
}

func addModifierStates[M gurps.Node[M]](states map[gurps.GeneralModifier]bool, modifiers []M) {
	gurps.Traverse(func(one M) bool {
		if gm, ok := any(one).(gurps.GeneralModifier); ok {
			states[gm] = gm.Enabled()
		}
		return false
	}, false, false, modifiers...)
}

// setModifierStates enables or disables each of the modifiers as the states say.
func setModifierStates(states map[gurps.GeneralModifier]bool) {
	for gm, enabled := range states {
		gm.SetDisabled(!enabled)
	}
}

// answerModifiersRandomly answers the modifier prompt for the row (see modifierPromptOf) in its place when it asks for
// a pick: each of its mandatory choices still to be made is given the option intn picks, and everything else is left as
// it is. Returns false, having done nothing, when the prompt asks for no pick.
func answerModifiersRandomly[T gurps.Node[T]](row T, requirePicks, asked bool, intn func(int) int) bool {
	switch t := any(row).(type) {
	case *gurps.Trait:
		return pickMandatoryModifierChoices(modifiersToAskAbout(row, t.Modifiers, requirePicks, asked), requirePicks, intn)
	case *gurps.Equipment:
		return pickMandatoryModifierChoices(modifiersToAskAbout(row, t.Modifiers, requirePicks, asked), requirePicks, intn)
	default:
		return false
	}
}

// pickMandatoryModifierChoices gives each mandatory choice among the modifiers still to be made the option intn picks.
// Returns false, having done nothing, when a prompt for the modifiers would ask for no pick: no mandatory choice among
// them is still to be made, or requirePicks is false.
func pickMandatoryModifierChoices[M gurps.Node[M]](modifiers []M, requirePicks bool, intn func(int) int) bool {
	return requirePicks && gurps.PickUnresolvedModifierChoices(intn, modifiers...)
}

// modifierPromptOf returns what puts up the prompt for the row's modifiers and reports whether it was canceled or
// closed with Back, or nil if the row has none to ask about (see modifiersToAskAbout).
func modifierPromptOf[T gurps.Node[T]](row T, requirePicks, asked bool) func(info *modifierPromptInfo) bool {
	switch t := any(row).(type) {
	case *gurps.Trait:
		return modifierPromptFor(t.Modifiers, modifiersToAskAbout(row, t.Modifiers, requirePicks, asked),
			promptForTraitModifiers)
	case *gurps.Equipment:
		return modifierPromptFor(t.Modifiers, modifiersToAskAbout(row, t.Modifiers, requirePicks, asked),
			promptForEquipmentModifiers)
	default:
		return nil
	}
}

func modifierPromptFor[M gurps.Node[M]](all, mods []M, prompt func(*modifierPromptInfo, []M) (changed, canceled bool)) func(*modifierPromptInfo) bool {
	if len(mods) == 0 {
		return nil
	}
	return func(info *modifierPromptInfo) bool {
		info.locked = lockedModifierNames(all, mods)
		_, canceled := prompt(info, mods)
		return canceled
	}
}

// lockedModifierNames returns the names of the enabled modifiers among all that aren't in asked or below one of them.
func lockedModifierNames[M gurps.Node[M]](all, asked []M) []string {
	var names []string
	gurps.Traverse(func(m M) bool {
		for one := m; !xreflect.IsNil(one); one = one.Parent() {
			if slices.Contains(asked, one) {
				return false
			}
		}
		if gm, ok := any(m).(gurps.GeneralModifier); ok {
			names = append(names, gm.NameWithReplacements())
		}
		return false
	}, true, true, all...)
	return names
}

// modifiersToAskAbout returns the modifiers of the row to ask about: all of them for a row that isn't preconfigured or
// asked already, and for one that is, just the outermost of the mandatory choices it has left unresolved, and only if
// requirePicks.
func modifiersToAskAbout[T gurps.Node[T], M gurps.Node[M]](row T, modifiers []M, requirePicks, asked bool) []M {
	if !asked && !gurps.IsNodePreconfigured(row) {
		return modifiers
	}
	if !requirePicks {
		return nil
	}
	// A choice within another is shown along with it.
	unresolved := gurps.UnresolvedModifierChoices(modifiers...)
	return slices.DeleteFunc(slices.Clone(unresolved), func(one M) bool {
		for parent := one.Parent(); !xreflect.IsNil(parent); parent = parent.Parent() {
			if slices.Contains(unresolved, parent) {
				return true
			}
		}
		return false
	})
}

// showModifiersDialog asks which of the modifiers to enable (see newModifierSelection).
func showModifiersDialog[T gurps.Node[T]](info *modifierPromptInfo, modifiers []T) (changed, canceled bool) {
	early := info.early
	selection := newModifierSelection(modifiers, info.requirePicks, early != nil)
	if selection == nil {
		return false, false
	}
	header := i18n.Text("Select Modifiers for:")
	if info.steps > 1 {
		header = i18n.Text("Select Modifiers (%d of %d) for:", info.step, info.steps)
	}
	name, maxLen := info.name, maxRowNameLength
	if len(info.locked) != 0 {
		name += " [" + strings.Join(info.locked, ", ") + "]"
		maxLen = maxContextLineLength
	}
	extraHeaders := []*unison.Label{newTruncatedLabel(name, maxLen, unison.SystemFont)}
	if info.location != "" {
		extraHeaders = append(extraHeaders, newTruncatedLabel(info.location, maxContextLineLength, fonts.FieldSecondary))
	}
	buttons := []*unison.DialogButtonInfo{unison.NewCancelButtonInfo(), unison.NewOKButtonInfo()}
	if early != nil {
		if n := selection.mandatoryCount(); n != 0 {
			text := i18n.Text("%d choices to make", n)
			if n == 1 {
				text = i18n.Text("1 choice to make")
			}
			if early.preconfigured {
				text += i18n.Text(" (the rest are preconfigured)")
			}
			extraHeaders = append(extraHeaders, newTruncatedLabel(text, maxContextLineLength, fonts.FieldSecondary))
		}
		buttons = []*unison.DialogButtonInfo{
			{Title: i18n.Text("Clear Selections"), ResponseCode: unison.ModalResponseUserBase + 1},
			buttons[0],
			{Title: i18n.Text("Override"), ResponseCode: unison.ModalResponseUserBase},
			buttons[1],
		}
	}
	// One put up early is part of the picker it is put up from, which has the run's Back.
	back := early == nil && info.op.run.canGoBack()
	if back {
		buttons = slices.Insert(buttons, 0, &unison.DialogButtonInfo{Title: i18n.Text("Back"), ResponseCode: backResponse})
	}
	op := info.op.at(promptstep.Modifiers)
	panel, scroll := newListQuestionPanel(op, header, selection.list, extraHeaders...)
	// The list has room for as many rows as the template picker's, however few modifiers it holds.
	setListMinSize(scroll)
	var cost *unison.Label
	if early != nil {
		if selection.italics {
			note := unison.NewLabel()
			note.Font = fonts.FieldSecondary
			note.SetTitle(i18n.Text("Italic names are filled in after the choices are made."))
			panel.AddChild(note)
		}
		cost = unison.NewLabel()
		cost.SetLayoutData(&unison.FlexLayoutData{HAlign: align.End})
		panel.AddChild(cost)
	}
	// A prompt has a pick to make at random while a mandatory choice is unmade, as one put up early has again once
	// Clear Selections takes its picks back. One put up early is only one of the picks its picker is waiting on, so it
	// doesn't offer to make the rest.
	autoPick := !selection.complete() || (early != nil && selection.mandatoryCount() != 0)
	if autoPick {
		buttons = withAutoPickButtons(buttons, early == nil && info.random != nil)
	}
	dialog, err := newPromptDialog(op, nil, nil, panel, buttons...)
	if err != nil {
		errs.Log(err)
		return false, true
	}
	var pickHere *unison.Button
	if autoPick {
		pickHere = setupAutoPickButtons(dialog, func(all bool) {
			if all {
				info.random.rest = true
			}
			dialog.StopModal(autoPickResponse)
		})
	}
	holdMinSizeOnDisplay(dialog.Window())
	if back {
		dialog.Button(backResponse).Tooltip = newWrappedTooltip(i18n.Text("Return to the previous prompt to change it, keeping what is set here in case these modifiers come up again"))
	}
	selection.onChange = func() {
		complete := selection.complete()
		dialog.Button(unison.ModalResponseOK).SetEnabled(complete)
		if pickHere != nil {
			// Once every pick here is made there is none to make at random, though the prompts to come may have some.
			pickHere.SetEnabled(!complete)
		}
		if cost != nil {
			cost.SetTitle(selection.preview(early.cost))
			cost.MarkForLayoutRecursivelyUpward()
		}
	}
	selection.onChange()
	if early != nil {
		// Clearing leaves the prompt up.
		dialog.Button(unison.ModalResponseUserBase + 1).ClickCallback = selection.clear
		dialog.Button(unison.ModalResponseUserBase).Tooltip = newWrappedTooltip(
			i18n.Text("Keep what is answered so far; the rest is asked when the template is applied"),
		)
	}
	response := dialog.RunModal()
	if response == backResponse {
		// Kept on the modifiers, for the run to take back and put up again (see modifierAnswers.keep).
		info.op.run.goBack()
		return selection.apply(), true
	}
	if response != unison.ModalResponseOK && response != unison.ModalResponseUserBase &&
		response != autoPickResponse {
		return false, true
	}
	changed = selection.apply()
	if response == autoPickResponse {
		// After the answers are applied, since that turns off every option of a choice with none picked.
		changed = gurps.PickUnresolvedModifierChoices(info.random.intn, modifiers...) || changed
	}
	if early != nil {
		early.backedOut = response == unison.ModalResponseUserBase && !changed
	}
	return changed, false
}

// modifierSelection is the content of the prompt asking which modifiers to enable.
type modifierSelection struct {
	list     *unison.Panel
	boxes    map[*unison.CheckBox]gurps.GeneralModifier
	choices  []*choiceRadioGroup
	onChange func()
	changed  func()
	// italics is true when a modifier's name, shown in italics, holds a nameable key still to be filled in.
	italics bool
}

// choiceRadioGroup holds the radio buttons of the options of one modifier choice.
type choiceRadioGroup struct {
	group   *unison.Group
	options map[*unison.RadioButton]gurps.GeneralModifier
	// none is the "None" of an optional choice; it is nil for a mandatory one.
	none *unison.RadioButton
	// mandatory is true for a choice whose pick has to be made before the prompt can finish.
	mandatory bool
	// updateStatus refreshes the flag a mandatory choice shows; it is nil for any other.
	updateStatus func(made bool)
}

// made returns true if the choice has been made, which an optional one always has.
func (c *choiceRadioGroup) made() bool {
	return !c.mandatory || c.hasPickedOption()
}

// newModifierSelection builds the content of the prompt asking which of the modifiers to enable, or returns nil if
// there is nothing to ask about. An optional choice also offers "None"; when requirePicks is true a mandatory choice
// doesn't, and holds the prompt open until picked. With italicNameables, names still holding nameable keys are in
// italics.
func newModifierSelection[T gurps.Node[T]](modifiers []T, requirePicks, italicNameables bool) *modifierSelection {
	s := &modifierSelection{
		list:  unison.NewPanel(),
		boxes: make(map[*unison.CheckBox]gurps.GeneralModifier),
	}
	s.list.SetBorder(unison.NewEmptyBorder(geom.NewUniformInsets(unison.StdHSpacing)))
	s.list.SetLayout(&unison.FlexLayout{
		Columns:  1,
		HSpacing: unison.StdHSpacing,
		VSpacing: 2 * unison.StdVSpacing,
	})
	changed := func() {
		for _, choice := range s.choices {
			if choice.updateStatus != nil {
				choice.updateStatus(choice.made())
			}
		}
		if s.onChange != nil {
			s.onChange()
		}
	}
	s.changed = changed
	choices := make(map[T]*choiceRadioGroup)
	gurps.Traverse(func(m T) bool {
		gm, ok := any(m).(gurps.GeneralModifier)
		if !ok {
			return false
		}
		text := gm.FullDescription()
		if italicNameables && !m.Container() && len(nameable.Extract(nil, nil, gm.NameWithReplacements())) != 0 {
			text = "*" + text + "*"
			s.italics = true
		}
		if cost := gm.FullCostDescription(); cost != "" {
			text += "; **" + cost + "**"
		}
		if m.Container() {
			if !gurps.IsModifierChoice(m) {
				s.addRow(gm.Depth(), text, nil, nil)
				return false
			}
			choice := &choiceRadioGroup{
				group:   unison.NewGroup(),
				options: make(map[*unison.RadioButton]gurps.GeneralModifier),
				// A choice with no options can't hold the prompt open.
				mandatory: requirePicks && gurps.IsMandatoryModifierChoice(m) &&
					len(gurps.ModifierChoiceOptions(m)) != 0,
			}
			choices[m] = choice
			s.choices = append(s.choices, choice)
			text += "; *" + gurps.ModifierChoiceDescription(m) + "*"
			if choice.mandatory {
				status, update := newPickerStatePill(0)
				status.Font = fonts.FieldSecondary
				choice.updateStatus = func(made bool) {
					if made {
						update(pickerOK, i18n.Text("Picked"))
					} else {
						update(pickerError, i18n.Text("Required"))
					}
				}
				s.addRow(gm.Depth(), text, nil, status)
				return false
			}
			s.addRow(gm.Depth(), text, nil, nil)
			choice.none = choice.newRadio(i18n.Text("None"), changed)
			choice.group.Select(choice.none)
			s.addRow(gm.Depth()+1, "*"+i18n.Text("None")+"*", choice.none, nil)
			return false
		}
		if owner, found := gurps.ModifierChoiceFor(m); found && choices[owner] != nil {
			choice := choices[owner]
			rb := choice.newRadio(gm.NameWithReplacements(), changed)
			choice.options[rb] = gm
			if gm.Enabled() && !choice.hasPickedOption() {
				choice.group.Select(rb)
			}
			s.addRow(gm.Depth(), text, rb, nil)
			return false
		}
		cb := unison.NewCheckBox()
		cb.Font = unison.DefaultMarkdownTheme.Font
		cb.Accessibility.Name = gm.NameWithReplacements()
		cb.State = check.FromBool(gm.Enabled())
		cb.ClickCallback = changed
		s.boxes[cb] = gm
		s.addRow(gm.Depth(), text, cb, nil)
		return false
	}, false, false, modifiers...)
	children := s.list.Children()
	if len(children) == 0 {
		return nil
	}
	if border, ok := children[len(children)-1].Border().(*unison.EmptyBorder); ok {
		insets := border.Insets()
		insets.Bottom = 0
		children[len(children)-1].SetBorder(unison.NewEmptyBorder(insets))
	}
	changed()
	return s
}

// newRadio returns a radio button for one answer to the choice.
func (c *choiceRadioGroup) newRadio(name string, onClick func()) *unison.RadioButton {
	rb := unison.NewRadioButton()
	rb.Font = unison.DefaultMarkdownTheme.Font
	rb.Accessibility.Name = name
	rb.ClickCallback = onClick
	c.group.Add(rb)
	return rb
}

// hasPickedOption returns true if one of the options, rather than "None", is picked.
func (c *choiceRadioGroup) hasPickedOption() bool {
	for rb := range c.options {
		if c.group.Selected(rb) {
			return true
		}
	}
	return false
}

// addRow adds a row to the list, indented for its depth, with the optional control and status around the text.
// Clicking the text clicks the control.
func (s *modifierSelection) addRow(depth int, text string, control interface {
	unison.Paneler
	Click()
}, status *unison.Label,
) {
	indent := float32(depth) * xmath.Ceil(unison.DefaultMarkdownTheme.Font.Baseline()*1.5)
	wrapper := unison.NewPanel()
	md := unison.NewMarkdown(false)
	md.SetLayoutData(&unison.FlexLayoutData{
		HAlign: align.Fill,
		VAlign: align.Start,
		HGrab:  true,
	})
	md.SetContent(text, 800-indent)
	md.MouseDownCallback = func(_ geom.Point, _, _ int, _ mod.Modifiers) bool {
		return true
	}
	md.UpdateCursorCallback = func(_ geom.Point) *unison.Cursor {
		return unison.PointingCursor()
	}
	if control != nil {
		panel := control.AsPanel()
		panel.SetLayoutData(&unison.FlexLayoutData{
			VAlign: align.Start,
		})
		panel.SetBorder(unison.NewEmptyBorder(geom.Insets{Top: 2}))
		md.MouseUpCallback = func(where geom.Point, _ int, _ mod.Modifiers) bool {
			if where.In(md.ContentRect(false)) {
				control.Click()
			}
			return true
		}
		wrapper.AddChild(control)
	}
	wrapper.AddChild(md)
	if status != nil {
		status.SetLayoutData(&unison.FlexLayoutData{
			HAlign: align.End,
			VAlign: align.Start,
		})
		wrapper.AddChild(status)
	}
	wrapper.SetLayout(&unison.FlexLayout{
		Columns:  len(wrapper.Children()),
		HSpacing: unison.StdHSpacing,
		VSpacing: unison.StdVSpacing,
		HAlign:   align.Fill,
		VAlign:   align.Start,
	})
	wrapper.SetBorder(unison.NewEmptyBorder(geom.Insets{Left: indent}))
	s.list.AddChild(wrapper)
}

// complete returns true if every mandatory choice has been made.
func (s *modifierSelection) complete() bool {
	for _, choice := range s.choices {
		if !choice.made() {
			return false
		}
	}
	return true
}

// mandatoryCount returns how many of the choices have to be made.
func (s *modifierSelection) mandatoryCount() int {
	n := 0
	for _, choice := range s.choices {
		if choice.mandatory {
			n++
		}
	}
	return n
}

// clear takes back the pick of every choice and unchecks every check box.
func (s *modifierSelection) clear() {
	for cb := range s.boxes {
		cb.State = check.Off
		cb.MarkForRedraw()
	}
	for _, choice := range s.choices {
		choice.group.Select(choice.none)
	}
	s.changed()
}

// preview returns what fn does with the modifiers enabled as the answers stand, putting them back as they were after.
func (s *modifierSelection) preview(fn func() string) string {
	was := make(map[gurps.GeneralModifier]bool)
	for _, gm := range s.boxes {
		was[gm] = gm.Enabled()
	}
	for _, choice := range s.choices {
		for _, gm := range choice.options {
			was[gm] = gm.Enabled()
		}
	}
	defer func() {
		for gm, on := range was {
			gm.SetDisabled(!on)
		}
	}()
	s.apply()
	return fn()
}

// apply enables the modifiers the answers pick and disables the rest, reporting whether any of them changed.
func (s *modifierSelection) apply() (changed bool) {
	set := func(gm gurps.GeneralModifier, on bool) {
		if gm.Enabled() != on {
			gm.SetDisabled(!on)
			changed = true
		}
	}
	for cb, gm := range s.boxes {
		set(gm, cb.State == check.On)
	}
	for _, choice := range s.choices {
		for rb, gm := range choice.options {
			set(gm, choice.group.Selected(rb))
		}
	}
	return changed
}
