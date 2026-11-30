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

	"github.com/richardwilkes/gcs/v5/model/criteria"
	"github.com/richardwilkes/gcs/v5/model/fxp"
	"github.com/richardwilkes/gcs/v5/model/gurps"
	traitcontainer "github.com/richardwilkes/gcs/v5/model/gurps/enums/container"
	"github.com/richardwilkes/gcs/v5/model/gurps/enums/picker"
	"github.com/richardwilkes/toolbox/v2/i18n"
	"github.com/richardwilkes/toolbox/v2/xreflect"
	"github.com/richardwilkes/toolbox/v2/xstrings"
	"github.com/richardwilkes/unison"
)

// pickerState is how a template choice stands, from best to worst.
type pickerState byte

const (
	// pickerOK means its own rule is met and nothing chosen from it has a problem.
	pickerOK pickerState = iota
	// pickerOpen means its picks could still meet its rule, or something chosen from it is still to be answered.
	pickerOpen
	// pickerWarning means its own rule is met, but a choice chosen from it is in error or warning.
	pickerWarning
	// pickerError means its own rule isn't met.
	pickerError
)

type pickerMeasureKey[T comparable] struct {
	row  T
	kind picker.Type
}

// pickerSession holds what has been answered for one part's template choices. Nothing dissolves until every choice
// dialog of the transfer is answered, and Back to one of them from a later prompt puts the choices back (see
// processPickers). What a dialog left when closed with Back, or when Back took back its answer, is held apart as a
// draft (see drafts), so that it counts for nothing until that dialog is put up again.
type pickerSession[T gurps.Node[T]] struct {
	op             promptOperation
	prompted       bool
	chosen         map[T]bool
	pickerAnswered map[T]bool
	modsAnswered   map[T]bool
	// modsKept holds the rows picked at random whose mandatory modifier choices were all made already (see settle).
	// Those count as made as they stand, but unlike the rows in modsAnswered, these are still asked about later.
	modsKept map[T]bool
	// above holds the containers above a choice container and the organizing groups, whose modifier choices count as
	// they stand for the rows inside until asked.
	above map[T]bool
	// groups holds the organizing groups kept with what was picked from them, inner ones first.
	groups []T
	// modPrompts holds the modifier prompt of each row with modifiers to ask about, as it stood at the start.
	modPrompts map[T]func(info *modifierPromptInfo) bool
	// expected holds what each choice container should come to by its rules alone, whatever is picked below it, with
	// the modifiers above it as they stood when last chosen.
	expected map[pickerMeasureKey[T]]gurps.NumericRange
	// runPicker puts up the dialog for a choice container, returning how it was closed.
	runPicker func(row T, depth int) int
	// random makes the picks the user asks to have made at random. The parts of one transfer share it.
	random *randomPicks
	// randomFailed holds why no random picks were found for a choice container (see pickRandomly), until its dialog
	// closes or something in it changes.
	randomFailed map[T]string
	// settled holds the choice containers answered by their own dialog or at random in its place as the rows were asked
	// about (see askRows), until Back takes that back.
	settled map[T]bool
	// reopen holds the choice container Back returns to, whose dialog is put up again even when the picks still to come
	// are to be made at random.
	reopen map[T]bool
	// drafts holds, for each choice container whose dialog was closed with Back or had its answer taken back, what that
	// dialog left at or below it, until the dialog is next put up as one of the run's (see answer).
	drafts map[T]pickerDraft[T]
}

// pickerDraft is what a choice container's dialog left at or below it when Back closed it or took back its answer, with
// what was there before that dialog was put up.
type pickerDraft[T gurps.Node[T]] struct {
	base, left pickerRecord[T]
}

// pickerRecord holds what a picker dialog can change at or below a row: the answers and what choices are expected to
// come to for each row there, and their levels, points, quantities and enabled modifiers.
type pickerRecord[T gurps.Node[T]] struct {
	rows      []pickerRowRecord[T]
	modifiers map[gurps.GeneralModifier]bool
}

// pickerRowRecord is what a pickerRecord holds for one row.
type pickerRowRecord[T gurps.Node[T]] struct {
	row                                            T
	chosen, pickerAnswered, modsAnswered, modsKept savedEntry[bool]
	expected                                       [len(pickerExpectedKinds)]savedEntry[gurps.NumericRange]
	// amount is the row's level, quantity or points, whichever a picker dialog edits for its kind.
	amount fxp.Int
}

// pickerExpectedKinds holds the kinds of measure each choice container is expected to come to (see
// pickerSession.expected).
var pickerExpectedKinds = [...]picker.Type{picker.Points, picker.Value, picker.Weight}

