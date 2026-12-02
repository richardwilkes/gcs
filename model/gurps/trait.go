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
	"cmp"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"fmt"
	"hash"
	"io/fs"
	"maps"
	"slices"
	"strings"

	"github.com/richardwilkes/gcs/v5/model/fxp"
	"github.com/richardwilkes/gcs/v5/model/gurps/enums/affects"
	"github.com/richardwilkes/gcs/v5/model/gurps/enums/cell"
	"github.com/richardwilkes/gcs/v5/model/gurps/enums/container"
	"github.com/richardwilkes/gcs/v5/model/gurps/enums/display"
	"github.com/richardwilkes/gcs/v5/model/gurps/enums/emweight"
	"github.com/richardwilkes/gcs/v5/model/gurps/enums/frequency"
	"github.com/richardwilkes/gcs/v5/model/gurps/enums/picker"
	"github.com/richardwilkes/gcs/v5/model/gurps/enums/selector"
	"github.com/richardwilkes/gcs/v5/model/gurps/enums/selfctrl"
	"github.com/richardwilkes/gcs/v5/model/gurps/enums/study"
	"github.com/richardwilkes/gcs/v5/model/gurps/enums/traitsel"
	"github.com/richardwilkes/gcs/v5/model/kinds"
	"github.com/richardwilkes/gcs/v5/model/nameable"
	"github.com/richardwilkes/gcs/v5/model/txtutil"
	"github.com/richardwilkes/toolbox/v2/i18n"
	"github.com/richardwilkes/toolbox/v2/tid"
	"github.com/richardwilkes/toolbox/v2/xbytes"
	"github.com/richardwilkes/toolbox/v2/xhash"
	"github.com/richardwilkes/unison/enums/align"
)

var (
	_ = assertNode[*Trait]
	_ = assertModifiableNode[*Trait]
	_ = assertTemplatePickerNode[*Trait]
	_ = assertEditorData[*TraitEditData]

	_ WeaponOwner               = &Trait{}
	_ WeaponHolder              = &Trait{}
	_ TemplatePickerProvider    = &Trait{}
	_ templateChoiceConvertible = &Trait{}
	_ LeveledOwner              = &Trait{}
	_ FeatureSwitcher           = &Trait{}

	_ TemplatePickerProvider = &TraitData{}
	_ TemplatePickerProvider = &TraitEditData{}
	_ TemplatePickerProvider = &TraitContainerSyncData{}
)

// Columns that can be used with the trait method .CellData()
const (
	TraitDescriptionColumn = iota
	TraitPointsColumn
	TraitTagsColumn
	TraitReferenceColumn
	TraitLibSrcColumn
	TraitSwitchColumn
)

// Trait holds an advantage, disadvantage, quirk, or perk.
type Trait struct {
	TraitData
	owner             DataOwner
	UnsatisfiedReason string
	resolvingLevel    bool
	// prereqVerdict is what Entity.processTraitPrereqs last decided about this trait's prerequisites. When the owning
	// sheet enforces trait prerequisites and this trait's are unsatisfied, the verdict is to disable it, and the trait
	// then behaves as though it were disabled, without altering the Disabled flag the user controls. It is recomputed
	// on every pass of Entity.Recalculate and is never saved.
	prereqVerdict traitPrereqVerdict
	// prereqContradicted is set by Entity.Recalculate when it finds this trait caught in a contradiction among the
	// prerequisites, such that no choice of traits satisfies them all. The sheet then leaves the trait enabled, with
	// any unmet prerequisite still shown, rather than disabling it. It is recomputed on every Recalculate and is never
	// saved.
	prereqContradicted bool
	// prereqsUnmet is whether Entity.processTraitPrereqs last found this trait's prerequisites unmet, as distinct from
	// its level exceeding the maximum, which UnsatisfiedReason reports as well. It is never saved.
	prereqsUnmet bool
	// disabledIfChecked is whether Entity.processTraitPrereqs last found that the sheet would disable this trait for
	// its unmet prerequisites, which the grant giving its details treats as met, had that grant checked them, as the
	// one giving its details as a carrier's prerequisites see it does, or, for a trait a pool threshold's grant not in
	// effect put on the sheet, were it in effect with them checked; see disabledForPrereqsOf. It is never saved.
	disabledIfChecked bool
	// enforcedMaxLevels is the maximum level Entity.processTraitPrereqs last found for this trait, when the sheet
	// disables a trait above its maximum, or zero. A carrier's prerequisites see the trait disabled when the level it
	// has as they see it is above this one; see disabledForPrereqsOf. It is never saved.
	enforcedMaxLevels fxp.Int
	// enabledAsJudged is whether Entity.processTraitPrereqs last found that the sheet, which disables this trait for
	// its unmet prerequisites or its level above the maximum, would leave it enabled were it given its details by the
	// grant giving them as a carrier's prerequisites see it: that grant treats its prerequisites as met, or they are
	// met, and gives it a level within the maximum; see enabledForPrereqsOf. It is never saved.
	enabledAsJudged bool
	// featuresJudgedOnly is whether Entity.processFeatures last collected the features of this trait, which the sheet
	// disabled, for the prerequisites that see it enabled alone; see hiddenFromPrereqs. It is never saved.
	featuresJudgedOnly bool
	grant              grantState
	// savedLevel is the level the trait showed, savedCurrentLevel the current level and savedDisabledByPrereqs whether
	// the sheet disabled the trait for unmet prerequisites, as the "calc" object of the file the trait was loaded from
	// recorded them. They are only kept by a load that asks for them (see NewEntityFromFileWithSavedCalc) and only read
	// by StringWithSavedCalc.
	savedLevel             *fxp.Int
	savedCurrentLevel      *fxp.Int
	savedDisabledByPrereqs bool
}

// TraitData holds the Trait data that is written to disk.
type TraitData struct {
	SourcedID
	Granted *GrantedBy `json:"granted_by,omitempty"`
	TraitEditData
	ThirdParty map[string]any `json:"third_party,omitempty"`
	Children   []*Trait       `json:"children,omitempty"` // Only for containers
	parent     *Trait
}

// TraitEditData holds the Trait data that can be edited by the UI detail editor.
type TraitEditData struct {
	TraitSyncData
	VTTNotes     string            `json:"vtt_notes,omitzero"`
	UserDesc     string            `json:"userdesc,omitzero"`
	Replacements map[string]string `json:"replacements,omitempty"`
	Modifiers    []*TraitModifier  `json:"modifiers,omitempty"`
	SelfControl  selfctrl.Roll     `json:"cr,omitzero"`
	Frequency    frequency.Roll    `json:"frequency,omitzero"`
	Disabled     bool              `json:"disabled,omitzero"`

	// NameableLinks maps the ID of each modifier with links to a map of its codes to the codes of this trait's that
	// answer them.
	NameableLinks map[tid.TID]map[string]string `json:"nameable_links,omitempty"`

	ItemSwitch
	preconfigurable
	choiceGrouping
	TraitNonContainerOnlyEditData
	TraitContainerSyncData
}

// TraitNonContainerOnlyEditData holds the Trait data that is only applicable to traits that aren't containers.
type TraitNonContainerOnlyEditData struct {
	TraitNonContainerSyncData
	Levels           fxp.Int     `json:"levels,omitzero"`
	Study            []*Study    `json:"study,omitempty"`
	StudyHoursNeeded study.Level `json:"study_hours_needed,omitzero"`
}

// TraitSyncData holds the Trait sync data that is common to both containers and non-containers.
type TraitSyncData struct {
	NodeSyncData
	Prereq         *PrereqList         `json:"prereqs,omitzero"`
	SelfControlAdj selfctrl.Adjustment `json:"cr_adj,omitzero"`
}

// TraitNonContainerSyncData holds the Trait sync data that is only applicable to traits that aren't containers.
type TraitNonContainerSyncData struct {
	BasePoints     fxp.Int   `json:"base_points,omitzero"`
	PointsPerLevel fxp.Int   `json:"points_per_level,omitzero"`
	MaxLevels      string    `json:"max_levels,omitzero"`
	Weapons        []*Weapon `json:"weapons,omitempty"`
	Features       Features  `json:"features,omitempty"`
	RoundCostDown  bool      `json:"round_down,omitzero"`
	CanLevel       bool      `json:"can_level,omitzero"`
}

// TraitContainerSyncData holds the Trait sync data that is only applicable to traits that are containers.
type TraitContainerSyncData struct {
	Ancestry         string         `json:"ancestry,omitzero"`
	TemplatePicker   TemplatePicker `json:"template_picker,omitzero"`
	ContainerType    container.Type `json:"container_type,omitzero"`
	AlternativeSlots int            `json:"alternative_slots,omitzero"`
}

// NewTraitsFromFile loads a Trait list from a file.
func NewTraitsFromFile(fileSystem fs.FS, filePath string) ([]*Trait, error) {
	return loadRows[*Trait](fileSystem, filePath, TraitListDataKind)
}

// SaveTraits writes the Trait list to the file as JSON.
func SaveTraits(traits []*Trait, filePath string) error {
	return saveRows(filePath, TraitListDataKind, traits)
}

// NewTrait creates a new Trait.
func NewTrait(owner DataOwner, parent *Trait, isContainer bool) *Trait {
	var t Trait
	t.TID = tid.MustNewTID(traitKind(isContainer))
	t.parent = parent
	t.owner = owner
	t.Name = t.Kind()
	t.SetOpen(isContainer)
	return &t
}

// NewTraitChoiceContainer creates a new template choice container for traits.
func NewTraitChoiceContainer(owner DataOwner, parent *Trait) *Trait {
	t := NewTrait(owner, parent, true)
	t.TemplatePicker = newTemplateChoicePicker()
	t.Name = t.Kind()
	return t
}

