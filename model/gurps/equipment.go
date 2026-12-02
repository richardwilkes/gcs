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
	"fmt"
	"hash"
	"io/fs"
	"maps"
	"slices"
	"strings"

	"github.com/richardwilkes/gcs/v5/model/fxp"
	"github.com/richardwilkes/gcs/v5/model/gurps/enums/cell"
	"github.com/richardwilkes/gcs/v5/model/gurps/enums/display"
	"github.com/richardwilkes/gcs/v5/model/gurps/enums/eqcontainer"
	"github.com/richardwilkes/gcs/v5/model/gurps/enums/equipmentsel"
	"github.com/richardwilkes/gcs/v5/model/gurps/enums/picker"
	"github.com/richardwilkes/gcs/v5/model/gurps/enums/skillsel"
	"github.com/richardwilkes/gcs/v5/model/gurps/enums/wsel"
	"github.com/richardwilkes/gcs/v5/model/kinds"
	"github.com/richardwilkes/gcs/v5/model/nameable"
	"github.com/richardwilkes/gcs/v5/model/txtutil"
	"github.com/richardwilkes/toolbox/v2/i18n"
	"github.com/richardwilkes/toolbox/v2/tid"
	"github.com/richardwilkes/toolbox/v2/xhash"
	"github.com/richardwilkes/toolbox/v2/xstrings"
	"github.com/richardwilkes/unison/enums/align"
)

var (
	_ = assertNode[*Equipment]
	_ = assertModifiableNode[*Equipment]
	_ = assertTemplatePickerNode[*Equipment]
	_ = assertEditorData[*EquipmentEditData]

	_ WeaponOwner               = &Equipment{}
	_ WeaponHolder              = &Equipment{}
	_ LeveledOwner              = &Equipment{}
	_ TechLevelProvider         = &Equipment{}
	_ FeatureSwitcher           = &Equipment{}
	_ TemplatePickerProvider    = &Equipment{}
	_ templateChoiceConvertible = &Equipment{}
	_ groupConvertible          = &Equipment{}

	_ TemplatePickerProvider = &EquipmentData{}
	_ TemplatePickerProvider = &EquipmentEditData{}
	_ TemplatePickerProvider = &EquipmentContainerSyncData{}
)

// Columns that can be used with the equipment method .CellData()
const (
	EquipmentEquippedColumn = iota
	EquipmentQuantityColumn
	EquipmentDescriptionColumn
	_ // Was EquipmentUsesColumn
	EquipmentTLColumn
	EquipmentLCColumn
	EquipmentCostColumn
	EquipmentExtendedCostColumn
	EquipmentWeightColumn
	EquipmentExtendedWeightColumn
	EquipmentTagsColumn
	EquipmentReferenceColumn
	EquipmentLibSrcColumn
	EquipmentSwitchColumn
)

// MaxEquipmentMaxUses is the largest permitted resolved value for an Equipment's maximum uses.
const MaxEquipmentMaxUses = 9999999

// Equipment holds a piece of equipment.
type Equipment struct {
	EquipmentData
	owner             DataOwner
	UnsatisfiedReason string
}

// EquipmentData holds the Equipment data that is written to disk.
type EquipmentData struct {
	SourcedID
	// ContainerType is the kind of container this is, when it is one. It is kept out of the data an editor edits, since
	// no editor changes it: a container changes kind only through a conversion, and an editor opened before one would
	// otherwise put the old kind back when applied.
	ContainerType eqcontainer.Type `json:"container_type,omitzero"`
	EquipmentEditData
	ThirdParty map[string]any `json:"third_party,omitempty"`
	Children   []*Equipment   `json:"children,omitempty"` // Only for containers
	parent     *Equipment
}

// EquipmentEditData holds the Equipment data that can be edited by the UI detail editor.
type EquipmentEditData struct {
	EquipmentSyncData
	EquipmentContainerSyncData
	VTTNotes     string               `json:"vtt_notes,omitzero"`
	Replacements map[string]string    `json:"replacements,omitempty"`
	Modifiers    []*EquipmentModifier `json:"modifiers,omitempty"`
	RatedST      fxp.Int              `json:"rated_strength,omitzero"`
	Quantity     fxp.Int              `json:"quantity"`
	Level        fxp.Int              `json:"level,omitzero"`
	Uses         int                  `json:"uses,omitzero"`
	Equipped     bool                 `json:"equipped,omitzero"`
	Disabled     bool                 `json:"disabled,omitzero"`

	// NameableLinks maps the ID of each modifier with links to a map of its codes to the codes of this equipment's that
	// answer them.
	NameableLinks map[tid.TID]map[string]string `json:"nameable_links,omitempty"`

	ItemSwitch
	preconfigurable
	choiceGrouping
}

// EquipmentSyncData holds the equipment sync data that is common to both containers and non-containers.
type EquipmentSyncData struct {
	Name                   string      `json:"description,omitzero"`
	PageRef                string      `json:"reference,omitzero"`
	PageRefHighlight       string      `json:"reference_highlight,omitzero"`
	LocalNotes             string      `json:"local_notes,omitzero"`
	TechLevel              string      `json:"tech_level,omitzero"`
	LegalityClass          string      `json:"legality_class,omitzero"`
	Tags                   []string    `json:"tags,omitempty"`
	BaseValue              string      `json:"base_value,omitzero"`
	BaseWeight             string      `json:"base_weight,omitzero"`
	MaxUses                int         `json:"max_uses,omitzero"`
	Prereq                 *PrereqList `json:"prereqs,omitzero"`
	Weapons                []*Weapon   `json:"weapons,omitempty"`
	Features               Features    `json:"features,omitempty"`
	WeightIgnoredForSkills bool        `json:"ignore_weight_for_skills,omitzero"`
	nameablesSyncData
}

// EquipmentContainerSyncData holds the equipment sync data that is only applicable to equipment that are containers and
// that an editor may edit. The kind of container is kept in EquipmentData instead.
type EquipmentContainerSyncData struct {
	TemplatePicker TemplatePicker `json:"template_picker,omitzero"`
}

// NewEquipmentFromFile loads an Equipment list from a file.
func NewEquipmentFromFile(fileSystem fs.FS, filePath string) ([]*Equipment, error) {
	return loadRows[*Equipment](fileSystem, filePath, EquipmentListDataKind)
}

// SaveEquipment writes the Equipment list to the file as JSON.
func SaveEquipment(equipment []*Equipment, filePath string) error {
	AdjustEquipmentUsesForSave(equipment)
	return saveRows(filePath, EquipmentListDataKind, equipment)
}

// defaultLegalityClass is the legality class new equipment starts out with.
const defaultLegalityClass = "4"

// NewEquipment creates a new Equipment.
func NewEquipment(owner DataOwner, parent *Equipment, container bool) *Equipment {
	var e Equipment
	e.TID = tid.MustNewTID(equipmentKind(container))
	e.Name = e.Kind()
	e.LegalityClass = defaultLegalityClass
	e.Quantity = fxp.One
	e.Equipped = true
	e.parent = parent
	e.owner = owner
	e.SetOpen(container)
	return &e
}

// NewEquipmentGroup creates a new equipment group: a container that only organizes the equipment it holds, having no
// value, weight or anything else of its own.
func NewEquipmentGroup(owner DataOwner, parent *Equipment) *Equipment {
	e := NewEquipment(owner, parent, true)
	e.ContainerType = eqcontainer.Group
	e.ClearUnusedFieldsForType()
	e.Name = e.Kind()
	return e
}

// NewEquipmentChoiceContainer creates a new template choice container for equipment.
func NewEquipmentChoiceContainer(owner DataOwner, parent *Equipment) *Equipment {
	e := NewEquipmentGroup(owner, parent)
	e.TemplatePicker = newTemplateChoicePicker()
	e.Name = e.Kind()
	return e
}

// IsGroup returns true if this is a group, that is, a container that only organizes the equipment it holds. A template
// choice container for equipment is always a group. A group keeps nothing of its own: no quantity, value, weight or
// modifiers.
func (e *Equipment) IsGroup() bool {
	return e.Container() && e.ContainerType == eqcontainer.Group
}

