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
	"bytes"
	"reflect"
	"regexp"

	"github.com/richardwilkes/gcs/v5/model/gurps"
	"github.com/richardwilkes/gcs/v5/model/nameable"
	"github.com/richardwilkes/gcs/v5/ux/svg"
	"github.com/richardwilkes/toolbox/v2/errs"
	"github.com/richardwilkes/toolbox/v2/i18n"
	"github.com/richardwilkes/toolbox/v2/xreflect"
	"github.com/richardwilkes/unison"
)

var (
	_ unison.Dockable            = &editor[*gurps.Note, *gurps.NoteEditData]{}
	_ unison.TabCloser           = &editor[*gurps.Note, *gurps.NoteEditData]{}
	_ ModifiableRoot             = &editor[*gurps.Note, *gurps.NoteEditData]{}
	_ unison.UndoManagerProvider = &editor[*gurps.Note, *gurps.NoteEditData]{}
	_ GroupedCloser              = &editor[*gurps.Note, *gurps.NoteEditData]{}
	_ Rebuildable                = &editor[*gurps.Note, *gurps.NoteEditData]{}
	_ Owned                      = &editor[*gurps.Note, *gurps.NoteEditData]{}
	_ readOnlyView               = &editor[*gurps.Note, *gurps.NoteEditData]{}
	_ SheetSourceUser            = &editor[*gurps.Note, *gurps.NoteEditData]{}
)

// The data of every kind of item whose editor gets the Set Substitutions button, which relies on it.
var (
	_ nameable.Setter = &gurps.EquipmentEditData{}
	_ nameable.Setter = &gurps.NoteEditData{}
	_ nameable.Setter = &gurps.SkillEditData{}
	_ nameable.Setter = &gurps.SpellEditData{}
	_ nameable.Setter = &gurps.TraitEditData{}
)

type editor[N gurps.Node[N], D gurps.EditorData[N]] struct {
	editorShell
	target               N
	nameablesButton      *unison.Button
	meleeWeapons         *weaponsPanel
	rangedWeapons        *weaponsPanel
	content              *unison.Panel
	initContent          func(*editor[N, D], *unison.Panel) func()
	beforeData           D
	editorData           D
	nameablesScratch     N
	nameablesKeys        map[string]string
	modificationCallback func()
	// sheetChangedCallback brings up to date what the content shows from the target's sheet that DeepSync doesn't
	// reach, such as the note preview; see SheetChanged.
	sheetChangedCallback func()
	preApplyCallback     func(D)
	scale                int
	// syncedChoice is the choice picker a pending "Sync with Source" last changed the target's to, or nil if none has
	// changed it.
	syncedChoice *gurps.TemplatePicker
	// sourceCleared is a pending "Clear Source", since the source isn't part of the editor's data.
	sourceCleared bool
	// readOnly is set for an editor that only shows its target; see makeReadOnly.
	readOnly bool
}

func displayEditor[N gurps.Node[N], D gurps.EditorData[N]](owner Rebuildable, target N, icon *unison.SVG, helpMD string, initToolbar func(*editor[N, D], *unison.Panel), initContent func(*editor[N, D], *unison.Panel) func(), preApplyCallback func(D)) *editor[N, D] {
	var found *editor[N, D]
	lookFor := target.ID()
	if Activate(func(d unison.Dockable) bool {
		if e, ok := d.AsPanel().Self.(*editor[N, D]); ok {
			if e.owner == owner && e.target.ID() == lookFor {
				found = e
				return true
			}
		}
		return false
	}) {
		return found
	}
	e := &editor[N, D]{
		owner:            owner,
		icon:             icon,
		target:           target,
		scale:            gurps.GlobalSettings().General.InitialEditorUIScale,
		preApplyCallback: preApplyCallback,
	}
	e.Self = e
	// An editor opened from a read-only one, such as for one of its modifiers, or from a locked list is read-only too.
	// This is known before the content is built, since its tables are built without the commands that change them in a
	// read-only editor.
	ro, ok := any(target).(interface{ ReadOnly() bool })
	e.readOnly = (ok && ro.ReadOnly()) || inReadOnlyView(owner)

	e.beforeData = newEditorData[N, D](target)
	e.editorData = newEditorData[N, D](target)

	content := e.setUp(2)
	e.AddChild(e.createToolbar(helpMD, initToolbar))
	e.AddChild(e.scroll)
	e.fillContent(content, initContent)
	if e.readOnly {
		e.makeReadOnly()
	}
	e.placeInDock(target.ID())
	e.focusAtStart(content)
	return e
}