func (t *Trait) canPickSeparately() bool {
	return t.Container() && t.ContainerType == container.Group && t.TemplatePicker.IsZero()
}

func (t *Trait) canBecomeTemplateChoiceContainer() bool {
	return t.ContainerType == container.Group
}

func (t *Trait) templateChoiceContainerExclusions() []string {
	var list []string
	if t.VTTNotes != "" {
		list = append(list, i18n.Text("VTT notes"))
	}
	if len(t.Tags) != 0 {
		list = append(list, i18n.Text("tags"))
	}
	if len(t.Modifiers) != 0 {
		list = append(list, i18n.Text("modifiers"))
	}
	if t.SelfControl != selfctrl.None || t.SelfControlAdj != selfctrl.NoAdjustment {
		list = append(list, i18n.Text("self-control roll"))
	}
	if t.Frequency != frequency.None {
		list = append(list, i18n.Text("frequency of appearance"))
	}
	if t.Preconfigured {
		list = append(list, i18n.Text("preconfigured mark"))
	}
	if t.IsDisabled() {
		list = append(list, i18n.Text("disabled state"))
	}
	if t.SwitchedOn {
		list = append(list, i18n.Text("switched on state"))
	}
	if !t.Prereq.IsZero() {
		list = append(list, i18n.Text("prerequisites"))
	}
	return list
}

// clearTemplateChoiceContainerExclusions also makes the container a plain group. The container type means nothing to a
// container that dissolves into the choices made from it, and only a group may become a choice container anyway.
func (t *Trait) clearTemplateChoiceContainerExclusions() {
	if t.ContainerType != container.Group {
		t.ContainerType = container.Group
		t.ClearUnusedFieldsForType()
	}
	t.VTTNotes = ""
	t.Tags = nil
	t.Modifiers = nil
	t.NameableLinks = nil
	t.SelfControl = selfctrl.None
	t.SelfControlAdj = selfctrl.NoAdjustment
	t.Frequency = frequency.None
	t.Preconfigured = false
	t.SetDisabled(false)
	t.SwitchedOn = false
	t.Prereq = nil
}

func (t *Trait) clearStudy() {
	t.Study = nil
	t.StudyHoursNeeded = study.Standard
}

// ClearUserDesc removes the user descriptions of the traits among the nodes and their children. A user description is
// the user's own note on a trait of their character sheet, so it only means something there. The copy of a trait a
// grant holds is left alone, since it only ever reaches a sheet.
func ClearUserDesc[T Node[T]](nodes ...T) {
	Traverse(func(node T) bool {
		if t, ok := any(node).(*Trait); ok {
			t.UserDesc = ""
		}
		return false
	}, false, false, nodes...)
}

func traitKind(isContainer bool) byte {
	if isContainer {
		return kinds.TraitContainer
	}
	return kinds.Trait
}

// ID returns the local ID of this data.
func (t *Trait) ID() tid.TID {
	return t.TID
}

// Container returns true if this is a container.
func (t *Trait) Container() bool {
	return tid.IsKind(t.TID, kinds.TraitContainer)
}

// HasChildren returns true if this node has children.
func (t *Trait) HasChildren() bool {
	return t.Container() && len(t.Children) > 0
}

// NodeChildren returns the children of this node, if any.
func (t *Trait) NodeChildren() []*Trait {
	return t.Children
}

// SetChildren sets the children of this node.
func (t *Trait) SetChildren(children []*Trait) {
	t.Children = children
}

// Parent returns the parent.
func (t *Trait) Parent() *Trait {
	return t.parent
}

// SetParent sets the parent.
func (t *Trait) SetParent(parent *Trait) {
	t.parent = parent
}

// IsOpen returns true if this node is currently open.
func (t *Trait) IsOpen() bool {
	return IsNodeOpen(t)
}

// SetOpen sets the current open state for this node.
func (t *Trait) SetOpen(open bool) {
	SetNodeOpen(t, open)
}

// Clone implements Node.
func (t *Trait) Clone(from LibraryFile, owner DataOwner, parent *Trait, mode CloneMode) *Trait {
	other := NewTrait(owner, parent, t.Container())
	other.AdjustSource(from, t.SourcedID, mode)
	other.SetOpen(t.IsOpen())
	other.ThirdParty = t.ThirdParty
	other.copyFrom(other, &t.TraitEditData, false, mode)
	other.Granted = cloneGrantedBy(t.Granted, t, other)
	PropagateNodeNoteClosedState(t, other)
	if t.HasChildren() {
		other.Children = make([]*Trait, 0, len(t.Children))
		for _, child := range t.Children {
			other.Children = append(other.Children, child.Clone(from, owner, other, mode))
		}
	}
	return other
}

// MarshalJSONTo implements json.MarshalerTo. For a leveled trait, the "calc" object records both the level the trait
// shows, bonuses included, whether or not it is in effect, and its current level, which is zero while it is not.
func (t *Trait) MarshalJSONTo(enc *jsontext.Encoder) error {
	type calc struct {
		Points              fxp.Int  `json:"points"`
		UnsatisfiedReason   string   `json:"unsatisfied_reason,omitzero"`
		PrereqContradiction string   `json:"prereq_contradiction,omitzero"`
		ResolvedNotes       string   `json:"resolved_notes,omitzero"`
		Level               *fxp.Int `json:"level,omitzero"`
		CurrentLevel        *fxp.Int `json:"current_level,omitzero"`
	}
	t.ClearUnusedFieldsForType()
	slices.Sort(t.Tags)
	data := &t.TraitData
	if t.Granted != nil && omitCalc(enc) {
		data = withoutGrantDetails(data)
	}
	return marshalNodeData(enc, data, func() *calc {
		// The "calc" object is always written, even when empty.
		unsatisfiedReason, contradiction := t.PrereqStatus()
		c := &calc{
			Points:              t.AdjustedPoints(nil),
			UnsatisfiedReason:   unsatisfiedReason,
			PrereqContradiction: contradiction,
			ResolvedNotes:       resolvedNotesFor(t.ResolveLocalNotes(), t.LocalNotes),
		}
		if t.IsLeveled() {
			shown := t.internalCurrentLevel(nil)
			c.Level = &shown
			level := t.CurrentLevel()
			c.CurrentLevel = &level
		}
		return c
	})
}

// UnmarshalJSONFrom implements json.UnmarshalerFrom.
func (t *Trait) UnmarshalJSONFrom(dec *jsontext.Decoder) error {
	var localData struct {
		TraitData
		// Old data fields
		Type         string   `json:"type"`
		ExprNotes    string   `json:"notes"`
		Categories   []string `json:"categories"`
		Mental       bool     `json:"mental"`
		Physical     bool     `json:"physical"`
		Social       bool     `json:"social"`
		Exotic       bool     `json:"exotic"`
		Supernatural bool     `json:"supernatural"`
		IsOpen       bool     `json:"open"`
		// Written for third parties and normally ignored on load; see keepSavedCalc.
		Calc jsontext.Value `json:"calc"`
	}
	if err := json.UnmarshalDecode(dec, &localData); err != nil {
		return err
	}
	open := fixupLegacyTID(&localData.TID, localData.Type, traitKind, kinds.Trait, kinds.TraitContainer) &&
		localData.IsOpen
	t.TraitData = localData.TraitData
	t.Modifiers = dropNilNodes(t.Modifiers)
	t.Weapons = dropNilNodes(t.Weapons)
	// A load that keeps the saved calc never attaches the trait, yet its title shows its modifiers.
	AttachModifiers(t, t.Modifiers)
	if keepSavedCalc(dec) {
		saved := savedCalc[savedTraitCalc](localData.Calc)
		t.savedLevel = saved.Level
		t.savedCurrentLevel = saved.CurrentLevel
		t.savedDisabledByPrereqs = strings.HasSuffix(saved.UnsatisfiedReason, disabledByPrereqsNote())
	}
	t.Replacements = nameable.Normalize(t.Replacements)
	migrateLegacyText(&t.LocalNotes, localData.ExprNotes)
	if !t.Container() {
		if t.Levels < 0 {
			t.Levels = 0
		}
		if t.Levels != 0 || t.PointsPerLevel != 0 {
			t.CanLevel = true
		}
	}
	t.ClearUnusedFieldsForType()
	t.transferOldTypeFlagToTags(i18n.Text("Mental"), localData.Mental)
	t.transferOldTypeFlagToTags(i18n.Text("Physical"), localData.Physical)
	t.transferOldTypeFlagToTags(i18n.Text("Social"), localData.Social)
	t.transferOldTypeFlagToTags(i18n.Text("Exotic"), localData.Exotic)
	t.transferOldTypeFlagToTags(i18n.Text("Supernatural"), localData.Supernatural)
	finishNodeUnmarshal(t, &t.Tags, localData.Categories, open)
	return nil
}

func (t *Trait) transferOldTypeFlagToTags(name string, flag bool) {
	if flag && !slices.Contains(t.Tags, name) {
		t.Tags = append(t.Tags, name)
	}
}

// EffectivelyDisabled returns true if this node or a parent is disabled.
func (t *Trait) EffectivelyDisabled() bool {
	return !t.Enabled()
}

// traitPrereqVerdict is what Entity.processTraitPrereqs decided about a trait's prerequisites in the last pass of a
// recalculation.
type traitPrereqVerdict int8

