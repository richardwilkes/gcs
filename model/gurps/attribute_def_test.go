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
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/richardwilkes/gcs/v5/model/fxp"
	"github.com/richardwilkes/gcs/v5/model/gurps/enums/attribute"
	"github.com/richardwilkes/gcs/v5/model/gurps/enums/progression"
	"github.com/richardwilkes/gcs/v5/model/jio"
	"github.com/richardwilkes/toolbox/v2/check"
)

func newTraitNamed(e *Entity, name string) *Trait {
	t := NewTrait(e, nil, false)
	t.Name = name
	return t
}

// TestAttributeDefEffectivePlacement verifies that a hidden attribute takes its placement for when the trait it names
// is present once the entity has that trait, and stays hidden without an entity, without the trait or without a name
// for one, while any other placement ignores the trait.
func TestAttributeDefEffectivePlacement(t *testing.T) {
	c := check.New(t)
	e := NewEntity()
	e.Traits = append(e.Traits, newTraitNamed(e, "Magery"))

	def := &AttributeDef{
		DefID: "mana",
		Type:  attribute.Integer,
		Base:  "10",
	}

	// A plain Hidden placement stays hidden regardless of traits.
	def.Placement = attribute.Hidden
	c.Equal(attribute.Hidden, def.EffectivePlacement(e), "hidden with no trait override")
	c.Equal(attribute.Hidden, def.EffectivePlacement(nil), "hidden with nil entity")

	// With a trait override that matches, the alternate placement is used.
	def.PlacementTrait = "Magery"
	def.PlacementWhenPresent = attribute.Secondary
	c.Equal(attribute.Secondary, def.EffectivePlacement(e), "override applies when trait present")
	c.Equal(attribute.Hidden, def.EffectivePlacement(nil), "override needs an entity")

	// When the trait is absent, it remains hidden.
	def.PlacementTrait = "Combat Reflexes"
	c.Equal(attribute.Hidden, def.EffectivePlacement(e), "override ignored when trait absent")

	// An empty trait name keeps the original (hidden) behavior even if a present-placement is set.
	def.PlacementTrait = ""
	c.Equal(attribute.Hidden, def.EffectivePlacement(e), "empty trait name keeps it hidden")

	// A non-hidden placement never consults the trait override.
	def.Placement = attribute.Primary
	def.PlacementTrait = "Magery"
	c.Equal(attribute.Primary, def.EffectivePlacement(e), "non-hidden placement ignores override")
}

// TestAttributeDefPlacementResolution verifies that the kind and relevance of a hidden attribute follow the placement
// it takes once the trait it names is present, so that the sheet lays it out in that section alone.
func TestAttributeDefPlacementResolution(t *testing.T) {
	c := check.New(t)
	e := NewEntity()

	def := &AttributeDef{
		DefID:                "mana",
		Type:                 attribute.Integer,
		Base:                 "10",
		Placement:            attribute.Hidden,
		PlacementTrait:       "Magery",
		PlacementWhenPresent: attribute.Primary,
	}

	// Without the trait, the attribute is hidden, so it is not relevant to any displayed kind. (Relevant is the gate
	// used when laying out the sheet.)
	c.False(def.Relevant(e, PrimaryAttrKind), "hidden: not relevant as primary")
	c.False(def.Relevant(e, SecondaryAttrKind), "hidden: not relevant as secondary")

	// Adding the trait reveals it with the requested placement.
	e.Traits = append(e.Traits, newTraitNamed(e, "Magery"))
	c.True(def.Relevant(e, PrimaryAttrKind), "revealed: relevant as primary")
	c.False(def.Relevant(e, SecondaryAttrKind), "revealed: not relevant as secondary")
	c.True(def.Primary(e), "revealed: primary")
	c.False(def.Secondary(e), "revealed: not secondary")
	c.Equal(PrimaryAttrKind, def.Kind(e), "revealed: primary kind")

	// Switching the alternate placement to Secondary moves it to the secondary section.
	def.PlacementWhenPresent = attribute.Secondary
	c.True(def.Relevant(e, SecondaryAttrKind), "revealed as secondary: relevant as secondary")
	c.False(def.Relevant(e, PrimaryAttrKind), "revealed as secondary: not relevant as primary")
	c.Equal(SecondaryAttrKind, def.Kind(e), "revealed as secondary: secondary kind")
}