// followRow keeps an editor open on one of a sheet's granted rows on that row after the sheet's grants were reconciled,
// which remakes a granted row whose grant changed as a new object under the row's ID (see grantReconciler.replace),
// rewrites a row's details in place when which grant gives them changes, as when one stands in for another (see
// takeGrantDetails), and takes the rows whose grants are gone off the sheet: the editor shows the new object or the
// row's new details, or closes with the row. Only a granted row changes this way, and only a read-only editor is open
// on one, so no pending change is lost. The editors opened from it, on the old object's modifiers and weapons, close
// with a new object, since those objects are gone, and stay open otherwise. Editors on the sheet's other rows are left
// alone, since what takes those rows off the sheet closes them itself (see CloseID and discardEditorsFor).
func (e *editor[N, D]) followRow(entity *gurps.Entity) {
	if !gurps.IsGranted(e.target) {
		return
	}
	var rows []N
	switch list := any(&rows).(type) {
	case *[]*gurps.Trait:
		*list = entity.Traits
	case *[]*gurps.Skill:
		*list = entity.Skills
	case *[]*gurps.Spell:
		*list = entity.Spells
	default:
		return
	}
	id := e.target.ID()
	var current N
	gurps.Traverse(func(node N) bool {
		if node.ID() == id {
			current = node
			return true
		}
		return false
	}, false, false, rows...)
	if xreflect.IsNil(current) {
		e.discardAndCloseAll()
		return
	}
	data := newEditorData[N, D](current)
	if current == e.target {
		if sameEditorData(e.beforeData, data) {
			return
		}
	} else {
		traverseGroup(e, func(target GroupedCloser) bool {
			if sub, ok := target.(interface{ shell() *editorShell }); ok {
				sub.shell().discardAndCloseAll()
			}
			return false
		})
	}
	// The rebuild replaces the content, which may hold the focus: closing a sub-editor gives it to the list the
	// sub-editor was opened from.
	var focus *contentFocus
	if unison.AncestorIsOrSelf(e.Window().CurrentFocus(), e.content) {
		focus = e.noteFocus()
		e.releaseContentFocus()
	}
	e.target = current
	e.beforeData = data
	e.editorData = newEditorData[N, D](current)
	var none N
	e.nameablesScratch = none
	e.rebuildContent()
	focus.restore(e.content, e.scroll)
}

// makeReadOnly makes the editor only show its target. Every widget of its content is disabled, but for the panels
// that make themselves read-only instead, so that their rows can still be read in full or opened, as can the page
// reference. MarkModified calls it again, since the editor turns some of its widgets back on then.
func (e *editor[N, D]) makeReadOnly() {
	e.readOnly = true
	disableAllBut(e.content, func(panel *unison.Panel) bool {
		p, ok := panel.Self.(interface{ makeReadOnly() })
		if ok {
			p.makeReadOnly()
		}
		return ok
	})
}

func (e *editor[N, D]) isReadOnly() bool {
	return e.readOnly
}

// readOnlyView is a view that can refuse every change to what it shows: an editor that only shows its target, or a
// locked list.
type readOnlyView interface {
	isReadOnly() bool
}

// inReadOnlyView returns true if the panel is within a view that refuses changes just now (see readOnlyView).
func inReadOnlyView(panel unison.Paneler) bool {
	v := unison.AncestorOrSelf[readOnlyView](panel)
	return v != nil && v.isReadOnly()
}