const (
	// prereqsNotJudged means the trait's prerequisites were not judged, because the trait is disabled, itself or by way
	// of a container above it, so they are moot. It is also every trait's verdict when a recalculation begins.
	prereqsNotJudged traitPrereqVerdict = iota
	// prereqsLeaveEnabled means the trait is left enabled: its prerequisites are met, or the sheet does not enforce
	// them, or the trait is caught in a contradiction among them.
	prereqsLeaveEnabled
	// prereqsDisable means the sheet disables the trait, since it enforces trait prerequisites and this trait's are
	// unmet.
	prereqsDisable
)

// DisabledByPrereqs returns true if this trait is enabled by the user but is being treated as disabled because the
// sheet enforces trait prerequisites and this trait's are unsatisfied. Parents are not consulted.
func (t *Trait) DisabledByPrereqs() bool {
	return t.prereqVerdict == prereqsDisable && !t.IsDisabled()
}

// ContradictedPrereqs returns true if the sheet found this trait caught in a contradiction among the prerequisites,
// such that no choice of traits satisfies them all, and so leaves it enabled although its own may be unsatisfied.
func (t *Trait) ContradictedPrereqs() bool {
	return t.prereqContradicted
}

func (t *Trait) setPrereqVerdict(verdict traitPrereqVerdict) {
	t.prereqVerdict = verdict
}

// resetPrereqVerdict forgets what the sheet decided about this trait's prerequisites, so that a recalculation starts
// from the sheet's data alone.
func (t *Trait) resetPrereqVerdict() {
	t.prereqVerdict = prereqsNotJudged
	t.prereqContradicted = false
	t.disabledIfChecked = false
	t.enforcedMaxLevels = 0
	t.enabledAsJudged = false
}

// selfDisabled returns true if this trait itself is disabled, either by the user, because the sheet enforces
// prerequisites and this trait's are unsatisfied, unless the prerequisites being judged see it enabled (see
// enabledForPrereqsOf), or because the grant that put it on the sheet is not in effect. Parents are not consulted; see
// Enabled for that.
func (t *Trait) selfDisabled() bool {
	return t.IsDisabled() ||
		(t.prereqVerdict == prereqsDisable && !t.enabledForPrereqsOf(EntityFromNode(t).judgingOr(nil))) ||
		t.grantNotInEffect()
}

// enabledForPrereqsOf returns true if the prerequisites of exclude, which may be nil, see the trait enabled, although
// the sheet disabled it for its unmet prerequisites or its level above the maximum: another grant than the one giving
// its details on the sheet gives them as exclude's prerequisites see it (see grantState.viewFor), as which the sheet
// would leave it enabled (see enabledAsJudged).
func (t *Trait) enabledForPrereqsOf(exclude any) bool {
	return exclude != nil && t.enabledAsJudged && t.prereqVerdict == prereqsDisable && t.grant.judged != nil &&
		exclude == t.grant.judgedFor
}

// disabledForPrereqsOf returns true if the prerequisites of exclude, which may be nil, see the trait disabled, unless
// it is caught in a contradiction among the prerequisites: given its details by the grant giving them as exclude's
// prerequisites see it (see grantState.viewFor and Entity.grantsAsJudged), the trait has a level above the maximum the
// sheet enforces (see enforcedMaxLevels), or that grant checks its unmet prerequisites, which the grant giving its
// details treated as met when it was last judged, or which no grant in effect gave it then, and the sheet would then
// disable it (see disabledIfChecked).
func (t *Trait) disabledForPrereqsOf(exclude any) bool {
	if exclude == nil || t.prereqContradicted || (t.enforcedMaxLevels <= 0 && !t.disabledIfChecked) {
		return false
	}
	view := EntityFromNode(t).grantsAsJudged(t).viewFor(exclude)
	if t.enforcedMaxLevels > 0 {
		level := t.Levels
		if view.detail != nil {
			level = view.detail.amount()
		}
		if level > t.enforcedMaxLevels {
			return true
		}
	}
	return t.disabledIfChecked && view.inEffect && !view.bypass
}

// PrereqStatus returns what to show for the trait's prerequisites, in the trait table, the "calc" object and the
// exports alike. unsatisfiedReason is the reason they are unmet, followed by a note when the sheet disabled the trait
// for it or found the trait caught in a contradiction among the prerequisites, and is empty when they are met.
// contradiction explains, for a trait whose own prerequisites are met but which is nonetheless caught in a
// contradiction, that they are met only while other traits whose prerequisites are unmet are left enabled, since
// nothing would otherwise look amiss with the trait. It is empty otherwise, so at most one of the two is set. The two
// are kept apart because whatever shows unsatisfiedReason flags it as an unsatisfied prerequisite, which the
// contradiction is not.
func (t *Trait) PrereqStatus() (unsatisfiedReason, contradiction string) {
	unsatisfiedReason = t.UnsatisfiedReason
	switch {
	case t.DisabledByPrereqs():
		unsatisfiedReason += "\n\n" + disabledByPrereqsNote()
	case t.ContradictedPrereqs() && unsatisfiedReason != "":
		unsatisfiedReason += "\n\n" + i18n.Text("This trait's prerequisites contradict those of other traits, so no choice among them satisfies every one. The traits caught in the contradiction are left enabled rather than disabling any of them.")
	case t.ContradictedPrereqs():
		contradiction = i18n.Text("This trait's prerequisites are met only while other traits whose prerequisites are unmet are left enabled: they contradict one another, so no choice among the traits caught in the contradiction satisfies every one, and all of them are left enabled rather than disabling any of them.")
	}
	return unsatisfiedReason, contradiction
}

// disabledByPrereqsNote returns the note PrereqStatus appends for a trait the sheet disabled for unmet prerequisites.
// A file written before the "calc" object recorded the level a trait shows marks such a trait only with this note (see
// StringWithSavedCalc), so its text must not change.
func disabledByPrereqsNote() string {
	return i18n.Text("The sheet settings disable traits whose prerequisites are unsatisfied, so this trait is treated as disabled until they are met.")
}

// TemplatePickerData implements TemplatePickerProvider.
func (t *TraitContainerSyncData) TemplatePickerData() ([]picker.Type, *TemplatePicker) {
	return picker.TypesForTraits, &t.TemplatePicker
}

// TraitsHeaderData returns the header data information for the given trait column.
func TraitsHeaderData(columnID int) HeaderData {
	var data HeaderData
	switch columnID {
	case TraitDescriptionColumn:
		data.Title = i18n.Text("Trait")
		data.Primary = true
	case TraitPointsColumn:
		data = abbreviatedHeaderData(i18n.Text("Pts"), i18n.Text("Points"))
		data.Less = PointsLessFromString
	case TraitTagsColumn:
		data = tagsHeaderData()
	case TraitReferenceColumn:
		data = pageRefHeaderData()
	case TraitLibSrcColumn:
		data = libSrcHeaderData()
	case TraitSwitchColumn:
		data = switchHeaderData()
	}
	return data
}

// CellData returns the cell data information for the given column.
func (t *Trait) CellData(columnID int, data *CellData) {
	data.Self = t
	data.Dim = !t.Enabled()
	switch columnID {
	case TraitDescriptionColumn:
		data.Type = cell.Text
		var tooltip, overrideTooltip xbytes.InsertBuffer
		data.Primary = t.NameAndLevel(&tooltip)
		var parts []string
		if resolvedSelfControl := t.ResolvedSelfControl(&overrideTooltip); resolvedSelfControl > selfctrl.None {
			parts = append(parts, resolvedSelfControl.ShortString())
		}
		if resolvedFrequency := t.ResolvedFrequency(&overrideTooltip); resolvedFrequency > frequency.None {
			parts = append(parts, resolvedFrequency.ShortString())
		}
		data.Primary += parenthetical(slices.Concat(t.titleNotes(true), parts, t.titleNotes(false)))
		data.Secondary = t.SecondaryText(func(option display.Option) bool { return option.Inline() })
		data.Disabled = t.EffectivelyDisabled()
		data.GrantedBy = grantedByText(t.Granted, &t.grant, nil)
		data.Grants = EntityFromNode(t).grantSummary(t)
		data.UnsatisfiedReason, data.PrereqContradiction = t.PrereqStatus()
		data.UnresolvedChoice = unresolvedModifierChoiceText(t, t.Modifiers)
		data.Tooltip = t.SecondaryText(func(option display.Option) bool { return option.Tooltip() })
		if tooltip.Len() != 0 {
			data.Tooltip = JoinTooltipBlocks(i18n.Text("Trait level adjustments:\n")+
				strings.ReplaceAll(tooltip.String(), "\n", "\n- "), data.Tooltip)
		}
		if overrideTooltip.Len() != 0 {
			data.Tooltip = JoinTooltipBlocks(i18n.Text("Overrides:\n")+
				strings.ReplaceAll(overrideTooltip.String(), "\n", "\n- "), data.Tooltip)
		}
		data.TemplateInfo = t.TemplatePicker.String()
		data.ScriptError = t.scriptError()
		if t.Container() {
			data.InlineTag = t.ContainerType.AltString()
			if t.ContainerType == container.AlternativeAbilities {
				if slots := t.ResolvedAlternativeSlots(); slots > 1 {
					data.InlineTag = fmt.Sprintf("%s x%d", data.InlineTag, slots)
				}
			}
		}
	case TraitPointsColumn:
		// An organizing group is never picked as a whole, so its total means nothing.
		if IsOrganizingGroup(t) {
			break
		}
		var tooltip xbytes.InsertBuffer
		r := t.PointsRange(&tooltip)
		if tooltip.Len() != 0 {
			data.Tooltip = IncludesModifiersFrom() + ":" + tooltip.String()
		}
		fillPointsCell(data, r)
	case TraitTagsColumn:
		fillTagsCell(data, t.Tags)
	case TraitReferenceColumn, PageRefCellAlias:
		fillPageRefCell(data, t.PageRef, t.PageRefHighlight, t.NameWithReplacements)
	case TraitLibSrcColumn:
		fillLibSrcCell(data, t.owner, t)
	case TraitSwitchColumn:
		// Only items with something to switch get a cell; the rest are left blank.
		if t.HasSwitchableFeatures() {
			data.Type = cell.Switch
			data.Name = SwitchCellName()
			data.Checked = t.SwitchedOn
			data.Alignment = align.Middle
			data.Tooltip = SwitchCellTooltip(t.Container())
			// A disabled trait -- or one inside a disabled container -- was dimmed above, which is what the switch cell
			// wants: throwing the switch changes nothing the user can see, since every collection pass skips traits
			// that aren't enabled and ResolvedMaxLevels is only consulted for enabled ones. The cell stays a live
			// switch either way; the dimming is purely visual.
		}
	}
}

