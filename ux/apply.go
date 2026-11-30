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

	"github.com/richardwilkes/gcs/v5/model/gurps"
	"github.com/richardwilkes/gcs/v5/model/gurps/enums/promptstep"
	"github.com/richardwilkes/toolbox/v2/errs"
	"github.com/richardwilkes/toolbox/v2/i18n"
	"github.com/richardwilkes/toolbox/v2/tid"
	"github.com/richardwilkes/toolbox/v2/xreflect"
	"github.com/richardwilkes/unison"
)

// transferKind classifies a document by what may arrive in it. Rows landing on a sheet are applied to it, settling
// every choice they carry; rows landing on a template are kept as authored; anything else is treated as a library.
type transferKind uint8

const (
	transferLibrary transferKind = iota
	transferSheet
	transferTemplate
)

// transferKindOf returns the kind of document the panel belongs to. Character sheets and loot sheets are both sheets.
func transferKindOf(panel unison.Paneler) transferKind {
	if xreflect.IsNil(panel) {
		return transferLibrary
	}
	switch transferOwnerOf(panel).(type) {
	case *Sheet, *LootSheet:
		return transferSheet
	case *Template:
		return transferTemplate
	default:
		return transferLibrary
	}
}

// transferOwnerOf returns the document the panel belongs to: the dockable holding it, or, for a list the page layout
// leaves off the page, which is never attached to it, the table's owner. The result is untyped nil when there is
// neither.
func transferOwnerOf(panel unison.Paneler) any {
	var owner any = unison.AncestorOrSelf[unison.Dockable](panel)
	if xreflect.IsNil(owner) {
		owner = panel.AsPanel().ClientData()[TableOwnerClientKey]
	}
	return owner
}

// applyOptions selects the steps of applyTransfer that rows arriving in a document go through.
type applyOptions struct {
	// normalizeChoices strips the template choice containers among the rows of everything a choice container doesn't
	// use (see gurps.NormalizeTemplateChoiceContainers), as a template does to the rows it loads.
	normalizeChoices bool
	// resolvePickers asks the user to settle the template choices the rows carry, which the destination can't hold.
	resolvePickers bool
	// askAncestry offers to disable the character's existing ancestry when the rows bring one of their own.
	askAncestry bool
	// promptForChoices asks the user to settle the rows' modifiers and nameables.
	promptForChoices bool
	// randomize offers to reapply the profile randomization when the rows bring an ancestry.
	randomize bool
	// suppressRandomizePrompt randomizes without asking first.
	suppressRandomizePrompt bool
	// clearPreconfigured clears the Preconfigured flag, which means nothing on a sheet.
	clearPreconfigured bool
	// clearTemplateOnly removes what only a template holds: the template choices the rows still carry, once the user
	// agrees to it, and the flags to pick a group in one separately.
	clearTemplateOnly bool
	// clearSheetOnly removes what only a character sheet holds: the study recorded against the rows and the user
	// descriptions of the traits among them.
	clearSheetOnly bool
	// merge folds the points of rows that duplicate a row already present into that row.
	merge bool
}

// applyOptionsFor returns the steps that rows moving from the source's document into the destination's go through. Rows
// arriving on a sheet from anywhere but another sheet are fully applied; from another sheet they are a plain copy, save
// for settling any template choices a sheet can't hold, the ancestry question and the offer to randomize. Rows arriving
// on a template are kept as authored, save that their choice containers are normalized, their study and user
// descriptions are removed and those from a library have their modifiers and nameables prompted for. They are never
// merged into a row already there: points only combine once the template is applied to a sheet. Rows arriving in a
// library are kept as they are, Preconfigured flag included, save for their study and user descriptions and for the
// template choices and the flags to pick groups in them separately, which only a template can hold.
func applyOptionsFor(source, destination unison.Paneler) applyOptions {
	from := transferKindOf(source)
	switch transferKindOf(destination) {
	case transferSheet:
		if from == transferSheet {
			return applyOptions{
				resolvePickers:     true,
				askAncestry:        true,
				randomize:          true,
				clearPreconfigured: true,
				clearTemplateOnly:  true,
				merge:              true,
			}
		}
		return applyOptions{
			resolvePickers:     true,
			askAncestry:        true,
			promptForChoices:   true,
			randomize:          true,
			clearPreconfigured: true,
			clearTemplateOnly:  true,
			merge:              true,
		}
	case transferTemplate:
		return applyOptions{normalizeChoices: true, promptForChoices: from == transferLibrary, clearSheetOnly: true}
	default:
		return applyOptions{clearTemplateOnly: true, clearSheetOnly: true}
	}
}