func (e *editor[N, D]) createToolbar(helpMD string, initToolbar func(*editor[N, D], *unison.Panel)) unison.Paneler {
	toolbar := NewToolbar()
	toolbar.AddChild(NewDefaultInfoPop())

	if helpMD != "" {
		addHelpButton(toolbar, helpMD)
	}

	AddUIScaleField(toolbar, func() int { return gurps.GlobalSettings().General.InitialEditorUIScale },
		func() int { return e.scale }, func(scale int) { e.scale = scale }, false, e.scroll)

	e.addApplyAndCancelButtons(toolbar, e.apply)

	target := any(e.target)
	if _, ok := target.(*gurps.Weapon); !ok {
		if _, ok = target.(*gurps.EquipmentModifier); !ok {
			if _, ok = target.(*gurps.TraitModifier); !ok {
				e.nameablesButton = unison.NewSVGButton(svg.Naming)
				e.nameablesButton.Tooltip = newWrappedTooltip(i18n.Text("Set Substitutions"))
				e.nameablesButton.ClickCallback = func() {
					if tmp, m := e.prepareForSubstitutions(); len(m) > 0 {
						if !promptForNameables(promptOperation{}, []nameablesSection{{
							Title:       tmp.String(),
							Nameables:   m,
							Definitions: nameableDefinitions(tmp),
						}}) {
							return
						}
						tmp.ApplyNameableKeys(m)
						// Applying nameable keys only alters the replacements map, so copy just that back, which the
						// data of every kind of item that gets this button can do. CopyFrom would replace the entire
						// object graph with fresh sub-objects, orphaning the widgets already bound to the existing ones
						// (e.g. the modifiers table) and silently losing their later edits.
						if setter, ok2 := any(e.editorData).(nameable.Setter); ok2 {
							setter.SetNameableReplacements(tmp.NameableReplacements())
							e.Rebuild(false)
							e.showSubstitutions()
						}
					}
				}
				toolbar.AddChild(e.nameablesButton)
			}
		}
		toolbar.AddChild(e.newSourceButton())
	}
	// Every kind of item has a field that holds a script, if only its notes.
	toolbar.AddChild(newLineNumbersToggle())

	if initToolbar != nil {
		initToolbar(e, toolbar)
	}

	FinishToolbarLayout(toolbar)
	return toolbar
}

// fillContent fills the content panel using initContent, keeping both so that rebuildContent can do it again.
func (e *editor[N, D]) fillContent(content *unison.Panel, initContent func(*editor[N, D], *unison.Panel) func()) {
	e.content = content
	e.initContent = initContent
	e.modificationCallback = initContent(e, content)
}

// rebuildContent refills the content panel after the editor's data has been replaced wholesale, which leaves the old
// widgets bound to objects it no longer holds. Sections of rows are shown as they were, collapsed or not and with the
// same row open. The undo history is cleared, since its edits refer to those widgets and objects, and only once the new
// content has settled, since settling may record edits of its own, as the equipment editor does when it clamps the uses
// left to a lower maximum. Not for the weapon editor, whose initContent keeps state across calls.
func (e *editor[N, D]) rebuildContent() {
	sections := rowSections(e.content)
	views := make([]rowsView, len(sections))
	for i, one := range sections {
		views[i] = one.view()
	}
	e.content.RemoveAllChildren()
	e.meleeWeapons = nil
	e.rangedWeapons = nil
	e.modificationCallback = e.initContent(e, e.content)
	// Which sections there are depends on the target, which is the same, so they come in the same order.
	if sections = rowSections(e.content); len(sections) == len(views) {
		for i, one := range sections {
			one.setView(views[i])
		}
	}
	// Copying the data from another node leaves its modifiers and weapons pointed at that node.
	for _, child := range e.content.Children() {
		if list, ok := child.Self.(interface{ reattach() }); ok {
			list.reattach()
		}
	}
	e.Rebuild(false)
	e.content.ValidateScrollRoot()
	e.undoMgr.Clear()
}

