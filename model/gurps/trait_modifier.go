// Copyright (c) 1998-2026 by Richard A. Wilkes. All rights reserved.
//
// This Source Code Form is subject to the terms of the Mozilla Public
// License, version 2.0. If a copy of the MPL was not distributed with
// this file, You can obtain one at http://mozilla.org/MPL/2.0/.
//
// This Source Code Form is "Incompatible With Secondary Licenses", as
// defined by the Mozilla Public License, version 2.0.

package gurps

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"hash"
	"io/fs"
	"maps"
	"slices"
	"strings"

	"github.com/richardwilkes/gcs/v5/model/fxp"
	"github.com/richardwilkes/gcs/v5/model/gurps/enums/affects"
	"github.com/richardwilkes/gcs/v5/model/gurps/enums/cell"
	"github.com/richardwilkes/gcs/v5/model/gurps/enums/display"
	"github.com/richardwilkes/gcs/v5/model/gurps/enums/emweight"
	"github.com/richardwilkes/gcs/v5/model/kinds"
	"github.com/richardwilkes/gcs/v5/model/nameable"
	"github.com/richardwilkes/toolbox/v2/i18n"
	"github.com/richardwilkes/toolbox/v2/tid"
	"github.com/richardwilkes/toolbox/v2/xhash"
	"github.com/richardwilkes/unison/enums/align"
)

var (
	_ = assertNode[*TraitModifier]
	_ = assertModifierNode[*TraitModifier]
	_ = assertEditorData[*TraitModifierEditData]

	_ GeneralModifier       = &TraitModifier{}
	_ LeveledOwner          = &TraitModifier{}
	_ WeaponHolder          = &TraitModifier{}
	_ WeaponHoldingModifier = &TraitModifier{}
)

// Columns that can be used with the trait modifier method .CellData()
const (
	TraitModifierEnabledColumn = iota
	TraitModifierDescriptionColumn
	TraitModifierCostColumn
	TraitModifierTagsColumn
	TraitModifierReferenceColumn
	TraitModifierLibSrcColumn
)

// TraitModifier holds a modifier to a Trait.
type TraitModifier struct {
	TraitModifierData
	owner DataOwner
	trait *Trait
}

// TraitModifierData holds the TraitModifier data that is written to disk.
type TraitModifierData struct {
	SourcedID
	TraitModifierEditData
	ThirdParty map[string]any   `json:"third_party,omitempty"`
	Children   []*TraitModifier `json:"children,omitempty"` // Only for containers
	parent     *TraitModifier
}

// TraitModifierEditData holds the TraitModifier data that can be edited by the UI detail editor.
type TraitModifierEditData struct {
	TraitModifierSyncData
	VTTNotes     string            `json:"vtt_notes,omitzero"`
	Replacements map[string]string `json:"replacements,omitempty"` // No longer used; kept only to migrate old data
	TraitModifierEditDataNonContainerOnly
	ModifierContainerSyncData
}

// TraitModifierEditDataNonContainerOnly holds the TraitModifier data that is only applicable to TraitModifiers that
// aren't containers.
type TraitModifierEditDataNonContainerOnly struct {
	TraitModifierNonContainerSyncData
	Levels   fxp.Int `json:"levels,omitzero"`
	Disabled bool    `json:"disabled,omitzero"`
}

// TraitModifierSyncData holds the TraitModifier sync data that is common to both containers and non-containers.
type TraitModifierSyncData = NodeSyncData