// newPickerSession returns a session for the rows. prompted says whether the modifier prompt follows (see
// gurps.PickerMeasureRange).
func newPickerSession[T gurps.Node[T]](op promptOperation, rows []T, prompted bool) *pickerSession[T] {
	s := &pickerSession[T]{
		op:             op,
		prompted:       prompted,
		chosen:         make(map[T]bool),
		pickerAnswered: make(map[T]bool),
		modsAnswered:   make(map[T]bool),
		modsKept:       make(map[T]bool),
		above:          make(map[T]bool),
		modPrompts:     make(map[T]func(info *modifierPromptInfo) bool),
		expected:       make(map[pickerMeasureKey[T]]gurps.NumericRange),
		random:         &randomPicks{},
		randomFailed:   make(map[T]string),
		settled:        make(map[T]bool),
		reopen:         make(map[T]bool),
		drafts:         make(map[T]pickerDraft[T]),
	}
	s.runPicker = s.showPicker
	gurps.Traverse(func(row T) bool {
		if gurps.IsOrganizingGroup(row) {
			s.above[row] = true
		}
		if gurps.IsTemplateChoiceContainer(row) {
			for parent := row.Parent(); !xreflect.IsNil(parent); parent = parent.Parent() {
				if !gurps.IsTemplateChoiceContainer(parent) {
					s.above[parent] = true
				}
			}
		}
		if prompted {
			// Choices are only resolved for a sheet, where picks are required.
			if ask := modifierPromptOf(row, true, false); ask != nil {
				s.modPrompts[row] = ask
			}
		}
		return false
	}, false, false, rows...)
	s.expect(rows...)
	return s
}

// expect records what each choice container at or below the rows should come to by its rules alone.
func (s *pickerSession[T]) expect(rows ...T) {
	gurps.Traverse(func(row T) bool {
		if gurps.IsTemplateChoiceContainer(row) {
			for _, kind := range pickerExpectedKinds {
				s.expected[pickerMeasureKey[T]{row, kind}] = gurps.PickerMeasureRange(row, kind, s.prompted, s.byRules)
			}
		}
		return false
	}, false, false, rows...)
}

// askRows puts up the dialog for each choice container among the rows, however deep, still to be answered, unless its
// picks are to be made at random and can be, then does the same for what was picked from it. It leaves the rows as they
// are, so that a dialog Back returns to finds its options in place, until processRows replaces the choices once every
// part is answered. Returns false if a dialog was canceled or closed with Back (see promptRun).
func (s *pickerSession[T]) askRows(rows []T) bool {
	for _, row := range rows {
		if !s.askRow(row) {
			return false
		}
	}
	return true
}

func (s *pickerSession[T]) askRow(row T) bool {
	if !row.Container() {
		return true
	}
	if !gurps.IsTemplateChoiceContainer(row) {
		return s.askRows(row.NodeChildren())
	}
	if !s.pickerAnswered[row] && !s.settled[row] && !s.answer(row) {
		return false
	}
	return s.askPicked(row)
}

// askPicked asks about what was picked from the container as askRows does, looking within its organizing groups.
func (s *pickerSession[T]) askPicked(container T) bool {
	for _, child := range container.NodeChildren() {
		answered := true
		switch {
		case gurps.IsOrganizingGroup(child):
			answered = s.askPicked(child)
		case s.chosen[child]:
			answered = s.askRow(child)
		}
		if !answered {
			return false
		}
	}
	return true
}

// answer makes the choice container's picks at random, when those still to come are to be and can be, or else puts up
// its dialog, recording either with the run for Back to take back. Closing the dialog with Back, or taking back its
// answer, puts everything at or below the container back as it was before the dialog was put up and keeps what the
// dialog left as its draft, which is put back when the dialog is next put up (see restoreDraft), but not for picks made
// at random in its place. Taking back its answer also makes it the one put up next, and has the picks still to come
// made at random only if they were before it was put up. Taking back random picks puts back what they replaced. Returns
// false if the dialog was canceled or closed with Back.
func (s *pickerSession[T]) answer(row T) bool {
	if s.random.remaining() && !s.reopen[row] {
		restore := s.keep(row)
		if s.pickRandomly(row) {
			s.settled[row] = true
			s.op.run.undoWithLast(func() {
				restore()
				delete(s.settled, row)
			})
			return true
		}
	}
	delete(s.reopen, row)
	before := s.record(row)
	s.restoreDraft(row, before)
	rest := s.random.rest
	switch s.runPicker(row, 0) {
	case unison.ModalResponseCancel, unison.ModalResponseDiscard:
		return false
	case backResponse:
		s.keepDraft(row, before)
		s.op.run.goBack()
		return false
	default:
	}
	s.settled[row] = true
	s.op.run.answered(func() {
		s.keepDraft(row, before)
		delete(s.settled, row)
		s.reopen[row] = true
		s.random.rest = rest
	})
	return true
}