// TestAttributeDefsWithNullRows verifies that JSON null entries in an attribute definition list (or in a pool's
// threshold list) are dropped rather than dereferenced. json/v2 decodes a null array entry into a nil pointer without
// error, so a hand-edited or corrupt .attr file — or the SheetSettings.Attributes embedded in a .gcs sheet or a
// settings file — used to crash GCS with a nil-pointer panic instead of loading.
func TestAttributeDefsWithNullRows(t *testing.T) {
	c := check.New(t)

	const data = `{
	"version": 5,
	"rows": [
		{"id":"st","type":"integer","name":"ST","base":"10","cost_per_point":10},
		null,
		{"id":"hp","type":"pool","name":"HP","base":"$st","cost_per_point":2,"thresholds":[
			null,
			{"state":"Dead","value":"-$self*5","ops":["halve_move"]}
		]}
	]
}`
	defs, err := NewAttributeDefsFromFile(fstest.MapFS{"Test.attr": {Data: []byte(data)}}, "Test.attr")
	c.NoError(err, "a file with a null row should load")
	c.Equal(2, len(defs.Set), "the null row should be dropped")
	list := defs.List(false)
	c.Equal("st", list[0].ID(), "first surviving row")
	c.Equal(1, list[0].Order, "orders remain sequential with no gap for the dropped row")
	c.Equal("hp", list[1].ID(), "second surviving row")
	c.Equal(2, list[1].Order, "orders remain sequential with no gap for the dropped row")
	c.Equal(1, len(list[1].Thresholds), "the null threshold should be dropped")
	c.Equal("Dead", list[1].Thresholds[0].State, "the surviving threshold is intact")
	c.Equal("-$hp*5", list[1].Thresholds[0].Value, "$self is still resolved in the surviving threshold")

	// Cloning and hashing must not trip over the sanitized data either.
	c.NotNil(defs.Clone(), "clone works")
	c.Equal(Hash64(defs), Hash64(defs.Clone()), "hash of clone matches")
}

// TestAttributeDefPoolSettingsOnlyForPools pins that a definition read from a file keeps its thresholds and its counting
// up for the pool types alone, as a copy of one does, so that whether a definition has them never depends on whether it
// was loaded or copied, and that a pool's counting up is written out and hashed.
func TestAttributeDefPoolSettingsOnlyForPools(t *testing.T) {
	c := check.New(t)
	for _, typ := range attribute.Types {
		var def AttributeDef
		c.NoError(jio.Unmarshal([]byte(`{"id":"x","type":"`+typ.Key()+
			`","name":"X","increasing":true,"thresholds":[{"state":"Low"}]}`), &def))
		pool := typ == attribute.Pool || typ == attribute.PoolRef
		c.Equal(pool, len(def.Thresholds) != 0, "%s: thresholds loaded", typ.Key())
		c.Equal(pool, def.Increasing, "%s: counting up loaded", typ.Key())
		data, err := jio.Marshal(&def)
		c.NoError(err)
		c.Equal(pool, strings.Contains(string(data), `"increasing"`), "%s: counting up saved in %s", typ.Key(), data)

		built := &AttributeDef{
			DefID:      "x",
			Type:       typ,
			Increasing: true,
			Thresholds: []*PoolThreshold{NewPoolThreshold()},
		}
		copied := built.Clone()
		c.Equal(pool, len(copied.Thresholds) != 0, "%s: thresholds copied", typ.Key())
		c.Equal(pool, copied.Increasing, "%s: counting up copied", typ.Key())
	}
	down := &AttributeDef{DefID: "x", Type: attribute.Pool}
	up := down.Clone()
	up.Increasing = true
	c.NotEqual(Hash64(down), Hash64(up), "counting up changes the hash")
}