// applyPart holds the rows of one type being applied to a document, along with the table they are going into and where
// in it they are to be placed.
type applyPart[T gurps.Node[T]] struct {
	table *unison.Table[*Node[T]]
	rows  []T
	// parent is the container the rows go into; the zero value places them at the top level.
	parent T
	// index is the position among the parent's children the rows go to; -1 places them after the last of them.
	index int
	// placed holds the rows that were placed, which leaves out any that were merged into a row already present.
	placed []T
	// opened is set when place opened the parent, which is not part of the undo data (see setParentOpen).
	opened bool
	// asked holds the rows whose modifiers were answered from the template picker or at random, so are asked about again
	// only for a mandatory choice they have left unmade (see modifiersToAskAbout).
	asked map[T]bool
	// groups holds the organizing groups kept with what was picked from them, inner ones first.
	groups []T
	// pickers holds what has been answered of the template choices among the rows while they are put to the user (see
	// processPickers).
	pickers *pickerSession[T]
	// modifierAnswers and nameableAnswers hold what is kept of the prompts for the rows' modifiers and nameable keys
	// while they are put to the user (see promptForModifierTargets and processNameables).
	modifierAnswers modifierAnswers[T]
	nameableAnswers nameableAnswers[T]
}

// applyPartOps is what applyTransfer needs of each part, whatever its row type.
type applyPartOps interface {
	normalizeChoices()
	startPickers(op promptOperation, promptChoices bool, random *randomPicks)
	askPickers() bool
	finishPickers() (undo func())
	pickerContainers() []string
	clearTemplateOnly()
	clearSheetOnly()
	answerModifiersRandomly(random *randomPicks, run *promptRun) int
	modifierTargetCount() int
	promptForModifiers(op promptOperation, count *modifierPromptCount, random *randomPicks) bool
	promptForNameables(op promptOperation) bool
	place(merge bool)
	setParentOpen(open bool)
	clearPreconfigured()
	undoData() tableRestorer
	refKey() string
	changed() (unison.Paneler, Rebuildable)
}

// applyParts holds everything being applied to a document: the rows of each type, and the body type a template may
// bring along with them.
type applyParts struct {
	// random makes the picks the user asks to have made at random, for every part.
	random randomPicks
	// modifierCount numbers the modifier prompts while they are put to the user (see promptForModifiers).
	modifierCount *modifierPromptCount
	bodyType      *gurps.Body
	traits        applyPart[*gurps.Trait]
	skills        applyPart[*gurps.Skill]
	spells        applyPart[*gurps.Spell]
	equipment     applyPart[*gurps.Equipment]
	notes         applyPart[*gurps.Note]
}

// newApplyParts returns parts holding just the one given part.
func newApplyParts[T gurps.Node[T]](part applyPart[T]) *applyParts {
	var parts applyParts
	switch p := any(part).(type) {
	case applyPart[*gurps.Trait]:
		parts.traits = p
	case applyPart[*gurps.Skill]:
		parts.skills = p
	case applyPart[*gurps.Spell]:
		parts.spells = p
	case applyPart[*gurps.Equipment]:
		parts.equipment = p
	case applyPart[*gurps.Note]:
		parts.notes = p
	}
	return &parts
}

// all calls fn for each part in turn, stopping at the first to return false, in which case false is returned.
func (a *applyParts) all(fn func(part applyPartOps) bool) bool {
	for _, part := range []applyPartOps{&a.traits, &a.skills, &a.spells, &a.equipment, &a.notes} {
		if !fn(part) {
			return false
		}
	}
	return true
}

// each calls fn for each part in turn.
func (a *applyParts) each(fn func(part applyPartOps)) {
	a.all(func(part applyPartOps) bool {
		fn(part)
		return true
	})
}