// keepDraft keeps what the choice container's dialog left at or below it as its draft, then puts back what was there
// before the dialog was put up.
func (s *pickerSession[T]) keepDraft(row T, before pickerRecord[T]) {
	s.drafts[row] = pickerDraft[T]{base: before, left: s.record(row)}
	s.putBack(before)
}

// restoreDraft puts back the choice container's draft as its dialog is put up, provided everything at or below it is
// still, as now records, what was there before the dialog that left the draft, so that nothing done since is
// overwritten. The draft is dropped either way.
func (s *pickerSession[T]) restoreDraft(row T, now pickerRecord[T]) {
	draft, ok := s.drafts[row]
	if !ok {
		return
	}
	delete(s.drafts, row)
	if draft.base.same(now) {
		s.putBack(draft.left)
	}
}

// processRows replaces each choice container among the rows, however deep, with what was picked from it, once askRows
// has had every one answered.
func (s *pickerSession[T]) processRows(rows []T) []T {
	revised := make([]T, 0, len(rows))
	for _, one := range rows {
		revised = append(revised, s.processRow(one)...)
	}
	return revised
}

func (s *pickerSession[T]) processRow(row T) []T {
	if !row.Container() {
		return []T{row}
	}
	if !gurps.IsTemplateChoiceContainer(row) {
		children := s.processRows(row.NodeChildren())
		row.SetChildren(children)
		SetParents(children, row)
		return []T{row}
	}
	revised := s.pickedFrom(row)
	SetParents(revised, row.Parent())
	return revised
}

// pickedFrom returns what was picked from the container, processed, keeping each organizing group with only the picks
// in it and dropping one with none.
func (s *pickerSession[T]) pickedFrom(container T) []T {
	var revised []T
	for _, child := range container.NodeChildren() {
		switch {
		case gurps.IsOrganizingGroup(child):
			if result := s.pickedFrom(child); len(result) != 0 {
				child.SetChildren(result)
				SetParents(result, child)
				s.groups = append(s.groups, child)
				revised = append(revised, child)
			}
		case s.chosen[child]:
			revised = append(revised, s.processRow(child)...)
		}
	}
	return revised
}

// taken reports whether the modifier choices asked about on the row count as made: for the rows inside it when
// inherited is true, else for the row itself.
func (s *pickerSession[T]) taken(row T, inherited bool) bool {
	return s.modsAnswered[row] || s.modsKept[row] || (inherited && s.above[row])
}

// byRules is taken for a choice costed by its rules alone: the rows inside take the choices of a container above them
// as they stand, and nothing else counts as made.
func (s *pickerSession[T]) byRules(row T, inherited bool) bool {
	return inherited && s.above[row]
}

// modTargets returns the row and the rows below it that have modifiers to ask about, leaving out a choice below it,
// whose options are answered in its own dialog.
func (s *pickerSession[T]) modTargets(row T) []T {
	var targets []T
	if s.modPrompts[row] != nil {
		targets = append(targets, row)
	}
	for _, child := range row.NodeChildren() {
		if !gurps.IsTemplateChoiceContainer(child) {
			targets = append(targets, s.modTargets(child)...)
		}
	}
	return targets
}

// nestedChoices returns the choices held by the row or by the plain containers below it, leaving out those within
// such a choice.
func (s *pickerSession[T]) nestedChoices(row T) []T {
	var choices []T
	for _, child := range row.NodeChildren() {
		if gurps.IsTemplateChoiceContainer(child) {
			choices = append(choices, child)
		} else {
			choices = append(choices, s.nestedChoices(child)...)
		}
	}
	return choices
}

// modsOpen returns true if the row or a row below it has a mandatory modifier choice still to be made.
func (s *pickerSession[T]) modsOpen(row T) bool {
	return slices.ContainsFunc(s.modTargets(row), func(one T) bool {
		return gurps.HasOpenModifierChoice(one, s.prompted, s.taken)
	})
}