// showSubstitutions makes the rows of the editor's prerequisites, defaults and features again, and those of the editors
// open on its weapons, its modifiers and their weapons (see showSubEditorSubstitutions), so that they show the
// substitutions set since they were made.
func (e *editor[N, D]) showSubstitutions() {
	for _, section := range rowSections(e.content) {
		section.rebuild("")
	}
	e.showSubEditorSubstitutions()
}

// showSubEditorSubstitutions makes the rows of the editors open on the editor's weapons, its modifiers and their
// weapons again, which take their substitutions, and a modifier's nameables what defines its codes, from it, so that
// they show what it holds now.
func (e *editor[N, D]) showSubEditorSubstitutions() {
	traverseGroupDeep(e, func(target GroupedCloser) bool {
		var content *unison.Panel
		switch other := target.(type) {
		case *editor[*gurps.Weapon, *gurps.Weapon]:
			content = other.content
		case *editor[*gurps.TraitModifier, *gurps.TraitModifierEditData]:
			content = other.content
		case *editor[*gurps.EquipmentModifier, *gurps.EquipmentModifierEditData]:
			content = other.content
		}
		if content != nil {
			for _, section := range rowSections(content) {
				section.rebuild("")
			}
		}
		return false
	})
}

// pendingNameables returns the source of the substitutions the editor holds, which Set Substitutions changes ahead of
// their being applied: the editor's data or, for a modifier edited from its item's editor, the substitutions that
// editor's data holds, as the modifier sees them through the links held for it. It returns nil if there is none.
func (e *editor[N, D]) pendingNameables() nameable.Accesser {
	if source, ok := any(e.editorData).(nameable.Accesser); ok {
		return source
	}
	// A bare item with just the substitutions and links, and a bare modifier with the edited one's ID, resolve them as
	// the edited modifier does those its item has applied.
	switch mod := any(e.target).(type) {
	case *gurps.TraitModifier:
		if item, ok := e.owner.(*editor[*gurps.Trait, *gurps.TraitEditData]); ok && item.target == mod.Target() {
			return nameablesFunc(func() map[string]string {
				view := &gurps.Trait{}
				view.Replacements = item.editorData.Replacements
				view.NameableLinks = item.editorData.NameableLinks
				m := &gurps.TraitModifier{}
				m.TID = mod.TID
				return m.SetTarget(view).NameableReplacements()
			})
		}
	case *gurps.EquipmentModifier:
		if item, ok := e.owner.(*editor[*gurps.Equipment, *gurps.EquipmentEditData]); ok && item.target == mod.Target() {
			return nameablesFunc(func() map[string]string {
				view := &gurps.Equipment{}
				view.Replacements = item.editorData.Replacements
				view.NameableLinks = item.editorData.NameableLinks
				m := &gurps.EquipmentModifier{}
				m.TID = mod.TID
				return m.SetTarget(view).NameableReplacements()
			})
		}
	}
	return nil
}

// nameablesFunc is a nameable.Accesser whose substitutions the function returns each time they are asked for.
type nameablesFunc func() map[string]string

// NameableReplacements implements nameable.Accesser.
func (f nameablesFunc) NameableReplacements() map[string]string {
	return f()
}

// rowSection is a section of an editor's content made of sentence rows, whose view rebuildContent keeps, and which
// Set Substitutions rebuilds.
type rowSection interface {
	view() rowsView
	setView(view rowsView)
	rebuild(focus string)
}

// rowSections returns the sections of the content made of sentence rows, in order.
func rowSections(content *unison.Panel) []rowSection {
	var sections []rowSection
	for _, child := range content.Children() {
		if section, ok := child.Self.(rowSection); ok {
			sections = append(sections, section)
		}
	}
	return sections
}

// editedClone returns a copy of the target with the editor's pending changes applied. It has no parent, so that nothing
// done to it can reach into the target's tree.
func (e *editor[N, D]) editedClone() N {
	var none N
	return e.editedUnder(none)
}