// TraitModifierNonContainerSyncData holds the TraitModifier sync data that is only applicable to TraitModifiers that
// aren't containers.
type TraitModifierNonContainerSyncData struct {
	CostAdj           string         `json:"cost_adj,omitzero"`
	UseLevelFromTrait bool           `json:"use_level_from_trait,omitzero"`
	CostIgnoresLevel  bool           `json:"cost_ignores_level,omitzero"`
	ShowNotesOnWeapon bool           `json:"show_notes_on_weapon,omitzero"`
	Affects           affects.Option `json:"affects,omitzero"`
	// Weapons are the attacks the modifier gives its trait, which belong to the trait while the modifier is enabled.
	Weapons []*Weapon `json:"weapons,omitempty"`
	// WeaponsUseLevel makes the per-level damage of the modifier's weapons count the modifier's levels rather than the
	// trait's, while the modifier has levels of its own.
	WeaponsUseLevel bool     `json:"weapons_use_level,omitzero"`
	Features        Features `json:"features,omitempty"`
	// HideNotes keeps the modifier's notes out of its owner's notes, where it is still listed.
	HideNotes bool `json:"hide_notes,omitzero"`
	// ShowInTitle moves the modifier from its owner's notes to the title notes after its owner's name. A modifier with
	// notes of its own still shows them in its owner's notes, unless HideNotes is set, as does one with an adjustment
	// while the sheet settings say to show those.
	ShowInTitle bool `json:"show_in_title,omitzero"`
}

// NewTraitModifiersFromFile loads a TraitModifier list from a file.
func NewTraitModifiersFromFile(fileSystem fs.FS, filePath string) ([]*TraitModifier, error) {
	return loadRows[*TraitModifier](fileSystem, filePath, TraitModifierListDataKind)
}

// SaveTraitModifiers writes the TraitModifier list to the file as JSON.
func SaveTraitModifiers(modifiers []*TraitModifier, filePath string) error {
	return saveRows(filePath, TraitModifierListDataKind, modifiers)
}

// NewTraitModifier creates a TraitModifier.
func NewTraitModifier(owner DataOwner, parent *TraitModifier, container bool) *TraitModifier {
	var t TraitModifier
	t.TID = tid.MustNewTID(traitModifierKind(container))
	t.parent = parent
	t.owner = owner
	t.Name = t.Kind()
	t.SetOpen(container)
	return &t
}

// NewTraitModifierChoice creates a new trait modifier choice, which asks for exactly one of its options.
func NewTraitModifierChoice(owner DataOwner, parent *TraitModifier) *TraitModifier {
	t := NewTraitModifier(owner, parent, true)
	t.SetMandatoryChoice(true)
	t.Name = t.Kind()
	return t
}

func traitModifierKind(container bool) byte {
	if container {
		return kinds.TraitModifierContainer
	}
	return kinds.TraitModifier
}

// ID returns the local ID of this data.
func (t *TraitModifier) ID() tid.TID {
	return t.TID
}

// Container returns true if this is a container.
func (t *TraitModifier) Container() bool {
	return tid.IsKind(t.TID, kinds.TraitModifierContainer)
}

// HasChildren returns true if this node has children.
func (t *TraitModifier) HasChildren() bool {
	return t.Container() && len(t.Children) > 0
}

// NodeChildren returns the children of this node, if any.
func (t *TraitModifier) NodeChildren() []*TraitModifier {
	return t.Children
}

// SetChildren sets the children of this node.
func (t *TraitModifier) SetChildren(children []*TraitModifier) {
	t.Children = children
}

// Parent returns the parent.
func (t *TraitModifier) Parent() *TraitModifier {
	return t.parent
}

// SetParent sets the parent.
func (t *TraitModifier) SetParent(parent *TraitModifier) {
	t.parent = parent
}

// IsOpen returns true if this node is currently open.
func (t *TraitModifier) IsOpen() bool {
	return IsNodeOpen(t)
}

// SetOpen sets the current open state for this node.
func (t *TraitModifier) SetOpen(open bool) {
	SetNodeOpen(t, open)
}

// Clone implements Node.
func (t *TraitModifier) Clone(from LibraryFile, owner DataOwner, parent *TraitModifier, mode CloneMode) *TraitModifier {
	other := NewTraitModifier(owner, parent, t.Container())
	other.AdjustSource(from, t.SourcedID, mode)
	other.SetOpen(t.IsOpen())
	other.ThirdParty = t.ThirdParty
	other.copyFrom(other, &t.TraitModifierEditData, mode)
	PropagateNodeNoteClosedState(t, other)
	if t.HasChildren() {
		other.Children = make([]*TraitModifier, 0, len(t.Children))
		for _, child := range t.Children {
			other.Children = append(other.Children, child.Clone(from, owner, other, mode))
		}
	}
	return other
}