// IsPhysicalContainer returns true if this is a container that is itself a piece of equipment, such as a backpack,
// with a value, weight and so on of its own in addition to those of the equipment it holds.
func (e *Equipment) IsPhysicalContainer() bool {
	return e.Container() && e.ContainerType == eqcontainer.Container
}

// CanConvertToGroup returns true if this is a container that can be converted to a group.
func (e *Equipment) CanConvertToGroup() bool {
	return e.IsPhysicalContainer()
}

// GroupConversionLosses returns a description of each piece of data this container would lose by being converted to a
// group.
func (e *Equipment) GroupConversionLosses() []string {
	var list []string
	add := func(has bool, what string) {
		if has {
			list = append(list, what)
		}
	}
	add(e.Quantity != fxp.One, i18n.Text("quantity"))
	add(e.BaseValue != "", i18n.Text("value"))
	add(e.BaseWeight != "", i18n.Text("weight"))
	add(e.TechLevel != "", i18n.Text("tech level"))
	// Every new piece of equipment starts out with the default legality class, so only one that was changed from it is
	// worth a warning.
	add(e.LegalityClass != "" && e.LegalityClass != defaultLegalityClass, i18n.Text("legality class"))
	add(e.MaxUses != 0 || e.Uses != 0, i18n.Text("uses"))
	add(e.RatedST != 0, i18n.Text("rated ST"))
	add(e.Level != 0, i18n.Text("level"))
	add(e.WeightIgnoredForSkills, i18n.Text("ignore weight for skills"))
	add(e.SwitchedOn, i18n.Text("switched on state"))
	add(e.Preconfigured, i18n.Text("preconfigured mark"))
	add(!e.Prereq.IsZero(), i18n.Text("prerequisites"))
	add(len(e.Features) != 0, i18n.Text("features"))
	add(len(e.Modifiers) != 0, i18n.Text("modifiers"))
	add(len(e.Weapons) != 0, i18n.Text("weapons"))
	return list
}

// ConvertToGroup converts this container to a group, if it can be, discarding the data GroupConversionLosses describes.
func (e *Equipment) ConvertToGroup() {
	if e.CanConvertToGroup() {
		e.ContainerType = eqcontainer.Group
		e.ClearUnusedFieldsForType()
	}
}

// CanConvertToPhysicalContainer returns true if this is a group, other than a template choice container, that can be
// converted to a physical container. Nothing is lost by doing so.
func (e *Equipment) CanConvertToPhysicalContainer() bool {
	return e.IsGroup() && e.TemplatePicker.IsZero()
}

// ConvertToPhysicalContainer converts this group to a physical container, if it can be. The container starts out with
// no value or weight of its own, and with the legality class new equipment starts out with, which converting to a group
// removes without a warning. A physical container is picked as a unit, so its flag to pick from it separately goes.
func (e *Equipment) ConvertToPhysicalContainer() {
	if e.CanConvertToPhysicalContainer() {
		e.ContainerType = eqcontainer.Container
		e.PickSeparately = false
		if e.LegalityClass == "" {
			e.LegalityClass = defaultLegalityClass
		}
	}
}

func (e *Equipment) canPickSeparately() bool {
	return e.IsGroup() && e.TemplatePicker.IsZero()
}

func (e *Equipment) canBecomeTemplateChoiceContainer() bool {
	return e.IsGroup()
}

// templateChoiceContainerExclusions describes what a group may hold that a choice container can't. A choice container
// is replaced by the options chosen from it, which keep their own equipped state.
func (e *Equipment) templateChoiceContainerExclusions() []string {
	var list []string
	if e.VTTNotes != "" {
		list = append(list, i18n.Text("VTT notes"))
	}
	if len(e.Tags) != 0 {
		list = append(list, i18n.Text("tags"))
	}
	if !e.Equipped {
		list = append(list, i18n.Text("unequipped state"))
	}
	return list
}

// clearTemplateChoiceContainerExclusions also makes the container a group, clearing everything a group doesn't hold,
// since a choice container only declares the choice and holds the options for it, and so has nothing of its own a
// physical container would.
func (e *Equipment) clearTemplateChoiceContainerExclusions() {
	if e.ContainerType != eqcontainer.Group {
		e.ContainerType = eqcontainer.Group
		e.ClearUnusedFieldsForType()
	}
	e.VTTNotes = ""
	e.Tags = nil
	e.Equipped = true
}

func equipmentKind(container bool) byte {
	if container {
		return kinds.EquipmentContainer
	}
	return kinds.Equipment
}

// ID returns the local ID of this data.
func (e *Equipment) ID() tid.TID {
	return e.TID
}

// Container returns true if this is a container.
func (e *Equipment) Container() bool {
	return tid.IsKind(e.TID, kinds.EquipmentContainer)
}

// HasChildren returns true if this node has children.
func (e *Equipment) HasChildren() bool {
	return e.Container() && len(e.Children) > 0
}

// NodeChildren returns the children of this node, if any.
func (e *Equipment) NodeChildren() []*Equipment {
	return e.Children
}

// SetChildren sets the children of this node.
func (e *Equipment) SetChildren(children []*Equipment) {
	e.Children = children
}

// Parent returns the parent.
func (e *Equipment) Parent() *Equipment {
	return e.parent
}

// SetParent sets the parent.
func (e *Equipment) SetParent(parent *Equipment) {
	e.parent = parent
}

// IsOpen returns true if this node is currently open.
func (e *Equipment) IsOpen() bool {
	return IsNodeOpen(e)
}

// SetOpen sets the current open state for this node.
func (e *Equipment) SetOpen(open bool) {
	SetNodeOpen(e, open)
}

// Clone implements Node.
func (e *Equipment) Clone(from LibraryFile, owner DataOwner, parent *Equipment, mode CloneMode) *Equipment {
	other := NewEquipment(owner, parent, e.Container())
	other.AdjustSource(from, e.SourcedID, mode)
	other.SetOpen(e.IsOpen())
	other.ThirdParty = e.ThirdParty
	other.ContainerType = e.ContainerType
	other.copyFrom(other, &e.EquipmentEditData, false, mode)
	if EntityFromNode(other) == nil {
		// Disabling only means something on a sheet.
		other.SetDisabled(false)
	}
	PropagateNodeNoteClosedState(e, other)
	if e.HasChildren() {
		other.Children = make([]*Equipment, 0, len(e.Children))
		for _, child := range e.Children {
			other.Children = append(other.Children, child.Clone(from, owner, other, mode))
		}
	}
	return other
}

// MarshalJSONTo implements json.MarshalerTo.
func (e *Equipment) MarshalJSONTo(enc *jsontext.Encoder) error {
	type calc struct {
		Value                   fxp.Int     `json:"value"`
		ExtendedValue           fxp.Int     `json:"extended_value"`
		Weight                  fxp.Weight  `json:"weight"`
		ExtendedWeight          fxp.Weight  `json:"extended_weight"`
		ExtendedWeightForSkills *fxp.Weight `json:"extended_weight_for_skills,omitzero"`
		ResolvedNotes           string      `json:"resolved_notes,omitzero"`
		UnsatisfiedReason       string      `json:"unsatisfied_reason,omitzero"`
	}
	e.ClearUnusedFieldsForType()
	slices.Sort(e.Tags)
	return marshalNodeData(enc, &e.EquipmentData, func() *calc {
		// The "calc" object is always written, even when empty.
		defUnits := SheetSettingsFor(EntityFromNode(e)).DefaultWeightUnits
		c := &calc{
			Value:             e.AdjustedValue(),
			ExtendedValue:     e.ExtendedValue(),
			Weight:            e.AdjustedWeight(false, defUnits),
			ExtendedWeight:    e.ExtendedWeight(false, defUnits),
			ResolvedNotes:     resolvedNotesFor(e.ResolveLocalNotes(), e.LocalNotes),
			UnsatisfiedReason: e.UnsatisfiedReason,
		}
		if e.WeightIgnoredForSkills && e.ReallyEquipped() {
			w := e.ExtendedWeight(true, defUnits)
			c.ExtendedWeightForSkills = &w
		}
		return c
	})
}