// TestNamelessAttributeNamedByFullNameOrID pins that a defined attribute with no name, as one just added in the
// attribute settings has until a name is typed, is named by its full name, or while that is empty too, by its ID,
// wherever it is named, rather than by nothing.
func TestNamelessAttributeNamedByFullNameOrID(t *testing.T) {
	c := check.New(t)
	for _, one := range []struct {
		fullName string
		want     string
	}{
		{"", "a"},
		{"Sanity", "Sanity"},
	} {
		e := NewEntity()
		def := &AttributeDef{
			DefID:    "a",
			Type:     attribute.Integer,
			FullName: one.fullName,
			Base:     "10",
			Order:    len(e.SheetSettings.Attributes.Set),
		}
		e.SheetSettings.Attributes.Set[def.DefID] = def
		e.Attributes.Set[def.DefID] = NewAttribute(e, def.DefID, def.Order)
		c.Equal(one.want, ResolveAttributeName(e, "a"))
		c.Equal(one.want, e.ResolveAttributeName("a"))
		bonus := NewAttributeBonus("a")
		c.Equal("+1 to "+one.want, bonus.Describe(e, nil, func(s string) string { return s }))
		_, current := AttributeChoices(e, "to", 0, "a")
		c.Equal("to "+one.want, current.Title)
		c.Equal(one.want, def.String(), "as the source of a bonus one of its thresholds gives")
		c.Equal(one.want, def.ResolveFullName())
		c.Equal(one.want, def.CombinedName())
		c.Equal(one.want+"|"+one.want, ResolveScript(e, ScriptSelfProvider{},
			`entity.attributes.filter(a => a.id == "a").map(a => a.name + "|" + a.fullName).join()`))
	}
}

// TestAttributesWithNullRows verifies that a JSON null entry in an entity's attribute list is dropped rather than
// dereferenced while decoding.
func TestAttributesWithNullRows(t *testing.T) {
	c := check.New(t)

	var attrs Attributes
	c.NoError(jio.Unmarshal([]byte(`[{"attr_id":"st","adj":2},null,{"attr_id":"dx","adj":1}]`), &attrs),
		"a null attribute entry should not panic or error")
	c.Equal(2, len(attrs.Set), "the null entry should be dropped")
	list := attrs.List()
	c.Equal("st", list[0].ID(), "first surviving attribute")
	c.Equal(0, list[0].Order, "orders remain sequential with no gap for the dropped entry")
	c.Equal("dx", list[1].ID(), "second surviving attribute")
	c.Equal(1, list[1].Order, "orders remain sequential with no gap for the dropped entry")
}

// TestAttributeDefKindByTypeAndPlacement pins down the classification for every combination of attribute type,
// placement and base kind, and checks that Primary, Secondary and Pool agree with Kind.
func TestAttributeDefKindByTypeAndPlacement(t *testing.T) {
	c := check.New(t)
	e := NewEntity()
	bases := map[string]bool{"10": true, "$iq": false} // base -> numeric?
	for _, typ := range attribute.Types {
		for _, placement := range attribute.Placements {
			for base, numeric := range bases {
				def := &AttributeDef{DefID: "x", Type: typ, Base: base, Placement: placement}
				var expected int
				switch typ {
				case attribute.PrimarySeparator:
					expected = PrimaryAttrKind
				case attribute.SecondarySeparator:
					expected = SecondaryAttrKind
				case attribute.PoolSeparator:
					expected = PoolAttrKind
				case attribute.Pool, attribute.PoolRef:
					expected = -1
					if placement == attribute.Automatic {
						expected = PoolAttrKind
					}
				default:
					switch {
					case placement == attribute.Primary, placement != attribute.Secondary && numeric:
						expected = PrimaryAttrKind
					default:
						expected = SecondaryAttrKind
					}
				}
				desc := typ.String() + "/" + placement.String() + "/" + base
				c.Equal(expected, def.Kind(e), desc)
				c.Equal(expected == PrimaryAttrKind, def.Primary(e), desc+" primary")
				c.Equal(expected == SecondaryAttrKind, def.Secondary(e), desc+" secondary")
				c.Equal(expected == PoolAttrKind, def.Pool(e), desc+" pool")
				for _, kind := range []int{PrimaryAttrKind, SecondaryAttrKind, PoolAttrKind} {
					c.Equal(kind == expected && placement != attribute.Hidden, def.Relevant(e, kind), desc+" relevant")
				}
			}
		}
	}
}

