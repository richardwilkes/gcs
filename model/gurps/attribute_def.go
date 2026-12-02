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
	"slices"
	"strings"

	"github.com/richardwilkes/gcs/v5/model/fxp"
	"github.com/richardwilkes/gcs/v5/model/gurps/enums/attribute"
	"github.com/richardwilkes/gcs/v5/model/gurps/enums/progression"
	"github.com/richardwilkes/toolbox/v2/errs"
	"github.com/richardwilkes/toolbox/v2/xhash"
)

// Possible attribute kinds.
const (
	PrimaryAttrKind = iota
	SecondaryAttrKind
	PoolAttrKind
)

var _ Hashable = &AttributeDef{}

// ReservedIDs holds a list of IDs that are reserved for internal use. The attribute settings never give a definition one
// (see SanitizeID), and UnmarshalJSONFrom refuses to load a definition that has one, which only a hand-edited file can
// hold, so nothing else need cope with one.
var ReservedIDs = []string{SkillID, ParryID, BlockID, SizeModifierID, "10"}

// ReservedIDsForNew holds the IDs the attribute and body settings never give a definition (see SanitizeID): those of
// ReservedIDs and SpellID, by which a default's type names a spell. A definition that already has SpellID still loads
// and works, other than as a default's type, which rests on a spell instead.
var ReservedIDsForNew = append(slices.Clone(ReservedIDs), SpellID)

// AttributeDef holds the definition of an attribute.
type AttributeDef struct {
	AttributeDefData
	Order     int
	KeyPrefix string
}

// AttributeDefData holds the data that will be serialized for the AttributeDef.
type AttributeDefData struct {
	DefID                string              `json:"id"`
	Type                 attribute.Type      `json:"type"`
	Placement            attribute.Placement `json:"placement,omitzero"`
	PlacementWhenPresent attribute.Placement `json:"placement_when_present,omitzero"`
	PlacementTrait       string              `json:"placement_trait,omitzero"`
	Name                 string              `json:"name"`
	FullName             string              `json:"full_name,omitzero"`
	Base                 string              `json:"base,omitzero"`
	CostPerPoint         fxp.Int             `json:"cost_per_point,omitzero"`
	CostAdjPercentPerSM  fxp.Int             `json:"cost_adj_percent_per_sm,omitzero"`
	// Increasing has a pool count up from its value rather than down from it; see Attribute.Current.
	Increasing bool             `json:"increasing,omitzero"`
	Thresholds []*PoolThreshold `json:"thresholds,omitempty"`
}

// MarshalJSONTo implements json.MarshalerTo.
func (a *AttributeDef) MarshalJSONTo(enc *jsontext.Encoder) error {
	return json.MarshalEncode(enc, &a.AttributeDefData)
}

// UnmarshalJSONFrom implements json.UnmarshalerFrom.
func (a *AttributeDef) UnmarshalJSONFrom(dec *jsontext.Decoder) error {
	var legacy struct {
		AttributeDefData
		// Old data fields
		AttributeBase string `json:"attribute_base"`
	}
	if err := json.UnmarshalDecode(dec, &legacy); err != nil {
		return err
	}
	a.AttributeDefData = legacy.AttributeDefData
	if slices.Contains(ReservedIDs, a.DefID) {
		return errs.Newf("attribute definition %q uses a reserved ID", a.DefID)
	}
	if a.Base == "" && legacy.AttributeBase != "" {
		a.Base = ExprToScript(legacy.AttributeBase)
	}
	if a.Type != attribute.Pool && a.Type != attribute.PoolRef {
		// Only the pool types keep thresholds and count up, as with a copy; see Clone.
		a.Thresholds = nil
		a.Increasing = false
	}
	a.Thresholds = slices.DeleteFunc(a.Thresholds, func(one *PoolThreshold) bool { return one == nil })
	for _, threshold := range a.Thresholds {
		threshold.Value = strings.ReplaceAll(threshold.Value, "$self", "$"+a.DefID)
	}
	return nil
}

// Clone returns a copy of this AttributeDef. Thresholds and Increasing are only carried over for the pool types.
func (a *AttributeDef) Clone() *AttributeDef {
	clone := *a
	if a.Type == attribute.Pool || a.Type == attribute.PoolRef {
		if a.Thresholds != nil {
			clone.Thresholds = make([]*PoolThreshold, len(a.Thresholds))
			for i, one := range a.Thresholds {
				clone.Thresholds[i] = one.Clone()
			}
		}
	} else {
		clone.Thresholds = nil
		clone.Increasing = false
	}
	return &clone
}

