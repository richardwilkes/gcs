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
	"github.com/richardwilkes/toolbox/v2/xreflect"
	"github.com/richardwilkes/toolbox/v2/xstrings"
	"github.com/richardwilkes/unison"
	"github.com/richardwilkes/unison/enums/align"
)

// The nameables prompt is held in a variable so that tests can substitute a non-interactive implementation.
var promptForNameables = showNameablesDialog

// processNameables processes the rows and their children for any nameables, as processNameableGroups does, as a prompt
// of the operation's run (see promptRun). Back taking back its answer puts back the replacements the rows held before.
// What was entered in it when Back left it or took it back is entered again when it is next put up, in the fields it
// still has of the same rows. The operation describes what the prompt is part of and may be empty (see
// newOperationLabel). Returns false if the user closed the prompt with Back, or canceled it, in which case the caller
// is expected to abandon the whole operation the prompt was part of.
func processNameables[T gurps.Node[T]](op promptOperation, rows []T, answers *nameableAnswers[T]) bool {
	prompt := newNameablesPrompt([]NameableGroup[T]{{Rows: rows}})
	if len(prompt.data) == 0 {
		return true
	}
	prompt.fill(answers.draft)
	answers.draft = nil
	if !promptForNameables(op, prompt.sections) {
		if op.run.wentBack() {
			answers.draft = prompt.entries()
		}
		return false
	}
	restore := prompt.replacementsRestorer()
	prompt.apply()
	op.run.answered(func() {
		answers.draft = prompt.entries()
		restore()
	})
	return true
}

// nameableAnswers holds what was entered in the substitutions prompt of a run for the rows of one list when Back left
// it or took it back (see processNameables). The zero value is ready to use.
type nameableAnswers[T comparable] struct {
	draft nameableEntries[T]
}

// nameableEntries holds what was entered in a nameables prompt in the fields of each row. A field showing «not set» is
// held as missing if «not set» was chosen in it, and otherwise as the nameable.Unset it started with.
type nameableEntries[T comparable] map[T]map[string]savedEntry[string]

// NameableGroup is a set of rows whose entries in the nameables prompt share a label. An entry is normally titled with
// the row's own name; a non-empty label makes the title "label: name", which is what tells apart otherwise identical
// rows -- the copies of one modifier that a single drop attached to several traits, say, each needing an answer of
// their own.
type NameableGroup[T gurps.Node[T]] struct {
	Label string
	Rows  []T
	// SharedReplacements indicates the rows keep their replacements in one place, as the modifiers of one trait or
	// piece of equipment do, so a key used by more than one row is asked about once, under the first of them, and that
	// answer is applied to all of them.
	SharedReplacements bool
}

// sharedNameableKey records a key used by the entry at 'entry' but asked about under the entry at 'from', whose answer
// it takes (see NameableGroup.SharedReplacements).
type sharedNameableKey struct {
	entry int
	from  int
	key   string
}

// processNameableGroups processes the rows of each group and their children for any nameables, putting up one prompt
// that covers all of the groups. Nothing is rebuilt or reported here; the caller does that once the answers are in.
// The operation describes what the prompt is part of and may be empty (see newOperationLabel). Returns false if the
// user canceled the prompt, in which case the caller is expected to abandon the whole operation the prompt was part of.
func processNameableGroups[T gurps.Node[T]](op promptOperation, groups []NameableGroup[T]) bool {
	prompt := newNameablesPrompt(groups)
	if len(prompt.data) == 0 {
		return true
	}
	if !promptForNameables(op, prompt.sections) {
		return false
	}
	prompt.apply()
	return true
}

// nameablesPrompt is what the nameables prompt asks about the rows of some groups.
type nameablesPrompt[T gurps.Node[T]] struct {
	// data holds the rows asked about, and sections the section of the prompt for each, in the same order.
	data     []T
	sections []nameablesSection
	// fields holds the keys each section asks about.
	fields [][]string
	shared []sharedNameableKey
}