// promptForModifiers puts up the modifier prompts for the rows of every part, numbering them across all of the parts
// rather than starting over with each, since the user sees them as one run. They are counted when they start, which
// they do again only once the operation's run has gone back before them (see promptRun). Once the remaining picks are
// to be made at random, whether from the start or from one of these prompts, the prompts still to come that ask for
// one are answered at once, so that they aren't counted. Returns false if a prompt was canceled or closed with Back.
func (a *applyParts) promptForModifiers(op promptOperation) bool {
	if a.modifierCount == nil {
		count := &modifierPromptCount{answerRest: func() int {
			answered := 0
			a.each(func(part applyPartOps) { answered += part.answerModifiersRandomly(&a.random, op.run) })
			return answered
		}}
		a.each(func(part applyPartOps) { count.total += part.modifierTargetCount() })
		a.modifierCount = count
		op.run.undoWithLast(func() { a.modifierCount = nil })
		if a.random.rest {
			count.randomRest()
		}
	}
	return a.all(func(part applyPartOps) bool { return part.promptForModifiers(op, a.modifierCount, &a.random) })
}

// startPickers readies the template choices of every part to be put to the user (see processPickers), unless they
// already are.
func (a *applyParts) startPickers(op promptOperation, promptChoices bool) {
	a.each(func(part applyPartOps) { part.startPickers(op, promptChoices, &a.random) })
}

// goInto returns true if one of the parts goes into the table with the reference key.
func (a *applyParts) goInto(refKey string) bool {
	return !a.all(func(part applyPartOps) bool { return part.refKey() != refKey })
}

// pickerContainers returns the names of the containers among the parts' rows that carry template picker data.
func (a *applyParts) pickerContainers() []string {
	var names []string
	a.each(func(part applyPartOps) { names = append(names, part.pickerContainers()...) })
	return names
}

func (p *applyPart[T]) normalizeChoices() {
	gurps.NormalizeTemplateChoiceContainers(p.rows...)
}

// startPickers, askPickers and finishPickers put the template choices among the rows to the user (see processPickers):
// startPickers before any is asked about, askPickers whenever the run comes to them, and finishPickers once every
// part's are answered, replacing them with what was picked and returning what puts them back, so that the dialogs find
// their options in place again.
func (p *applyPart[T]) startPickers(op promptOperation, promptChoices bool, random *randomPicks) {
	if p.pickers == nil {
		p.pickers = newPickerSession(op, p.rows, promptChoices)
		p.pickers.random = random
	}
}

func (p *applyPart[T]) askPickers() bool {
	return p.pickers.askRows(p.rows)
}

func (p *applyPart[T]) finishPickers() (undo func()) {
	type place struct {
		row, parent T
		children    []T
	}
	var places []place
	gurps.Traverse(func(row T) bool {
		places = append(places, place{row: row, parent: row.Parent(), children: row.NodeChildren()})
		return false
	}, false, false, p.rows...)
	rows, sessionGroups := p.rows, p.pickers.groups
	p.rows = p.pickers.processRows(p.rows)
	// A copy, since the modifier prompts add to it.
	p.asked = maps.Clone(p.pickers.modsAnswered)
	p.groups = p.pickers.groups
	return func() {
		for _, one := range places {
			one.row.SetParent(one.parent)
			if one.row.Container() {
				one.row.SetChildren(one.children)
			}
		}
		// The asked rows and groups are left alone, as nothing reads them before finishPickers sets them again.
		p.rows, p.pickers.groups = rows, sessionGroups
	}
}

func (p *applyPart[T]) pickerContainers() []string {
	var names []string
	gurps.Traverse(func(row T) bool {
		if gurps.IsTemplateChoiceContainer(row) {
			names = append(names, row.String())
		}
		return false
	}, false, false, p.rows...)
	return names
}

func (p *applyPart[T]) clearTemplateOnly() {
	gurps.ClearTemplatePickerData(p.rows...)
}

func (p *applyPart[T]) clearSheetOnly() {
	gurps.ClearStudy(p.rows...)
	gurps.ClearUserDesc(p.rows...)
}