// ID returns the ID.
func (a *AttributeDef) ID() string {
	return a.DefID
}

// SetID sets the ID, sanitizing it in the process, so the stored value may differ from what was passed in.
func (a *AttributeDef) SetID(value string) {
	a.DefID = SanitizeID(value, false, ReservedIDsForNew...)
}

// ResolveName returns the name, or while that is empty, as it is for a definition just added in the attribute settings,
// the full name, or while both are, the ID, so that what names the attribute is never empty.
func (a *AttributeDef) ResolveName() string {
	return cmp.Or(a.Name, a.FullName, a.DefID)
}

// ResolveFullName returns the full name, or while that is empty, the name, or while both are, the ID.
func (a *AttributeDef) ResolveFullName() string {
	return cmp.Or(a.FullName, a.Name, a.DefID)
}

// CombinedName returns the full name followed by the name in parentheses, or what ResolveFullName does when either is
// empty or they are the same.
func (a *AttributeDef) CombinedName() string {
	if a.Name == "" || a.FullName == "" || a.Name == a.FullName {
		return a.ResolveFullName()
	}
	return a.FullName + " (" + a.Name + ")"
}

// String implements fmt.Stringer, naming the attribute as tooltips name the pool whose threshold a bonus comes from;
// see ResolveName.
func (a *AttributeDef) String() string {
	return a.ResolveName()
}

// IsSeparator returns true if this is actually just a separator.
func (a *AttributeDef) IsSeparator() bool {
	return a.Type == attribute.PrimarySeparator || a.Type == attribute.SecondarySeparator || a.Type == attribute.PoolSeparator
}

// EffectivePlacement returns the placement to use for this attribute. When the Placement is Hidden, a PlacementTrait
// has been specified, and the entity has an enabled trait with that name, PlacementWhenPresent is returned instead.
func (a *AttributeDef) EffectivePlacement(entity *Entity) attribute.Placement {
	if a.Placement == attribute.Hidden && a.PlacementTrait != "" && entity.HasTraitNamed(a.PlacementTrait) {
		return a.PlacementWhenPresent
	}
	return a.Placement
}

// Kind returns the kind of attribute this is, resolved against the given entity: PrimaryAttrKind, SecondaryAttrKind,
// PoolAttrKind, or -1 for a pool whose effective placement is not automatic.
func (a *AttributeDef) Kind(entity *Entity) int {
	switch a.Type {
	case attribute.PrimarySeparator:
		return PrimaryAttrKind
	case attribute.SecondarySeparator:
		return SecondaryAttrKind
	case attribute.PoolSeparator:
		return PoolAttrKind
	case attribute.Pool, attribute.PoolRef:
		if a.EffectivePlacement(entity) == attribute.Automatic {
			return PoolAttrKind
		}
		return -1
	default:
		switch a.EffectivePlacement(entity) {
		case attribute.Primary:
			return PrimaryAttrKind
		case attribute.Secondary:
			return SecondaryAttrKind
		default:
			// Automatic (or hidden) placement: a base that is a plain number is a primary attribute; a base that is an
			// expression is derived from other attributes, so it is a secondary one.
			if _, err := fxp.FromString(strings.TrimSpace(a.Base)); err == nil {
				return PrimaryAttrKind
			}
			return SecondaryAttrKind
		}
	}
}

// Relevant returns true if the attribute is relevant to the given kind, resolved against the given entity.
func (a *AttributeDef) Relevant(entity *Entity, kind int) bool {
	return a.EffectivePlacement(entity) != attribute.Hidden && a.Kind(entity) == kind
}

// Primary returns true if Kind(entity) is PrimaryAttrKind.
func (a *AttributeDef) Primary(entity *Entity) bool {
	return a.Kind(entity) == PrimaryAttrKind
}

// Secondary returns true if Kind(entity) is SecondaryAttrKind.
func (a *AttributeDef) Secondary(entity *Entity) bool {
	return a.Kind(entity) == SecondaryAttrKind
}

// Pool returns true if Kind(entity) is PoolAttrKind.
func (a *AttributeDef) Pool(entity *Entity) bool {
	return a.Kind(entity) == PoolAttrKind
}

// AllowsDecimal returns true if the value can have a decimal point in it.
func (a *AttributeDef) AllowsDecimal() bool {
	return a.Type == attribute.Decimal || a.Type == attribute.DecimalRef
}