// scriptError returns what stops the scripts of the trait's notes and maximum level, and those in the notes of the
// modifiers in effect on it, from producing a result, one per line, each led by the name of its field. A field's name
// is only looked up when it has something to report, since this runs for every row.
func (t *Trait) scriptError() string {
	var lines []string
	if problem := t.LocalNotesScriptError(); problem != "" {
		lines = appendScriptError(lines, i18n.Text("Notes"), problem)
	}
	if problem := t.MaxLevelsScriptError(); problem != "" {
		lines = appendScriptError(lines, i18n.Text("Maximum Level"), problem)
	}
	return strings.Join(appendModifierNotesScriptErrors(lines, t.Modifiers, nil), "\n")
}

// Depth returns the number of parents this node has.
func (t *Trait) Depth() int {
	count := 0
	p := t.parent
	for p != nil {
		count++
		p = p.parent
	}
	return count
}

// DataOwner returns the data owner.
func (t *Trait) DataOwner() DataOwner {
	return t.owner
}

// SetDataOwner sets the data owner and configures any sub-components as needed.
func (t *Trait) SetDataOwner(owner DataOwner) {
	t.owner = owner
	if t.Container() {
		for _, child := range t.Children {
			child.SetDataOwner(owner)
		}
	} else {
		t.AttachWeapons(t.Weapons)
	}
	AttachModifiers(t, t.Modifiers)
}

// IsLeveled returns true if the Trait is capable of having levels.
func (t *Trait) IsLeveled() bool {
	return t.CanLevel && !t.Container()
}

// CurrentLevel returns the current level of the trait, or zero if it is disabled or not leveled.
func (t *Trait) CurrentLevel() fxp.Int {
	if t.Enabled() {
		return t.internalCurrentLevel(nil)
	}
	return 0
}

// levelForPrereqsOf returns the trait's level as the prerequisites of exclude see it: as CurrentLevel does, but without
// the levels grants carried by exclude merged into it, since an item never meets its own prerequisites with what it
// grants.
func (t *Trait) levelForPrereqsOf(exclude any) fxp.Int {
	if t.Enabled() {
		return t.currentLevelExcept(exclude, nil)
	}
	return 0
}

func (t *Trait) internalCurrentLevel(tooltip *xbytes.InsertBuffer) fxp.Int {
	return t.currentLevelExcept(EntityFromNode(t).judgingOr(nil), tooltip)
}

// currentLevelExcept is internalCurrentLevel as the prerequisites of exclude see it, without the levels grants carried
// by exclude merged in; see grantState.applyLevelNotes, grantState.viewFor and Entity.grantsAsJudged.
func (t *Trait) currentLevelExcept(exclude any, tooltip *xbytes.InsertBuffer) fxp.Int {
	if !t.IsLeveled() {
		return 0
	}
	levels := t.Levels
	entity := EntityFromNode(t)
	grants := entity.grantsAsJudged(t)
	if detail := grants.viewFor(exclude).detail; detail != nil {
		levels = detail.amount()
	}
	if t.resolvingLevel {
		// A per-level trait bonus whose leveled owner is this trait -- because the bonus matches the trait's own name,
		// or because two traits adjust each other's level -- would re-enter here while resolving the adjustment. Fall
		// back to the unadjusted level to break the cycle.
		return levels.Max(0)
	}
	t.resolvingLevel = true
	defer func() { t.resolvingLevel = false }()
	var levelAdjustment fxp.Int
	if entity != nil {
		levelAdjustment = entity.TraitBonusFor(t.NameWithReplacements(), t.Tags, tooltip)
	}
	// A level a grant keeps is compared with the trait's own, before the bonuses, which the kept one gets too.
	return (grants.applyLevelNotes(exclude, levels, tooltip, nil, nil) + levelAdjustment).Max(0)
}

// ResolvedMaxLevels returns the maximum level for this trait, resolving the MaxLevels expression (a plain number or an
// embedded script) and applying any matching TraitMaxLevelBonus features. A return value of zero means the trait has no
// maximum level. "This trait" bonuses on this trait or its enabled modifiers apply with or without an owning entity;
// "traits whose name" bonuses are gathered from the owning entity. Bonuses only adjust a maximum the trait already
// declares -- a trait with no maximum stays unlimited no matter what matches it.
func (t *Trait) ResolvedMaxLevels() fxp.Int {
	if !t.IsLeveled() {
		return 0
	}
	base := fxp.Int(0)
	if strings.TrimSpace(t.MaxLevels) != "" {
		base = ResolveToNumber(t.maxLevelsScript())
	}
	// The level driving a per-level bonus comes from the node the bonus is attached to, matching how
	// Entity.processFeatures assigns the leveled owner for trait and trait modifier features.
	adj := newMaxAdjustment()
	addMaxAdjustmentsFrom(&adj, t.ActiveFeatures(), traitsel.ThisTrait, t)
	Traverse(func(mod *TraitModifier) bool {
		addMaxAdjustmentsFrom(&adj, mod.Features.Active(t.SwitchedOn), traitsel.ThisTrait, mod)
		return false
	}, true, true, t.Modifiers...)
	if entity := EntityFromNode(t); entity != nil {
		for _, bonus := range entity.TraitMaxLevelBonusesFor(t.NameWithReplacements(), t.Tags, nil) {
			adj.add(&bonus.MaxUsesModAmount)
		}
	}
	return adj.apply(base)
}

// MaxLevelsScriptError returns what stops the maximum level's script from resolving to a number, or "" when nothing
// does or ResolvedMaxLevels doesn't consult it. Without an entity, only syntax errors are reported.
func (t *Trait) MaxLevelsScriptError() string {
	if !t.IsLeveled() || strings.TrimSpace(t.MaxLevels) == "" {
		return ""
	}
	return NumberScriptError(t.maxLevelsScript())
}

// maxLevelsScript returns what ResolvedMaxLevels resolves the maximum level with.
func (t *Trait) maxLevelsScript() (entity *Entity, self ScriptSelfProvider, text string) {
	return EntityFromNode(t), deferredNewScriptTrait(t), t.MaxLevels
}

// AdjustedPoints returns the total points, taking levels and modifiers into account. Something presenting a choice
// every outcome of which costs the same reports that cost; see PointsRange for one whose outcomes differ. The tooltip
// is accepted so that every node's cost can be asked for the same way, but nothing here ever fills it: no feature
// adds points to a trait the way one can to a skill or a spell, so there are no sources to name.
func (t *Trait) AdjustedPoints(_ *xbytes.InsertBuffer) fxp.Int {
	return t.adjustedPoints(nil)
}

// adjustedPoints is AdjustedPoints with each modifier choice fixed holds a pick for counted as made with it (see
// pointsRange).
func (t *Trait) adjustedPoints(fixed modifierChoicePicks[*TraitModifier]) fxp.Int {
	if t.EffectivelyDisabled() || t.Granted != nil {
		return 0
	}
	if !t.Container() {
		// An open mandatory modifier choice counts as the least it may come to (see PointsRange).
		if r, open := t.modifierChoicePointsRange(fixed, choiceView{}); open {
			return *r.Min
		}
		return t.pointsWith(t.AllModifiers())
	}
	// See pickerContainerPoints for what a container presenting a choice is worth.
	if !t.TemplatePicker.IsZero() {
		if value, settled := t.pointsRange(fixed, choiceView{}).Settled(); settled {
			return value
		}
	}
	// Open choices the traits inside inherit are made for all of them at once, and the container counts as the least of
	// those ways. Past the cap, fixed holds the picks as they stand.
	choices, fixed := t.containerModifierChoices(fixed, choiceView{})
	costs := t.childCosts(fixed, choices, choiceView{}, true)
	values := make([]fxp.Int, len(costs))
	least := fxp.Max
	eachModifierChoicePick(choices, fixed, func(picks modifierChoicePicks[*TraitModifier]) {
		var points fxp.Int
		for i, cost := range costs {
			values[i] = *cost(picks).Min
			points += values[i]
		}
		if t.TemplatePicker.IsZero() && t.ContainerType == container.AlternativeAbilities {
			points = alternativeAbilitiesPoints(values, t.ResolvedAlternativeSlots(), t.RoundCostDown)
		}
		least = min(least, points)
	})
	return least
}

// PointsRange returns the span of point costs this trait may end up being worth, once every choice it or anything
// inside it presents has been made. With no choice left to make, the range is settled and holds the same value
// AdjustedPoints returns. The tooltip is never filled; see AdjustedPoints.
func (t *Trait) PointsRange(_ *xbytes.InsertBuffer) NumericRange {
	return t.pointsRange(nil, choiceView{})
}