// chooseModifiers puts up the modifier prompts for the row now rather than after the choices. Confirming counts them
// as answered and checks the row, unless each was an Override that changed nothing, which leaves them to be asked
// later. Canceling puts everything back as it was and returns false.
func (s *pickerSession[T]) chooseModifiers(row T) bool {
	restore := s.snapshot(row)
	targets := s.modTargets(row)
	answered := false
	for i, target := range targets {
		early := &earlyModifierPrompt{
			cost:          func() string { return target.String() + ": " + s.costText(target) },
			preconfigured: gurps.IsNodePreconfigured(target),
		}
		if s.modPrompts[target](&modifierPromptInfo{
			op:           s.op,
			name:         target.String(),
			location:     rowLocation(target),
			step:         i + 1,
			steps:        len(targets),
			requirePicks: true,
			early:        early,
			random:       s.random,
		}) {
			restore()
			return false
		}
		if !early.backedOut {
			s.modsAnswered[target] = true
			answered = true
		}
	}
	if answered {
		s.chosen[row] = true
	}
	// The choices below are now expected to come to what their rules give with the modifiers as they stand.
	s.expect(row)
	return true
}

// chooseWithin puts up the modifier prompts for the row, unless all are answered while a choice inside it is still to
// be made, then the dialog for each choice inside it (only those still to be made, if any are), stopping at the first
// canceled, which keeps what the popups before it answered. Confirming any of those choices checks the row.
func (s *pickerSession[T]) chooseWithin(row T, depth int) {
	targets := s.modTargets(row)
	answered := !slices.ContainsFunc(targets, func(one T) bool { return !s.modsAnswered[one] })
	pending := slices.ContainsFunc(s.nestedChoices(row), func(choice T) bool { return !s.resolved(choice) })
	if len(targets) != 0 && (!answered || !pending) && !s.chooseModifiers(row) {
		return
	}
	for _, choice := range s.nestedChoices(row) {
		if pending && s.resolved(choice) {
			continue
		}
		confirmed, canceled := s.choosePicks(choice, depth)
		if canceled {
			return
		}
		if confirmed {
			s.chosen[row] = true
		}
	}
}

// choosePicks puts up the dialog for a choice container picked from another now rather than after the outer OK.
// Confirming counts it as answered and checks the row, unless Override kept nothing, which leaves it to be asked later.
// Canceling puts everything back as it was.
func (s *pickerSession[T]) choosePicks(row T, depth int) (confirmed, canceled bool) {
	restore := s.snapshot(row)
	switch s.runPicker(row, depth+1) {
	case unison.ModalResponseOK:
	case unison.ModalResponseUserBase:
		if !s.hasPicks(row) {
			// Even if answered before, it is asked later.
			delete(s.pickerAnswered, row)
			return false, false
		}
	default:
		restore()
		return false, true
	}
	s.pickerAnswered[row] = true
	s.chosen[row] = true
	return true, false
}

// clear takes back the container's own picks, leaving the answers below them alone.
func (s *pickerSession[T]) clear(container T) {
	for _, child := range gurps.TemplateChoiceOptions(container) {
		delete(s.chosen, child)
	}
}

// costText returns what the row costs, counting its modifier picks as made.
func (s *pickerSession[T]) costText(row T) string {
	taken := func(one T, inherited bool) bool { return one == row || s.taken(one, inherited) }
	if _, ok := any(row).(*gurps.Equipment); ok {
		return formatPickerTotal(row, picker.Value, gurps.PickerMeasureRange(row, picker.Value, true, taken)) + ", " +
			formatPickerTotal(row, picker.Weight, gurps.PickerMeasureRange(row, picker.Weight, true, taken))
	}
	return pointsText(gurps.PickerMeasureRange(row, picker.Points, true, taken))
}

// snapshot returns what puts back everything a popup for the row can change: the answers, what choices are expected to
// come to, and the levels, points, quantities and enabled modifiers at or below the row.
func (s *pickerSession[T]) snapshot(row T) (restore func()) {
	chosen, pickerAnswered, modsAnswered := maps.Clone(s.chosen), maps.Clone(s.pickerAnswered), maps.Clone(s.modsAnswered)
	modsKept, expected := maps.Clone(s.modsKept), maps.Clone(s.expected)
	var undo []func()
	gurps.Traverse(func(one T) bool {
		switch item := any(one).(type) {
		case *gurps.Trait:
			levels := item.Levels
			undo = append(snapshotEnabled(undo, item.Modifiers), func() { item.Levels = levels })
		case *gurps.Equipment:
			quantity := item.Quantity
			undo = append(snapshotEnabled(undo, item.Modifiers), func() { item.Quantity = quantity })
		case gurps.RawPointsAdjuster:
			points := item.RawPoints()
			undo = append(undo, func() { item.SetRawPoints(points) })
		}
		return false
	}, false, false, row)
	return func() {
		s.chosen, s.pickerAnswered, s.modsAnswered, s.modsKept = chosen, pickerAnswered, modsAnswered, modsKept
		s.expected = expected
		for _, one := range undo {
			one()
		}
	}
}