// UnmarshalJSONFrom implements json.UnmarshalerFrom.
func (e *Equipment) UnmarshalJSONFrom(dec *jsontext.Decoder) error {
	var localData struct {
		EquipmentData
		// Old data fields
		Type       string     `json:"type"`
		ExprNotes  string     `json:"notes"`
		Categories []string   `json:"categories"`
		Value      fxp.Int    `json:"value"`
		Weight     fxp.Weight `json:"weight"`
		IsOpen     bool       `json:"open"`
	}
	if err := json.UnmarshalDecode(dec, &localData); err != nil {
		return err
	}
	open := fixupLegacyTID(&localData.TID, localData.Type, equipmentKind, kinds.Equipment, kinds.EquipmentContainer) &&
		localData.IsOpen
	e.EquipmentData = localData.EquipmentData
	e.Modifiers = dropNilNodes(e.Modifiers)
	e.Weapons = dropNilNodes(e.Weapons)
	// A load that keeps the saved calc never attaches the equipment, yet its title shows its modifiers.
	AttachModifiers(e, e.Modifiers)
	e.Replacements = nameable.Normalize(e.Replacements)
	if e.BaseValue == "" && localData.Value != 0 {
		e.BaseValue = localData.Value.String()
	}
	if e.BaseWeight == "" && localData.Weight != 0 {
		e.BaseWeight = fxp.Pound.Format(localData.Weight)
	}
	migrateLegacyText(&e.LocalNotes, localData.ExprNotes)
	e.ClearUnusedFieldsForType()
	finishNodeUnmarshal(e, &e.Tags, localData.Categories, open)
	return nil
}

// EquipmentHeaderData returns the header data information for the given equipment column.
func EquipmentHeaderData(columnID int, provider EquipmentListProvider, carried, forPage bool) HeaderData {
	var data HeaderData
	// Templates and loot sheets have no entity, so this resolves to the default sheet settings for them, which is where
	// their WeightUnit() comes from as well. It is the one source of the weight units here, so the totals and the
	// column sort order cannot come to use different units.
	settings := SheetSettingsFor(provider.DataOwner().OwningEntity())
	switch columnID {
	case EquipmentEquippedColumn:
		data = imageHeaderData(HeaderCheckmark, i18n.Text("Equipped"),
			i18n.Text("Whether this piece of equipment is equipped or just carried. Items that are not equipped do not apply any features they may normally contribute to the character."))
	case EquipmentQuantityColumn:
		data = abbreviatedHeaderData(i18n.Text("#"), i18n.Text("Quantity"))
		data.Less = fxp.IntLessFromString
	case EquipmentDescriptionColumn:
		data.Title = i18n.Text("Equipment")
		if forPage {
			if carried {
				title := i18n.Text("Carried Equipment")
				if _, ok := provider.(*Template); ok {
					title = i18n.Text("Equipment")
				}
				data.Title, data.Detail = equipmentTotalsTitle(title, provider.CarriedEquipmentList(), settings)
			} else {
				title := i18n.Text("Other Equipment")
				if _, ok := provider.(*Loot); ok {
					title = i18n.Text("Equipment")
				}
				data.Title, data.Detail = equipmentTotalsTitle(title, provider.OtherEquipmentList(), settings)
			}
		}
		data.Primary = true
	case EquipmentTLColumn:
		data = abbreviatedHeaderData(i18n.Text("TL"), i18n.Text("Tech Level"))
	case EquipmentLCColumn:
		data = abbreviatedHeaderData(i18n.Text("LC"), i18n.Text("Legality Class"))
	case EquipmentCostColumn:
		data = imageHeaderData(HeaderCoins, i18n.Text("Value"), i18n.Text("The value of one of these pieces of equipment"))
		data.Less = ValueRangeLessFromString
	case EquipmentExtendedCostColumn:
		data = imageHeaderData(HeaderStackedCoins, i18n.Text("Extended Value"),
			i18n.Text("The value of all of these pieces of equipment, plus the value of any contained equipment"))
		data.Less = ValueRangeLessFromString
	case EquipmentWeightColumn:
		data = imageHeaderData(HeaderWeight, i18n.Text("Weight"), i18n.Text("The weight of one of these pieces of equipment"))
		data.Less = WeightRangeLessFromStringFunc(settings.DefaultWeightUnits)
	case EquipmentExtendedWeightColumn:
		data = imageHeaderData(HeaderStackedWeight, i18n.Text("Extended Weight"),
			i18n.Text("The weight of all of these pieces of equipment, plus the weight of any contained equipment"))
		data.Less = WeightRangeLessFromStringFunc(settings.DefaultWeightUnits)
	case EquipmentTagsColumn:
		data = tagsHeaderData()
	case EquipmentReferenceColumn:
		data = pageRefHeaderData()
	case EquipmentLibSrcColumn:
		data = libSrcHeaderData()
	case EquipmentSwitchColumn:
		data = switchHeaderData()
	}
	return data
}

// equipmentTotalsTitle returns the header title for an equipment list on a page, with the list's total weight and value
// appended using the sheet's display formats. When those formats change the rendering of either total, the exact totals
// are returned as well, for the header's tooltip: a total is rounded once after summing, so what shows need not match
// either the exact total or the sum of the rounded rows. A template's totals may be ranges, when it offers choices whose
// options differ in weight or value.
func equipmentTotalsTitle(title string, list []*Equipment, settings *SheetSettings) (fullTitle, exactTotals string) {
	weight, value := equipmentRangeTotals(list, settings.DefaultWeightUnits)
	shownWeight := FormatWeightRange(weight, settings.FormatEquipmentWeight)
	shownValue := FormatValueRange(value, settings.FormatEquipmentValue)
	exactWeight := FormatWeightRange(weight, settings.DefaultWeightUnits.Format)
	exactValue := FormatValueRange(value, fxp.Int.Comma)
	fullTitle = i18n.Text("%s (%s; $%s)", title, shownWeight, shownValue)
	if shownWeight != exactWeight || shownValue != exactValue {
		exactTotals = i18n.Text("%s; $%s", exactWeight, exactValue)
	}
	return fullTitle, exactTotals
}

// valueCellData fills in the cell data for a monetary value. On a sheet page, the value is shown using the sheet's
// equipment value display format, with the exact value available as a tooltip whenever the two differ.
func (e *Equipment) valueCellData(data *CellData, value fxp.Int) {
	data.Type = cell.Text
	data.Alignment = align.End
	data.Primary = value.Comma()
	if data.ForPage {
		if text := SheetSettingsFor(EntityFromNode(e)).FormatEquipmentValue(value); text != data.Primary {
			data.Tooltip = data.Primary
			data.Primary = text
		}
	}
}

// weightCellData fills in the cell data for a weight. On a sheet page, the weight is shown using the sheet's equipment
// weight display format, with the exact weight available as a tooltip whenever the two differ.
func (e *Equipment) weightCellData(data *CellData, weigh func(forSkills bool, defUnits fxp.WeightUnit) fxp.Weight) {
	data.Type = cell.Text
	data.Alignment = align.End
	settings := SheetSettingsFor(EntityFromNode(e))
	weight := weigh(false, settings.DefaultWeightUnits)
	data.Primary = settings.DefaultWeightUnits.Format(weight)
	if data.ForPage {
		if text := settings.FormatEquipmentWeight(weight); text != data.Primary {
			data.Tooltip = data.Primary
			data.Primary = text
		}
	}
}