// answerModifiersRandomly answers, in its place, each modifier prompt for the rows that asks for a pick (see the
// function of the same name), which leaves it out of those still to be put up, and records what takes each answer back
// with the run (see promptRun.undoWithLast). Returns how many it answered.
func (p *applyPart[T]) answerModifiersRandomly(random *randomPicks, run *promptRun) int {
	requirePicks := p.requirePicks()
	answered := 0
	for _, target := range modifierTargets(p.rows, requirePicks, p.asked) {
		before := modifierStates(target)
		if answerModifiersRandomly(target, requirePicks, p.asked[target], random.intn) {
			if p.asked == nil {
				p.asked = make(map[T]bool)
			}
			wasAsked := saveEntry(p.asked, target)
			p.asked[target] = true
			run.undoWithLast(func() {
				setModifierStates(before)
				wasAsked.putBack(func(v bool) { p.asked[target] = v }, func() { delete(p.asked, target) })
			})
			answered++
		}
	}
	return answered
}

func (p *applyPart[T]) modifierTargetCount() int {
	return len(modifierTargets(p.rows, p.requirePicks(), p.asked))
}

// requirePicks reports whether the rows are headed for a sheet (see modifierPromptInfo.requirePicks).
func (p *applyPart[T]) requirePicks() bool {
	return transferKindOf(p.table) == transferSheet
}

// promptForModifiers and promptForNameables put up the prompts for the rows' modifiers and nameable keys, as part of
// the operation's run, the former passing over those already answered (see promptForModifierTargets and
// processNameables). Neither rebuilds or reports anything: the rows aren't in a table yet, and applyTransfer does both
// once the answers are in. promptForModifiers numbers its prompts as count says.
func (p *applyPart[T]) promptForModifiers(op promptOperation, count *modifierPromptCount, random *randomPicks) bool {
	requirePicks := p.requirePicks()
	if p.asked == nil {
		// The prompts read it as answerModifiersRandomly fills it in while they are up.
		p.asked = make(map[T]bool)
	}
	targets := modifierTargets(p.rows, requirePicks, p.asked)
	return promptForModifierTargets(op, targets, count, requirePicks, p.asked, random, &p.modifierAnswers)
}

func (p *applyPart[T]) promptForNameables(op promptOperation) bool {
	return processNameables(op, p.rows, &p.nameableAnswers)
}

// place puts the rows into their table and leaves them selected. With merge, the points of any row that duplicates one
// already present are first folded into that row instead (see mergePoints), and the row is left out, as is a group kept
// for what was picked from it once all of that merged away.
func (p *applyPart[T]) place(merge bool) {
	if p.table == nil || len(p.rows) == 0 {
		return
	}
	provider, ok := p.table.ClientData()[TableProviderClientKey].(TableProvider[T])
	if !ok {
		return
	}
	selMap := make(map[tid.TID]bool)
	p.placed = p.rows
	if merge {
		// The rows aren't among their parent's children yet, so they are merged as top-level rows: mergePoints takes a
		// merged row out of its parent's children when it has one, which would leave a row not yet placed there in the
		// list to be placed, its points counted twice. The parent is set again when the rows are placed below.
		var noParent T
		SetParents(p.rows, noParent)
		p.placed = mergeIncoming(p.table, p.rows, selMap)
		for _, group := range p.groups {
			if !group.HasChildren() {
				p.placed = removeRow(p.placed, group)
			}
		}
	}
	var siblings []T
	if xreflect.IsNil(p.parent) {
		siblings = provider.RootData()
	} else {
		siblings = p.parent.NodeChildren()
	}
	index := p.index
	if index < 0 || index > len(siblings) {
		index = len(siblings)
	}
	SetParents(p.placed, p.parent)
	siblings = slices.Insert(slices.Clone(siblings), index, p.placed...)
	if xreflect.IsNil(p.parent) {
		provider.SetRootData(siblings)
	} else {
		p.parent.SetChildren(siblings)
		// Opened so that the rows show, since only rows that are showing can be selected, and the provider's own
		// processing below works from the selection.
		if !p.parent.IsOpen() {
			setContainerOpen(p.table, p.parent, true)
			p.opened = true
		}
	}
	p.table.SyncToModel()
	for _, one := range p.placed {
		selMap[one.ID()] = true
	}
	p.table.SetSelectionMap(selMap)
	provider.ProcessDropData(nil, p.table)
	p.table.ScrollRowCellIntoView(p.table.LastSelectedRowIndex(), 0)
	p.table.ScrollRowCellIntoView(p.table.FirstSelectedRowIndex(), 0)
}