// MarshalJSONTo implements json.MarshalerTo.
func (t *TraitModifier) MarshalJSONTo(enc *jsontext.Encoder) error {
	t.ClearUnusedFieldsForType()
	slices.Sort(t.Tags)
	return marshalNodeData(enc, &t.TraitModifierData, func() *notesCalc {
		return newNotesCalc(t.ResolveLocalNotes(), t.LocalNotes)
	})
}

// UnmarshalJSONFrom implements json.UnmarshalerFrom.
func (t *TraitModifier) UnmarshalJSONFrom(dec *jsontext.Decoder) error {
	var localData struct {
		TraitModifierData
		// Old data fields
		Cost       fxp.Int  `json:"cost"`
		CostType   string   `json:"cost_type"`
		Type       string   `json:"type"`
		ExprNotes  string   `json:"notes"`
		Categories []string `json:"categories"`
		IsOpen     bool     `json:"open"`
	}
	if err := json.UnmarshalDecode(dec, &localData); err != nil {
		return err
	}
	open := fixupLegacyTID(&localData.TID, localData.Type, traitModifierKind, kinds.TraitModifier,
		kinds.TraitModifierContainer) && localData.IsOpen
	if localData.CostAdj == "" && localData.Cost != 0 {
		switch localData.CostType {
		case "points":
			localData.CostAdj = localData.Cost.String()
		case "multiplier":
			localData.CostAdj = "x" + localData.Cost.String()
		default:
			localData.CostAdj = localData.Cost.String() + "%"
		}
	}
	t.TraitModifierData = localData.TraitModifierData
	t.Weapons = dropNilNodes(t.Weapons)
	t.Replacements = nameable.Normalize(t.Replacements)
	migrateLegacyText(&t.LocalNotes, localData.ExprNotes)
	t.ClearUnusedFieldsForType()
	finishNodeUnmarshal(t, &t.Tags, localData.Categories, open)
	SettleModifierChoices(nil, t)
	return nil
}

// TagList returns the list of tags.
func (t *TraitModifier) TagList() []string {
	return t.Tags
}

// TraitModifierHeaderData returns the header data information for the given trait modifier column.
func TraitModifierHeaderData(columnID int) HeaderData {
	var data HeaderData
	switch columnID {
	case TraitModifierEnabledColumn:
		data = enabledHeaderData()
	case TraitModifierDescriptionColumn:
		data.Title = i18n.Text("Trait Modifier")
		data.Primary = true
	case TraitModifierCostColumn:
		data.Title = i18n.Text("Cost Adjustment")
	case TraitModifierTagsColumn:
		data = tagsHeaderData()
	case TraitModifierReferenceColumn:
		data = pageRefHeaderData()
	case TraitModifierLibSrcColumn:
		data = libSrcHeaderData()
	}
	return data
}

// CellData returns the cell data information for the given column.
func (t *TraitModifier) CellData(columnID int, data *CellData) {
	data.Self = t
	switch columnID {
	case TraitModifierEnabledColumn:
		if !t.Container() {
			data.Type = cell.Toggle
			data.Name = i18n.Text("Enabled")
			data.Checked = t.Enabled()
			data.Alignment = align.Middle
		}
	case TraitModifierDescriptionColumn:
		data.Type = cell.Text
		data.Primary = t.NameWithReplacements()
		data.Secondary = t.SecondaryText(func(option display.Option) bool { return option.Inline() })
		data.Tooltip = t.SecondaryText(func(option display.Option) bool { return option.Tooltip() })
		data.ScriptError = t.LocalNotesScriptError()
		fillModifierChoiceCell(t, data)
	case TraitModifierCostColumn:
		if !t.Container() {
			data.Type = cell.Text
			data.Primary = t.CostDescription()
		}
	case TraitModifierTagsColumn:
		fillTagsCell(data, t.Tags)
	case TraitModifierReferenceColumn, PageRefCellAlias:
		fillPageRefCell(data, t.PageRef, t.PageRefHighlight, t.NameWithReplacements)
	case TraitModifierLibSrcColumn:
		fillLibSrcCell(data, t.owner, t)
	}
}

// Depth returns the number of parents this node has.
func (t *TraitModifier) Depth() int {
	count := 0
	p := t.parent
	for p != nil {
		count++
		p = p.parent
	}
	return count
}