func snapshotEnabled[M gurps.Node[M]](undo []func(), modifiers []M) []func() {
	gurps.Traverse(func(one M) bool {
		if gm, ok := any(one).(gurps.GeneralModifier); ok {
			enabled := gm.Enabled()
			undo = append(undo, func() { gm.SetDisabled(!enabled) })
		}
		return false
	}, false, false, modifiers...)
	return undo
}

// record returns what a picker dialog can change at or below the row, as it is now, for putBack.
func (s *pickerSession[T]) record(row T) pickerRecord[T] {
	r := pickerRecord[T]{modifiers: make(map[gurps.GeneralModifier]bool)}
	gurps.Traverse(func(one T) bool {
		entry := pickerRowRecord[T]{
			row:            one,
			chosen:         saveEntry(s.chosen, one),
			pickerAnswered: saveEntry(s.pickerAnswered, one),
			modsAnswered:   saveEntry(s.modsAnswered, one),
			modsKept:       saveEntry(s.modsKept, one),
		}
		for i, kind := range pickerExpectedKinds {
			entry.expected[i] = saveEntry(s.expected, pickerMeasureKey[T]{one, kind})
		}
		switch item := any(one).(type) {
		case *gurps.Trait:
			entry.amount = item.Levels
			addModifierStates(r.modifiers, item.Modifiers)
		case *gurps.Equipment:
			entry.amount = item.Quantity
			addModifierStates(r.modifiers, item.Modifiers)
		case gurps.RawPointsAdjuster:
			entry.amount = item.RawPoints()
		}
		r.rows = append(r.rows, entry)
		return false
	}, false, false, row)
	return r
}

// putBack sets everything the record covers as it was recorded, leaving the rest of the session alone.
func (s *pickerSession[T]) putBack(r pickerRecord[T]) {
	for _, entry := range r.rows {
		one := entry.row
		entry.chosen.putBack(func(v bool) { s.chosen[one] = v }, func() { delete(s.chosen, one) })
		entry.pickerAnswered.putBack(func(v bool) { s.pickerAnswered[one] = v },
			func() { delete(s.pickerAnswered, one) })
		entry.modsAnswered.putBack(func(v bool) { s.modsAnswered[one] = v }, func() { delete(s.modsAnswered, one) })
		entry.modsKept.putBack(func(v bool) { s.modsKept[one] = v }, func() { delete(s.modsKept, one) })
		for i, kind := range pickerExpectedKinds {
			key := pickerMeasureKey[T]{one, kind}
			entry.expected[i].putBack(func(v gurps.NumericRange) { s.expected[key] = v },
				func() { delete(s.expected, key) })
		}
		switch item := any(one).(type) {
		case *gurps.Trait:
			item.Levels = entry.amount
		case *gurps.Equipment:
			item.Quantity = entry.amount
		case gurps.RawPointsAdjuster:
			// Only when changed, as setting them works out the row's level again.
			if item.RawPoints() != entry.amount {
				item.SetRawPoints(entry.amount)
			}
		}
	}
	setModifierStates(r.modifiers)
}

// same returns true if the records hold the same.
func (r pickerRecord[T]) same(other pickerRecord[T]) bool {
	return slices.EqualFunc(r.rows, other.rows, pickerRowRecord[T].same) && maps.Equal(r.modifiers, other.modifiers)
}

func (e pickerRowRecord[T]) same(other pickerRowRecord[T]) bool {
	// The answers are compared by value, since an entry of false, which unchecking a box leaves, reads as no entry.
	if e.row != other.row || e.chosen.value != other.chosen.value ||
		e.pickerAnswered.value != other.pickerAnswered.value || e.modsAnswered.value != other.modsAnswered.value ||
		e.modsKept.value != other.modsKept.value || e.amount != other.amount {
		return false
	}
	for i, one := range e.expected {
		if one.ok != other.expected[i].ok || !sameNumericRange(one.value, other.expected[i].value) {
			return false
		}
	}
	return true
}

// sameNumericRange returns true if the ranges have the same bounds.
func sameNumericRange(a, b gurps.NumericRange) bool {
	same := func(x, y *fxp.Int) bool { return x == y || (x != nil && y != nil && *x == *y) }
	return same(a.Min, b.Min) && same(a.Max, b.Max)
}

