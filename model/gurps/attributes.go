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
	"hash"
	"slices"
	"strings"

	"github.com/richardwilkes/gcs/v5/model/fxp"
)

var _ Hashable = &Attributes{}

// Attributes holds a set of Attribute objects.
type Attributes struct {
	Set map[string]*Attribute
}

// NewAttributes creates a new Attributes.
func NewAttributes(entity *Entity) *Attributes {
	a := &Attributes{Set: make(map[string]*Attribute)}
	for attrID, def := range entity.SheetSettings.Attributes.Set {
		a.Set[attrID] = NewAttribute(entity, attrID, def.Order)
	}
	return a
}

// MatchAttributesToDefs gives the entity an attribute for each of its attribute definitions that has none, drops the
// attributes whose definition is gone, and gives the rest the order of their definitions. Whatever replaces the
// entity's attribute definitions must call it.
func (e *Entity) MatchAttributesToDefs() {
	defs := e.SheetSettings.Attributes.Set
	for attrID, def := range defs {
		if attr, exists := e.Attributes.Set[attrID]; exists {
			attr.Order = def.Order
		} else {
			e.Attributes.Set[attrID] = NewAttribute(e, attrID, def.Order)
		}
	}
	for attrID := range e.Attributes.Set {
		if _, exists := defs[attrID]; !exists {
			delete(e.Attributes.Set, attrID)
		}
	}
}

// ResolveWithAttributeDefs returns what f returns for the attributes the entity would have were defs its attribute
// definitions (see MatchAttributesToDefs), run with defs and those attributes, copies of its own, in place of its own,
// and apart from the entity (see ResolveApart), so that nothing f derives from them is kept. The entity is left as it
// was. The Attribute Settings check the scripts of the definitions they hold this way before they are applied.
func ResolveWithAttributeDefs[T any](entity *Entity, defs *AttributeDefs, f func(attrs *Attributes) T) T {
	return ResolveApart(entity, func() T {
		savedDefs, savedAttrs := entity.SheetSettings.Attributes, entity.Attributes
		defer func() { entity.SheetSettings.Attributes, entity.Attributes = savedDefs, savedAttrs }()
		attrs := &Attributes{Set: make(map[string]*Attribute, len(defs.Set))}
		for attrID, def := range defs.Set {
			attr, exists := savedAttrs.Set[attrID]
			if exists {
				attr = attr.Clone(entity)
				attr.Order = def.Order
			} else {
				attr = NewAttribute(entity, attrID, def.Order)
			}
			attrs.Set[attrID] = attr
		}
		entity.SheetSettings.Attributes, entity.Attributes = defs, attrs
		return f(attrs)
	})
}

// MarshalJSONTo implements json.MarshalerTo.
func (a *Attributes) MarshalJSONTo(enc *jsontext.Encoder) error {
	return json.MarshalEncode(enc, a.List())
}

// UnmarshalJSONFrom implements json.UnmarshalerFrom.
func (a *Attributes) UnmarshalJSONFrom(dec *jsontext.Decoder) error {
	var list []*Attribute
	if err := json.UnmarshalDecode(dec, &list); err != nil {
		return err
	}
	list = slices.DeleteFunc(list, func(one *Attribute) bool { return one == nil })
	a.Set = make(map[string]*Attribute, len(list))
	for i, one := range list {
		one.Order = i
		a.Set[one.ID()] = one
	}
	return nil
}

// Clone returns a copy of this Attributes, bound to the given Entity.
func (a *Attributes) Clone(entity *Entity) *Attributes {
	clone := &Attributes{Set: make(map[string]*Attribute)}
	for k, v := range a.Set {
		clone.Set[k] = v.Clone(entity)
	}
	return clone
}

// List returns the map of Attribute objects as an ordered list.
func (a *Attributes) List() []*Attribute {
	list := make([]*Attribute, 0, len(a.Set))
	for _, v := range a.Set {
		list = append(list, v)
	}
	slices.SortFunc(list, func(a, b *Attribute) int { return cmp.Compare(a.Order, b.Order) })
	return list
}

// Hash writes this object's contents into the hasher.
func (a *Attributes) Hash(h hash.Hash) {
	hashList(h, a.List())
}

// Find resolves the given ID or name to an Attribute other than a separator, or nil if not found.
func (a *Attributes) Find(idOrName string) *Attribute {
	if attr, ok := a.Set[idOrName]; ok {
		if def := attr.AttributeDef(); def == nil || !def.IsSeparator() {
			return attr
		}
	}
	list := a.List()
	for _, one := range list {
		if one.NameMatches(idOrName) {
			return one
		}
	}
	return nil
}

// Cost returns the points spent for the specified Attribute.
func (a *Attributes) Cost(attrID string) fxp.Int {
	if attr, ok := a.Set[attrID]; ok {
		return attr.PointCost()
	}
	return 0
}

// Current resolves the given attribute ID (or numeric literal) to its current value, or fxp.Min.
func (a *Attributes) Current(attrID string) fxp.Int {
	if attr, ok := a.Set[attrID]; ok {
		return attr.Current()
	}
	if v, err := fxp.FromString(attrID); err == nil {
		return v
	}
	return fxp.Min
}

// Maximum resolves the given attribute ID (or numeric literal) to its maximum value, or fxp.Min.
func (a *Attributes) Maximum(attrID string) fxp.Int {
	if attr, ok := a.Set[attrID]; ok {
		return attr.Maximum()
	}
	if v, err := fxp.FromString(attrID); err == nil {
		return v
	}
	return fxp.Min
}

// PoolThreshold resolves the given attribute ID and state to the value for its pool threshold, or fxp.Min.
func (a *Attributes) PoolThreshold(attrID, state string) fxp.Int {
	if attr, ok := a.Set[attrID]; ok {
		if def := attr.AttributeDef(); def != nil {
			for _, one := range def.Thresholds {
				if strings.EqualFold(one.State, state) {
					return one.Threshold(attr)
				}
			}
		}
	}
	return fxp.Min
}

// FirstDisclosureState returns the open state of the first row that can be opened.
func (a *Attributes) FirstDisclosureState(entity *Entity) (open, exists bool) {
	for _, one := range a.List() {
		def := one.AttributeDef()
		if def != nil && def.IsSeparator() {
			return def.IsOpen(entity, 0), true
		}
	}
	return false, false
}

// SetDisclosureState sets the open state of all rows that can be opened.
func (a *Attributes) SetDisclosureState(entity *Entity, open bool) {
	m := make(map[int]int)
	for _, one := range a.List() {
		def := one.AttributeDef()
		if def != nil && def.IsSeparator() {
			kind := def.Kind(entity)
			sepCount := m[kind]
			m[kind] = sepCount + 1
			def.SetOpen(entity, sepCount, open)
		}
	}
}