// Target returns the trait being targeted for modification
func (t *TraitModifier) Target() *Trait {
	return t.trait
}

// DataOwner returns the data owner.
func (t *TraitModifier) DataOwner() DataOwner {
	return t.owner
}

// WeaponOwner implements WeaponHolder. A modifier's weapons belong to its trait, so this is nil while it has none.
func (t *TraitModifier) WeaponOwner() WeaponOwner {
	if t.trait == nil {
		return nil
	}
	return t.trait
}

// AttachWeapons implements WeaponHolder.
func (t *TraitModifier) AttachWeapons(list []*Weapon) {
	owner := t.WeaponOwner()
	for _, w := range list {
		w.setOwner(owner, t)
	}
}

// SetTarget sets the trait being targeted for modification and configures any sub-components as needed.
func (t *TraitModifier) SetTarget(target *Trait) *TraitModifier {
	t.trait = target

	// COMPAT: Promote replacements from this node up to the target node
	if target != nil && len(t.Replacements) != 0 {
		target.Replacements = mergeReplacements(target.Replacements, t.Replacements)
		t.Replacements = nil
	}

	if t.Container() {
		for _, child := range t.Children {
			child.SetTarget(target)
		}
	} else {
		t.AttachWeapons(t.Weapons)
	}

	return t
}

// SetDataOwner sets the data owner and configures any sub-components as needed.
func (t *TraitModifier) SetDataOwner(owner DataOwner) {
	t.owner = owner
	if t.Container() {
		for _, child := range t.Children {
			child.SetDataOwner(owner)
		}
	} else {
		t.AttachWeapons(t.Weapons)
	}
}

// CostModifierType returns the type of cost modifier.
func (t *TraitModifier) CostModifierType() emweight.Value {
	return emweight.ValueFromString(t.CostAdj)
}

// CostModifier returns the total cost modifier.
func (t *TraitModifier) CostModifier() fxp.Fraction {
	return t.CostModifierForTrait(t.trait)
}

// CostModifierForTrait returns the total cost modifier as applied to the given trait, which is used in place of the
// modifier's own owning trait when resolving a "use level from owner" modifier. This allows a modifier inherited from a
// parent container (or one held only by an editor's working copy) to be costed against the trait it is being applied
// to without re-pointing the modifier at that trait. Containers have no cost modifier and always yield zero. When
// CostIgnoresLevel is set, the adjustment is not multiplied by the level here, which lets a modifier drive per-level
// features from the trait's level without its own price being scaled by that level as well. A point adder whose
// Affects is "levels only" is still charged for each of the trait's levels either way, since AdjustedPoints folds it
// into the trait's cost per level.
func (t *TraitModifier) CostModifierForTrait(trait *Trait) fxp.Fraction {
	if t.Container() {
		return fxp.Fraction{Denominator: fxp.One}
	}
	f := t.CostModifierType().ExtractFraction(t.CostAdj)
	if !t.CostIgnoresLevel && t.isLeveledForTrait(trait) {
		f.Numerator = f.Numerator.Mul(t.costLevelsForTrait(trait))
	}
	f.Normalize()
	return f
}

// costLevelsForTrait returns the number of levels the cost adjustment is multiplied by when applied to the given
// trait. A "use level from owner" modifier is costed against the trait's purchased levels rather than its current
// level: bonus-granted levels are free, so they must not attract enhancement or limitation percentages. This matches
// Trait.AdjustedPoints, which derives the leveled base cost from those same purchased levels, and Trait.pointsWith,
// which takes those of a granted trait as the prerequisites being judged see them (see judgedDetail).
func (t *TraitModifier) costLevelsForTrait(trait *Trait) fxp.Int {
	var levels fxp.Int
	if t.UseLevelFromTrait {
		if trait != nil && trait.IsLeveled() {
			levels = trait.Levels
			if detail := judgedDetail(trait); detail != nil {
				levels = detail.amount()
			}
		}
	} else {
		levels = t.Levels
	}
	if levels <= 0 {
		levels = fxp.One
	}
	return levels
}