// CellData returns the cell data information for the given column.
func (e *Equipment) CellData(columnID int, data *CellData) {
	data.Self = e
	data.Dim = e.Quantity == 0 || !e.Enabled()
	e1 := e
	for !data.Dim && e1.parent != nil {
		e1 = e1.parent
		data.Dim = e1.Quantity == 0
	}
	// A group has no quantity, value or weight of its own to show, and a template choice container is replaced by the
	// options chosen from it, so it has no equipped state that means anything either. Its totals are shown as the range
	// of what the options chosen from it may come to.
	choice := IsTemplateChoiceContainer(e)
	switch columnID {
	case EquipmentEquippedColumn:
		if choice {
			break
		}
		data.Type = cell.Toggle
		data.Name = i18n.Text("Equipped")
		data.Checked = e.Equipped
		data.Alignment = align.Middle
		data.Tooltip = i18n.Text("Click to toggle whether this piece of equipment is equipped or just carried. Items that are not equipped do not apply any features they may normally contribute to the character. Note that if a parent container is not equipped, none of its contents are considered to be equipped either and any checkmark here will be dimmed to reflect this.")
		if !e.ReallyEquipped() {
			data.Dim = true
		}
	case EquipmentQuantityColumn:
		if e.IsGroup() {
			break
		}
		data.Type = cell.Text
		data.Primary = e.Quantity.Comma()
		data.Alignment = align.End
	case EquipmentDescriptionColumn:
		data.Type = cell.Text
		data.Primary = e.String()
		data.Disabled = !e.Enabled()
		data.Secondary = e.SecondaryText(func(option display.Option) bool { return option.Inline() })
		data.UnsatisfiedReason = e.UnsatisfiedReason
		data.UnresolvedChoice = unresolvedModifierChoiceText(e, e.Modifiers)
		data.Tooltip = e.SecondaryText(func(option display.Option) bool { return option.Tooltip() })
		data.TemplateInfo = e.TemplatePicker.String()
		data.Grants = EntityFromNode(e).grantSummary(e)
		data.ScriptError = e.scriptError()
	case EquipmentTLColumn:
		data.Type = cell.Text
		data.Primary = e.TechLevel
		data.Alignment = align.End
	case EquipmentLCColumn:
		data.Type = cell.Text
		data.Primary = e.LegalityClass
		data.Alignment = align.End
	case EquipmentCostColumn:
		if e.IsGroup() {
			break
		}
		e.valueRangeCellData(data, e.adjustedValueRange())
	case EquipmentExtendedCostColumn:
		// An organizing group is never picked as a whole, so its total means nothing.
		if IsOrganizingGroup(e) {
			break
		}
		e.valueRangeCellData(data, e.ExtendedValueRange())
	case EquipmentWeightColumn:
		if e.IsGroup() {
			break
		}
		e.weightRangeCellData(data, e.adjustedWeightRange)
	case EquipmentExtendedWeightColumn:
		if IsOrganizingGroup(e) {
			break
		}
		e.weightRangeCellData(data, e.ExtendedWeightRange)
	case EquipmentTagsColumn:
		fillTagsCell(data, e.Tags)
	case EquipmentReferenceColumn, PageRefCellAlias:
		fillPageRefCell(data, e.PageRef, e.PageRefHighlight, e.NameWithReplacements)
	case EquipmentLibSrcColumn:
		fillLibSrcCell(data, e.owner, e)
	case EquipmentSwitchColumn:
		if e.HasSwitchableFeatures() {
			data.Type = cell.Switch
			data.Name = SwitchCellName()
			data.Checked = e.SwitchedOn
			data.Alignment = align.Middle
			data.Tooltip = SwitchCellTooltip(e.Container())
			// Dim (but leave usable) a switch that would change nothing if thrown right now. The character only
			// collects features from carried equipment that is really equipped, but the features the equipment
			// resolves for itself take effect no matter which list it lives in.
			//
			// The tests are ordered by cost, since this runs for every column of every row on each sort and each
			// keystroke of a search: ReallyEquipped only walks the parent chain, IsCarried additionally scans the
			// entity's root equipment lists, and switchMattersWhileUnequipped traverses every modifier.
			if (!e.ReallyEquipped() || !e.IsCarried()) && !e.switchMattersWhileUnequipped() {
				data.Dim = true
			}
		}
	}
}

// scriptError returns what stops the scripts of the equipment's notes, value and weight, and those in the notes of the
// modifiers in effect on it, from producing a result, one per line, each led by the name of its field. A field's name
// is only looked up when it has something to report, since this runs for every row.
func (e *Equipment) scriptError() string {
	var lines []string
	if problem := e.LocalNotesScriptError(); problem != "" {
		lines = appendScriptError(lines, i18n.Text("Notes"), problem)
	}
	if problem := e.BaseValueScriptError(); problem != "" {
		lines = appendScriptError(lines, i18n.Text("Value"), problem)
	}
	if problem := e.BaseWeightScriptError(); problem != "" {
		lines = appendScriptError(lines, i18n.Text("Weight"), problem)
	}
	return strings.Join(appendModifierNotesScriptErrors(lines, e.Modifiers, nil), "\n")
}

// ReallyEquipped returns true if this equipment is enabled, equipped and has a quantity > 0 and all of its parents do
// too.
func (e *Equipment) ReallyEquipped() bool {
	for p := e; p != nil; p = p.parent {
		if p.IsDisabled() || !p.Equipped || p.Quantity <= 0 {
			return false
		}
	}
	return true
}

// IsCarried returns true if this equipment is not rooted in the other equipment list of the entity that owns it. The
// entity only collects features from carried equipment (see Entity.processFeatures), so an item in the other equipment
// list contributes nothing to the character no matter what its equipped state says -- and that state can easily say
// "equipped", since new equipment starts out equipped and nothing clears the flag when an item is created in or moved
// to the other list. Equipment with no owning entity -- a library list, a template or a loot sheet -- has no second
// list to be told apart from, so it is considered carried.
//
// A row on a sheet is always rooted in one of the two lists, and the other equipment list is checked first, since it is
// normally the far shorter of the two. A root found in neither list is either an editor's working clone, which keeps
// the ID of the row it stands for and is settled by that ID, so its preview of Extended Value and Extended Weight
// agrees with the sheet, or a row in flight between the lists, which has no such counterpart and is treated as carried.
func (e *Equipment) IsCarried() bool {
	entity := EntityFromNode(e)
	if entity == nil {
		return true
	}
	root := e
	for root.parent != nil {
		root = root.parent
	}
	if slices.Contains(entity.OtherEquipment, root) {
		return false
	}
	if slices.Contains(entity.CarriedEquipment, root) {
		return true
	}
	// An orphan root: look for the row it stands for in the other equipment list, at any depth. No matching lookup in
	// the carried equipment list is needed, since "carried" is the answer whenever nothing says otherwise.
	standsForOther := false
	Traverse(func(other *Equipment) bool {
		standsForOther = other.TID == root.TID
		return standsForOther
	}, false, false, entity.OtherEquipment...)
	return !standsForOther
}

// Depth returns the number of parents this node has.
func (e *Equipment) Depth() int {
	count := 0
	p := e.parent
	for p != nil {
		count++
		p = p.parent
	}
	return count
}

// DataOwner returns the data owner.
func (e *Equipment) DataOwner() DataOwner {
	return e.owner
}

// SetDataOwner sets the data owner and configures any sub-components as needed.
func (e *Equipment) SetDataOwner(owner DataOwner) {
	e.owner = owner
	e.AttachWeapons(e.Weapons)
	if e.Container() {
		for _, child := range e.Children {
			child.SetDataOwner(owner)
		}
	}
	AttachModifiers(e, e.Modifiers)
}

// IsLeveled returns true if the equipment is capable of having levels.
func (e *Equipment) IsLeveled() bool {
	return e.Level > 0
}

// CurrentLevel returns the current level of the equipment or zero if it is not leveled.
func (e *Equipment) CurrentLevel() fxp.Int {
	if e.IsLeveled() {
		return e.Level
	}
	return 0
}