// newNameablesPrompt returns what the nameables prompt asks about the rows of each group and their children.
func newNameablesPrompt[T gurps.Node[T]](groups []NameableGroup[T]) *nameablesPrompt[T] {
	var data []T
	var sections []nameablesSection
	var fields [][]string
	var shared []sharedNameableKey
	for _, group := range groups {
		// For a group with shared replacements, the entry each key was first asked about under.
		askedUnder := make(map[string]int)
		for _, row := range group.Rows {
			gurps.Traverse(func(row T) bool {
				m := make(map[string]string)
				row.FillWithNameableKeys(m, nil)
				if len(m) == 0 {
					return false
				}
				var keys []string
				if gurps.IsNodePreconfigured(row) {
					// Only prompt for keys with no replacement recorded; the rest were already resolved.
					if keys = missingNameableKeys(row, m); len(keys) == 0 {
						return false
					}
				}
				if group.SharedReplacements {
					// A key an earlier row already asks about is left out of this row's fields and takes that row's
					// answer instead, since an untouched second field would put its starting value back over the first
					// answer. A row with nothing left to ask about is left out of the prompt.
					if keys == nil {
						keys = slices.Sorted(maps.Keys(m))
					}
					own := make([]string, 0, len(keys))
					var taken []sharedNameableKey
					for _, k := range keys {
						if from, asked := askedUnder[k]; asked {
							taken = append(taken, sharedNameableKey{entry: len(data), from: from, key: k})
						} else {
							own = append(own, k)
						}
					}
					if len(own) == 0 {
						return false
					}
					shared = append(shared, taken...)
					for _, k := range own {
						askedUnder[k] = len(data)
					}
					keys = own
				}
				title := row.String()
				if group.Label != "" {
					title = group.Label + ": " + title
				}
				data = append(data, row)
				sections = append(sections, nameablesSection{
					Title:       title,
					Location:    rowLocation(row),
					Nameables:   m,
					Definitions: nameableDefinitions(row),
					VisibleKeys: keys, // nil means "show all keys"
				})
				if keys == nil {
					keys = slices.Collect(maps.Keys(m))
				}
				fields = append(fields, keys)
				return false
			}, false, false, row)
		}
	}
	return &nameablesPrompt[T]{data: data, sections: sections, fields: fields, shared: shared}
}

// apply applies the answers in the sections to the rows.
func (p *nameablesPrompt[T]) apply() {
	for _, one := range p.shared {
		if v, ok := p.sections[one.from].Nameables[one.key]; ok {
			p.sections[one.entry].Nameables[one.key] = v
		} else {
			// Cleared under the entry it was asked about, so cleared here too.
			delete(p.sections[one.entry].Nameables, one.key)
		}
	}
	for i, row := range p.data {
		row.ApplyNameableKeys(p.sections[i].Nameables)
	}
}

// replacementsRestorer returns what puts back the replacements the rows hold now.
func (p *nameablesPrompt[T]) replacementsRestorer() (restore func()) {
	saved := make([]map[string]string, len(p.data))
	for i, row := range p.data {
		if accessor, ok := any(row).(nameable.Accesser); ok {
			saved[i] = maps.Clone(accessor.NameableReplacements())
		}
	}
	return func() {
		for i, row := range p.data {
			if setter, ok := any(row).(nameable.Setter); ok {
				setter.SetNameableReplacements(saved[i])
			}
		}
	}
}

// entries returns what is entered in the fields of each row.
func (p *nameablesPrompt[T]) entries() nameableEntries[T] {
	entries := make(nameableEntries[T], len(p.data))
	for i, row := range p.data {
		fields := make(map[string]savedEntry[string], len(p.fields[i]))
		for _, k := range p.fields[i] {
			fields[k] = saveEntry(p.sections[i].Nameables, k)
		}
		entries[row] = fields
	}
	return entries
}

// fill puts the entries in those of the fields the prompt asks about that are of the same rows. A field left «not set»
// is put back as nameable.Unset rather than as a missing key, which would drop the field from a section that shows
// every key it holds.
func (p *nameablesPrompt[T]) fill(entries nameableEntries[T]) {
	for i, row := range p.data {
		m := p.sections[i].Nameables
		for _, k := range p.fields[i] {
			if entry, ok := entries[row][k]; ok {
				entry.putBack(func(v string) { m[k] = v }, func() { m[k] = nameable.Unset })
			}
		}
	}
}

// missingNameableKeys returns the keys of nameables that have no explicit replacement recorded on row.
func missingNameableKeys[T gurps.Node[T]](row T, nameables map[string]string) []string {
	var replacements map[string]string
	if accessor, ok := any(row).(nameable.Accesser); ok && !xreflect.IsNil(accessor) {
		replacements = accessor.NameableReplacements()
	}
	return nameable.Missing(nameables, replacements)
}