// IsLeveled returns true if this TraitModifier is leveled.
func (t *TraitModifier) IsLeveled() bool {
	return t.isLeveledForTrait(t.trait)
}

// isLeveledForTrait returns true if this TraitModifier is leveled when applied to the given trait, which stands in for
// the modifier's own owning trait when resolving a "use level from owner" modifier.
func (t *TraitModifier) isLeveledForTrait(trait *Trait) bool {
	if t.Container() {
		return false
	}
	if t.UseLevelFromTrait {
		return trait != nil && trait.IsLeveled()
	}
	return t.Levels > 0
}

// RawCurrentLevel returns the current level of the modifier or zero if it is not leveled.
func (t *TraitModifier) RawCurrentLevel() fxp.Int {
	var level fxp.Int
	if t.UseLevelFromTrait {
		if t.trait != nil && t.trait.IsLeveled() {
			level = t.trait.CurrentLevel()
		}
	} else {
		level = t.Levels
	}
	return level
}

// CurrentLevel returns the current level of the modifier, at least 1, or zero if it is disabled or not leveled. Unlike
// the levels the cost is computed from, a "use level from owner" modifier reports the trait's current level,
// bonus-granted levels included, since this drives the per-level features the modifier carries, which are not a matter
// of what was paid for.
func (t *TraitModifier) CurrentLevel() fxp.Int {
	if t.Enabled() && t.IsLeveled() {
		return t.RawCurrentLevel().Max(fxp.One)
	}
	return 0
}

// String implements fmt.Stringer. A modifier with its own levels shows them; one that takes its level from its trait
// doesn't, since the trait already shows it.
func (t *TraitModifier) String() string {
	var buffer strings.Builder
	buffer.WriteString(t.NameWithReplacements())
	if t.IsLeveled() && !t.UseLevelFromTrait {
		buffer.WriteByte(' ')
		buffer.WriteString(t.Levels.Max(fxp.One).String())
	}
	return buffer.String()
}

// ShowsInTitle returns true if the modifier is shown in its owner's title notes.
func (t *TraitModifier) ShowsInTitle() bool {
	return t.ShowInTitle
}

// ResolveLocalNotes resolves the local notes, running any embedded scripts to get the final result.
func (t *TraitModifier) ResolveLocalNotes() string {
	return resolveFieldText(t.localNotesScripts())
}

// LocalNotesScriptError returns what stops the scripts in the local notes from producing a result, one per line, or ""
// when nothing does. Without an entity, only syntax errors are reported.
func (t *TraitModifier) LocalNotesScriptError() string {
	return textScriptError(t.localNotesScripts())
}

// localNotesScripts returns what ResolveLocalNotes resolves the scripts of the local notes with.
func (t *TraitModifier) localNotesScripts() (entity *Entity, self ScriptSelfProvider, text string,
	field *scriptField,
) {
	return textFieldScripts(t.LocalNotesWithReplacements(), func() (*Entity, ScriptSelfProvider, *scriptField) {
		return EntityFromNode(t), deferredNewScriptTraitModifier(t),
			ownerScriptField(t.LocalNotes, t.trait, t.nameableLinks())
	})
}

// ShowsNotesOnWeapon returns true if the modifier's notes are to be shown on the weapons of the trait it belongs to.
func (t *TraitModifier) ShowsNotesOnWeapon() bool {
	return t.ShowNotesOnWeapon
}

// SecondaryText returns the "secondary" text: the text displayed below the modifier.
func (t *TraitModifier) SecondaryText(optionChecker func(display.Option) bool) string {
	return modifierSecondaryText(t, optionChecker)
}

// FullDescription returns a full description.
func (t *TraitModifier) FullDescription() string {
	return t.describe(t.String(), t.ResolveLocalNotes())
}

// NotesDescription returns the description shown in its owner's notes, which leaves out its notes when HideNotes is
// set, or "" when it is shown in the title and the description would hold nothing but its name: no notes to show and
// no adjustment, which the title leaves out, that the sheet settings say to show.
func (t *TraitModifier) NotesDescription() string {
	var notes string
	if !t.HideNotes {
		notes = t.ResolveLocalNotes()
	}
	name := t.String()
	desc := t.describe(name, notes)
	if desc == name && t.ShowsInTitle() {
		return ""
	}
	return desc
}