// editedInPlace returns a copy of the target with the editor's pending changes applied, under the target's parent, so
// that its scripts find what the target's would, such as self.parent. Unlike editedClone's, its parent leads into the
// target's tree, so it is for reading only, through readApart; the parent doesn't hold it.
func (e *editor[N, D]) editedInPlace() N {
	return e.editedUnder(e.target.Parent())
}

// readApart returns what read returns for a copy of an item holding an editor's pending changes, with the scripts it
// resolves kept apart (see gurps.ResolveApart). A script's result is keyed by the ID of the item it runs as and its
// text, not by what it reads. The copy keeps the item's ID, so its results must neither be taken from the item's nor
// take their place; a weapon's editor data, a copy with an ID of its own, keeps that ID as it is edited, so its results
// must not outlast the read.
func readApart[N gurps.Node[N], T any](edited N, read func(N) T) T {
	return gurps.ResolveApart(gurps.EntityFromNode(edited), func() T { return read(edited) })
}

// editedUnder returns a copy of the target, under the parent, with the editor's pending changes applied.
func (e *editor[N, D]) editedUnder(parent N) N {
	clone := cloneWithEdits(e.target, e.editorData, parent)
	if e.sourceCleared {
		clone.ClearSource()
	}
	return clone
}

// cloneWithEdits returns a copy of the target, under the parent, with the editor data applied.
func cloneWithEdits[N gurps.Node[N], D gurps.EditorData[N]](target N, data D, parent N) N {
	clone := target.Clone(target.GetSource().LibraryFile, target.DataOwner(), parent, gurps.Copy)
	data.ApplyTo(clone)
	return clone
}

// pageRefHighlight returns the text to look for on the page the editor's page reference opens: the highlight the
// editor holds or, while it holds none, the name as edited, resolved by the page reference cell of the target with
// the pending changes applied so that it matches what the table the target sits in opens with.
func (e *editor[N, D]) pageRefHighlight() string {
	return readApart(e.editedClone(), func(edited N) string {
		var data gurps.CellData
		edited.CellData(gurps.PageRefCellAlias, &data)
		return data.Secondary
	})
}

func (e *editor[N, D]) prepareForSubstitutions() (tmpNode N, m map[string]string) {
	tmpNode = e.editedClone()
	m = make(map[string]string)
	tmpNode.FillWithNameableKeys(m, nil)
	return tmpNode, m
}

func (e *editor[N, D]) Title() string {
	// An editor opened from another editor, such as for one of its modifiers, is named for its item, since the other
	// editor's title would only repeat where it is. The editor of a grant's item has its owner name the item instead;
	// see grantItemOwner.String.
	if _, nested := e.owner.(interface{ editor() editorDockable }); nested {
		return i18n.Text("%s Editor for %s", e.target.Kind(), e.target.String())
	}
	return i18n.Text("%s Editor for %s", e.target.Kind(), e.owner.String())
}

func (e *editor[N, D]) Owner() Rebuildable {
	return e.owner
}

// targetName names the item the editor edits.
func (e *editor[N, D]) targetName() string {
	return e.target.String()
}

// editTarget returns the item the editor edits, for a caller that doesn't know its kind.
func (e *editor[N, D]) editTarget() any {
	return e.target
}

func (e *editor[N, D]) Target() N {
	return e.target
}

var pruneIDFields = regexp.MustCompile(`\s*"id":\s*"[^"]+",?\s*`)

func (e *editor[N, D]) isModified() bool {
	if e.readOnly {
		return false
	}
	if e.sourceCleared {
		return true
	}
	return !sameEditorData(e.beforeData, e.editorData)
}