// SecondaryText returns the "secondary" text: the text displayed below the description.
func (e *Equipment) SecondaryText(optionChecker func(display.Option) bool) string {
	var buffer strings.Builder
	settings := SheetSettingsFor(EntityFromNode(e))
	if optionChecker(settings.ModifiersDisplay) {
		txtutil.AppendStringOntoNewLine(&buffer, e.ModifierNotes())
	}
	if optionChecker(settings.NotesDisplay) {
		var localBuffer strings.Builder
		if e.RatedST != 0 {
			fmt.Fprintf(&localBuffer, i18n.Text("Rated ST %s"), e.RatedST.Comma())
		}
		if maxUses := e.ResolvedMaxUses(); maxUses > 0 {
			if localBuffer.Len() != 0 {
				localBuffer.WriteString("; ")
			}
			fmt.Fprintf(&localBuffer, i18n.Text("%s of %s uses left"), xstrings.CommaInt(min(e.Uses, maxUses)),
				xstrings.CommaInt(maxUses))
		}
		if localNotes := e.ResolveLocalNotes(); localNotes != "" {
			if localBuffer.Len() != 0 {
				localBuffer.WriteString("; ")
			}
			localBuffer.WriteString(localNotes)
		}
		txtutil.AppendBufferOntoNewLine(&buffer, &localBuffer)
	}
	return buffer.String()
}

// String implements fmt.Stringer.
func (e *Equipment) String() string {
	var buffer strings.Builder
	buffer.WriteString(e.NameWithReplacements())
	if e.IsLeveled() {
		buffer.WriteByte(' ')
		buffer.WriteString(e.Level.String())
	}
	buffer.WriteString(parenthetical(e.TitleNotes()))
	return buffer.String()
}

// TitleNotes returns the title notes of the equipment and its enabled modifiers, including the names of those shown in
// the title, with those placed before the built-in parts first.
func (e *Equipment) TitleNotes() []string {
	return append(e.titleNotes(true), e.titleNotes(false)...)
}

func (e *Equipment) titleNotes(before bool) []string {
	return modifierTitleNotes(appendTitleNotes(nil, e.Replacements, before, e.Features), before, e.Modifiers,
		func(mod *EquipmentModifier) Features { return mod.Features })
}

// ResolveLocalNotes resolves the local notes, running any embedded scripts to get the final result.
func (e *Equipment) ResolveLocalNotes() string {
	return resolveFieldText(e.localNotesScripts())
}

// LocalNotesScriptError returns what stops the scripts in the local notes from producing a result, one per line, or ""
// when nothing does. Without an entity, only syntax errors are reported.
func (e *Equipment) LocalNotesScriptError() string {
	return textScriptError(e.localNotesScripts())
}

// localNotesScripts returns what ResolveLocalNotes resolves the scripts of the local notes with.
func (e *Equipment) localNotesScripts() (entity *Entity, self ScriptSelfProvider, text string, field *scriptField) {
	return textFieldScripts(e.LocalNotesWithReplacements(), func() (*Entity, ScriptSelfProvider, *scriptField) {
		return EntityFromNode(e), deferredNewScriptEquipment(e),
			&scriptField{shown: e.LocalNotes, replacements: e.Replacements}
	})
}

// Notes returns the resolved local notes.
func (e *Equipment) Notes() string {
	return e.ResolveLocalNotes()
}

// ActiveFeatures returns the features of this equipment that currently take effect, i.e. all of them except any
// switchable ones while the equipment's switch is off. Features of the equipment's modifiers are not included.
func (e *Equipment) ActiveFeatures() Features {
	return e.Features.Active(e.SwitchedOn)
}

// HasSwitchableFeatures implements FeatureSwitcher.
func (e *Equipment) HasSwitchableFeatures() bool {
	if e.Features.AnySwitchable() {
		return true
	}
	return anyModifierSwitchable(e.Modifiers, func(mod *EquipmentModifier) Features { return mod.Features })
}

// switchMattersWhileUnequipped returns true if any of the switchable features this equipment contributes -- its own or
// those of its enabled modifiers -- would still take effect while the entity isn't collecting from the equipment, i.e.
// while it isn't really equipped or isn't carried at all. A handful of features are resolved by the equipment itself,
// no matter which list it lives in or whether it is equipped, so the switch controlling one of those is never inert.
func (e *Equipment) switchMattersWhileUnequipped() bool {
	if e.anySwitchableMattersWhileUnequipped(e.Features) {
		return true
	}
	return AnyEnabledNonContainerModifier(e.Modifiers, func(mod *EquipmentModifier) bool {
		return e.anySwitchableMattersWhileUnequipped(mod.Features)
	})
}

// anySwitchableMattersWhileUnequipped returns true if any of the given features is switchable and is one this
// equipment resolves for itself rather than one that only reaches the character through the owning entity.
func (e *Equipment) anySwitchableMattersWhileUnequipped(features Features) bool {
	for _, one := range features {
		if !one.IsSwitchable() {
			continue
		}
		switch f := one.(type) {
		case *ContainedWeightReduction:
			// Applied by ContainedWeightAdjustedForModifiers, which runs for every container in both the carried and
			// the other equipment lists -- but there is nothing to reduce without contents.
			if len(e.Children) != 0 {
				return true
			}
		case *EquipmentMaxUsesBonus:
			// "To this equipment" bonuses are applied by ResolvedMaxUses, which the equipment resolves for itself.
			if f.SelectionType == equipmentsel.ThisEquipment {
				return true
			}
		case *WeaponBonus:
			// "To this weapon" bonuses are resolved by the weapon itself, and the weapons of unequipped equipment are
			// still displayed when the sheet is set to show them all. "To a named weapon" bonuses count, too: the
			// weapon reads its owner's active features directly, no matter where that owner lives, so such a bonus
			// still lands on this equipment's weapons, its enabled modifiers' included, whenever the criteria match.
			if (f.SelectionType == wsel.ThisWeapon || f.SelectionType == wsel.WithName) && e.hasWeaponsInPlay() {
				return true
			}
		case *SkillBonus:
			// Likewise for a skill bonus aimed at this equipment's weapons.
			if f.SelectionType == skillsel.ThisWeapon && e.hasWeaponsInPlay() {
				return true
			}
		case *SelectorOverride:
			// And for an override aimed at this equipment's weapons, whether it selects them or names them.
			if f.weaponScoped() && (f.SelectionType == wsel.ThisWeapon || f.SelectionType == wsel.WithName) &&
				e.hasWeaponsInPlay() {
				return true
			}
		}
	}
	return false
}

// hasWeaponsInPlay returns true if the equipment or any of its enabled modifiers holds a weapon.
func (e *Equipment) hasWeaponsInPlay() bool {
	return len(e.Weapons) != 0 ||
		AnyEnabledNonContainerModifier(e.Modifiers, func(mod *EquipmentModifier) bool { return len(mod.Weapons) != 0 })
}

// weaponsInPlay returns the equipment's weapons together with those of its enabled modifiers, which belong to the
// equipment too. Only the equipment's own slice is ever returned as is, so the result is for reading.
func (e *Equipment) weaponsInPlay() []*Weapon {
	return appendModifierWeapons(slices.Clip(e.Weapons), e.Modifiers,
		func(mod *EquipmentModifier) []*Weapon { return mod.Weapons })
}

// TagList returns the list of tags.
func (e *Equipment) TagList() []string {
	return e.Tags
}

// WeaponOwner implements WeaponHolder.
func (e *Equipment) WeaponOwner() WeaponOwner {
	return e
}

// AttachWeapons implements WeaponHolder.
func (e *Equipment) AttachWeapons(list []*Weapon) {
	for _, w := range list {
		w.SetOwner(e)
	}
}

// RatedStrength returns the rated ST for this equipment, or 0 if it has none.
func (e *Equipment) RatedStrength() fxp.Int {
	return e.RatedST
}

// BaseValueWithReplacements returns the base value with any replacements applied.
func (e *Equipment) BaseValueWithReplacements() string {
	return nameable.Apply(e.BaseValue, e.Replacements)
}

// ResolvedBaseValue resolves the base value, running any embedded scripts to get the final result.
func (e *Equipment) ResolvedBaseValue() fxp.Int {
	return ResolveToNumber(e.baseValueScript()).Min(fxp.Max - 1).Max(0)
}