// setParentOpen opens or closes the parent, if place opened it, ahead of a redo or an undo of the edit, as the move
// commands do for the containers they open.
func (p *applyPart[T]) setParentOpen(open bool) {
	if p.opened {
		setContainersOpen(p.table, []T{p.parent}, open)
	}
}

func (p *applyPart[T]) clearPreconfigured() {
	gurps.ClearPreconfigured(p.placed...)
}

func (p *applyPart[T]) undoData() tableRestorer {
	if p.table != nil {
		if data := NewTableUndoEditData(p.table); data != nil {
			return data
		}
	}
	return nil
}

// refKey returns the reference key of the table the rows go into, or "" when there is none.
func (p *applyPart[T]) refKey() string {
	if p.table == nil {
		return ""
	}
	return p.table.RefKey
}

// changed returns the table the rows went into, along with its owner, if any, for reporting the change (see
// restoredTables). A row that merged into one already present changed that row, so the table is returned even when no
// row was placed; nothing is returned only when there were no rows at all.
func (p *applyPart[T]) changed() (unison.Paneler, Rebuildable) {
	if p.table == nil || len(p.rows) == 0 {
		return nil, nil
	}
	if owner, ok := p.table.ClientData()[TableOwnerClientKey].(Rebuildable); ok {
		return p.table, owner
	}
	return p.table, nil
}