// pointsRange is PointsRange seen as view says, with each modifier choice fixed holds a pick for counted as made with
// it, as a container makes the choices among its modifiers for everything inside it.
func (t *Trait) pointsRange(fixed modifierChoicePicks[*TraitModifier], view choiceView) NumericRange {
	if !t.Container() {
		if t.EffectivelyDisabled() || t.Granted != nil {
			return NumericRangeOf(0)
		}
		if r, open := t.modifierChoicePointsRange(fixed, view); open {
			return r
		}
		return NumericRangeOf(t.pointsWith(t.AllModifiers()))
	}
	if t.EffectivelyDisabled() {
		return NumericRangeOf(0)
	}
	if value, settled := settledPickerCost(t.TemplatePicker); settled {
		return NumericRangeOf(value)
	}
	choices, fixed := t.containerModifierChoices(fixed, view)
	costs := t.childCosts(fixed, choices, view, false)
	var spans []NumericRange
	eachModifierChoicePick(choices, fixed, func(picks modifierChoicePicks[*TraitModifier]) {
		ranges := make([]NumericRange, len(costs))
		for i, cost := range costs {
			ranges[i] = cost(picks)
		}
		if t.TemplatePicker.IsZero() && t.ContainerType == container.AlternativeAbilities {
			spans = append(spans, t.alternativeAbilitiesPointsRange(ranges))
		} else {
			// A picker with nothing to pick from, and a container carrying no picker at all, both come back as the
			// total of the children, which is what everything inside a container being taken costs.
			spans = append(spans, pointsRangeForPicker(t.TemplatePicker, ranges))
		}
	})
	return rangeForPickerByCount(newTemplateChoicePicker().Qualifier, spans)
}

// childCosts returns, for each child of this container (each option, for a choice; see TemplateChoiceOptions), what it
// costs with each set of picks for fixed and choices the container makes: pointsRange, or adjustedPoints when adjusted
// is true. A trait's modifiers are laid out just once.
func (t *Trait) childCosts(fixed modifierChoicePicks[*TraitModifier], choices []*TraitModifier, view choiceView, adjusted bool) []func(modifierChoicePicks[*TraitModifier]) NumericRange {
	keys := make(modifierChoicePicks[*TraitModifier], len(fixed)+len(choices))
	maps.Copy(keys, fixed)
	for _, one := range choices {
		keys[one] = nil
	}
	options := TemplateChoiceOptions(t)
	costs := make([]func(modifierChoicePicks[*TraitModifier]) NumericRange, len(options))
	for i, one := range options {
		switch {
		case one.Container() && adjusted:
			costs[i] = func(picks modifierChoicePicks[*TraitModifier]) NumericRange {
				return NumericRangeOf(one.adjustedPoints(picks))
			}
		case one.Container():
			costs[i] = func(picks modifierChoicePicks[*TraitModifier]) NumericRange { return one.pointsRange(picks, view) }
		default:
			costs[i] = one.pointsRangeFor(keys, view)
		}
	}
	return costs
}

// pointsRangeFor returns what this non-container costs with each set of picks for the choices keys holds, as
// pointsRange does.
func (t *Trait) pointsRangeFor(keys modifierChoicePicks[*TraitModifier], view choiceView) func(modifierChoicePicks[*TraitModifier]) NumericRange {
	var ways *modifierChoiceWays[*TraitModifier, *Trait]
	var cost NumericRange
	switch {
	case t.EffectivelyDisabled() || t.Granted != nil:
		cost = NumericRangeOf(0)
	case choicesMade(t, view):
		cost = NumericRangeOf(t.pointsWith(t.AllModifiers()))
	default:
		var open bool
		if ways, open = newModifierChoiceWays(t, t.AllModifiers(), keys, view); !open {
			cost = NumericRangeOf(t.pointsWith(t.AllModifiers()))
		}
	}
	if ways == nil {
		return func(modifierChoicePicks[*TraitModifier]) NumericRange { return cost }
	}
	eval := t.pointsWithEach()
	return func(picks modifierChoicePicks[*TraitModifier]) NumericRange { return ways.rangeOf(picks, eval) }
}

// ModifierChoicePointsRange returns the costs of this non-container trait while a modifier choice is open, or false.
func (t *Trait) ModifierChoicePointsRange() (NumericRange, bool) {
	return t.modifierChoicePointsRange(nil, choiceView{})
}

// modifierChoicePointsRange is ModifierChoicePointsRange seen as view says, with the picks in fixed counted as made.
func (t *Trait) modifierChoicePointsRange(fixed modifierChoicePicks[*TraitModifier], view choiceView) (NumericRange, bool) {
	if choicesMade(t, view) {
		return NumericRange{}, false
	}
	return modifierChoiceRange(t, t.AllModifiers(), fixed, view, t.pointsWithEach())
}

// pointsWith returns the cost of this non-container trait with the given modifiers, at the levels, self-control roll
// and frequency the prerequisites being judged see (see judgedDetail), which are also the levels a "use level from
// owner" modifier is costed at.
func (t *Trait) pointsWith(modifiers []*TraitModifier) fxp.Int {
	levels, selfControl, freq := t.Levels, t.SelfControl, t.Frequency
	if detail := judgedDetail(t); detail != nil {
		if t.IsLeveled() {
			levels = detail.amount()
		}
		selfControl, freq = detail.Trait.SelfControl, detail.Trait.Frequency
	}
	return AdjustedPoints(EntityFromNode(t), t, t.CanLevel, t.BasePoints, levels, t.PointsPerLevel, selfControl, freq,
		modifiers, t.RoundCostDown)
}

// pointsWithEach returns pointsWith as a range, for costing many ways of making choices among the same modifiers: what
// each modifier adjusts the cost by is worked out just once. It takes the trait's levels, self-control roll and
// frequency as they stand rather than as the judged view has them (see judgedDetail), which only a granted row has
// while prerequisites are judged, and nothing costs choices then.
func (t *Trait) pointsWithEach() func([]*TraitModifier) NumericRange {
	entity := EntityFromNode(t)
	adjustments := make(map[*TraitModifier]traitCostAdjustment)
	costOf := func(mod *TraitModifier) traitCostAdjustment {
		adjustment, ok := adjustments[mod]
		if !ok {
			adjustment = costAdjustmentOf(mod, t)
			adjustments[mod] = adjustment
		}
		return adjustment
	}
	return func(modifiers []*TraitModifier) NumericRange {
		return NumericRangeOf(adjustedPointsBy(entity, t.CanLevel, t.BasePoints, t.Levels, t.PointsPerLevel,
			t.SelfControl, t.Frequency, modifiers, t.RoundCostDown, costOf))
	}
}

// containerModifierChoices returns the open mandatory choices among this container's modifiers, and for a choice its
// organizing groups', that fixed holds no pick for, which it makes for everything inside it, and the picks those inside
// are to count: fixed, or past maxModifierChoiceVariants, fixed plus every open choice within the container as made
// with the picks it has.
func (t *Trait) containerModifierChoices(fixed modifierChoicePicks[*TraitModifier], view choiceView) ([]*TraitModifier, modifierChoicePicks[*TraitModifier]) {
	if choicesMade(t, view) {
		return nil, fixed
	}
	// With no choice of its own, each trait inside keeps to the cap alone. A choice's organizing groups make theirs
	// for the options inside them.
	own, _ := openMandatoryModifierChoices(t, t.AllModifiers(), fixed, view)
	if IsTemplateChoiceContainer(t) {
		own = append(own, organizingModifierChoices(t.Children, fixed, view)...)
	}
	if len(own) == 0 {
		return nil, fixed
	}
	most := 1
	var within []*TraitModifier
	Traverse(func(one *Trait) bool {
		open, variants := openMandatoryModifierChoices(one, one.AllModifiers(), fixed, view)
		within = append(within, open...)
		most = max(most, variants)
		return false
	}, false, false, t)
	if most > maxModifierChoiceVariants {
		asTheyStand := make(modifierChoicePicks[*TraitModifier], len(fixed)+len(within))
		maps.Copy(asTheyStand, fixed)
		for _, one := range within {
			asTheyStand[one] = nil
		}
		return nil, asTheyStand
	}
	return own, fixed
}

// organizingModifierChoices returns the open mandatory choices among the modifiers of the organizing groups among the
// children, and those nested in them, asked about on a trait inside so they count as inherited, as options see them.
func organizingModifierChoices(children []*Trait, fixed modifierChoicePicks[*TraitModifier], view choiceView) []*TraitModifier {
	var open []*TraitModifier
	for _, group := range children {
		if pickedSeparately(group) && len(group.Children) != 0 {
			choices, _ := openMandatoryModifierChoices(group.Children[0], group.Modifiers, fixed, view)
			open = append(append(open, choices...), organizingModifierChoices(group.Children, fixed, view)...)
		}
	}
	return open
}

// alternativeAbilitiesPointsRange returns the span of costs a set of alternative abilities may be worth, given the
// ranges of the abilities themselves. Each end is worked out from the matching end of the children's. That is a bound
// rather than an exact answer when a child is itself unsettled, since the cheapest child need not be the cheapest one
// to treat as the primary ability, but alternative abilities never hold template choices in practice.
func (t *Trait) alternativeAbilitiesPointsRange(ranges []NumericRange) NumericRange {
	var result NumericRange
	mins := make([]fxp.Int, 0, len(ranges))
	maxes := make([]fxp.Int, 0, len(ranges))
	noLowerLimit := false
	noUpperLimit := false
	for _, one := range ranges {
		if one.Min == nil {
			noLowerLimit = true
		} else {
			mins = append(mins, *one.Min)
		}
		if one.Max == nil {
			noUpperLimit = true
		} else {
			maxes = append(maxes, *one.Max)
		}
	}
	slots := t.ResolvedAlternativeSlots()
	if !noLowerLimit {
		minimum := alternativeAbilitiesPoints(mins, slots, t.RoundCostDown)
		result.Min = &minimum
	}
	if !noUpperLimit {
		maximum := alternativeAbilitiesPoints(maxes, slots, t.RoundCostDown)
		result.Max = &maximum
	}
	return result
}