func (t *TraitModifier) describe(name, notes string) string {
	var buffer strings.Builder
	buffer.WriteString(name)
	if notes != "" {
		buffer.WriteString(" (")
		buffer.WriteString(notes)
		buffer.WriteByte(')')
	}
	if SheetSettingsFor(EntityFromNode(t)).ShowTraitModifierAdj {
		buffer.WriteString(" [")
		buffer.WriteString(t.CostDescription())
		buffer.WriteByte(']')
	}
	return buffer.String()
}

// FullCostDescription is the same as CostDescription().
func (t *TraitModifier) FullCostDescription() string {
	return t.CostDescription()
}

// CostDescription returns the formatted cost.
func (t *TraitModifier) CostDescription() string {
	if t.Container() {
		return ""
	}
	base := t.CostModifierType().Format(t.CostModifier().Simplify())
	if desc := t.Affects.AltString(); desc != "" {
		base += " " + desc
	}
	return base
}

// NameWithReplacements returns the name with any replacements applied.
func (t *TraitModifier) NameWithReplacements() string {
	return applyOwnerReplacements(t.Name, t.trait, t.nameableLinks())
}

// LocalNotesWithReplacements returns the local notes with any replacements applied.
func (t *TraitModifier) LocalNotesWithReplacements() string {
	return applyOwnerReplacements(t.LocalNotes, t.trait, t.nameableLinks())
}

// NameableReplacements returns the replacements to be used with Nameables.
func (t *TraitModifier) NameableReplacements() map[string]string {
	if t == nil || t.trait == nil {
		return nil
	}
	return linkedReplacements(t.trait.Replacements, t.nameableLinks())
}

// nameableLinks returns the links its trait holds for this modifier's codes, or nil if it has none.
func (t *TraitModifier) nameableLinks() map[string]string {
	if t.trait == nil {
		return nil
	}
	return t.trait.NameableLinks[t.TID]
}

// FillWithNameableKeys adds any nameable keys found in this TraitModifier to the provided map, provided it is enabled.
// Containers take part too, since their name and notes are displayed with replacements applied just as a leaf
// modifier's are.
func (t *TraitModifier) FillWithNameableKeys(m, existing map[string]string) {
	if t.Enabled() {
		t.fillWithNameableKeysEvenIfDisabled(m, existing)
	}
}

// fillWithNameableKeysEvenIfDisabled implements Modifier.
func (t *TraitModifier) fillWithNameableKeysEvenIfDisabled(m, existing map[string]string) {
	links := t.nameableLinks()
	found := m
	if len(links) != 0 {
		found = make(map[string]string)
	}
	if existing == nil {
		existing = t.NameableReplacements()
	} else {
		existing = linkedReplacements(existing, links)
	}
	nameable.Extract(
		found, existing,
		t.Name,
		t.LocalNotes,
	)
	for _, one := range t.Features {
		one.FillWithNameableKeys(found, existing)
	}
	for _, one := range t.Weapons {
		one.FillWithNameableKeys(found, existing)
	}
	addLinkedNameableKeys(m, found, links)
}

// ApplyNameableKeys merges the values for this modifier's keys into the owning trait's replacements, which is where
// they are kept (see modifierNameableReplacements).
func (t *TraitModifier) ApplyNameableKeys(m map[string]string) {
	if t.trait != nil {
		t.trait.Replacements = modifierNameableReplacements(t.trait.Replacements, t, m)
	}
}

// enabledVariant implements Modifier.
func (t *TraitModifier) enabledVariant() *TraitModifier { //nolint:unused // Only called through the Modifier constraint
	if t.Enabled() {
		return t
	}
	variant := *t
	variant.SetDisabled(false)
	return &variant
}

// Enabled returns true if this node is enabled.
func (t *TraitModifier) Enabled() bool {
	return !t.IsDisabled() || t.Container()
}

// SetDisabled implements Disableable. A container can't be disabled.
func (t *TraitModifier) SetDisabled(disabled bool) {
	if !t.Container() {
		t.TraitModifierEditDataNonContainerOnly.SetDisabled(disabled)
	}
}