// applyTransfer applies the parts to the destination -- a sheet having a template applied to it, or the table rows are
// being copied or dropped into -- going through the steps opts selects. It works in two phases. First, every question
// is put to the user against the incoming rows alone, before they have been added to anything: the template choices,
// the modifiers, the nameables, among which Back returns to the one before (see promptForTransfer), then the ancestry
// question and the randomization. Canceling any of them discards the rows, leaving the destination exactly as it was,
// and returns false. Only once every answer is in is the destination changed, all at once, and the change is recorded
// as a single undo edit with the given name. The operation describes the transfer, such as "Copying Broadsword to Sir
// Bob", and each question shows it (see newOperationLabel), since the questions are otherwise asked with nothing around
// them to say what they are part of.
func applyTransfer(destination unison.Paneler, parts *applyParts, opts applyOptions, op promptOperation, editName string) bool {
	if !promptForTransfer(parts, opts, op) {
		return false
	}
	// The ancestries arriving are only known once the template choices have been settled, since an ancestry may be one
	// of the options of a choice and not be chosen. They are named by their containers rather than by the ancestries
	// the containers link to, since many containers may link to the same ancestry, each with details of its own, and
	// the names are only final once the nameables have been settled.
	owner := transferOwnerOf(destination)
	sheet, isSheet := owner.(*Sheet)
	var entity *gurps.Entity
	var incomingAncestries []*gurps.Trait
	if isSheet {
		entity = sheet.Entity()
		incomingAncestries = gurps.ActiveAncestryTraits(parts.traits.rows)
	}
	disableExistingAncestries := false
	if opts.askAncestry && len(incomingAncestries) != 0 {
		if existing := gurps.ActiveAncestryTraits(entity.Traits); len(existing) != 0 {
			disableExistingAncestries = askToDisableExistingAncestry(op, ancestryNames(incomingAncestries),
				ancestryNames(existing))
		}
	}
	randomize := opts.randomize && len(incomingAncestries) != 0 && gurps.GlobalSettings().General.AutoFillProfile &&
		(opts.suppressRandomizePrompt || askToRandomizeAgain(op))

	// Every answer is in, so the destination is changed from this point on. The undo manager is found first, since the
	// rebuild that reports the change can replace the table it would otherwise be found through. A list off the page
	// has nothing to find it through, so its owner's is used.
	mgr := unison.UndoManagerFor(destination)
	if mgr == nil {
		if provider, ok := owner.(unison.UndoManagerProvider); ok {
			mgr = provider.UndoManager()
		}
	}
	// Disabling the existing ancestries takes away the grants of the traits within them, and with them the rows those
	// put in the sheet's lists, so the lists no part goes into are part of the edit as well; see grantRowListsOf.
	grantRows := disableExistingAncestries && carriesGrants(gurps.ActiveAncestryTraits(entity.Traits))
	before := newApplyUndoEditData(sheet, parts, grantRows)
	if opts.clearTemplateOnly {
		parts.each(applyPartOps.clearTemplateOnly)
	}
	if opts.clearSheetOnly {
		parts.each(applyPartOps.clearSheetOnly)
	}
	if entity != nil && parts.bodyType != nil {
		entity.SheetSettings.BodyType = parts.bodyType.Clone(entity, nil)
	}
	if disableExistingAncestries {
		for _, one := range gurps.ActiveAncestryTraits(entity.Traits) {
			one.SetDisabled(true)
		}
	}
	// The change is reported once for the whole of it, after every table has been changed (see restoredTables). A sheet
	// is always rebuilt, since its body type may have changed even when no rows were placed.
	var changed restoredTables
	if isSheet {
		changed.add(nil, sheet)
	}
	parts.each(func(part applyPartOps) {
		part.place(opts.merge)
		if opts.clearPreconfigured {
			part.clearPreconfigured()
		}
		changed.add(part.changed())
	})
	if randomize {
		// The randomizers work from the character as it now is -- the ancestry's scripts derive height and weight from
		// ST, which the rows just placed may have raised -- so the entity is brought up to date with them first rather
		// than being left for the rebuild below.
		entity.Recalculate()
		entity.Profile.ApplyRandomizers(entity)
		updateRandomizedProfileFieldsWithoutUndo(sheet)
	}
	changed.report()
	if mgr != nil {
		mgr.Add(&unison.UndoEdit[*applyUndoEditData]{
			ID:       unison.NextUndoID(),
			EditName: editName,
			UndoFunc: func(e *unison.UndoEdit[*applyUndoEditData]) {
				parts.each(func(part applyPartOps) { part.setParentOpen(false) })
				e.BeforeData.Apply()
			},
			RedoFunc: func(e *unison.UndoEdit[*applyUndoEditData]) {
				parts.each(func(part applyPartOps) { part.setParentOpen(true) })
				e.AfterData.Apply()
			},
			AbsorbFunc: func(_ *unison.UndoEdit[*applyUndoEditData], _ unison.Undoable) bool { return false },
			BeforeData: before,
			AfterData:  newApplyUndoEditData(sheet, parts, grantRows),
		})
	}
	return true
}

// promptForTransfer puts the questions about the incoming rows alone to the user, as opts selects: the template
// choices, the removal of template-only data, the modifiers and the nameables. They are put as one run (see promptRun),
// in which Back in a template choice, modifier or substitutions prompt returns to the one answered before it, whichever
// of those it was; the removal question offers no Back and is never returned to. It returns false if any of them is
// canceled. The rows must be clones, since the answers change them even when a later question is canceled.
func promptForTransfer(parts *applyParts, opts applyOptions, op promptOperation) bool {
	// Normalizing comes first so that no prompt asks about modifiers or nameables a choice container is about to lose.
	if opts.normalizeChoices {
		parts.each(applyPartOps.normalizeChoices)
	}
	run := &promptRun{}
	op.run = run
	var stages []func() bool
	if opts.resolvePickers {
		stages = append(stages, func() bool { return promptForPickers(op, parts, opts.promptForChoices) })
	}
	if opts.clearTemplateOnly {
		stages = append(stages, func() bool {
			pickerContainers := parts.pickerContainers()
			return len(pickerContainers) == 0 || confirmTemplatePickerDataRemoval(op, pickerContainers)
		})
	}
	if opts.promptForChoices {
		stages = append(stages, func() bool { return parts.promptForModifiers(op) })
		parts.each(func(part applyPartOps) {
			stages = append(stages, func() bool { return part.promptForNameables(op) })
		})
	}
	return run.ask(stages...)
}

