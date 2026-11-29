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
	"cmp"

	"github.com/richardwilkes/unison"
	"github.com/richardwilkes/unison/accessibility"
)

// undoableFieldSelf is what a field that embeds an undoableField provides to it: the steps the base dispatches to the
// embedding field, so that whatever the embedding field layers on top of the base's versions of them is not bypassed.
// Undo edits are applied through it too, since the field that has replaced this one after a rebuild is located by its
// Self.
type undoableFieldSelf interface {
	unison.Paneler
	Syncer
	SetText(text string)
	gainedFocus()
	lostFocus()
	setWithoutUndo(state *unison.FieldState, focus bool)
}

// undoableField is the editing core shared by StringField, NumericField and OptionalDecimalField: a unison.Field whose
// text is parsed into a value that is handed to a setter, with each change recorded for undo against a target key, and
// which Sync keeps in step with the value it edits.
type undoableField[T comparable] struct {
	*unison.Field
	self      undoableFieldSelf
	targetMgr *TargetMgr
	targetKey string
	undoTitle string
	get       func() T
	set       func(T)
	// parse converts the field's text into a value and format renders a value as the field's text.
	parse  func(string) T
	format func(T) string
	last   T
	useGet bool
	// hasFocus records whether the field holds the keyboard focus, as reported by its own focus callbacks.
	// Panel.Focused() is not used for this because it also requires the window to be active, and a field keeps the
	// focus -- and receives the next keystroke -- across its window being deactivated and reactivated, with no focus
	// callbacks fired in between.
	hasFocus bool
	// focusedForReading records whether the field gained the focus while disabled, which happens only for a screen
	// reader to read it (see unison.SetFocusForReading).
	focusedForReading bool
	marksModified     bool
	// skipUndo leaves undo to the setter, which records its changes some other way.
	skipUndo bool
	// editUndoID, while not unison.NoUndoID, replaces the field's own undo ID for the change being recorded; see
	// setTextAsEdit.
	editUndoID int64
}

// init sets the field up to edit the value the accessors reach, on behalf of self, the field embedding it.
func (f *undoableField[T]) init(self undoableFieldSelf, field *unison.Field, targetMgr *TargetMgr, targetKey, undoTitle string, get func() T, set func(T), parse func(string) T, format func(T) string) {
	f.Field = field
	f.self = self
	f.targetMgr = targetMgr
	f.targetKey = targetKey
	f.undoTitle = undoTitle
	f.get = get
	f.set = set
	f.parse = parse
	f.format = format
	f.last = get()
	f.useGet = true
	f.marksModified = true
	f.Self = self
	unison.UninstallFocusBorders(f, f)
	f.GainedFocusCallback = self.gainedFocus
	f.LostFocusCallback = self.lostFocus
	unison.InstallDefaultFieldBorder(f, f)
	f.ModifiedCallback = f.modified
	f.Accessibility.Callback = accessibilityNameFallback(undoTitle)
	setTargetRefKey(f, targetMgr, targetKey)
}

// accessibilityNameFallback returns an Accessibility.Callback that names a control after the given title when nothing
// else has: the callback runs after the label laid out before the control, the one it points at with LabeledBy and any
// Accessibility.Name of its own have all had their say, so those still win. The undo title a field or popup is given
// is what the Undo menu calls a change to it, which makes it a serviceable name for a control whose layout has left it
// with none -- a criteria qualifier that follows its comparison popup, say -- while a control whose title reads badly
// as a name should still be given one outright.
func accessibilityNameFallback(title string) func(node *accessibility.Node) {
	return func(node *accessibility.Node) {
		if node.Name == "" {
			node.Name = title
		}
	}
}

func (f *undoableField[T]) gainedFocus() {
	f.hasFocus = true
	f.focusedForReading = !f.Enabled()
	f.DefaultFocusGained()
}

// lostFocus reformats the field's text, other than in a field that gained the focus while disabled and is still
// disabled: that field was only being read, and reformatting could clamp a value nobody edited.
func (f *undoableField[T]) lostFocus() {
	f.hasFocus = false
	if !f.focusedForReading || f.Enabled() {
		f.SetText(f.format(f.parse(f.Text())))
	}
	f.focusedForReading = false
	f.DefaultFocusLost()
}