func (s *pickerSession[T]) hasPicks(container T) bool {
	return slices.ContainsFunc(gurps.TemplateChoiceOptions(container), func(child T) bool { return s.chosen[child] })
}

// actual returns what the row counts toward a choice made by kind: a choice container answered or with picks, what the
// picks come to (so a count overridden past its number costs every pick); any other, what its rules expect; a
// container that rolls up the choices it holds (see rollsUp), what its rows come to, a physical container adding its
// own; anything else, its range with the modifiers answered so far.
func (s *pickerSession[T]) actual(row T, kind picker.Type) gurps.NumericRange {
	if kind != picker.Count && gurps.IsTemplateChoiceContainer(row) {
		if s.pickerAnswered[row] || s.hasPicks(row) {
			return s.total(row, kind)
		}
		// Costed live, as a container above it may have been answered since.
		return gurps.PickerMeasureRange(row, kind, s.prompted, s.byRules)
	}
	if kind != picker.Count && s.rollsUp(row) {
		total := gurps.NumericRangeOf(0)
		for _, child := range row.NodeChildren() {
			total = total.Add(s.actual(child, kind))
		}
		if eqp, ok := any(row).(*gurps.Equipment); ok && eqp.IsPhysicalContainer() {
			return gurps.PickerMeasureRangeWithContents(row, kind, s.prompted, s.taken, total)
		}
		return total
	}
	return gurps.PickerMeasureRange(row, kind, s.prompted, s.taken)
}

// rollsUp returns true if the row holds a choice and costs what its rows add up to, a physical equipment container
// adding its own. Alternative abilities and a trait container with a modifier choice of its own still open are costed
// as a whole.
func (s *pickerSession[T]) rollsUp(row T) bool {
	if len(s.nestedChoices(row)) == 0 {
		return false
	}
	switch item := any(row).(type) {
	case *gurps.Trait:
		return item.ContainerType != traitcontainer.AlternativeAbilities &&
			!gurps.HasOpenModifierChoice(row, s.prompted, s.taken)
	default:
		return true
	}
}

// total returns what the container's picks come to toward a choice made by kind.
func (s *pickerSession[T]) total(container T, kind picker.Type) gurps.NumericRange {
	total := gurps.NumericRangeOf(0)
	for _, child := range gurps.TemplateChoiceOptions(container) {
		if s.chosen[child] {
			total = total.Add(s.actual(child, kind))
		}
	}
	return total
}

// ownState judges the container's picks against its own rule alone.
func (s *pickerSession[T]) ownState(container T) pickerState {
	tp := templatePicker(container)
	total := s.total(container, tp.Type)
	switch {
	case !total.CanSatisfy(tp.Qualifier):
		return pickerError
	case total.IsSettled():
		return pickerOK
	default:
		return pickerOpen
	}
}

// state judges the container: its own error, then trouble in a choice picked from it, then anything still open.
func (s *pickerSession[T]) state(container T) pickerState {
	state := s.ownState(container)
	switch {
	case state == pickerError:
	case len(s.troubled(container)) != 0:
		state = pickerWarning
	case len(s.unresolved(container)) != 0:
		state = pickerOpen
	}
	return state
}

// troubled returns the container's picks that are, or hold, a choice with picks in error or warning.
func (s *pickerSession[T]) troubled(container T) []T {
	return s.picks(container, s.inTrouble)
}

// inTrouble returns true if the row is a choice with picks in error or warning, or holds one.
func (s *pickerSession[T]) inTrouble(row T) bool {
	if gurps.IsTemplateChoiceContainer(row) {
		return s.hasPicks(row) && s.state(row) >= pickerWarning
	}
	return slices.ContainsFunc(s.nestedChoices(row), s.inTrouble)
}

// unresolved returns the container's picks that have something left to answer.
func (s *pickerSession[T]) unresolved(container T) []T {
	return s.picks(container, func(child T) bool { return !s.resolved(child) })
}

// picks returns the container's picks that match.
func (s *pickerSession[T]) picks(container T, match func(T) bool) []T {
	var list []T
	for _, child := range gurps.TemplateChoiceOptions(container) {
		if s.chosen[child] && match(child) {
			list = append(list, child)
		}
	}
	return list
}

// resolved returns true if nothing is left to answer for the row.
func (s *pickerSession[T]) resolved(row T) bool {
	if gurps.IsTemplateChoiceContainer(row) {
		return s.state(row) == pickerOK
	}
	return !s.modsOpen(row) &&
		!slices.ContainsFunc(s.nestedChoices(row), func(choice T) bool { return !s.resolved(choice) })
}

