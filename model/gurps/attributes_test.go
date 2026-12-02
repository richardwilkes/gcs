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
	"testing"

	"github.com/richardwilkes/gcs/v5/model/gurps/enums/attribute"
	"github.com/richardwilkes/toolbox/v2/check"
)

// TestResolveWithAttributeDefsLeavesTheEntityAlone verifies that what runs with other attribute definitions in place
// sees the attributes those define, one they add included and one they drop left out, and that the entity keeps its own
// definitions and attributes and none of the results found meanwhile.
func TestResolveWithAttributeDefsLeavesTheEntityAlone(t *testing.T) {
	c := check.New(t)
	e := NewEntity()
	e.Recalculate()
	defs, attrs := e.SheetSettings.Attributes, e.Attributes
	pending := defs.Clone()
	delete(pending.Set, "dx")
	pending.Set["a"] = &AttributeDef{DefID: "a", Type: attribute.Integer, Base: "7", Order: len(defs.Set)}
	const script = "[typeof $dx, typeof $a == 'undefined' ? 'none' : $a + 0].join()"
	c.Equal("object,none", ResolveScript(e, ScriptSelfProvider{}, script), "precondition: the entity's attributes")
	c.Equal("undefined,7", ResolveWithAttributeDefs(e, pending, func(pendingAttrs *Attributes) string {
		c.True(pendingAttrs == e.Attributes && pendingAttrs != attrs, "the attributes in place are copies")
		return ResolveScript(e, ScriptSelfProvider{}, script)
	}), "the attributes the other definitions define")
	c.True(defs == e.SheetSettings.Attributes && attrs == e.Attributes,
		"the entity keeps its own definitions and attributes")
	c.Equal("object,none", ResolveScript(e, ScriptSelfProvider{}, script), "and its own results")
}