// sameEditorData returns true if the two copies of an editor's data hold the same values, the IDs within them aside.
// Copies that can't be encoded count as the same.
func sameEditorData[D any](d1, d2 D) bool {
	b1, err := gurps.MarshalWithoutCalc(d1)
	if err != nil {
		errs.Log(err)
		return true
	}
	var b2 []byte
	if b2, err = gurps.MarshalWithoutCalc(d2); err != nil {
		errs.Log(err)
		return true
	}
	none := []byte{}
	return bytes.Equal(pruneIDFields.ReplaceAll(b1, none), pruneIDFields.ReplaceAll(b2, none))
}

func (e *editor[N, D]) Modified() bool {
	modified := e.enableApplyAndCancel(e.isModified())
	if e.nameablesButton != nil {
		e.nameablesButton.SetEnabled(!e.readOnly && e.hasNameableKeys())
	}
	return modified
}

// hasNameableKeys reports whether the current editor data contains any nameable keys. It reuses a single scratch node
// to avoid cloning the target on every call, since Modified is invoked frequently during layout and redraw.
func (e *editor[N, D]) hasNameableKeys() bool {
	if xreflect.IsNil(e.nameablesScratch) {
		e.nameablesScratch = e.target.Clone(e.target.GetSource().LibraryFile, e.target.DataOwner(), nil, gurps.Copy)
		e.nameablesKeys = make(map[string]string)
	} else {
		clear(e.nameablesKeys)
	}
	e.editorData.ApplyTo(e.nameablesScratch)
	e.nameablesScratch.FillWithNameableKeys(e.nameablesKeys, nil)
	return len(e.nameablesKeys) > 0
}

func (e *editor[N, D]) MarkModified(_ unison.Paneler) {
	invalidateDisplayData()
	// Syncing refreshes the editor's live previews (extended value/weight, markdown, etc.), which resolve the often
	// incomplete script expressions the user is still typing, so don't log their resolution failures.
	gurps.SuppressScriptResolveErrorLogging(func() {
		UpdateTitleForDockable(e)
		DeepSync(e)
		if e.modificationCallback != nil {
			e.modificationCallback()
		}
	})
	if e.readOnly {
		e.makeReadOnly()
	}
	// The editor's tables show row state -- a modifier's enabled checkmark, a weapon's Hide checkmark -- that DeepSync
	// misses, since neither unison.Table nor the panels wrapping the editor's tables is a Syncer. A cell click flips
	// its own drawable, but toggling by command, undo or redo would otherwise leave a stale checkmark. The display
	// epoch moved on above, so Node.ColumnCell re-derives the cell data on the next draw, and a redraw is enough.
	e.MarkForRedraw()
}

func (e *editor[N, D]) Rebuild(_ bool) {
	invalidateDisplayData()
	if entity := gurps.EntityFromNode(e.target); entity != nil {
		entity.DiscardCaches()
	} else {
		gurps.DiscardGlobalResolveCache()
	}
	// An item edited in its own editor may now need a taller or shorter row.
	for _, child := range e.content.Children() {
		if list, ok := child.Self.(interface{ syncRows() }); ok {
			list.syncRows()
		}
	}
	e.MarkModified(nil)
	e.MarkForLayoutRecursively()
}

// SheetChanged implements SheetSourceUser. What the content shows of the target with the pending changes applied, such
// as whether its scripts fail, is resolved against the sheet the target is on, so a change to that sheet brings it up
// to date, without logging the failures of a script still being typed. Unlike MarkModified, it leaves out the
// modification callback, which may change the editor's data, as the equipment editor's does when it clamps the uses
// left to a lower maximum.
func (e *editor[N, D]) SheetChanged(sheet *Sheet) {
	if entity := gurps.EntityFromNode(e.target); entity == nil || entity != sheet.Entity() {
		return
	}
	gurps.SuppressScriptResolveErrorLogging(func() {
		DeepSync(e.content)
		for _, child := range e.content.Children() {
			if follower, ok := child.Self.(sheetFollower); ok {
				follower.sheetChanged()
			}
		}
		if e.sheetChangedCallback != nil {
			e.sheetChangedCallback()
		}
	})
	if e.readOnly {
		e.makeReadOnly()
	}
	e.MarkForRedraw()
}