// IsDisabled implements Disableable.
func (d *TraitModifierEditDataNonContainerOnly) IsDisabled() bool {
	return d.Disabled
}

// SetDisabled implements Disableable.
func (d *TraitModifierEditDataNonContainerOnly) SetDisabled(disabled bool) {
	d.Disabled = disabled
}

// Kind returns the kind of data.
func (t *TraitModifier) Kind() string {
	if t.Container() {
		if t.IsChoice() {
			return i18n.Text("Trait Modifier Choice")
		}
		return i18n.Text("Trait Modifier Group")
	}
	return i18n.Text("Trait Modifier")
}

// ClearUnusedFieldsForType zeroes out the fields that are not applicable to this type (container vs not-container).
func (t *TraitModifier) ClearUnusedFieldsForType() {
	if t.Container() {
		t.TraitModifierEditDataNonContainerOnly = TraitModifierEditDataNonContainerOnly{}
		t.VTTNotes = ""
		t.normalizeModifierChoice()
	} else {
		t.ModifierContainerSyncData = ModifierContainerSyncData{}
		t.Children = nil
	}
}

// SyncWithSource synchronizes this data with the source.
func (t *TraitModifier) SyncWithSource() {
	syncFromSource(t, func(other *TraitModifier) {
		t.TraitModifierSyncData = other.TraitModifierSyncData
		t.Tags = slices.Clone(other.Tags)
		t.Nameables = nameable.CloneDetails(other.Nameables)
		if t.Container() {
			t.ModifierContainerSyncData = other.ModifierContainerSyncData
			SettleModifierChoicesAround(t)
		} else {
			t.TraitModifierNonContainerSyncData = other.TraitModifierNonContainerSyncData
			t.Weapons = cloneWeaponsHeldBy(other.Weapons, t.WeaponOwner(), t, Reference)
			t.Features = other.Features.Clone()
		}
	})
}

// Hash writes this object's contents into the hasher. Note that this only hashes the data that is considered to be
// "source" data, i.e. not expected to be modified by the user after copying from a library.
func (t *TraitModifier) Hash(h hash.Hash) {
	xhash.Num8(h, syncKind(t))
	t.TraitModifierSyncData.hash(h)
	if t.Container() {
		t.ModifierContainerSyncData.hash(h)
	} else {
		t.TraitModifierNonContainerSyncData.hash(h)
	}
}

func (t *TraitModifierNonContainerSyncData) hash(h hash.Hash) {
	xhash.StringWithLen(h, t.CostAdj)
	xhash.Bool(h, t.UseLevelFromTrait)
	xhash.Bool(h, t.CostIgnoresLevel)
	xhash.Bool(h, t.ShowNotesOnWeapon)
	xhash.Num8(h, t.Affects)
	hashList(h, t.Weapons)
	xhash.Bool(h, t.WeaponsUseLevel)
	hashList(h, t.Features)
	xhash.Bool(h, t.HideNotes)
	xhash.Bool(h, t.ShowInTitle)
}

// CopyFrom implements EditorData.
func (t *TraitModifierEditData) CopyFrom(other *TraitModifier) {
	t.copyFrom(other, &other.TraitModifierEditData, Copy)
}

// ApplyTo implements EditorData.
func (t *TraitModifierEditData) ApplyTo(other *TraitModifier) {
	other.copyFrom(other, t, Copy)
	slices.Sort(other.Tags)
}

// copyFrom copies other into t, which is the data of holder, or an editor's working copy of it. mode controls how the
// weapons are cloned: CopyFrom and ApplyTo use Copy, since that's staging or committing the same modifier's own data,
// while Clone passes its own mode through.
func (t *TraitModifierEditData) copyFrom(holder *TraitModifier, other *TraitModifierEditData, mode CloneMode) {
	*t = *other
	t.Tags = slices.Clone(other.Tags)
	t.Replacements = maps.Clone(other.Replacements)
	t.Nameables = nameable.CloneDetails(other.Nameables)
	t.Weapons = cloneWeaponsHeldBy(other.Weapons, holder.WeaponOwner(), holder, mode)
	t.Features = other.Features.Clone()
}