// TestAttributeDefReservedIDRefusedOnLoad pins that a definition whose ID is one of the ReservedIDs, which only a
// hand-edited file can hold since the attribute settings never give one, fails to load, on its own and within a set, so
// that nothing else need cope with an attribute standing where the Skill, Parry, Block, Size Modifier or 10 choices do.
func TestAttributeDefReservedIDRefusedOnLoad(t *testing.T) {
	c := check.New(t)
	for _, id := range ReservedIDs {
		def := `{"id":"` + id + `","type":"integer","name":"X","base":"10"}`
		c.HasError(jio.Unmarshal([]byte(def), &AttributeDef{}), "%s: alone", id)
		data := `{"version":5,"rows":[{"id":"st","type":"integer","name":"ST","base":"10","cost_per_point":10},` + def + `]}`
		_, err := NewAttributeDefsFromFile(fstest.MapFS{"Test.attr": {Data: []byte(data)}}, "Test.attr")
		c.HasError(err, "%s: in a set", id)
		if err != nil {
			c.Contains(err.Error(), `"`+id+`" uses a reserved ID`, "%s: names the ID", id)
		}
	}
	c.NoError(jio.Unmarshal([]byte(`{"id":"sm_","type":"integer","name":"X","base":"10"}`), &AttributeDef{}),
		"an ID SetID would turn a reserved one into loads")
	c.NoError(jio.Unmarshal([]byte(`{"id":"spell","type":"integer","name":"X","base":"10"}`), &AttributeDef{}),
		"an ID only a new definition is refused, which an existing one may have, loads")
}

// TestAttributeDefSetIDAvoidsReservedIDs verifies that SetID, which the attribute settings use, never gives a
// definition one of the ReservedIDs, nor the spell type's ID, which an existing definition may still have.
func TestAttributeDefSetIDAvoidsReservedIDs(t *testing.T) {
	c := check.New(t)
	for _, id := range append(slices.Clone(ReservedIDs), SpellID) {
		var def AttributeDef
		def.SetID(id)
		c.NotEqual(id, def.DefID, "%s: SetID changes it", id)
	}
}

// TestAttributeDefComputeCost verifies an attribute's point cost: the value times the cost per point, less the cost
// reduction and the definition's percentage for each level of a positive size modifier, though not for ST or HP under
// either Knowing Your Own Strength progression, with the reduction capped at 80% and a fraction of a point rounded up.
func TestAttributeDefComputeCost(t *testing.T) {
	c := check.New(t)
	e := NewEntity()
	defs := FactoryAttributeDefs()
	st := defs.Set[StrengthID]
	hp := defs.Set[HitPointsID]
	other := &AttributeDef{DefID: "x", Type: attribute.Integer, CostPerPoint: fxp.Ten, CostAdjPercentPerSM: fxp.Ten}
	for _, one := range []struct {
		name          string
		def           *AttributeDef
		progression   progression.Option
		costReduction fxp.Int
		value         int
		sm            int
		want          int
	}{
		{"plain", st, progression.BasicSet, 0, 5, 0, 50},
		{"size modifier", st, progression.BasicSet, 0, 5, 3, 35},
		{"cost reduction and size modifier", st, progression.BasicSet, fxp.Twenty, 5, 3, 25},
		{"negative size modifier", st, progression.BasicSet, fxp.Twenty, 5, -2, 40},
		{"capped at 80%", st, progression.BasicSet, fxp.Fifty, 5, 5, 10},
		{"fraction of a point", st, progression.BasicSet, fxp.FromInteger(35), 1, 0, 7},
		{"ST under Knowing Your Own Strength", st, progression.KnowingYourOwnStrength, 0, 5, 3, 50},
		{"HP under its variant without lift", hp, progression.KnowingYourOwnStrengthNoLift, 0, 5, 3, 10},
		{"another attribute under Knowing Your Own Strength", other, progression.KnowingYourOwnStrength, 0, 5, 3, 35},
	} {
		e.SheetSettings.DamageProgression = one.progression
		c.Equal(fxp.FromInteger(one.want),
			one.def.ComputeCost(e, fxp.FromInteger(one.value), one.costReduction, one.sm), one.name)
	}
}

// TestAttributeDefLegacyBase verifies that a definition saved when its base was an expression held in
// "attribute_base" loads with that expression converted to a script, unless it has a base of its own.
func TestAttributeDefLegacyBase(t *testing.T) {
	c := check.New(t)
	for _, one := range []struct {
		data string
		want string
	}{
		{`{"id":"x","type":"integer","name":"X","attribute_base":"$st/2"}`, ExprToScript("$st/2")},
		{`{"id":"x","type":"integer","name":"X","base":"$dx","attribute_base":"$st/2"}`, "$dx"},
	} {
		var def AttributeDef
		c.NoError(jio.Unmarshal([]byte(one.data), &def), one.data)
		c.Equal(one.want, def.Base, one.data)
	}
}