// sheetFollower is a section of an editor's content that checks what it shows against the sheet the editor's target
// is on, but whose Sync checks it again only once what the section edits has changed, so SheetChanged tells it when
// the sheet has.
type sheetFollower interface {
	// sheetChanged tells the section that the sheet has changed.
	sheetChanged()
}

func (e *editor[N, D]) AttemptClose() bool {
	if !CloseGroup(e) || !e.confirmClose(e.isModified, e.apply) {
		return false
	}
	if p := e.returnToPrevious(); p != nil {
		if table, ok := p.Self.(*unison.Table[*Node[N]]); ok {
			revealRowForData(table, e.target)
		}
	}
	return AttemptCloseForDockable(e)
}

// revealRowForData scrolls the table's row holding data into view, but only if the table currently displays such a row
// and it is not already visible.
func revealRowForData[T gurps.Node[T]](table *unison.Table[*Node[T]], data T) {
	if index := rowIndexForData(table, data); index != -1 {
		table.ScrollRowIntoView(index)
	}
}

// rowIndexForData returns the index of the displayed row holding data, or -1 if the table does not currently display
// one.
func rowIndexForData[T gurps.Node[T]](table *unison.Table[*Node[T]], data T) int {
	id := data.ID()
	for i := table.LastRowIndex(); i >= 0; i-- {
		if row := table.RowFromIndex(i); row != nil && row.ID() == id {
			return i
		}
	}
	return -1
}

func (e *editor[N, D]) apply() {
	e.Window().FocusNext() // Move the focus to flush any pending edits
	e.applyEdits()
}

// applyEdits commits the editor's data to its target and records the change as an undoable edit.
func (e *editor[N, D]) applyEdits() {
	if e.preApplyCallback != nil {
		e.preApplyCallback(e.editorData)
	}
	owner := e.owner
	target := e.target
	// The source isn't part of the editor's data, so the undo edit has to carry it itself should applying the edit
	// have cleared it, whether by a pending "Clear Source" or by clearSourceOfTemplatePicker.
	sourceBefore := target.GetSource()
	// Nor are the other modifiers in the target's tree, which the choice rules may change along with it.
	optionsBefore := modifierEnabledStates([]N{target})
	wasEnabled := target.Enabled()
	changesEnabled := false
	if _, ok := gurps.ModifierChoiceFor(target); ok {
		changesEnabled = e.changesEnabled()
	}
	pickerBefore := modifierChoicePicker(target)
	wasChoice := gurps.IsModifierChoice(target)
	// Nor are the rows the target's grants put on the sheet, which go with the grants should the edit take them away,
	// so the lists they can be in are part of the edit; see grantRowListsOf.
	var listsBefore, listsAfter []tableRestorer
	if carriesGrants([]N{target}) {
		listsBefore = grantRowListsOf(owner, "")
	}
	e.editorData.ApplyTo(target)
	if e.sourceCleared {
		target.ClearSource()
	}
	pickerAfter := modifierChoicePicker(target)
	applyModifierChoiceRulesAfterEdit(target, wasEnabled, changesEnabled, wasChoice, pickerAfter != pickerBefore,
		e.syncedChoice != nil && *e.syncedChoice == pickerAfter)
	clearSourceOfTemplatePicker(target)
	sourceAfter := target.GetSource()
	optionsAfter := modifierEnabledStates([]N{target})
	if len(listsBefore) != 0 {
		listsAfter = grantRowListsOf(owner, "")
	}
	if mgr := unison.UndoManagerFor(owner); mgr != nil {
		mgr.Add(&unison.UndoEdit[D]{
			ID:       unison.NextUndoID(),
			EditName: i18n.Text("%s Changes", target.Kind()),
			UndoFunc: func(edit *unison.UndoEdit[D]) {
				restoreGrantRowLists(listsBefore)
				edit.BeforeData.ApplyTo(target)
				restoreSource(target, sourceBefore, sourceAfter)
				restoreModifierEnabledStates(optionsBefore)
				rebuildAsModified(owner, true)
			},
			RedoFunc: func(edit *unison.UndoEdit[D]) {
				restoreGrantRowLists(listsAfter)
				edit.AfterData.ApplyTo(target)
				restoreSource(target, sourceAfter, sourceBefore)
				restoreModifierEnabledStates(optionsAfter)
				rebuildAsModified(owner, true)
			},
			BeforeData: e.beforeData,
			AfterData:  e.editorData,
		})
	}
	rebuildAsModified(owner, true)
}