// BaseValueScriptError returns what stops the base value's script from resolving to a number, or "" when nothing does.
// Without an entity, only syntax errors are reported.
func (e *Equipment) BaseValueScriptError() string {
	entity, self, text := e.baseValueScript()
	return numberScriptError(entity, self, text, &scriptField{shown: e.BaseValue, replacements: e.Replacements})
}

// baseValueScript returns what ResolvedBaseValue resolves the base value with.
func (e *Equipment) baseValueScript() (entity *Entity, self ScriptSelfProvider, text string) {
	return EntityFromNode(e), deferredNewScriptEquipment(e), e.BaseValueWithReplacements()
}

// AdjustedValue returns the value after adjustments for any modifiers. Does not include the value of children. An open
// mandatory modifier choice counts as the least it may come to.
func (e *Equipment) AdjustedValue() fxp.Int {
	return lowerEndOf(e.adjustedValueRange())
}

// ExtendedValue returns the extended value. It is the single value ExtendedValueRange stands for (see singleValueOf):
// a choice yet to be made counts as the least it may come to, as does anything holding one.
func (e *Equipment) ExtendedValue() fxp.Int {
	return singleValueOf(e.ExtendedValueRange())
}

// ExtendedValueOfJustOne returns the extended value of just one piece of this equipment, including the value of
// children, or nothing when there are none of it at all.
func (e *Equipment) ExtendedValueOfJustOne() fxp.Int {
	if e.Quantity <= 0 {
		return 0
	}
	return singleValueOf(equipmentValue().rangeOf(e, fxp.One))
}

// BaseWeightWithReplacements returns the base weight with any replacements applied.
func (e *Equipment) BaseWeightWithReplacements() string {
	return nameable.Apply(e.BaseWeight, e.Replacements)
}

// ResolvedBaseWeight resolves the base weight, running any embedded scripts to get the final result.
func (e *Equipment) ResolvedBaseWeight() fxp.Weight {
	return ResolveToWeight(e.baseWeightScript())
}

// BaseWeightScriptError returns what stops the base weight's script from resolving to a weight, or "" when nothing
// does. Without an entity, only syntax errors are reported.
func (e *Equipment) BaseWeightScriptError() string {
	entity, self, text, defUnits := e.baseWeightScript()
	return weightScriptError(entity, self, text, defUnits,
		&scriptField{shown: e.BaseWeight, replacements: e.Replacements})
}

// baseWeightScript returns what ResolvedBaseWeight resolves the base weight with.
func (e *Equipment) baseWeightScript() (entity *Entity, self ScriptSelfProvider, text string, defUnits fxp.WeightUnit) {
	entity = EntityFromNode(e)
	return entity, deferredNewScriptEquipment(e), e.BaseWeightWithReplacements(),
		SheetSettingsFor(entity).DefaultWeightUnits
}

// AdjustedWeight returns the weight after adjustments for any modifiers. Does not include the weight of children. An
// open mandatory modifier choice counts as the least it may come to.
func (e *Equipment) AdjustedWeight(forSkills bool, defUnits fxp.WeightUnit) fxp.Weight {
	if forSkills && e.WeightIgnoredForSkills && e.ReallyEquipped() {
		return 0
	}
	return fxp.Weight(lowerEndOf(e.adjustedWeightRange(defUnits)))
}

// ExtendedWeight returns the extended weight. It is the single value ExtendedWeightRange stands for (see
// singleValueOf): a choice yet to be made counts as the least it may come to, as does anything holding one. The weight
// that counts toward the encumbrance for skills (forSkills) is worked out without the range where nothing is left to
// choose, as it always is on a sheet, the only place with encumbrance.
func (e *Equipment) ExtendedWeight(forSkills bool, defUnits fxp.WeightUnit) fxp.Weight {
	if !forSkills || IsTemplateChoiceContainer(e) || hasOpenMandatoryModifierChoice(e, e.Modifiers) {
		return fxp.Weight(singleValueOf(e.extendedWeightRange(forSkills, defUnits)))
	}
	return ExtendedWeightAdjustedForModifiers(e, defUnits, e.Quantity, e.ResolvedBaseWeight(), e.Modifiers, e.Features, e.Children, forSkills, e.WeightIgnoredForSkills && e.ReallyEquipped())
}

// ExtendedWeightAdjustedForModifiers calculates the extended weight.
func ExtendedWeightAdjustedForModifiers(equipment *Equipment, defUnits fxp.WeightUnit, qty fxp.Int, baseWeight fxp.Weight, modifiers []*EquipmentModifier, features Features, children []*Equipment, forSkills, weightIgnoredForSkills bool) fxp.Weight {
	if qty <= 0 {
		return 0
	}
	var base fxp.Int
	if !forSkills || !weightIgnoredForSkills {
		base = fxp.Int(WeightAdjustedForModifiers(equipment, baseWeight, modifiers, defUnits))
	}
	base += fxp.Int(ContainedWeightAdjustedForModifiers(equipment, defUnits, modifiers, features, children, forSkills))
	return fxp.Weight(base.Mul(qty))
}

// ContainedWeight returns the weight of the contents of this equipment, after any contained weight reductions have been
// applied. This is the weight held by a single instance of this equipment, so it is unaffected by the quantity, and
// does not include the weight of the equipment itself.
func (e *Equipment) ContainedWeight(forSkills bool, defUnits fxp.WeightUnit) fxp.Weight {
	return ContainedWeightAdjustedForModifiers(e, defUnits, e.Modifiers, e.Features, e.Children, forSkills)
}

// ContainedWeightAdjustedForModifiers calculates the weight of the contents of a container, after applying any
// contained weight reductions supplied by the features and modifiers. This is the weight held by a single instance of
// the container and does not include the weight of the container itself.
func ContainedWeightAdjustedForModifiers(equipment *Equipment, defUnits fxp.WeightUnit, modifiers []*EquipmentModifier, features Features, children []*Equipment, forSkills bool) fxp.Weight {
	if len(children) == 0 {
		return 0
	}
	var contained fxp.Int
	for _, one := range children {
		if !one.IsDisabled() {
			contained += fxp.Int(one.ExtendedWeight(forSkills, defUnits))
		}
	}
	return containedWeightReductionFor(equipment, defUnits, modifiers, features).apply(fxp.Weight(contained))
}

// containedWeightReduction is the reduction a container's features and modifiers make to the weight of its contents.
type containedWeightReduction struct {
	percentage fxp.Int
	fixed      fxp.Int
}

// removesEverything returns true if the reduction leaves the contents weighing nothing, whatever they weigh.
func (r containedWeightReduction) removesEverything() bool {
	return r.percentage >= fxp.Hundred
}

// apply returns the weight of the contents after the reduction.
func (r containedWeightReduction) apply(contained fxp.Weight) fxp.Weight {
	value := fxp.Int(contained)
	if r.percentage >= fxp.Hundred {
		value = 0
	} else if r.percentage > 0 {
		value -= value.Mul(r.percentage).Div(fxp.Hundred)
	}
	return fxp.Weight((value - r.fixed).Max(0))
}

// containedWeightReductionFor returns the reduction the features and modifiers make to the weight of the contents of
// the equipment.
func containedWeightReductionFor(equipment *Equipment, defUnits fxp.WeightUnit, modifiers []*EquipmentModifier, features Features) containedWeightReduction {
	// Switchable reductions, whether on the equipment or its modifiers, only apply while the equipment's switch is on.
	switchedOn := equipment != nil && equipment.SwitchedOn
	var percentage, reduction fxp.Int
	for _, one := range features.Active(switchedOn) {
		if cwr, ok := one.(*ContainedWeightReduction); ok {
			if cwr.IsPercentageReduction() {
				percentage += cwr.PercentageReduction()
			} else {
				reduction += fxp.Int(cwr.FixedReduction(defUnits))
			}
		}
	}
	Traverse(func(mod *EquipmentModifier) bool {
		for _, f := range mod.Features.Active(switchedOn) {
			if cwr, ok := f.(*ContainedWeightReduction); ok {
				if cwr.IsPercentageReduction() {
					percentage += cwr.PercentageReduction()
				} else {
					reduction += fxp.Int(cwr.FixedReduction(defUnits))
				}
			}
		}
		return false
	}, true, true, modifiers...)
	return containedWeightReduction{percentage: percentage, fixed: reduction}
}