// pillText returns what the container's picks come to against its target, as in "40~70 / 60" or "65 / ≥60".
func (s *pickerSession[T]) pillText(container T) string {
	tp := templatePicker(container)
	return formatPickerTotal(container, tp.Type, s.total(container, tp.Type)) + " / " +
		pickerTarget(container, formatPickerTotal[T])
}

// pickerText is a piece of the picker dialog's text, colored by the state it tells of, with a tooltip saying why.
type pickerText struct {
	text, tip string
	state     pickerState
}

// detail returns what follows the row's name: the modifiers enabled on it, or for a choice, what was picked from it or
// its rule, flagged when its picks miss that rule or have trouble below them.
func (s *pickerSession[T]) detail(row T) pickerText {
	if !gurps.IsTemplateChoiceContainer(row) {
		preconfigured := gurps.IsNodePreconfigured(row)
		names := enabledModifierNames(row)
		if len(names) == 0 {
			return pickerText{}
		}
		t := pickerText{text: " [" + strings.Join(names, ", ") + "]"}
		if preconfigured {
			t.tip = i18n.Text("Preconfigured")
		}
		return t
	}
	tp := templatePicker(row)
	t := pickerText{text: " (" + xstrings.FirstToLower(tp.StringWithUnits(pickerWeightUnits(row))) + ")"}
	if !s.hasPicks(row) {
		return t
	}
	if tp.Type == picker.Count && s.ownState(row) == pickerOK {
		t.text = ": " + rowNames(s.picks(row, func(T) bool { return true }))
	}
	switch state := s.state(row); state {
	case pickerError:
		t.tip, t.state = s.ruleMiss(row), state
	case pickerWarning:
		t.tip = i18n.Text("Something picked below needs attention: %s.", rowNames(s.troubled(row)))
		t.state = state
	default:
	}
	return t
}

// ruleMiss returns why the container's picks miss its rule.
func (s *pickerSession[T]) ruleMiss(container T) string {
	tp := templatePicker(container)
	total := s.total(container, tp.Type)
	target := pickerTarget(container, pickerMeasureText[T])
	if tp.Qualifier.Compare.EnsureValid() == criteria.NotEqualsNumber {
		target = i18n.Text("anything but %s",
			pickerMeasureText(container, tp.Type, gurps.NumericRangeOf(tp.Qualifier.Qualifier)))
	}
	if tp.Type == picker.Count {
		return i18n.Text("%s picked, but this asks for %s.", total.Comma(), target)
	}
	return i18n.Text("The picks come to %s, but this asks for %s.",
		pickerMeasureText(container, tp.Type, total), target)
}

// cost returns what the row comes to by kind: red, with what was expected, when a choice's picks come to more or less;
// amber while it is still a range. A row that costs no points shows none.
func (s *pickerSession[T]) cost(row T, kind picker.Type) pickerText {
	actual := s.actual(row, kind)
	t := pickerText{text: pickerMeasureText(row, kind, actual)}
	if !actual.IsSettled() {
		t.state = pickerOpen
	}
	if kind == picker.Points {
		if value, settled := actual.Settled(); settled && value == 0 {
			return pickerText{}
		}
		t.text = " [" + t.text + "]"
	}
	if expected, ok := s.expected[pickerMeasureKey[T]{row, kind}]; ok && s.hasPicks(row) {
		text := pickerMeasureText(row, kind, expected)
		above := actual.Min != nil && expected.Max != nil && *actual.Min > *expected.Max
		below := actual.Max != nil && expected.Min != nil && *actual.Max < *expected.Min
		if expected.Sign() == gurps.NumericRangeNegative {
			// Negative points are judged by how many are expected, so nearer zero is under.
			above, below = below, above
		}
		switch {
		case above:
			t.tip, t.state = i18n.Text("Over: expected %s.", text), pickerError
		case below:
			t.tip, t.state = i18n.Text("Under: expected %s.", text), pickerError
		default:
		}
	}
	return t
}