// alternativeAbilitiesPoints returns what a set of alternative abilities costs: the slots most expensive of them at
// full price and the rest at a fifth of theirs. values is sorted in place.
func alternativeAbilitiesPoints(values []fxp.Int, slots int, roundCostDown bool) fxp.Int {
	slices.SortFunc(values, func(a, b fxp.Int) int { return cmp.Compare(b, a) })
	slots = min(slots, len(values))
	var points fxp.Int
	for i, v := range values {
		if i < slots {
			points += v
		} else {
			points += fxp.ApplyRounding(v.Mul(fxp.Twenty).Div(fxp.Hundred), roundCostDown)
		}
	}
	return points
}

// AllModifiers returns the modifiers plus any inherited from parents.
func (t *Trait) AllModifiers() []*TraitModifier {
	all := make([]*TraitModifier, len(t.Modifiers))
	copy(all, t.Modifiers)
	p := t.parent
	for p != nil {
		all = append(all, p.Modifiers...)
		p = p.parent
	}
	return all
}

// Enabled returns true if this Trait and all of its parents are enabled. A trait the sheet has disabled for
// unsatisfied prerequisites (see SheetSettings.EnforceTraitPrereqs) counts as disabled here, just as one the user
// disabled does, unless the prerequisites being judged see it enabled (see enabledForPrereqsOf).
func (t *Trait) Enabled() bool {
	for p := t; p != nil; p = p.parent {
		if p.selfDisabled() {
			return false
		}
	}
	return true
}

// IsDisabled implements Disableable.
func (t *TraitEditData) IsDisabled() bool {
	return t.Disabled
}

// SetDisabled implements Disableable.
func (t *TraitEditData) SetDisabled(disabled bool) {
	t.Disabled = disabled
}

// NameWithReplacements returns the name with any replacements applied.
func (t *Trait) NameWithReplacements() string {
	return nameable.Apply(t.Name, t.Replacements)
}

// ResolveSelector resolves a trait-scoped multi-state field, applying any SelectorOverride features that target the
// given field and match this trait, less those Entity.excludedWhileJudging leaves out. base is the field's intrinsic
// value. When more than one override matches, the winner is chosen by the override-resolution ladder (priority, then
// specificity), and, if tooltip is non-nil, the full contest is reported.
func (t *Trait) ResolveSelector(field selector.Field, base string, tooltip *xbytes.InsertBuffer) string {
	entity := EntityFromNode(t)
	if entity == nil {
		return base
	}
	var candidates []OverrideCandidate[string]
	for _, override := range entity.bonusFeatures().selectorOverrides {
		if override.Field == field && !entity.excludedWhileJudging(override.Owner()) && override.MatchesTrait(t) {
			candidates = append(candidates, OverrideCandidate[string]{Value: override.Value, Override: override})
		}
	}
	return ResolveOverride(base, candidates, func(s string) string { return s }, tooltip)
}

// ResolvedFrequency returns the trait's frequency of appearance after applying any matching selector override, as the
// prerequisites being judged see it (see judgedDetail).
func (t *Trait) ResolvedFrequency(tooltip *xbytes.InsertBuffer) frequency.Roll {
	freq := t.Frequency
	if detail := judgedDetail(t); detail != nil {
		freq = detail.Trait.Frequency
	}
	return frequencyFromStateKey(t.ResolveSelector(selector.TraitFrequency, frequencyStateKey(freq), tooltip))
}

// ResolvedSelfControl returns the trait's self-control roll after applying any matching selector override, as the
// prerequisites being judged see it (see judgedDetail).
func (t *Trait) ResolvedSelfControl(tooltip *xbytes.InsertBuffer) selfctrl.Roll {
	roll := t.SelfControl
	if detail := judgedDetail(t); detail != nil {
		roll = detail.Trait.SelfControl
	}
	return selfControlRollFromStateKey(t.ResolveSelector(selector.TraitSelfControlRoll, selfControlRollStateKey(roll),
		tooltip))
}

// ResolvedSelfControlAdjustment returns the trait's self-control adjustment after applying any matching selector
// override.
func (t *Trait) ResolvedSelfControlAdjustment(tooltip *xbytes.InsertBuffer) selfctrl.Adjustment {
	return selfctrl.ExtractAdjustment(t.ResolveSelector(selector.TraitSelfControlAdjustment,
		t.SelfControlAdj.Key(), tooltip))
}

// mayTakeMerchantPenalty returns true if the trait's self-control adjustment is a major cost of living increase, which
// calls for a Merchant penalty, or would be with some of the selector overrides left out, as the prerequisites being
// judged leave some out (see ResolveSelector): its own adjustment or the value of an override that targets it is one.
func (t *Trait) mayTakeMerchantPenalty() bool {
	if t.SelfControlAdj.EnsureValid() == selfctrl.MajorCostOfLivingIncrease {
		return true
	}
	if entity := EntityFromNode(t); entity != nil {
		for _, override := range entity.features.selectorOverrides {
			if override.Field == selector.TraitSelfControlAdjustment &&
				selfctrl.ExtractAdjustment(override.Value) == selfctrl.MajorCostOfLivingIncrease &&
				override.MatchesTrait(t) {
				return true
			}
		}
	}
	return false
}

// LocalNotesWithReplacements returns the local notes with any replacements applied.
func (t *Trait) LocalNotesWithReplacements() string {
	return nameable.Apply(t.LocalNotes, t.Replacements)
}

// UserDescWithReplacements returns the user description with any replacements applied, as the prerequisites being
// judged see it (see judgedDetail).
func (t *Trait) UserDescWithReplacements() string {
	desc := t.UserDesc
	if detail := judgedDetail(t); detail != nil {
		desc = detail.Trait.UserDesc
	}
	return nameable.Apply(desc, t.Replacements)
}

// String implements fmt.Stringer.
func (t *Trait) String() string {
	return t.NameAndLevel(nil) + parenthetical(t.TitleNotes())
}

// TitleNotes returns the title notes of the trait and its enabled modifiers, including the names of those shown in the
// title, with those placed before the built-in parts first.
func (t *Trait) TitleNotes() []string {
	return append(t.titleNotes(true), t.titleNotes(false)...)
}

func (t *Trait) titleNotes(before bool) []string {
	return modifierTitleNotes(appendTitleNotes(nil, t.Replacements, before, t.Features), before, t.Modifiers,
		func(mod *TraitModifier) Features { return mod.Features })
}

// StringWithSavedCalc returns what String returned when the trait was last saved: its name and, when it is leveled, the
// level its file's "calc" object recorded it as showing, which includes the level bonuses that were in effect at the
// time, whether or not the trait was. It is for a trait loaded by one of the loaders that keep the saved calc
// (NewEntityFromFileWithSavedCalc and its counterpart for templates), whose entity, if it has one, has not been
// recalculated and so cannot resolve those bonuses itself. A trait loaded any other way, or from a file written before
// any level was recorded, falls back to its unadjusted level. A file written when only the current level was recorded,
// which is zero for a trait not in effect, is read as that level unless the user disabled the trait or a container
// above it, or the file records that the sheet disabled one of them for unmet prerequisites, or the trait is a granted
// one at level zero, whose grant may not have been in effect, since String shows the level such a trait would have;
// those fall back too. The title notes follow, as they do in String, though a modifier shown there that takes its level
// from the trait shows the trait's level without bonuses.
func (t *Trait) StringWithSavedCalc() string {
	if !t.IsLeveled() {
		return t.NameWithReplacements() + parenthetical(t.TitleNotes())
	}
	level := t.Levels.Max(0)
	switch {
	case t.savedLevel != nil:
		level = *t.savedLevel
	case t.savedCurrentLevel != nil && !userDisabled(t) && !t.disabledByPrereqsWhenSaved() &&
		(*t.savedCurrentLevel != 0 || t.Granted == nil):
		level = *t.savedCurrentLevel
	}
	return t.NameWithReplacements() + " " + level.String() + parenthetical(t.TitleNotes())
}

// disabledByPrereqsWhenSaved returns true if the file the trait was loaded from records that the sheet disabled it, or
// a container above it, for unmet prerequisites.
func (t *Trait) disabledByPrereqsWhenSaved() bool {
	for p := t; p != nil; p = p.parent {
		if p.savedDisabledByPrereqs {
			return true
		}
	}
	return false
}

// NameAndLevel returns the name and level of the trait.
func (t *Trait) NameAndLevel(tooltip *xbytes.InsertBuffer) string {
	var buffer strings.Builder
	buffer.WriteString(t.NameWithReplacements())
	if t.IsLeveled() {
		buffer.WriteByte(' ')
		buffer.WriteString(t.internalCurrentLevel(tooltip).String())
	}
	return buffer.String()
}

// Notes returns the local notes.
func (t *Trait) Notes() string {
	return t.ResolveLocalNotes()
}

// ResolveLocalNotes resolves the local notes, running any embedded scripts to get the final result.
func (t *Trait) ResolveLocalNotes() string {
	return resolveFieldText(t.localNotesScripts())
}

// LocalNotesScriptError returns what stops the scripts in the local notes from producing a result, one per line, or ""
// when nothing does. Without an entity, only syntax errors are reported.
func (t *Trait) LocalNotesScriptError() string {
	return textScriptError(t.localNotesScripts())
}