// ResolvedMaxUses returns the MaxUses adjusted by any applicable EquipmentMaxUsesBonus features, clamped to the range
// [0, MaxEquipmentMaxUses]. "This equipment" bonuses on this item or its enabled modifiers apply whether or not it is
// equipped, subject to its switch; "equipment whose name" bonuses are gathered from the owning entity, if there is one.
// A MaxUses of zero means the item has no maximum, and it stays that way no matter what bonuses match it, since bonuses
// adjust an existing cap rather than impose one.
func (e *Equipment) ResolvedMaxUses() int {
	// The level driving a per-level bonus comes from the item the bonus is attached to, even when the bonus is on one
	// of its modifiers, matching how Entity.processFeatures assigns the leveled owner for equipment features.
	adj := newMaxAdjustment()
	forEachActiveEquipmentFeatureList(e, func(_ fmt.Stringer, list Features) {
		addMaxAdjustmentsFrom(&adj, list, equipmentsel.ThisEquipment, e)
	})
	if entity := EntityFromNode(e); entity != nil {
		for _, bonus := range entity.EquipmentMaxUsesBonusesFor(e.NameWithReplacements(), e.TagList(), nil) {
			adj.add(&bonus.MaxUsesModAmount)
		}
	}
	return adj.apply(fxp.FromInteger(e.MaxUses)).Min(fxp.FromInteger(MaxEquipmentMaxUses)).AsInteger[int]()
}

// ResolvedUses returns the current Uses capped at ResolvedMaxUses. This is the value that should be displayed; the
// stored Uses value itself is intentionally left unchanged (a feature that lowers the maximum below the stored Uses
// only affects what is shown) until the user edits it or the data is saved.
func (e *Equipment) ResolvedUses() int {
	if maxUses := e.ResolvedMaxUses(); e.Uses > maxUses {
		return maxUses
	}
	return e.Uses
}

// AdjustUsesToResolvedMax caps the stored Uses at ResolvedMaxUses. It mutates the stored value and is intended to be
// called just before saving.
func (e *Equipment) AdjustUsesToResolvedMax() {
	if maxUses := e.ResolvedMaxUses(); e.Uses > maxUses {
		e.Uses = maxUses
	}
}

// AdjustEquipmentUsesForSave caps the stored Uses of every piece of equipment in the list (including its children) at
// its ResolvedMaxUses. Call this on a data object's equipment just before saving it to disk.
func AdjustEquipmentUsesForSave(list []*Equipment) {
	Traverse(func(e *Equipment) bool {
		e.AdjustUsesToResolvedMax()
		return false
	}, false, false, list...)
}

// NameableReplacements returns the replacements to be used with Nameables.
func (e *Equipment) NameableReplacements() map[string]string {
	if e == nil {
		return nil
	}
	return e.Replacements
}

// NameWithReplacements returns the name with any replacements applied.
func (e *Equipment) NameWithReplacements() string {
	return nameable.Apply(e.Name, e.Replacements)
}

// LocalNotesWithReplacements returns the local notes with any replacements applied.
func (e *Equipment) LocalNotesWithReplacements() string {
	return nameable.Apply(e.LocalNotes, e.Replacements)
}

// FillWithNameableKeys adds any nameable keys found to the provided map.
func (e *Equipment) FillWithNameableKeys(m, existing map[string]string) {
	if existing == nil {
		existing = e.Replacements
	}
	nameable.Extract(
		m, existing,
		e.Name,
		e.LocalNotes,
		e.BaseValue,
		e.BaseWeight,
	)
	if e.Prereq != nil {
		e.Prereq.FillWithNameableKeys(m, existing)
	}
	for _, one := range e.Features {
		one.FillWithNameableKeys(m, existing)
	}
	for _, one := range e.Weapons {
		one.FillWithNameableKeys(m, existing)
	}
	fillWithModifierNameableKeys(e.Modifiers, m, existing)
}

// ApplyNameableKeys replaces any nameable keys found with the corresponding values in the provided map, keeping the
// replacements held for disabled modifiers (see ownerNameableReplacements).
func (e *Equipment) ApplyNameableKeys(m map[string]string) {
	e.Replacements = ownerNameableReplacements(e, e.Replacements, m)
}

// DisplayLegalityClass returns a display version of the LegalityClass.
func (e *Equipment) DisplayLegalityClass() string {
	lc := strings.TrimSpace(e.LegalityClass)
	switch lc {
	case "0":
		return i18n.Text("LC0: Banned")
	case "1":
		return i18n.Text("LC1: Military")
	case "2":
		return i18n.Text("LC2: Restricted")
	case "3":
		return i18n.Text("LC3: Licensed")
	case "4":
		return i18n.Text("LC4: Open")
	default:
		return lc
	}
}

// ActiveModifierFor returns the first enabled, non-container modifier whose name matches (case-insensitive).
func (e *Equipment) ActiveModifierFor(name string) *EquipmentModifier {
	return activeModifierFor(e.Modifiers, name)
}

// ModifierNotes returns the notes due to modifiers.
func (e *Equipment) ModifierNotes() string {
	return modifierDescriptions(e.Modifiers)
}

// TL implements TechLevelProvider.
func (e *Equipment) TL() string {
	return e.TechLevel
}

// RequiresTL implements TechLevelProvider. A group has no tech level of its own.
func (e *Equipment) RequiresTL() bool {
	return !e.IsGroup()
}

// SetTL implements TechLevelProvider.
func (e *Equipment) SetTL(tl string) {
	e.TechLevel = tl
}

// Enabled returns true if this Equipment and all of its parents are enabled.
func (e *Equipment) Enabled() bool {
	for p := e; p != nil; p = p.parent {
		if p.IsDisabled() {
			return false
		}
	}
	return true
}

// IsDisabled implements Disableable.
func (e *EquipmentEditData) IsDisabled() bool {
	return e.Disabled
}

// SetDisabled implements Disableable.
func (e *EquipmentEditData) SetDisabled(disabled bool) {
	e.Disabled = disabled
}

// CanConvertToFromContainer returns true if this node can be converted to/from a container. A template choice container
// can't be, since it would leave its choice behind on a piece of equipment that isn't a container; it must first be
// converted to a group.
func (e *Equipment) CanConvertToFromContainer() bool {
	return !e.Container() || (!e.HasChildren() && !IsTemplateChoiceContainer(e))
}

// ConvertToContainer converts this node to a container. The container it becomes is always a physical container, since
// the piece of equipment it was already has everything one holds.
func (e *Equipment) ConvertToContainer() {
	e.TID = tid.TID(kinds.EquipmentContainer) + e.TID[1:]
	e.ContainerType = eqcontainer.Container
	e.EquipmentContainerSyncData = EquipmentContainerSyncData{}
}

// ConvertToNonContainer converts this node to a non-container. A group has no legality class of its own, so the piece
// of equipment it becomes starts out with the one new equipment does, just as a physical container converted from a
// group does.
func (e *Equipment) ConvertToNonContainer() {
	if e.IsGroup() && e.LegalityClass == "" {
		e.LegalityClass = defaultLegalityClass
	}
	e.TID = tid.TID(kinds.Equipment) + e.TID[1:]
	e.ContainerType = eqcontainer.Container
	e.EquipmentContainerSyncData = EquipmentContainerSyncData{}
}

// equipmentContainerConversionState is what converting equipment to or from a container, or between kinds of
// container, changes besides its kind of node.
type equipmentContainerConversionState struct {
	containerType eqcontainer.Type
	container     EquipmentContainerSyncData
	legalityClass string
}

// ContainerConversionState returns what converting this equipment to or from a container changes besides its kind, so
// that undoing the conversion can put it back (see RestoreContainerConversionState).
func (e *Equipment) ContainerConversionState() any {
	return equipmentContainerConversionState{
		containerType: e.ContainerType,
		container:     e.EquipmentContainerSyncData,
		legalityClass: e.LegalityClass,
	}
}