// nameablesSection is one row's part of the nameables dialog.
type nameablesSection struct {
	// Title names the row.
	Title string
	// Location is the row's kind and the containers above it (see rowLocation). It may be empty.
	Location string
	// Nameables maps each of the row's keys to its replacement, and receives the answers.
	Nameables map[string]string
	// Definitions holds the row's nameable definitions, used to label and constrain each key's field. A key without
	// one falls back to being parsed as a legacy inline marker.
	Definitions map[string]nameable.Detail
	// VisibleKeys restricts which keys of Nameables are shown and editable; nil shows all of them.
	VisibleKeys []string
}

// nameableDefinitions returns the nameable definitions a row's keys are described by, keyed as the keys are asked
// about: the row's own, plus its enabled modifiers', since a row's keys include theirs, each under the code of the
// row's that the modifier's is linked to (see gurps.Trait.NameableLinks). A modifier prompted for on its own takes them
// as the trait or equipment it belongs to does, since a code the modifier shares with it takes its answer; the
// modifier is among that item's enabled modifiers, or follows them when it is not. The definitions of the items the
// row's grants give come along as well, since the row's keys include the placeholders a granted item leaves to what
// carries the grant (see gurps.Grant.FillWithNameableKeys), keyed as the granted item asks about them and then, for a
// grant a modifier carries, as the modifier's codes are linked. The owner's definition wins when both it and a
// modifier define a code, and the row's or its modifiers' wins over a granted item's (see mergeNameableDefinitions).
func nameableDefinitions(row any) map[string]nameable.Detail {
	var sources []nameableDefinitionSource
	add := func(item any, features gurps.Features, links map[string]string) {
		source := nameableDefinitionSource{granted: grantedNameableDefinitions(features), links: links}
		if definer, ok := item.(nameable.Definer); ok {
			source.defs = definer.NameableDefinitions()
		}
		sources = append(sources, source)
	}
	// prompted is the modifier prompted for on its own, whose owner then stands in for it as the row, until it is
	// found among the owner's enabled modifiers.
	var prompted any
	switch r := row.(type) {
	case *gurps.TraitModifier:
		if owner := r.Target(); owner != nil {
			row, prompted = owner, r
		}
	case *gurps.EquipmentModifier:
		if owner := r.Target(); owner != nil {
			row, prompted = owner, r
		}
	}
	switch r := row.(type) {
	case *gurps.Trait:
		add(r, r.Features, nil)
		gurps.Traverse(func(mod *gurps.TraitModifier) bool {
			if mod == prompted {
				prompted = nil
			}
			add(mod, mod.Features, r.NameableLinks[mod.TID])
			return false
		}, true, false, r.Modifiers...)
		if mod, ok := prompted.(*gurps.TraitModifier); ok {
			add(mod, mod.Features, r.NameableLinks[mod.TID])
		}
	case *gurps.Equipment:
		add(r, r.Features, nil)
		gurps.Traverse(func(mod *gurps.EquipmentModifier) bool {
			if mod == prompted {
				prompted = nil
			}
			add(mod, mod.Features, r.NameableLinks[mod.TID])
			return false
		}, true, false, r.Modifiers...)
		if mod, ok := prompted.(*gurps.EquipmentModifier); ok {
			add(mod, mod.Features, r.NameableLinks[mod.TID])
		}
	case *gurps.TraitModifier:
		add(r, r.Features, nil)
	case *gurps.EquipmentModifier:
		add(r, r.Features, nil)
	case *gurps.Skill:
		add(r, r.Features, nil)
	case *gurps.Spell:
		add(r, r.Features, nil)
	default:
		add(row, nil, nil)
	}
	defs := make(map[string]nameable.Detail)
	for code, origin := range mergeNameableDefinitions(sources) {
		defs[code] = origin.detail
	}
	return defs
}

// nameableDefinitionSource is a part of a row that the prompt takes definitions for the row's keys from: the row
// itself or one of its enabled modifiers, or, for a modifier prompted for on its own, the trait or equipment it belongs
// to or one of that item's enabled modifiers.
type nameableDefinitionSource struct {
	// defs are the part's own definitions.
	defs map[string]nameable.Detail
	// granted are those of the items the part's grants give (see grantedNameableDefinitions).
	granted map[string]nameable.Detail
	// links map the part's codes to the codes of the row's they are asked about as (see gurps.Trait.NameableLinks).
	links map[string]string
}

// nameableDefinitionOrigin is the definition the prompt describes one of a row's keys by, and where it comes from.
type nameableDefinitionOrigin struct {
	detail nameable.Detail
	// source is the index of the part it comes from, among those given to mergeNameableDefinitions.
	source int
	// granted is whether it is that of an item one of the part's grants gives, rather than the part's own.
	granted bool
}