// BaseValue returns the resolved base value. That of a pool is found without the features the pools' thresholds hold,
// which never alter a pool; see Entity.untouchedByThresholds.
func (a *AttributeDef) BaseValue(attr *Attribute) fxp.Int {
	if a.IsSeparator() {
		return 0
	}
	entity, self, text, leave := a.baseScript(attr)
	defer leave()
	return ResolveToNumber(entity, self, text)
}

// BaseScriptError returns what stops the base value's script from resolving to a number for the attribute, or "" when
// nothing does. With no attribute, or one with no entity, only syntax errors are reported.
func (a *AttributeDef) BaseScriptError(attr *Attribute) string {
	if a.IsSeparator() {
		return ""
	}
	entity, self, text, leave := a.baseScript(attr)
	defer leave()
	return NumberScriptError(entity, self, text)
}

// baseScript returns what BaseValue resolves the base value with, having entered the view a pool's base is found in,
// which leave leaves.
func (a *AttributeDef) baseScript(attr *Attribute) (entity *Entity, self ScriptSelfProvider, text string,
	leave func(),
) {
	entity, self = attributeScriptContext(attr)
	leave = func() {}
	if a.Type == attribute.Pool || a.Type == attribute.PoolRef {
		leave = entity.untouchedByThresholdsWhile()
	}
	return entity, self, a.Base, leave
}

// attributeScriptContext returns the entity and self the scripts of the attribute's definition run with, which are none
// for a nil attribute.
func attributeScriptContext(attr *Attribute) (entity *Entity, self ScriptSelfProvider) {
	if attr == nil {
		return nil, ScriptSelfProvider{}
	}
	return attr.Entity, deferredNewScriptAttribute(attr)
}

// ComputeCost returns the point cost of value, reduced by the costReduction percentage plus any size modifier
// adjustment, with the total reduction capped at 80%.
func (a *AttributeDef) ComputeCost(entity *Entity, value, costReduction fxp.Int, sizeModifier int) fxp.Int {
	if a.IsSeparator() {
		return 0
	}
	cost := value.Mul(a.CostPerPoint)
	if sizeModifier > 0 && a.CostAdjPercentPerSM > 0 &&
		((a.DefID != HitPointsID && a.DefID != StrengthID) ||
			(entity.SheetSettings.DamageProgression != progression.KnowingYourOwnStrength &&
				entity.SheetSettings.DamageProgression != progression.KnowingYourOwnStrengthNoLift)) {
		costReduction += fxp.FromInteger(sizeModifier).Mul(a.CostAdjPercentPerSM)
	}
	if costReduction > 0 {
		if costReduction > fxp.Eighty {
			costReduction = fxp.Eighty
		}
		cost = cost.Mul(fxp.Hundred - costReduction).Div(fxp.Hundred)
	}
	return fxp.ApplyRounding(cost, false)
}

// Hash writes this object's contents into the hasher.
func (a *AttributeDef) Hash(h hash.Hash) {
	xhash.StringWithLen(h, a.DefID)
	xhash.Num8(h, a.Type)
	xhash.Num8(h, a.Placement)
	xhash.StringWithLen(h, a.PlacementTrait)
	xhash.Num8(h, a.PlacementWhenPresent)
	xhash.StringWithLen(h, a.Name)
	xhash.StringWithLen(h, a.FullName)
	xhash.StringWithLen(h, a.Base)
	xhash.Num64(h, a.CostPerPoint)
	xhash.Num64(h, a.CostAdjPercentPerSM)
	xhash.Bool(h, a.Increasing)
	hashList(h, a.Thresholds)
}

// IsOpen returns true if this attribute is a separator and it is open.
func (a *AttributeDef) IsOpen(entity *Entity, sepCount int) bool {
	return a.IsSeparator() && !IsClosed(a.openKey(entity, a.Kind(entity), sepCount))
}

// SetOpen sets the open state of this attribute. Does nothing if this attribute is not a separator.
func (a *AttributeDef) SetOpen(entity *Entity, sepCount int, open bool) {
	if a.IsSeparator() {
		SetClosedState(a.openKey(entity, a.Kind(entity), sepCount), !open)
	}
}

func (a *AttributeDef) openKey(entity *Entity, kind, sepCount int) string {
	var buffer strings.Builder
	buffer.WriteString("a:")
	if entity != nil {
		buffer.WriteString(string(entity.ID))
	} else {
		buffer.WriteString("-")
	}
	fmt.Fprintf(&buffer, ":%d:%d", kind, sepCount)
	return buffer.String()
}