// backResponse is the response code of a prompt's Back button, which follows those of its random buttons.
const backResponse = autoPickAllResponse + 1

// promptRun puts the prompts of one transfer to the user, stage by stage (see promptForTransfer), keeping those
// answered so far so that Back can return to each in turn, the last first. A prompt closed with Back tells the run so
// (see goBack) and reports itself as not answered, as a canceled one does, which its stage passes on.
type promptRun struct {
	// steps holds the prompts answered so far, in order.
	steps []promptStep
	// stage is the index of the stage being asked.
	stage int
	// back is set when a prompt is closed with Back, until the run returns to the prompt before it.
	back bool
}

// promptStep is a prompt of the run that was answered.
type promptStep struct {
	// undo holds what takes back the answer, then what takes back each thing done since without a prompt, such as picks
	// made at random (see undoWithLast). They are run last first.
	undo  []func()
	stage int
}

// ask calls each of the stages in turn, each putting its prompts to the user and returning false if one wasn't
// answered. When that was because of Back, it takes back the last prompt answered and asks again from its stage, which
// passes over the prompts answered before it and so puts that one up again. Returns false if a prompt was canceled.
func (r *promptRun) ask(stages ...func() bool) bool {
	for r.stage = 0; r.stage < len(stages); {
		if stages[r.stage]() {
			r.stage++
			continue
		}
		if !r.back {
			return false
		}
		r.back = false
		if last := len(r.steps) - 1; last >= 0 {
			step := r.steps[last]
			r.steps = r.steps[:last]
			for _, undo := range slices.Backward(step.undo) {
				undo()
			}
			r.stage = step.stage
		}
	}
	return true
}

// answered records a prompt of the stage being asked as answered, with what takes the answer back. A nil run records
// nothing.
func (r *promptRun) answered(undo func()) {
	if r != nil {
		r.steps = append(r.steps, promptStep{undo: []func(){undo}, stage: r.stage})
	}
}

// undoWithLast records what takes back something done without a prompt, such as picks made at random, which Back to the
// last prompt answered takes back along with its answer. What was done before any was answered stays, as there is no
// prompt before it for Back to return to.
func (r *promptRun) undoWithLast(undo func()) {
	if r == nil {
		return
	}
	if last := len(r.steps) - 1; last >= 0 {
		r.steps[last].undo = append(r.steps[last].undo, undo)
	}
}

// canGoBack returns true if a prompt was answered for Back to return to. A nil run has none.
func (r *promptRun) canGoBack() bool {
	return r != nil && len(r.steps) != 0
}

// goBack records that the prompt being shown was closed with Back.
func (r *promptRun) goBack() {
	if r != nil {
		r.back = true
	}
}

// wentBack returns true if the prompt last closed was closed with Back.
func (r *promptRun) wentBack() bool {
	return r != nil && r.back
}

// ancestryNames returns the names of the ancestry containers, with their nameables replaced.
func ancestryNames(ancestries []*gurps.Trait) []string {
	names := make([]string, len(ancestries))
	for i, one := range ancestries {
		names[i] = one.NameWithReplacements()
	}
	return names
}

// askToDisableExistingAncestry asks whether the character's existing ancestries should be disabled in favor of the ones
// arriving. It is held in a variable so that tests can substitute a non-interactive implementation.
var askToDisableExistingAncestry = func(op promptOperation, incoming, existing []string) bool {
	primary := i18n.Text("An ancestry is being added")
	if len(incoming) > 1 {
		primary = i18n.Text("Ancestries are being added")
	}
	question := i18n.Text("Disable the character's existing ancestry?")
	if len(existing) > 1 {
		question = i18n.Text("Disable all of the character's existing ancestries?")
	}
	detail := i18n.Text("Adding: %s\nExisting: %s\n\n%s", joinNames(incoming), joinNames(existing), question)
	return runPromptDialog(op.at(promptstep.Ancestry), newOperationMessagePanel(op, primary, detail),
		unison.NewNoButtonInfo(), unison.NewYesButtonInfo()) == unison.ModalResponseOK
}