// localNotesScripts returns what ResolveLocalNotes resolves the scripts of the local notes with.
func (t *Trait) localNotesScripts() (entity *Entity, self ScriptSelfProvider, text string, field *scriptField) {
	return textFieldScripts(t.LocalNotesWithReplacements(), func() (*Entity, ScriptSelfProvider, *scriptField) {
		return EntityFromNode(t), deferredNewScriptTrait(t),
			&scriptField{shown: t.LocalNotes, replacements: t.Replacements}
	})
}

// ActiveFeatures returns the features of this trait that currently take effect, i.e. all of them except any switchable
// ones while the trait's switch is off. Features of the trait's modifiers are not included.
func (t *Trait) ActiveFeatures() Features {
	return t.Features.Active(t.SwitchedOn)
}

// HasSwitchableFeatures implements FeatureSwitcher.
func (t *Trait) HasSwitchableFeatures() bool {
	if !t.Container() && t.Features.AnySwitchable() {
		return true
	}
	return anyModifierSwitchable(t.Modifiers, func(mod *TraitModifier) Features { return mod.Features })
}

// TagList returns the list of tags.
func (t *Trait) TagList() []string {
	return t.Tags
}

// RatedStrength always returns 0 for traits.
func (t *Trait) RatedStrength() fxp.Int {
	return 0
}

// WeaponOwner implements WeaponHolder.
func (t *Trait) WeaponOwner() WeaponOwner {
	return t
}

// AttachWeapons implements WeaponHolder.
func (t *Trait) AttachWeapons(list []*Weapon) {
	for _, w := range list {
		w.SetOwner(t)
	}
}

// weaponsInPlay returns the trait's weapons together with those of its enabled modifiers, which belong to the trait too.
// Only the trait's own slice is ever returned as is, so the result is for reading.
func (t *Trait) weaponsInPlay() []*Weapon {
	return appendModifierWeapons(slices.Clip(t.Weapons), t.Modifiers,
		func(mod *TraitModifier) []*Weapon { return mod.Weapons })
}

// NameableReplacements returns the replacements to be used with Nameables.
func (t *Trait) NameableReplacements() map[string]string {
	if t == nil {
		return nil
	}
	return t.Replacements
}

// FillWithNameableKeys adds any nameable keys found to the provided map.
func (t *Trait) FillWithNameableKeys(m, existing map[string]string) {
	if existing == nil {
		existing = t.Replacements
	}
	nameable.Extract(
		m, existing,
		t.Name,
		t.LocalNotes,
		t.UserDesc,
	)
	if t.Prereq != nil {
		t.Prereq.FillWithNameableKeys(m, existing)
	}
	for _, one := range t.Features {
		one.FillWithNameableKeys(m, existing)
	}
	for _, one := range t.Weapons {
		one.FillWithNameableKeys(m, existing)
	}
	fillWithModifierNameableKeys(t.Modifiers, m, existing)
}

// ApplyNameableKeys replaces any nameable keys found with the corresponding values in the provided map, keeping the
// replacements held for disabled modifiers (see ownerNameableReplacements).
func (t *Trait) ApplyNameableKeys(m map[string]string) {
	t.Replacements = ownerNameableReplacements(t, t.Replacements, m)
}

// ActiveModifierFor returns the first modifier that matches the name (case-insensitive).
func (t *Trait) ActiveModifierFor(name string) *TraitModifier {
	return activeModifierFor(t.Modifiers, name)
}

// ModifierNotes returns the notes due to modifiers, including the self-control and frequency rolls, if any.
func (t *Trait) ModifierNotes() string {
	return t.ModifierNotesIncluding(true, true)
}

// ModifierNotesIncluding returns the notes due to modifiers. The self-control roll and frequency roll lines may be
// individually suppressed, for export templates that emit those rolls separately via the CR and FR fields.
func (t *Trait) ModifierNotesIncluding(includeSelfControl, includeFrequency bool) string {
	var lines []string
	if resolvedSelfControl := t.ResolvedSelfControl(nil); includeSelfControl && resolvedSelfControl != selfctrl.None {
		resolvedAdjustment := t.ResolvedSelfControlAdjustment(nil)
		var buffer strings.Builder
		buffer.WriteString(i18n.Text("Self-Control Roll (CR): "))
		buffer.WriteString(resolvedSelfControl.String())
		if resolvedAdjustment != selfctrl.NoAdjustment {
			buffer.WriteString(", ")
			buffer.WriteString(resolvedAdjustment.Description(resolvedSelfControl))
		}
		lines = append(lines, buffer.String())
	}
	if resolvedFrequency := t.ResolvedFrequency(nil); includeFrequency && resolvedFrequency != frequency.None {
		lines = append(lines, i18n.Text("Frequency Roll (FR): %s", resolvedFrequency))
	}
	if descriptions := modifierDescriptions(t.Modifiers); descriptions != "" {
		lines = append(lines, descriptions)
	}
	if len(lines) == 0 {
		return ""
	}
	return strings.Join(lines, "\n")
}

// SecondaryText returns the "secondary" text: the text displayed below a Trait.
func (t *Trait) SecondaryText(optionChecker func(display.Option) bool) string {
	var buffer strings.Builder
	settings := SheetSettingsFor(EntityFromNode(t))
	if optionChecker(settings.UserDescriptionDisplay) {
		if userDesc := t.UserDescWithReplacements(); userDesc != "" {
			buffer.WriteString(userDesc)
		}
	}
	if optionChecker(settings.ModifiersDisplay) {
		txtutil.AppendStringOntoNewLine(&buffer, t.ModifierNotes())
	}
	if optionChecker(settings.NotesDisplay) {
		txtutil.AppendStringOntoNewLine(&buffer, strings.TrimSpace(t.Notes()))
		txtutil.AppendStringOntoNewLine(&buffer, StudyHoursProgressText(ResolveStudyHours(t.Study), t.StudyHoursNeeded, false))
	}
	return buffer.String()
}

// HasTag returns true if 'tag' is present in 'tags'. This check ignores case and matches either a whole tag or one of
// the colon-separated subsets within a tag.
func HasTag(tag string, tags []string) bool {
	tag = strings.TrimSpace(tag)
	for _, one := range tags {
		if strings.EqualFold(tag, strings.TrimSpace(one)) {
			return true
		}
		for part := range strings.SplitSeq(one, ":") {
			if strings.EqualFold(tag, strings.TrimSpace(part)) {
				return true
			}
		}
	}
	return false
}

// CombineTags combines multiple tags into a single string.
func CombineTags(tags []string) string {
	return strings.Join(tags, ", ")
}

// ExtractTags from a combined tags string.
func ExtractTags(tags string) []string {
	var list []string
	for one := range strings.SplitSeq(tags, ",") {
		if one = strings.TrimSpace(one); one != "" {
			list = append(list, one)
		}
	}
	return list
}

// AdjustedPoints returns the total points, taking levels and modifiers into account. 'entity' and 'trait' may be nil.
// 'trait' is only used to resolve the level of "use level from owner" modifiers; the modifiers themselves are left
// untouched, since the list may contain modifiers inherited from parent containers, which belong to those parents.
func AdjustedPoints(entity *Entity, trait *Trait, canLevel bool, basePoints, levels, pointsPerLevel fxp.Int, cr selfctrl.Roll, fr frequency.Roll, modifiers []*TraitModifier, roundCostDown bool) fxp.Int {
	return adjustedPointsBy(entity, canLevel, basePoints, levels, pointsPerLevel, cr, fr, modifiers, roundCostDown,
		func(mod *TraitModifier) traitCostAdjustment { return costAdjustmentOf(mod, trait) })
}

// traitCostAdjustment is what a trait modifier adjusts a trait's cost by.
type traitCostAdjustment struct {
	amount fxp.Fraction
	kind   emweight.Value
}

// costAdjustmentOf returns what the modifier adjusts the trait's cost by.
func costAdjustmentOf(mod *TraitModifier, trait *Trait) traitCostAdjustment {
	return traitCostAdjustment{amount: mod.CostModifierForTrait(trait), kind: mod.CostModifierType()}
}