// mergeNameableDefinitions returns the definitions the prompt describes a row's keys by, keyed as the keys are asked
// about, with where each comes from. The parts of the row are given in order of precedence, and the parts' own
// definitions all win over those of the items their grants give, each set taken in the order of the parts.
func mergeNameableDefinitions(sources []nameableDefinitionSource) map[string]nameableDefinitionOrigin {
	merged := make(map[string]nameableDefinitionOrigin)
	merge := func(source int, from map[string]nameable.Detail, granted bool) {
		// In code order, so that the same one wins each time when two codes are asked about as one.
		for _, code := range slices.Sorted(maps.Keys(from)) {
			key := code
			if target, linked := sources[source].links[code]; linked {
				key = target
			}
			if _, exists := merged[key]; !exists {
				merged[key] = nameableDefinitionOrigin{detail: from[code], source: source, granted: granted}
			}
		}
	}
	for i, one := range sources {
		merge(i, one.defs, false)
	}
	for i, one := range sources {
		merge(i, one.granted, true)
	}
	return merged
}

// grantedNameableDefinitions returns the nameable definitions that describe the keys of the items the grants among the
// features give (see nameableDefinitions), the first grant's winning when two define a code. They include those of the
// codes a granted item answers itself, not only of those it leaves to what carries the grant, and the prompt describes
// a key of the carrier's by one of them only when nothing it takes definitions from first, such as the carrier itself
// or an enabled modifier of the carrier's, defines that key (see mergeNameableDefinitions).
func grantedNameableDefinitions(features gurps.Features) map[string]nameable.Detail {
	var defs map[string]nameable.Detail
	for _, f := range features {
		g, ok := f.(*gurps.Grant)
		if !ok {
			continue
		}
		if item := g.Item(); item != nil {
			for code, detail := range nameableDefinitions(item) {
				if _, exists := defs[code]; !exists {
					if defs == nil {
						defs = make(map[string]nameable.Detail)
					}
					defs[code] = detail
				}
			}
		}
	}
	return defs
}

// showNameablesDialog shows a dialog for editing the nameables of each section, reporting whether it was accepted. The
// operation describes what the dialog is part of and may be empty (see newOperationLabel). As part of a run with a
// prompt answered before it, it offers Back, which tells the run (see promptRun.goBack).
func showNameablesDialog(op promptOperation, sections []nameablesSection) bool {
	list := unison.NewPanel()
	list.SetBorder(unison.NewEmptyBorder(geom.NewUniformInsets(unison.StdHSpacing)))
	list.SetLayout(&unison.FlexLayout{
		Columns:  2,
		HSpacing: unison.StdHSpacing,
		VSpacing: unison.StdVSpacing,
	})
	for i, section := range sections {
		keys := section.VisibleKeys
		if keys == nil {
			keys = make([]string, 0, len(section.Nameables))
			for k := range section.Nameables {
				keys = append(keys, k)
			}
		}
		xstrings.SortStringsNaturalAscending(keys)
		if i != 0 {
			sep := unison.NewSeparator()
			sep.SetLayoutData(&unison.FlexLayoutData{
				HSpan:  2,
				HAlign: align.Fill,
				VAlign: align.Middle,
				HGrab:  true,
			})
			list.AddChild(sep)
		}
		header := newTruncatedLabel(section.Title, maxRowNameLength, unison.SystemFont)
		header.SetLayoutData(&unison.FlexLayoutData{
			HSpan:  2,
			HAlign: align.Fill,
			VAlign: align.Middle,
			HGrab:  true,
		})
		list.AddChild(header)
		if section.Location != "" {
			location := newTruncatedLabel(section.Location, maxContextLineLength, fonts.FieldSecondary)
			location.SetLayoutData(&unison.FlexLayoutData{
				HSpan:  2,
				HAlign: align.Fill,
				VAlign: align.Middle,
				HGrab:  true,
			})
			list.AddChild(location)
		}
		for _, k := range keys {
			detail, ok := section.Definitions[k]
			if !ok {
				// No stored definition for this key (an undefined code, or a marker that holds its own definition), so
				// parse it as a marker.
				marker, parsed := nameable.NewMarker(k)
				if !parsed {
					continue
				}
				detail = nameable.Detail{
					Label:    marker.Label,
					Tooltip:  marker.Tooltip,
					Options:  marker.Options,
					FreeForm: marker.FreeForm,
					NotBlank: !marker.AllowEmpty,
				}
			}
			displayLabel := detail.Label
			if displayLabel == "" {
				displayLabel = k
			}
			label := unison.NewLabel()
			title := xstrings.Truncate(displayLabel, maxFieldLabelLength, true)
			tooltip := detail.Tooltip
			if title != displayLabel {
				tooltip = strings.TrimSpace(displayLabel + "\n\n" + tooltip)
			}
			label.SetTitle(title)
			if tooltip != "" {
				label.Tooltip = newWrappedTooltip(tooltip)
			}
			label.SetLayoutData(&unison.FlexLayoutData{
				HAlign: align.End,
				VAlign: align.Middle,
			})
			label.SetBorder(unison.NewEmptyBorder(geom.Insets{Left: 20}))
			list.AddChild(label)
			list.AddChild(createNameableField(k, &detail, section.Nameables))
		}
	}
	op = op.at(promptstep.Substitutions)
	panel, _ := newListQuestionPanel(op, i18n.Text("Provide substitutions:"), list)
	buttons := []*unison.DialogButtonInfo{unison.NewCancelButtonInfo(), unison.NewOKButtonInfo()}
	back := op.run.canGoBack()
	if back {
		buttons = slices.Insert(buttons, 0, &unison.DialogButtonInfo{Title: i18n.Text("Back"), ResponseCode: backResponse})
	}
	dialog, err := newPromptDialog(op, nil, nil, panel, buttons...)
	if err != nil {
		errs.Log(err)
		return false
	}
	if back {
		dialog.Button(backResponse).Tooltip = newWrappedTooltip(i18n.Text("Return to the previous prompt to change it, keeping what is entered here in case these substitutions come up again"))
	}
	switch dialog.RunModal() {
	case unison.ModalResponseOK:
		return true
	case backResponse:
		op.run.goBack()
	default:
	}
	return false
}