// askToRandomizeAgain asks whether the profile randomization should be applied again for the ancestry arriving. It is
// held in a variable so that tests can substitute a non-interactive implementation.
var askToRandomizeAgain = func(op promptOperation) bool {
	return runPromptDialog(op.at(promptstep.Randomize), newOperationMessagePanel(op,
		i18n.Text("Randomize the character's profile again?"),
		i18n.Text("An ancestry is being added. Randomizing replaces the character's name, gender,\nage, birthday, height, weight, eyes, hair, skin and handedness with new values.")),
		unison.NewNoButtonInfo(), unison.NewYesButtonInfo()) == unison.ModalResponseOK
}

// confirmTemplatePickerDataRemoval asks whether rows carrying template picker data may have that data removed so they
// can be added to something other than a template. The containers are the names of the rows that carry it. It is held
// in a variable so that tests can substitute a non-interactive implementation.
var confirmTemplatePickerDataRemoval = func(op promptOperation, containers []string) bool {
	remove := unison.NewOKButtonInfo()
	remove.Title = i18n.Text("Remove Choices")
	// Unlike the other prompts, this one carries an icon: continuing throws data away, which a warning should mark.
	dialog, err := newPromptDialog(op.at(promptstep.RemoveChoices), unison.DefaultDialogTheme.WarningIcon,
		unison.DefaultDialogTheme.WarningIconInk, newOperationMessagePanel(op,
			i18n.Text("Template choices can only be kept in a template"),
			i18n.Text(`These rows carry template choices, which only a template can hold:
%s

Continuing removes the choices, leaving the rows otherwise as they are.`, nameList(containers))),
		unison.NewCancelButtonInfo(), remove)
	if err != nil {
		errs.Log(err)
		return false
	}
	return dialog.RunModal() == unison.ModalResponseOK
}

// applyUndoEditData holds what applyTransfer can change: the tables the parts go into and, for a character sheet, the
// randomized profile fields, the body type and, when disabling its ancestries takes grants away, its other lists that a
// grant can put rows in.
type applyUndoEditData struct {
	sheet    *Sheet
	profile  gurps.ProfileRandom
	bodyType *gurps.Body
	tables   []tableRestorer
}

// newApplyUndoEditData collects the undo edit data for the tables the parts go into and, when sheet isn't nil, for the
// character sheet, along with, when grantRows is also set, the sheet's lists that a grant can put rows in and that no
// part goes into.
func newApplyUndoEditData(sheet *Sheet, parts *applyParts, grantRows bool) *applyUndoEditData {
	data := &applyUndoEditData{sheet: sheet}
	if sheet != nil {
		entity := sheet.Entity()
		data.profile = entity.Profile.ProfileRandom
		if entity.SheetSettings.BodyType != nil {
			data.bodyType = entity.SheetSettings.BodyType.Clone(entity, nil)
		}
	}
	parts.each(func(part applyPartOps) {
		if restorer := part.undoData(); restorer != nil {
			data.tables = append(data.tables, restorer)
		}
	})
	if grantRows {
		data.tables = append(data.tables, grantRowListsSkipping(sheet, parts.goInto)...)
	}
	return data
}

// Apply the data.
func (a *applyUndoEditData) Apply() {
	if a.sheet != nil {
		entity := a.sheet.Entity()
		entity.Profile.ProfileRandom = a.profile
		if a.bodyType != nil {
			entity.SheetSettings.BodyType = a.bodyType.Clone(entity, nil)
		}
		updateRandomizedProfileFieldsWithoutUndo(a.sheet)
	}
	// Every table is put back before any of them is reported, so that the document is updated just once.
	var restored restoredTables
	for _, one := range a.tables {
		restored.add(one.restore())
	}
	restored.report()
}

// newAppendPart returns a part holding clones of the rows, to be placed after the table's last top-level row.
func newAppendPart[T gurps.Node[T]](table *unison.Table[*Node[T]], rows []*Node[T]) applyPart[T] {
	clones := make([]T, 0, len(rows))
	for _, row := range rows {
		clones = append(clones, row.CloneForTarget(table, nil).Data())
	}
	return applyPart[T]{table: table, rows: clones, index: -1}
}