func (f *undoableField[T]) getData() string {
	if f.useGet {
		f.useGet = false
		return f.format(f.get())
	}
	return f.Text()
}

// CurrentValue returns the current committed value, which may not be the same as the value showing.
func (f *undoableField[T]) CurrentValue() T {
	return f.get()
}

// SetMarksModified sets whether this field will attempt to mark its ModifiableRoot as modified. Default is true.
func (f *undoableField[T]) SetMarksModified(marksModified bool) {
	f.marksModified = marksModified
}

// SetMinimumTextWidthUsing sets the MinimumTextWidth from the widest of the candidates, as the unison.Field method it
// hides does, and does so again after each change of fonts; see setMinimumTextWidthUsing.
func (f *undoableField[T]) SetMinimumTextWidthUsing(candidates ...string) {
	setMinimumTextWidthUsing(f.Field, candidates...)
}

// withoutUndo has the field leave undo to its setter, returning the field.
func (f *undoableField[T]) withoutUndo() *unison.Field {
	f.skipUndo = true
	return f.Field
}

// setTextAsEdit gives the field the text through the embedding field's SetText, marking it for layout as SetFieldValue
// does if its text changes, but records the change under undoID rather than under the field's own undo ID, which
// SetText leaves as it is, so that the undo manager merges the change into the edit before it only when that edit was
// recorded under the same ID.
func (f *undoableField[T]) setTextAsEdit(text string, undoID int64) {
	f.editUndoID = undoID
	defer func() { f.editUndoID = unison.NoUndoID }()
	before := f.Text()
	f.self.SetText(text)
	if f.Text() != before {
		MarkForLayoutWithinDockable(f)
	}
}

func (f *undoableField[T]) modified(before, after *unison.FieldState) {
	if !f.skipUndo {
		recordTargetUndo(f.self, f.targetMgr, f.targetKey, f.undoTitle, cmp.Or(f.editUndoID, f.CurrentUndoID()), before,
			after, func(self undoableFieldSelf, data *unison.FieldState) { self.setWithoutUndo(data, true) })
	}
	f.adjustForText()
}

func (f *undoableField[T]) adjustForText() {
	if v := f.parse(f.Text()); f.last != v {
		f.last = v
		f.set(v)
		MarkForLayoutWithinDockable(f)
		if f.marksModified {
			MarkModified(f.self)
		}
	}
}

func (f *undoableField[T]) setWithoutUndo(state *unison.FieldState, focus bool) {
	f.ApplyFieldState(state)
	f.adjustForText()
	if focus {
		f.RequestFocus()
	}
	f.Validate()
}

// Sync the field to the current value. While the field has the focus, the text in it is what the user is working on, so
// it is re-parsed rather than replaced. Nothing can be typed into a disabled field, which may hold the focus for a
// screen reader to read it (see unison.SetFocusForReading), so its text is always replaced. Replaced text the field
// can't show in full leaves the value as it is until the field is edited.
func (f *undoableField[T]) Sync() {
	if !f.hasFocus || !f.Enabled() {
		f.useGet = true
	}
	state := f.GetFieldState()
	fromValue := f.useGet
	state.Text = f.getData()
	if fromValue {
		f.ApplyFieldState(state)
		if shown := f.Text(); shown != state.Text {
			// The field dropped what it can't show, such as a newline. What is left is not the value, so it is not
			// handed to the setter: the value stays as it is until the field is edited, which hands over its text then.
			f.last = f.parse(shown)
			MarkForLayoutWithinDockable(f)
		}
	}
	f.self.setWithoutUndo(state, false)
}

// syncFromValue is Sync for a field whose text is a suggestion that follows its value until the user edits it: the text
// is replaced even while the field has the focus, since nothing has been typed into it, and controls that don't take
// the focus, such as buttons, may have changed the value while it is focused.
func (f *undoableField[T]) syncFromValue() {
	f.useGet = true
	f.self.Sync()
}