// createNameableField builds the widget used to edit the replacement value for code, given its definition. A FreeForm
// nameable (as every old-format marker is, matching such markers' traditional unrestricted typing) gets an editable
// combo field, while any other gets a popup menu limited to its options. A "not set" entry is always offered as well,
// since it is the only way to clear a substitution, and a nameable whose value in m is nameable.Unset starts out on it,
// regardless of the definition's Options and NotBlank settings.
func createNameableField(code string, detail *nameable.Detail, m map[string]string) unison.Paneler {
	var initial *string
	if v, ok := m[code]; ok && v != nameable.Unset {
		initial = &v
	}
	options := make([]*string, 0, len(detail.Options)+2)
	options = append(options, nil)
	if !detail.NotBlank {
		options = append(options, new(string))
	}
	for _, one := range detail.Options {
		options = append(options, &one)
	}

	apply := func(value *string) {
		if value == nil {
			delete(m, code)
			return
		}
		m[code] = *value
	}

	if detail.FreeForm {
		field := unison.NewComboField(options, initial, apply)
		installFieldSuggestions(field, func() []string { return detail.Options })

		// Use a fixed string to set the lower bounds on the ComboField width
		minWidth := field.MinimumTextWidth
		field.SetMinimumTextWidthUsing("A reasonably wide string")
		field.MinimumTextWidth = max(field.MinimumTextWidth, minWidth)

		field.SetLayoutData(&unison.FlexLayoutData{
			HAlign: align.Fill,
			VAlign: align.Middle,
			HGrab:  true,
		})
		return field
	}

	popup := unison.NewPopupMenu[*string]()
	var selected *string
	for _, one := range options {
		popup.AddItem(one)
		if one != nil && initial != nil && *one == *initial {
			selected = one
		}
	}
	if initial != nil && selected == nil {
		// The stored value doesn't match any of the marker's current options -- a legacy value, or the options
		// changed since it was set. Show it rather than displaying "«not set»" while silently leaving the old
		// value in place if the user presses OK without touching this field.
		popup.AddItem(initial)
		selected = initial
	}
	popup.Select(selected)
	popup.ItemRendererCallback = func(item *string) string {
		switch {
		case item == nil:
			return i18n.Text("«not set»")
		case *item == "":
			return i18n.Text("«empty»")
		default:
			return *item
		}
	}
	popup.SelectionChangedCallback = func(p *unison.PopupMenu[*string]) {
		if item, ok := p.Selected(); ok {
			apply(item)
		}
	}
	popup.SetLayoutData(&unison.FlexLayoutData{
		HAlign: align.Fill,
		VAlign: align.Middle,
		HGrab:  true,
	})
	return popup
}