// changesEnabled returns true if the editor's data turns the target on or off.
func (e *editor[N, D]) changesEnabled() bool {
	scratch := e.target.Clone(gurps.LibraryFile{}, e.target.DataOwner(), e.target.Parent(), gurps.Copy)
	e.beforeData.ApplyTo(scratch)
	before := scratch.Enabled()
	e.editorData.ApplyTo(scratch)
	return scratch.Enabled() != before
}

// modifierChoicePicker returns the picker of a modifier container, the zero value for a group or anything else.
func modifierChoicePicker[N gurps.Node[N]](node N) gurps.TemplatePicker {
	if provider, ok := any(node).(gurps.ModifierChoiceProvider); ok && !xreflect.IsNil(node) && node.Container() {
		return provider.ModifierChoiceData().Choice
	}
	return gurps.TemplatePicker{}
}

// applyModifierChoiceRulesAfterEdit applies the choice rules after an editor's data has been applied to the target. An
// option keeps its current state unless the editor changed it, since another may have been picked since the editor
// opened; a container, which wasChoice says was a choice before the edit, is settled only when the editor changed what
// it asks for. When what it now asks for is what a pending sync with its source changed it to (choiceSynced), no pick
// is made for it, as when synced from its list; otherwise a choice the user made mandatory is given one.
func applyModifierChoiceRulesAfterEdit[N gurps.Node[N]](target N, wasEnabled, changesEnabled, wasChoice, choiceChanged, choiceSynced bool) {
	if wasChoice || gurps.IsModifierChoice(target) {
		switch {
		case !choiceChanged:
		case choiceSynced:
			gurps.SettleModifierChoicesAround(target)
		default:
			gurps.EnsureModifierChoiceRules(target)
		}
		return
	}
	if _, ok := gurps.ModifierChoiceFor(target); !ok {
		return
	}
	on := target.Enabled()
	gurps.SetModifierEnabled(target, wasEnabled)
	if changesEnabled {
		targets, enabled := gurps.ModifierEnabledChanges([]N{target}, func(N) bool { return on })
		for _, one := range targets {
			gurps.SetModifierEnabled(one, enabled[one])
		}
	}
}

// restoreSource sets the target's source to want when applying an edit changed it from other, leaving it alone
// otherwise, so that undoing or redoing an edit that didn't touch the source can't disturb it.
func restoreSource[N gurps.Node[N]](target N, want, other gurps.Source) {
	if want == other {
		return
	}
	if setter, ok := any(target).(interface{ SetSource(src gurps.Source) }); ok {
		setter.SetSource(want)
	}
}

// newEditorData returns new editor data holding a copy of the target's data.
func newEditorData[N gurps.Node[N], D gurps.EditorData[N]](target N) D {
	var data D
	reflect.ValueOf(&data).Elem().Set(reflect.New(reflect.TypeFor[D]().Elem()))
	data.CopyFrom(target)
	return data
}

// clearSourceOfTemplatePicker clears the source of a container that carries template picker data. Only a template may
// hold picker data and a template is never a source, so the source such a container points at can't have it, and
// syncing with that source would quietly take the choices away.
func clearSourceOfTemplatePicker[N gurps.Node[N]](target N) {
	if !xreflect.IsNil(target) && gurps.IsTemplateChoiceContainer(target) {
		target.ClearSource()
	}
}