// adjustedPointsBy is AdjustedPoints with what each modifier adjusts the cost by given by costOf.
func adjustedPointsBy(entity *Entity, canLevel bool, basePoints, levels, pointsPerLevel fxp.Int, cr selfctrl.Roll, fr frequency.Roll, modifiers []*TraitModifier, roundCostDown bool, costOf func(*TraitModifier) traitCostAdjustment) fxp.Int {
	if !canLevel {
		levels = 0
		pointsPerLevel = 0
	}
	baseLim := fxp.Fraction{Denominator: fxp.One}
	levelLim := fxp.Fraction{Denominator: fxp.One}
	baseEnh := fxp.Fraction{Denominator: fxp.One}
	levelEnh := fxp.Fraction{Denominator: fxp.One}
	multiplier := fxp.Fraction{
		Numerator:   cr.Multiplier().Mul(fr.Multiplier()),
		Denominator: fxp.One,
	}
	Traverse(func(mod *TraitModifier) bool {
		adjustment := costOf(mod)
		modifier := adjustment.amount
		switch adjustment.kind {
		case emweight.Addition:
			if mod.Affects == affects.LevelsOnly {
				if canLevel {
					pointsPerLevel += modifier.Value()
				}
			} else {
				basePoints += modifier.Value()
			}
		case emweight.PercentageAdder:
			switch mod.Affects {
			case affects.Total:
				if modifier.Numerator < 0 {
					baseLim = baseLim.Add(modifier)
					levelLim = levelLim.Add(modifier)
				} else {
					baseEnh = baseEnh.Add(modifier)
					levelEnh = levelEnh.Add(modifier)
				}
			case affects.BaseOnly:
				if modifier.Numerator < 0 {
					baseLim = baseLim.Add(modifier)
				} else {
					baseEnh = baseEnh.Add(modifier)
				}
			case affects.LevelsOnly:
				if modifier.Numerator < 0 {
					levelLim = levelLim.Add(modifier)
				} else {
					levelEnh = levelEnh.Add(modifier)
				}
			}
		case emweight.PercentageMultiplier:
			multiplier = multiplier.Mul(modifier).Div(fxp.Fraction{Numerator: fxp.Hundred, Denominator: fxp.One})
		case emweight.Multiplier:
			multiplier = multiplier.Mul(modifier)
		}
		return false
	}, true, true, modifiers...)
	modifiedBasePoints := fxp.Fraction{Numerator: basePoints, Denominator: fxp.One}
	leveledPoints := fxp.Fraction{Numerator: pointsPerLevel.Mul(levels), Denominator: fxp.One}
	if baseEnh.Numerator != 0 || baseLim.Numerator != 0 || levelEnh.Numerator != 0 || levelLim.Numerator != 0 {
		if SheetSettingsFor(entity).UseMultiplicativeModifiers {
			if baseEnh == levelEnh && baseLim == levelLim {
				if baseLim.Value() < -fxp.Eighty {
					baseLim.Numerator = -fxp.Eighty
					baseLim.Denominator = fxp.One
				}
				modifiedBasePoints = modifyPoints(modifyPoints(modifiedBasePoints.Add(leveledPoints), baseEnh), baseLim)
			} else {
				if baseLim.Value() < -fxp.Eighty {
					baseLim.Numerator = -fxp.Eighty
					baseLim.Denominator = fxp.One
				}
				modifiedBasePoints = modifyPoints(modifyPoints(modifiedBasePoints, baseEnh), baseLim)
				if levelLim.Value() < -fxp.Eighty {
					levelLim.Numerator = -fxp.Eighty
					levelLim.Denominator = fxp.One
				}
				leveledPts := modifyPoints(modifyPoints(leveledPoints, levelEnh), levelLim)
				modifiedBasePoints = modifiedBasePoints.Add(leveledPts)
			}
		} else {
			baseMod := baseEnh.Add(baseLim)
			if baseMod.Value() < -fxp.Eighty {
				baseMod.Numerator = -fxp.Eighty
				baseMod.Denominator = fxp.One
			}
			levelMod := levelEnh.Add(levelLim)
			if levelMod.Value() < -fxp.Eighty {
				levelMod.Numerator = -fxp.Eighty
				levelMod.Denominator = fxp.One
			}
			if baseMod == levelMod {
				modifiedBasePoints = modifyPoints(modifiedBasePoints.Add(leveledPoints), baseMod)
			} else {
				modifiedBasePoints = modifyPoints(modifiedBasePoints, baseMod)
				modifiedBasePoints = modifiedBasePoints.Add(modifyPoints(leveledPoints, levelMod))
			}
		}
	} else {
		modifiedBasePoints = modifiedBasePoints.Add(leveledPoints)
	}
	return fxp.ApplyRounding(modifiedBasePoints.Mul(multiplier).Value(), roundCostDown)
}

func modifyPoints(points, modifier fxp.Fraction) fxp.Fraction {
	return points.Add(points.Mul(modifier).Div(fxp.Fraction{Numerator: fxp.Hundred, Denominator: fxp.One}))
}

// Kind returns the kind of data.
func (t *Trait) Kind() string {
	if t.Container() {
		if !t.TemplatePicker.IsZero() {
			return i18n.Text("Trait Choice")
		}
		return i18n.Text("Trait Container")
	}
	return i18n.Text("Trait")
}

// ClearUnusedFieldsForType zeroes out the fields that are not applicable to this type (container vs not-container).
func (t *Trait) ClearUnusedFieldsForType() {
	if !t.canPickSeparately() {
		t.PickSeparately = false
	}
	if t.Container() {
		t.TraitNonContainerOnlyEditData = TraitNonContainerOnlyEditData{}
		if t.ContainerType != container.Ancestry {
			t.Ancestry = ""
		}
		if t.ContainerType != container.AlternativeAbilities {
			t.AlternativeSlots = 0
		} else {
			t.AlternativeSlots = max(t.AlternativeSlots, 1)
		}
	} else {
		t.TraitContainerSyncData = TraitContainerSyncData{}
		t.Children = nil
		if !t.CanLevel {
			t.Levels = 0
			t.PointsPerLevel = 0
			t.MaxLevels = ""
		}
	}
}

// SyncWithSource synchronizes this data with the source.
func (t *Trait) SyncWithSource() {
	syncFromSource(t, func(other *Trait) {
		t.TraitSyncData = other.TraitSyncData
		t.Tags = slices.Clone(other.Tags)
		t.Nameables = nameable.CloneDetails(other.Nameables)
		t.Prereq = other.Prereq.CloneResolvingEmpty(false, true)
		if t.Container() {
			t.TraitContainerSyncData = other.TraitContainerSyncData
		} else {
			t.TraitNonContainerSyncData = other.TraitNonContainerSyncData
			t.Weapons = CloneWeapons(other.Weapons, t, Reference)
			t.Features = other.Features.Clone()
		}
	})
}

// Hash writes this object's contents into the hasher. Note that this only hashes the data that is considered to be
// "source" data, i.e. not expected to be modified by the user after copying from a library.
func (t *Trait) Hash(h hash.Hash) {
	xhash.Num8(h, syncKind(t))
	t.TraitSyncData.hash(h)
	if t.Container() {
		t.TraitContainerSyncData.hash(h)
	} else {
		t.TraitNonContainerSyncData.hash(h)
	}
}

func (t *TraitSyncData) hash(h hash.Hash) {
	t.NodeSyncData.hash(h)
	xhash.Num8(h, t.SelfControlAdj)
	t.Prereq.Hash(h)
}

func (t *TraitNonContainerSyncData) hash(h hash.Hash) {
	xhash.Num64(h, t.BasePoints)
	xhash.Num64(h, t.PointsPerLevel)
	xhash.StringWithLen(h, t.MaxLevels)
	hashList(h, t.Weapons)
	hashList(h, t.Features)
	xhash.Bool(h, t.RoundCostDown)
	xhash.Bool(h, t.CanLevel)
}

func (t *TraitContainerSyncData) hash(h hash.Hash) {
	t.TemplatePicker.Hash(h)
	xhash.Num8(h, t.ContainerType)
	switch t.ContainerType {
	case container.Ancestry:
		xhash.StringWithLen(h, t.Ancestry)
	case container.AlternativeAbilities:
		xhash.Num64(h, t.AlternativeSlots)
	}
}

// ResolvedAlternativeSlots returns the number of children that should be billed at full price when this is an
// Alternative Abilities container, i.e. the number of alternative abilities that can be active simultaneously.
func (t *TraitContainerSyncData) ResolvedAlternativeSlots() int {
	return max(t.AlternativeSlots, 1)
}

// CopyFrom implements EditorData.
func (t *TraitEditData) CopyFrom(other *Trait) {
	t.copyFrom(other, &other.TraitEditData, false, Copy)
}

// NameableReplacements returns the replacements to be used with Nameables.
func (t *TraitEditData) NameableReplacements() map[string]string {
	return t.Replacements
}

// SetNameableReplacements sets the replacements to be used with Nameables.
func (t *TraitEditData) SetNameableReplacements(replacements map[string]string) {
	t.Replacements = replacements
}

// ApplyTo implements EditorData.
func (t *TraitEditData) ApplyTo(other *Trait) {
	other.copyFrom(other, t, true, Copy)
	slices.Sort(other.Tags)
}

// copyFrom copies other into t. isApply distinguishes staging the editor's working copy from committing it back, and
// only affects how an empty Prereq list is resolved. mode controls how nested modifiers and weapons are cloned --
// CopyFrom/ApplyTo above always use Copy, since that's staging or committing the same trait's own data, not producing
// a new one; Clone passes its own mode through.
func (t *TraitEditData) copyFrom(trait *Trait, other *TraitEditData, isApply bool, mode CloneMode) {
	*t = *other
	t.Tags = slices.Clone(other.Tags)
	t.Replacements = maps.Clone(other.Replacements)
	t.Nameables = nameable.CloneDetails(other.Nameables)
	// Each copy is pointed at the trait it belongs to, so that a "use level from owner" modifier can resolve its level.
	t.Modifiers = cloneModifiers(other.Modifiers, trait, mode)
	t.NameableLinks = cloneNameableLinks(other.NameableLinks, other.Modifiers, t.Modifiers)
	// SetTarget() migrates a modifier's legacy replacements into the trait it was pointed at, which isn't the holder of
	// this data when an editor is being populated, so pick up anything it added. This is a no-op when this data is the
	// trait's own, since both maps are then the same one.
	t.Replacements = mergeReplacements(t.Replacements, trait.Replacements)
	t.Prereq = t.Prereq.CloneResolvingEmpty(false, isApply)
	t.Weapons = CloneWeapons(other.Weapons, trait, mode)
	t.Features = other.Features.Clone()
	t.Study = cloneStudyList(other.Study)
}

// CanPreconfigureContainer implements Preconfigurable.
func (t *TraitEditData) CanPreconfigureContainer() bool {
	return true
}

// ModifierList returns the list of modifiers
func (t *Trait) ModifierList() []*TraitModifier {
	return t.Modifiers
}

// SetModifiers sets the list of modifiers
func (t *Trait) SetModifiers(mods []*TraitModifier) {
	AttachModifiers(t, mods)
	t.Modifiers = mods
}

// AddModifiers adds the modifiers to the list.
func (t *Trait) AddModifiers(mods ...*TraitModifier) {
	AttachModifiers(t, mods)
	t.Modifiers = append(t.Modifiers, mods...)
}