// RestoreContainerConversionState puts back what ContainerConversionState returned.
func (e *Equipment) RestoreContainerConversionState(state any) {
	if s, ok := state.(equipmentContainerConversionState); ok {
		e.ContainerType = s.containerType
		e.EquipmentContainerSyncData = s.container
		e.LegalityClass = s.legalityClass
	}
}

// Kind returns the kind of data.
func (e *Equipment) Kind() string {
	if e.Container() {
		if e.ContainerType == eqcontainer.Group {
			if !e.TemplatePicker.IsZero() {
				return i18n.Text("Equipment Choice")
			}
			return i18n.Text("Equipment Group")
		}
		return i18n.Text("Equipment Container")
	}
	return i18n.Text("Equipment")
}

// ClearUnusedFieldsForType zeroes out the fields that are not applicable to this type (non-container, physical
// container or group). A group keeps only what organizes the equipment it holds; everything that would make it a piece
// of equipment in its own right is cleared, and its quantity is always one.
func (e *Equipment) ClearUnusedFieldsForType() {
	if !e.canPickSeparately() {
		e.PickSeparately = false
	}
	if !e.Container() {
		e.ContainerType = eqcontainer.Container
		e.EquipmentContainerSyncData = EquipmentContainerSyncData{}
		e.Children = nil
		return
	}
	if e.ContainerType == eqcontainer.Group {
		e.Quantity = fxp.One
		e.BaseValue = ""
		e.BaseWeight = ""
		e.TechLevel = ""
		e.LegalityClass = ""
		e.MaxUses = 0
		e.Uses = 0
		e.RatedST = 0
		e.Level = 0
		e.WeightIgnoredForSkills = false
		e.ItemSwitch = ItemSwitch{}
		e.Preconfigured = false
		e.Prereq = nil
		e.Features = nil
		e.Modifiers = nil
		e.NameableLinks = nil
		e.Weapons = nil
	}
}

// SyncWithSource synchronizes this data with the source.
func (e *Equipment) SyncWithSource() {
	syncFromSource(e, func(other *Equipment) {
		e.EquipmentSyncData = other.EquipmentSyncData
		if e.Container() {
			e.ContainerType = other.ContainerType
			e.EquipmentContainerSyncData = other.EquipmentContainerSyncData
		}
		e.Tags = slices.Clone(other.Tags)
		e.Nameables = nameable.CloneDetails(other.Nameables)
		e.Prereq = other.Prereq.CloneResolvingEmpty(false, true)
		e.Weapons = CloneWeapons(other.Weapons, e, Reference)
		e.Features = other.Features.Clone()
		// The source may be of another kind of container than this one was, so what that kind can't hold must go.
		e.ClearUnusedFieldsForType()
	})
}

// Hash writes this object's contents into the hasher. Note that this only hashes the data that is considered to be
// "source" data, i.e. not expected to be modified by the user after copying from a library.
func (e *Equipment) Hash(h hash.Hash) {
	xhash.Num8(h, syncKind(e))
	e.hash(h)
	// We exclude the container type from the hash of a non-container and from containers whose ContainerType is
	// Container to allow for equipment to be converted to/from a physical container without changing its hash.
	if e.Container() && e.ContainerType != eqcontainer.Container {
		e.TemplatePicker.Hash(h)
		xhash.Num8(h, e.ContainerType)
	}
}

// TemplatePickerData implements TemplatePickerProvider.
func (e *EquipmentContainerSyncData) TemplatePickerData() ([]picker.Type, *TemplatePicker) {
	return picker.TypesForEquipment, &e.TemplatePicker
}

func (e *EquipmentSyncData) hash(h hash.Hash) {
	xhash.StringWithLen(h, e.Name)
	xhash.StringWithLen(h, e.PageRef)
	xhash.StringWithLen(h, e.PageRefHighlight)
	xhash.StringWithLen(h, e.LocalNotes)
	xhash.StringWithLen(h, e.TechLevel)
	xhash.StringWithLen(h, e.LegalityClass)
	hashStrings(h, e.Tags)
	xhash.StringWithLen(h, e.BaseValue)
	xhash.StringWithLen(h, e.BaseWeight)
	xhash.Num64(h, e.MaxUses)
	e.Prereq.Hash(h)
	hashList(h, e.Weapons)
	hashList(h, e.Features)
	xhash.Bool(h, e.WeightIgnoredForSkills)
	e.nameablesSyncData.hash(h)
}

// CopyFrom implements EditorData.
func (e *EquipmentEditData) CopyFrom(other *Equipment) {
	e.copyFrom(other, &other.EquipmentEditData, false, Copy)
}

// NameableReplacements returns the replacements to be used with Nameables.
func (e *EquipmentEditData) NameableReplacements() map[string]string {
	return e.Replacements
}

// SetNameableReplacements sets the replacements to be used with Nameables.
func (e *EquipmentEditData) SetNameableReplacements(replacements map[string]string) {
	e.Replacements = replacements
}

// ApplyTo implements EditorData.
func (e *EquipmentEditData) ApplyTo(other *Equipment) {
	other.copyFrom(other, e, true, Copy)
	slices.Sort(other.Tags)
}

// copyFrom copies other into e. isApply distinguishes staging the editor's working copy from committing it back, and
// only affects how an empty Prereq list is resolved. mode controls how nested modifiers and weapons are cloned --
// CopyFrom/ApplyTo always use Copy, since they stage or commit the same equipment's own data rather than producing a
// new one; Clone passes its own mode through.
func (e *EquipmentEditData) copyFrom(equipment *Equipment, other *EquipmentEditData, isApply bool, mode CloneMode) {
	*e = *other
	e.Tags = slices.Clone(other.Tags)
	e.Replacements = maps.Clone(other.Replacements)
	e.Nameables = nameable.CloneDetails(other.Nameables)
	// Each copy is pointed at the equipment it belongs to, so its nameable placeholders resolve with that equipment's
	// replacements. Without this, the copies held in an editor show their raw placeholders (e.g. "@Material@"), since
	// the accessors fall back to the unsubstituted text when there is no equipment.
	e.Modifiers = cloneModifiers(other.Modifiers, equipment, mode)
	e.NameableLinks = cloneNameableLinks(other.NameableLinks, other.Modifiers, e.Modifiers)
	// SetTarget() migrates a modifier's legacy replacements into the equipment it was pointed at, which isn't the
	// holder of this data when an editor is being populated, so pick up anything it added. This is a no-op when this
	// data is the equipment's own, since both maps are then the same one.
	e.Replacements = mergeReplacements(e.Replacements, equipment.Replacements)
	e.Prereq = e.Prereq.CloneResolvingEmpty(false, isApply)
	e.Weapons = CloneWeapons(other.Weapons, equipment, mode)
	e.Features = other.Features.Clone()
}

// CanPreconfigureContainer implements Preconfigurable. The data an editor edits doesn't say what kind of container it
// belongs to, and the only editor that offers the setting is a physical container's; see Equipment's own
// CanPreconfigureContainer for the answer that takes the kind into account.
func (e *EquipmentEditData) CanPreconfigureContainer() bool {
	return true
}

// CanPreconfigureContainer implements Preconfigurable. Only a physical container has modifiers of its own to
// preconfigure.
func (e *Equipment) CanPreconfigureContainer() bool {
	return e.IsPhysicalContainer()
}

// ModifierList returns the list of modifiers
func (e *Equipment) ModifierList() []*EquipmentModifier {
	return e.Modifiers
}

// SetModifiers sets the list of modifiers
func (e *Equipment) SetModifiers(mods []*EquipmentModifier) {
	AttachModifiers(e, mods)
	e.Modifiers = mods
}

// AddModifiers adds the modifiers to the list
func (e *Equipment) AddModifiers(mods ...*EquipmentModifier) {
	AttachModifiers(e, mods)
	e.Modifiers = append(e.Modifiers, mods...)
}