// hint returns the line under the container's list: how far its picks are off, what needs attention below, and what
// can be done about it.
func (s *pickerSession[T]) hint(container T) pickerText {
	tp := templatePicker(container)
	t := pickerText{state: s.state(container)}
	var parts []string
	if failed := s.randomFailed[container]; failed != "" && t.state != pickerOK {
		parts = append(parts, failed)
	}
	if s.ownState(container) == pickerError {
		total, target := s.total(container, tp.Type), tp.Qualifier.Qualifier
		overBy, short := i18n.Text("Over by %s."), i18n.Text("%s short.")
		if target < 0 {
			// Negative points are judged by how many are asked for, so nearer zero is short.
			overBy, short = short, overBy
		}
		switch {
		case tp.Type == picker.Count:
			parts = append(parts, s.ruleMiss(container))
		case total.Min != nil && *total.Min > target:
			above := total.Add(gurps.NumericRangeOf(-target))
			parts = append(parts, fmt.Sprintf(overBy, pickerMeasureText(container, tp.Type, above)))
		case total.Max != nil && *total.Max < target:
			below := gurps.NumericRange{Min: new(target - *total.Max)}
			if total.Min != nil {
				below.Max = new(target - *total.Min)
			}
			parts = append(parts, fmt.Sprintf(short, pickerMeasureText(container, tp.Type, below)))
		default:
			parts = append(parts, s.ruleMiss(container))
		}
	}
	if troubled := s.troubled(container); len(troubled) != 0 {
		parts = append(parts, i18n.Text("Needs attention below: %s.", rowNames(troubled)))
	}
	open := len(s.unresolved(container))
	switch {
	case t.state >= pickerWarning:
		parts = append(parts, i18n.Text("Override to keep it anyway."))
	case open == 1:
		parts = append(parts, i18n.Text("1 pick still depends on choices below. Choose it now to fix its cost, or Override to answer it when the template is applied."))
	case open > 1:
		parts = append(parts, i18n.Text("%d picks still depend on choices below. Choose them now to fix the cost, or Override to answer them when the template is applied.", open))
	case t.state == pickerOpen:
		parts = append(parts, i18n.Text("Could still meet the rule."))
	default:
		parts = append(parts, i18n.Text("Every pick has a fixed cost."))
	}
	t.text = strings.Join(parts, " ")
	return t
}

// pillTip returns what the container's state means, for the pill.
func (s *pickerSession[T]) pillTip(container T) string {
	state := s.state(container)
	if state == pickerOpen && s.ownState(container) == pickerOK {
		return i18n.Text("The rule is met; choices below are still to be made.")
	}
	return state.tip()
}

// tip returns what the state means.
func (state pickerState) tip() string {
	switch state {
	case pickerOK:
		return i18n.Text("The rule is met.")
	case pickerOpen:
		return i18n.Text("Could still meet the rule once the choices below are made.")
	case pickerWarning:
		return i18n.Text("The rule is met, but something picked below needs attention.")
	default:
		return i18n.Text("The picks don't meet the rule.")
	}
}

// pickerTarget returns the container's target, formatted by format and marked with how it compares, as in "≥60".
func pickerTarget[T gurps.Node[T]](container T, format func(T, picker.Type, gurps.NumericRange) string) string {
	tp := templatePicker(container)
	target := format(container, tp.Type, gurps.NumericRangeOf(tp.Qualifier.Qualifier))
	switch tp.Qualifier.Compare.EnsureValid() {
	case criteria.AtLeastNumber:
		return "≥" + target
	case criteria.AtMostNumber:
		return "≤" + target
	case criteria.NotEqualsNumber:
		return "≠" + target
	default:
		return target
	}
}

// pickerMeasureText returns the measure as text, points being "5 points" rather than "5".
func pickerMeasureText[T gurps.Node[T]](row T, kind picker.Type, r gurps.NumericRange) string {
	if kind == picker.Points {
		return pointsText(r)
	}
	return formatPickerTotal(row, kind, r)
}

func rowNames[T gurps.Node[T]](rows []T) string {
	names := make([]string, len(rows))
	for i, row := range rows {
		names[i] = row.String()
	}
	return strings.Join(names, ", ")
}

// enabledModifierNames returns the names of the modifiers enabled on the row.
func enabledModifierNames[T gurps.Node[T]](row T) []string {
	switch item := any(row).(type) {
	case *gurps.Trait:
		return enabledNames(item.Modifiers)
	case *gurps.Equipment:
		return enabledNames(item.Modifiers)
	default:
		return nil
	}
}

func enabledNames[M gurps.Node[M]](modifiers []M) []string {
	var names []string
	gurps.Traverse(func(m M) bool {
		if gm, ok := any(m).(gurps.GeneralModifier); ok {
			names = append(names, gm.NameWithReplacements())
		}
		return false
	}, true, true, modifiers...)
	return names
}

// templatePicker returns the picker of a choice container.
func templatePicker[T gurps.Node[T]](container T) gurps.TemplatePicker {
	if tpp, ok := any(container).(gurps.TemplatePickerProvider); ok {
		_, tp := tpp.TemplatePickerData()
		return *tp
	}
	return gurps.TemplatePicker{}
}
