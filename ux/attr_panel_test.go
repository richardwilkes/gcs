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
	"slices"
	"strings"
	"testing"

	"github.com/richardwilkes/gcs/v5/model/criteria"
	"github.com/richardwilkes/gcs/v5/model/fxp"
	"github.com/richardwilkes/gcs/v5/model/gurps"
	"github.com/richardwilkes/gcs/v5/model/gurps/enums/attribute"
	"github.com/richardwilkes/gcs/v5/model/gurps/enums/feature"
	"github.com/richardwilkes/gcs/v5/model/gurps/enums/stlimit"
	"github.com/richardwilkes/gcs/v5/model/gurps/enums/wsel"
	"github.com/richardwilkes/gcs/v5/ux/uxtest"
	"github.com/richardwilkes/toolbox/v2/check"
	"github.com/richardwilkes/unison"
	"github.com/richardwilkes/unison/accessibility"
	"github.com/richardwilkes/unison/enums/role"
)

// TestAttrPanelHashReflectsTraitDrivenVisibility verifies that the panel's hash changes when a trait is added, removed,
// enabled, or disabled in a way that reveals or hides an attribute. Without folding the trait-driven placement into the
// hash, Sync would not rebuild the panel and the revealed/hidden attribute would not update on the sheet.
func TestAttrPanelHashReflectsTraitDrivenVisibility(t *testing.T) {
	c := check.New(t)
	e := gurps.NewEntity()

	// A hidden secondary attribute that becomes visible when the character has the "Magery" trait.
	defs := &gurps.AttributeDefs{Set: map[string]*gurps.AttributeDef{
		"mana": {AttributeDefData: gurps.AttributeDefData{
			DefID:                "mana",
			Type:                 attribute.Integer,
			Base:                 "10",
			Placement:            attribute.Hidden,
			PlacementTrait:       "Magery",
			PlacementWhenPresent: attribute.Secondary,
		}},
	}}

	panel := &AttrPanel{entity: e, kind: gurps.SecondaryAttrKind}
	hidden := panel.computeHash(defs)

	trait := gurps.NewTrait(e, nil, false)
	trait.Name = "Magery"
	e.Traits = append(e.Traits, trait)
	revealed := panel.computeHash(defs)
	c.NotEqual(hidden, revealed, "adding the trait must change the hash")

	trait.SetDisabled(true)
	c.Equal(hidden, panel.computeHash(defs), "disabling the trait must restore the hidden hash")

	trait.SetDisabled(false)
	c.Equal(revealed, panel.computeHash(defs), "re-enabling the trait must restore the revealed hash")

	e.Traits = nil
	c.Equal(hidden, panel.computeHash(defs), "removing the trait must restore the hidden hash")
}

// TestAttrPanelValueFieldTooltipMatchesNameLabel verifies that the tooltip on an attribute's name label lists the
// sources of its bonuses, after the full name for a point pool, and that the value field of the row carries the same
// tooltip, in all three kinds of panel. Sync must refresh both in place without rebuilding the panel, since a change to
// a trait or piece of equipment alters the bonuses without changing the attribute definitions. Users hover over the
// number at least as often as the name, so the sources of the bonuses must be reachable from there too.
func TestAttrPanelValueFieldTooltipMatchesNameLabel(t *testing.T) {
	for _, one := range []struct {
		name       string
		newPanel   func(*gurps.Entity, *TargetMgr) *AttrPanel
		attrID     string
		traitName  string
		withBonus  string
		withoutTip string
	}{
		{
			name:      "primary",
			newPanel:  NewPrimaryAttrPanel,
			attrID:    gurps.StrengthID,
			traitName: "Increased Strength",
			withBonus: "Includes modifiers from:\nIncreased Strength [+2]",
		},
		{
			name:      "secondary",
			newPanel:  NewSecondaryAttrPanel,
			attrID:    "will",
			traitName: "Strong Will",
			withBonus: "Includes modifiers from:\nStrong Will [+2]",
		},
		{
			name:       "pool",
			newPanel:   NewPointPoolsPanel,
			attrID:     "fp",
			traitName:  "Fit",
			withBonus:  "Fatigue Points\nIncludes modifiers from:\nFit [+2]",
			withoutTip: "Fatigue Points",
		},
	} {
		t.Run(one.name, func(t *testing.T) {
			c := check.New(t)
			e := gurps.NewEntity()
			e.Recalculate()
			panel := one.newPanel(e, NewTargetMgr(unison.NewPanel()))
			label := panel.nameLabels[one.attrID]
			c.NotNil(label, "the name label must be tracked")
			field := panel.valueFields[one.attrID]
			c.NotNil(field, "the value field must be tracked")
			if one.withoutTip == "" {
				c.Nil(label.Tooltip, "no bonuses means no tooltip on the name label")
				c.Nil(field.AsPanel().Tooltip, "no bonuses means no tooltip on the value field")
			} else {
				c.Equal(one.withoutTip, tooltipText(label.Tooltip), "without bonuses, only the full name is shown")
				c.Equal(one.withoutTip, tooltipText(field.AsPanel().Tooltip),
					"without bonuses, the value field shows what the name label shows")
			}

			trait := gurps.NewTrait(e, nil, false)
			trait.Name = one.traitName
			bonus := gurps.NewAttributeBonus(one.attrID)
			bonus.Amount = fxp.Two
			trait.Features = gurps.Features{bonus}
			e.Traits = append(e.Traits, trait)
			e.Recalculate()
			hash := panel.hash
			panel.Sync()
			c.Equal(hash, panel.hash, "a change to the bonuses alone must not rebuild the panel")
			c.True(label == panel.nameLabels[one.attrID], "the existing name label must be refreshed in place")
			c.True(field == panel.valueFields[one.attrID], "the existing value field must be refreshed in place")
			c.Equal(one.withBonus, tooltipText(field.AsPanel().Tooltip),
				"the value field lists the bonus and its source")
			c.Equal(tooltipText(label.Tooltip), tooltipText(field.AsPanel().Tooltip),
				"the value field and the name label show the same tooltip")

			e.Traits = nil
			e.Recalculate()
			panel.Sync()
			if one.withoutTip == "" {
				c.Nil(label.Tooltip, "removing the bonus removes the name label's tooltip")
				c.Nil(field.AsPanel().Tooltip, "removing the bonus removes the value field's tooltip")
			} else {
				c.Equal(one.withoutTip, tooltipText(label.Tooltip),
					"removing the bonus leaves just the full name behind")
				c.Equal(one.withoutTip, tooltipText(field.AsPanel().Tooltip),
					"removing the bonus leaves just the full name behind")
			}
		})
	}
}

// TestAttrPanelValueFieldKeepsValidationTooltip verifies that a Sync landing while the user has typed something invalid
// into an attribute's value field leaves the message explaining the problem in place, and that the bonus tooltip
// installed by that Sync takes over once the content is valid again. Sync runs on nearly every change to the sheet, so
// without this the explanation of why the typing was rejected would disappear while the user still needed it.
func TestAttrPanelValueFieldKeepsValidationTooltip(t *testing.T) {
	c := check.New(t)
	e := gurps.NewEntity()
	e.Recalculate()
	panel := NewPrimaryAttrPanel(e, NewTargetMgr(unison.NewPanel()))
	field, ok := panel.valueFields[gurps.StrengthID].(*IntegerField)
	c.True(ok, "the ST value field must be an integer field")

	field.SetText("not a number")
	c.Equal("Invalid value", tooltipText(field.Tooltip), "an invalid value explains itself via the tooltip")

	trait := gurps.NewTrait(e, nil, false)
	trait.Name = "Increased Strength"
	bonus := gurps.NewAttributeBonus(gurps.StrengthID)
	bonus.Amount = fxp.Two
	trait.Features = gurps.Features{bonus}
	e.Traits = append(e.Traits, trait)
	e.Recalculate()
	panel.Sync()
	c.Equal("Invalid value", tooltipText(field.Tooltip),
		"the tooltip installed by Sync must not displace the validation message")

	field.SetText("10")
	c.Equal("Includes modifiers from:\nIncreased Strength [+2]", tooltipText(field.Tooltip),
		"the bonus tooltip takes over once the value is valid again")
}

// TestAttrPanelMarksAttributesWhoseScriptsFail verifies that Sync, without a rebuild, marks the name of an attribute
// whose base script stops producing a result and leads the tooltips of its name and value with the error, and that
// both go once the script works again.
func TestAttrPanelMarksAttributesWhoseScriptsFail(t *testing.T) {
	c := check.New(t)
	e := gurps.NewEntity()
	e.SheetSettings.Attributes.Set["will"].Base = "entity.weightInPounds > 300 ? nosuch : 10"
	setWeight := func(pounds int) {
		e.Profile.Weight = fxp.WeightFromInteger(pounds, fxp.Pound)
		gurps.SuppressScriptResolveErrorLogging(e.Recalculate)
	}
	setWeight(150)
	panel := NewSecondaryAttrPanel(e, NewTargetMgr(unison.NewPanel()))
	label := panel.nameLabels["will"]
	field := panel.valueFields["will"]
	if label == nil || field == nil {
		t.Fatal("the Will row must be tracked")
	}
	marked := func() bool {
		_, isMark := label.Drawable.(*scriptErrorMark)
		return isMark
	}
	c.False(marked(), "a working script leaves the name unmarked")
	c.Nil(label.Tooltip, "a working script adds no tooltip")

	setWeight(400)
	hash := panel.hash
	// The fields resolve the failing script as they sync, which logs the error.
	gurps.SuppressScriptResolveErrorLogging(panel.Sync)
	c.Equal(hash, panel.hash, "a script that starts failing must not rebuild the panel")
	c.True(label == panel.nameLabels["will"], "the existing name label must be marked in place")
	c.True(marked(), "the name of an attribute whose script fails is marked")
	tip := tooltipText(label.Tooltip)
	c.True(strings.HasPrefix(tip, "Script error(s):\nBase Value: "), "the name's tooltip leads with the error: "+tip)
	c.Equal(tip, tooltipText(field.AsPanel().Tooltip), "the value field shows what the name shows")

	setWeight(150)
	panel.Sync()
	c.False(marked(), "the mark goes once the script works again")
	c.Nil(label.Tooltip, "as does the error in the name's tooltip")
	c.Nil(field.AsPanel().Tooltip, "and in the value field's")
}

// tooltipText returns the text of a tooltip built by newWrappedTooltip, one line per label. A nil tooltip yields a
// sentinel rather than panicking, so that a missing tooltip fails the comparison readably.
func tooltipText(tip *unison.Panel) string {
	if tip == nil {
		return "<nil>"
	}
	var lines []string
	for _, child := range tip.Children() {
		if label, ok := child.Self.(*unison.Label); ok {
			lines = append(lines, label.String())
		}
	}
	return strings.Join(lines, "\n")
}

// markdownText returns the text of the labels a rendered Markdown panel is drawn with, each ended by a line feed.
func markdownText(md *unison.Markdown) string {
	var b strings.Builder
	md.HasInSelfOrDescendants(func(p *unison.Panel) bool {
		if label, ok := p.Self.(*unison.Label); ok {
			b.WriteString(label.String())
			b.WriteByte('\n')
		}
		return false
	})
	return b.String()
}

// TestAttrPanelPointsFieldsAreSpokenAsPoints verifies that an attribute's points field is spoken as a count of points
// that follows the attribute, with the drawn text withheld from the node, since macOS would speak both the name and the
// text.
func TestAttrPanelPointsFieldsAreSpokenAsPoints(t *testing.T) {
	c := check.New(t)
	c.Equal("1 point", spokenPoints(fxp.One))
	c.Equal("-1 point", spokenPoints(fxp.NegOne))
	c.Equal("0 points", spokenPoints(0))
	c.Equal("40 points", spokenPoints(fxp.FromInteger(40)))
	c.Equal("2.5 points", spokenPoints(fxp.FromStringForced("2.5")))

	e := gurps.NewEntity()
	e.Recalculate()
	panel := NewPrimaryAttrPanel(e, NewTargetMgr(unison.NewPanel()))
	st := e.Attributes.Set[gurps.StrengthID]
	c.NotNil(st)
	children := panel.Children()
	i := slices.Index(children, panel.valueFields[gurps.StrengthID].AsPanel())
	if i < 2 {
		t.Fatalf("the points field must be laid out just before the value field, after the heading, but the value "+
			"field is child %d", i)
	}
	points, ok := children[i-1].Self.(*NonEditablePageField)
	if !ok {
		t.Fatalf("the panel before the value field must be the points field, not a %T", children[i-1].Self)
	}
	c.Equal("[0]", points.Text.String())
	c.Equal("0 points", points.Accessibility.Name)

	st.SetMaximum(st.Maximum() + fxp.Two)
	e.Recalculate()
	points.Sync()
	c.Equal("[20]", points.Text.String())
	c.Equal("20 points", points.Accessibility.Name, "the spoken points must follow the attribute")

	node := &accessibility.Node{Name: points.Accessibility.Name, Text: &accessibility.TextInfo{Text: "[20]"}}
	points.Accessibility.Callback(node)
	c.Nil(node.Text, "the drawn text must be withheld from the node")
	c.Equal("20 points", node.Name)
}

// tiredEntity returns a new entity whose FP are damaged to 7 of 10, which puts them in the Tired threshold, with the
// given features added to those the factory definitions give that threshold.
func tiredEntity(t *testing.T, features ...gurps.Feature) *gurps.Entity {
	t.Helper()
	e := gurps.NewEntity()
	var tired *gurps.PoolThreshold
	for _, one := range e.SheetSettings.Attributes.Set[gurps.FatiguePointsID].Thresholds {
		if one.State == "Tired" {
			tired = one
		}
	}
	if tired == nil {
		t.Fatal("the factory FP definition must have a Tired threshold")
	}
	tired.Features = append(tired.Features, features...)
	e.Attributes.Set[gurps.FatiguePointsID].Damage = fxp.Seven
	e.Recalculate()
	return e
}

// TestAttrPanelShowsAdjustedCurrentValue verifies that the value field of an attribute held away from its maximum by a
// pool threshold shows the current value in adjustedInk, names the maximum in its tooltip and spoken name, and puts
// the maximum in place for editing, with the current value spoken in its name instead, also for an assistive
// technology replacing the value without focusing the field, whose edit undo then reverts to the maximum, and that all
// of that goes once the threshold no longer applies.
func TestAttrPanelShowsAdjustedCurrentValue(t *testing.T) {
	c := check.New(t)
	halveST := gurps.NewAttributeBonus(gurps.StrengthID)
	halveST.Multiply = true
	halveST.Amount = fxp.Half
	e := tiredEntity(t, halveST)
	panel := NewPrimaryAttrPanel(e, NewTargetMgr(unison.NewPanel()))
	root := newPageUndoRoot()
	root.AddChild(panel)
	st := e.Attributes.Set[gurps.StrengthID]
	field, ok := panel.valueFields[gurps.StrengthID].(*IntegerField)
	c.True(ok, "the ST value field must be an integer field")
	dx, ok := panel.valueFields[gurps.DexterityID].(*IntegerField)
	c.True(ok, "the DX value field must be an integer field")
	normalInk := dx.OnEditableInk
	c.NotEqual(adjustedInk, normalInk, "an attribute left alone is drawn in the normal ink")
	spokenName := func() string {
		node := &accessibility.Node{Name: "ST"}
		field.Accessibility.Callback(node)
		return node.Name
	}

	c.Equal("5", field.Text(), "the current value shows while the field is not being edited")
	c.Equal(adjustedInk, field.OnEditableInk, "the adjusted value is drawn in adjustedInk")
	tip := tooltipText(field.Tooltip)
	c.Contains(tip, "Adjusted from 10", "the tooltip names the maximum")
	c.Contains(tip, "Tired (FP) [×0.5]", "the tooltip names the threshold")
	c.Equal("ST, adjusted from 10", spokenName())

	field.gainedFocus()
	c.Equal("10", field.Text(), "the maximum is what is edited")
	c.Equal("ST, adjusted to 5", spokenName(), "while the maximum is edited, the current value is spoken")
	field.lostFocus()
	c.Equal("5", field.Text(), "the current value returns once the focus is lost")
	c.Equal("ST, adjusted from 10", spokenName(), "and so does the spoken maximum")

	for _, req := range []accessibility.ActionRequest{
		{Action: accessibility.SetValue, Value: "12"},
		{Action: accessibility.ReplaceText, Start: 0, End: 1, Value: "12"},
	} {
		c.True(field.PerformAccessibilityAction(req), "%v: an assistive technology may replace the value", req.Action)
		c.Equal(fxp.Twelve, st.Maximum(), "%v: an assistive technology's value replaces the maximum", req.Action)
		root.mgr.Undo()
		c.Equal(fxp.Ten, st.Maximum(), "%v: undo restores the maximum rather than the current value shown",
			req.Action)
		// Undo focuses the field, which can't take the focus without a window.
		field.gainedFocus()
		c.Equal("10", field.Text(), "%v: undo puts the maximum in place for editing", req.Action)
		field.lostFocus()
		c.Equal("5", field.Text(), "%v: the current value returns once the focus is lost", req.Action)
	}
	c.False(field.PerformAccessibilityAction(accessibility.ActionRequest{
		Action: accessibility.ReplaceText, Start: 1, End: 1, Value: "0",
	}), "a range of the current value shown means nothing in the maximum, so replacing it is refused")
	c.Equal(fxp.Ten, st.Maximum(), "a refused replacement leaves the maximum alone")
	c.Equal("5", field.Text(), "a refused replacement leaves the current value showing")

	e.Attributes.Set[gurps.FatiguePointsID].Damage = 0
	e.Recalculate()
	DeepSync(panel)
	c.Equal("10", field.Text(), "rested, the current value is the maximum")
	c.Equal(normalInk, field.OnEditableInk, "rested, the value is drawn in the normal ink")
	c.NotContains(tooltipText(field.Tooltip), "Tired", "rested, the tooltip no longer names the threshold")
	c.Equal("ST", spokenName(), "rested, the spoken name is just the attribute's")
	c.True(field.PerformAccessibilityAction(accessibility.ActionRequest{
		Action: accessibility.ReplaceText, Start: 1, End: 2, Value: "1",
	}), "rested, the value shown is the maximum, so a range of it may be replaced")
	c.Equal(fxp.Eleven, st.Maximum(), "rested, replacing a range of the value shown edits the maximum")
}

// TestAttrPanelShowsAdjustedDisplayOnlyValue verifies that the value of a display-only attribute held away from its
// maximum by a pool threshold is drawn in adjustedInk and spoken as adjusted from the maximum, with the drawn text
// withheld, since macOS would speak both, and that it is drawn and spoken as before once the threshold no longer
// applies.
func TestAttrPanelShowsAdjustedDisplayOnlyValue(t *testing.T) {
	c := check.New(t)
	halve := gurps.NewAttributeBonus("shown")
	halve.Multiply = true
	halve.Amount = fxp.Half
	e := tiredEntity(t, halve)
	e.SheetSettings.Attributes.Set["shown"] = &gurps.AttributeDef{
		DefID:     "shown",
		Type:      attribute.IntegerRef,
		Placement: attribute.Secondary,
		Name:      "Shown",
		Base:      "10",
	}
	e.Attributes.Set["shown"] = gurps.NewAttribute(e, "shown", len(e.Attributes.Set))
	fp := e.Attributes.Set[gurps.FatiguePointsID]
	fp.Damage = 0
	e.Recalculate()
	panel := NewSecondaryAttrPanel(e, NewTargetMgr(unison.NewPanel()))
	field, ok := panel.valueFields["shown"].(*NonEditablePageField)
	if !ok {
		t.Fatalf("the value field of a display-only attribute must be a non-editable field, not a %T",
			panel.valueFields["shown"])
	}
	normalInk := field.OnBackgroundInk
	c.NotEqual(adjustedInk, normalInk, "rested, the value is drawn in the normal ink")
	// spoken returns the node describing the field, which, as for any static text, is named by the text it draws.
	spoken := func() *accessibility.Node {
		text := field.Text.String()
		node := &accessibility.Node{Role: role.Label, Name: text, Text: &accessibility.TextInfo{Text: text}}
		field.Accessibility.Callback(node)
		return node
	}
	// drawnInk returns the ink the field's text is drawn in.
	drawnInk := func() unison.Ink {
		var ink unison.Ink
		field.Text.AdjustDecorations(func(d *unison.TextDecoration) { ink = d.OnBackgroundInk })
		return ink
	}
	for _, damage := range []fxp.Int{fxp.Seven, 0} {
		fp.Damage = damage
		e.Recalculate()
		DeepSync(panel)
		node := spoken()
		if damage != 0 {
			c.Equal("5", field.Text.String(), "tired, the current value is halved")
			c.Equal(adjustedInk, field.OnBackgroundInk, "tired, the value is drawn in adjustedInk")
			c.Equal(adjustedInk, drawnInk(), "tired, the value is drawn in adjustedInk")
			c.Equal("5, adjusted from 10", node.Name, "tired, the adjustment is spoken")
			c.Nil(node.Text, "tired, the drawn text is withheld")
			continue
		}
		c.Equal("10", field.Text.String(), "rested again, the current value is the maximum")
		c.Equal(normalInk, field.OnBackgroundInk, "rested again, the value is drawn in the normal ink")
		c.Equal(normalInk, drawnInk(), "rested again, the value is drawn in the normal ink")
		c.Equal("10", node.Name, "rested again, the value alone is spoken")
		c.NotNil(node.Text, "rested again, the drawn text is left alone")
	}
}

// TestAttrPanelStandInLimitedBonusesAreNotAdjustments verifies that the value field of an attribute standing in for
// Striking ST, Lifting ST or Throwing ST, whose current value takes the ST bonuses limited to that use as part of the
// value, as the ST the sheet works out for that use without it does, is drawn in the normal ink and neither named nor
// spoken as adjusted while no threshold or multiplier alters it, even when it allows decimals and its current value
// drops the fraction its maximum has, and that it is once the factory Tired threshold halves lifting ST.
func TestAttrPanelStandInLimitedBonusesAreNotAdjustments(t *testing.T) {
	for _, standIn := range []struct {
		id         string
		name       string
		limitation stlimit.Option
	}{
		{id: gurps.StrikingStrengthID, name: "Striking ST", limitation: stlimit.StrikingOnly},
		{id: gurps.LiftingStrengthID, name: "Lifting ST", limitation: stlimit.LiftingOnly},
		{id: gurps.ThrowingStrengthID, name: "Throwing ST", limitation: stlimit.ThrowingOnly},
	} {
		for _, one := range []struct {
			name    string
			typ     attribute.Type
			base    string
			maximum string
		}{
			{name: "integer", typ: attribute.Integer, base: "$st", maximum: "10"},
			{name: "decimal", typ: attribute.Decimal, base: "$st + 0.5", maximum: "10.5"},
		} {
			t.Run(standIn.name+" "+one.name, func(t *testing.T) {
				c := check.New(t)
				e := gurps.NewEntity()
				e.SheetSettings.Attributes.Set[standIn.id] = &gurps.AttributeDef{
					DefID: standIn.id,
					Type:  one.typ,
					Name:  standIn.name,
					Base:  one.base,
				}
				e.Attributes.Set[standIn.id] = gurps.NewAttribute(e, standIn.id, len(e.Attributes.Set))
				trait := gurps.NewTrait(e, nil, false)
				trait.Name = "Harness"
				bonus := gurps.NewAttributeBonus(gurps.StrengthID)
				bonus.Amount = fxp.Two
				bonus.Limitation = standIn.limitation
				trait.Features = gurps.Features{bonus}
				e.Traits = append(e.Traits, trait)
				e.Recalculate()
				panel := NewSecondaryAttrPanel(e, NewTargetMgr(unison.NewPanel()))
				var field *unison.Field
				switch f := panel.valueFields[standIn.id].(type) {
				case *IntegerField:
					field = f.Field
				case *DecimalField:
					field = f.Field
				default:
					t.Fatalf("the %s value field must be a numeric field, not a %T", standIn.name, f)
				}
				spokenName := func() string {
					node := &accessibility.Node{Name: standIn.name}
					field.Accessibility.Callback(node)
					return node.Name
				}
				normalInk := field.OnEditableInk

				c.Equal("12", field.Text(), "the current value takes the limited ST bonus")
				tip := tooltipText(field.Tooltip)
				c.Contains(tip, "Harness [+2]", "the tooltip names the limited ST bonus")
				c.NotContains(tip, "Adjusted from", "a limited ST bonus is not an adjustment")
				c.Equal(standIn.name, spokenName(), "a limited ST bonus is not spoken as an adjustment")
				c.NotEqual(adjustedInk, field.OnEditableInk, "a limited ST bonus is not drawn in adjustedInk")
				if standIn.limitation != stlimit.LiftingOnly {
					return // The factory Tired threshold halves lifting ST alone.
				}

				e.Attributes.Set[gurps.FatiguePointsID].Damage = fxp.Seven
				e.Recalculate()
				DeepSync(panel)
				c.Equal("6", field.Text(), "tired, the current value is halved")
				c.Contains(tooltipText(field.Tooltip), "Adjusted from "+one.maximum,
					"tired, the tooltip names the maximum")
				c.Equal(standIn.name+", adjusted from "+one.maximum, spokenName(), "tired, the adjustment is spoken")
				c.Equal(adjustedInk, field.OnEditableInk, "tired, the value is drawn in adjustedInk")

				e.Attributes.Set[gurps.FatiguePointsID].Damage = 0
				e.Recalculate()
				DeepSync(panel)
				c.Equal(normalInk, field.OnEditableInk, "rested, the value is drawn in the normal ink again")
			})
		}
	}
}

// TestAttrPanelPoolStateListsThresholdFeatures verifies that the state of a pool whose current threshold has features
// is drawn in adjustedInk, with those features listed in its tooltip after the explanation, a switchable one without
// saying it is, since a threshold has no switch, and each as written rather than as Markdown, that the features a
// threshold ignores are neither listed nor enough to draw the state in adjustedInk, and that a threshold with no state
// is named as tooltips name it.
func TestAttrPanelPoolStateListsThresholdFeatures(t *testing.T) {
	c := check.New(t)
	switchable := gurps.NewAttributeBonus(gurps.DexterityID)
	switchable.SetSwitchable(true)
	lore := gurps.NewTraitBonus()
	lore.NameCriteria = criteria.Text{Compare: criteria.IsText, Qualifier: "Hidden _Lore_ of `Old`"}
	e := tiredEntity(t, switchable, lore)
	perLevel := gurps.NewAttributeBonus(gurps.StrengthID)
	perLevel.Amount = fxp.Two
	perLevel.PerLevel = true
	thisWeapon := gurps.NewWeaponBonus(feature.WeaponBonus)
	thisWeapon.SelectionType = wsel.ThisWeapon
	for _, one := range e.SheetSettings.Attributes.Set[gurps.FatiguePointsID].Thresholds {
		if one.State == "Tiring" {
			one.Features = gurps.Features{perLevel, gurps.NewAttributeBonus(gurps.FatiguePointsID), thisWeapon}
		}
	}
	panel := NewPointPoolsPanel(e, NewTargetMgr(unison.NewPanel()))
	label := panel.stateLabels[gurps.FatiguePointsID]
	c.NotNil(label, "the FP state label must be tracked")
	stateInk := func() unison.Ink {
		var ink unison.Ink
		label.Text.AdjustDecorations(func(d *unison.TextDecoration) { ink = d.OnBackgroundInk })
		return ink
	}
	c.Equal("[TIRED]", strings.ToUpper(label.Text.String()))
	c.Equal(adjustedInk, stateInk(), "a threshold with features is drawn in adjustedInk")
	md, _ := uxtest.FirstPanelOfType[*unison.Markdown](label.Tooltip)
	c.NotNil(md, "the tooltip must hold the explanation")
	text := markdownText(md)
	c.True(strings.HasPrefix(text, "Move, Dodge and ST are halved"), "the explanation leads the tooltip: %s", text)
	c.Contains(text, "\n•\n×0.5 to ", "the features are listed after it")
	c.Contains(text, "\n•\n+1 to DX\n", "a switchable one among them")
	c.NotContains(text, "switched on", "without a switch")
	c.Contains(text, "\n•\n+1 to the level of trait Hidden _Lore_ of `Old`\n", "a description shows as written")

	e.Attributes.Set[gurps.FatiguePointsID].Damage = fxp.Two
	e.Recalculate()
	panel.Sync()
	c.Equal("[TIRING]", strings.ToUpper(label.Text.String()))
	c.NotEqual(adjustedInk, stateInk(), "a threshold whose features all do nothing is drawn in the normal ink")
	c.Nil(label.Tooltip, "and lists none of them, there being no explanation either")

	threshold := e.Attributes.Set[gurps.FatiguePointsID].CurrentThreshold()
	threshold.State = ""
	panel.Sync()
	c.Equal("[UNNAMED THRESHOLD]", strings.ToUpper(panel.stateLabels[gurps.FatiguePointsID].Text.String()),
		"a threshold with no state is named as tooltips name it")
}

// TestAttrPanelPoolRowFollowsItsDirection verifies that a pool's row reads "of" between its current value and its
// maximum and keeps the current value at or below the maximum, while that of a pool that counts up reads "from" between
// its current value and the value it starts from and keeps the current value at or above that, with both fields
// refusing a fraction and the second named for what it holds, that a change to the pool's value, made in that field
// or, for a display-only pool, by its base, carries the current value and its limit with it, and that a change of the
// pool's direction keeps what it has lost or gained.
func TestAttrPanelPoolRowFollowsItsDirection(t *testing.T) {
	for _, one := range []struct {
		name       string
		joiner     string
		valueName  string
		threeAway  string
		beyond     string
		moved      string
		typ        attribute.Type
		increasing bool
	}{
		{name: "down", typ: attribute.Pool, joiner: "of", valueName: "Maximum Pool", threeAway: "7", beyond: "12", moved: "9"},
		{name: "up", typ: attribute.Pool, joiner: "from", valueName: "Starting Pool", threeAway: "13", beyond: "8", moved: "15", increasing: true},
		{name: "display-only down", typ: attribute.PoolRef, joiner: "of", threeAway: "7", beyond: "12", moved: "9"},
		{name: "display-only up", typ: attribute.PoolRef, joiner: "from", threeAway: "13", beyond: "8", moved: "15", increasing: true},
	} {
		t.Run(one.name, func(t *testing.T) {
			c := check.New(t)
			e := gurps.NewEntity()
			def := &gurps.AttributeDef{
				DefID:      "pool",
				Type:       one.typ,
				Name:       "Pool",
				Base:       "10",
				Increasing: one.increasing,
				Order:      1000,
			}
			e.SheetSettings.Attributes.Set["pool"] = def
			attr := gurps.NewAttribute(e, "pool", 1000)
			e.Attributes.Set["pool"] = attr
			e.Recalculate()
			panel := NewPointPoolsPanel(e, NewTargetMgr(unison.NewPanel()))
			root := newPageUndoRoot()
			root.AddChild(panel)
			current, ok := refKeySelf(panel.AsPanel(), panel.prefix+"pool:cur").(*DecimalField)
			if !ok {
				t.Fatal("the row has a field for the current value")
			}
			children := panel.Children()
			i := slices.Index(children, current.AsPanel())
			c.Equal([]string{one.joiner}, uxtest.LabelTexts(children[i+1]), "the word between the fields")
			c.False(current.RuneTypedCallback('.'), "a pool holds whole numbers, so its current value refuses a decimal point")

			current.SetText(one.threeAway)
			c.Equal(fxp.Three, attr.Damage, "the current value is three away from the pool's value")
			current.SetText(one.beyond)
			c.Equal(fxp.Int(0), attr.Damage, "a current value on the other side of the pool's value is brought back to it")

			current.SetText(one.threeAway)
			if one.typ == attribute.Pool {
				value, isField := panel.valueFields["pool"].(*DecimalField)
				if !isField {
					t.Fatal("the row has a field for the pool's value")
				}
				c.Equal(one.valueName, value.Accessibility.Name)
				c.False(value.RuneTypedCallback('.'), "a pool holds whole numbers, so its value refuses a decimal point")
				value.SetText("12")
			} else {
				def.Base = "12"
				e.Recalculate()
				DeepSync(root)
			}
			c.Equal(fxp.Twelve, attr.Maximum())
			c.Equal(fxp.Three, attr.Damage, "a change to the pool's value leaves what it has lost or gained alone")
			c.Equal(one.moved, current.Text(), "so the current value moves with it")
			limit := current.Max()
			if one.increasing {
				limit = current.Min()
			}
			c.Equal(fxp.Twelve, limit, "as does the limit on the current value")

			// The attribute settings put copies of the definitions in place, and a sync reaches the row's fields before
			// the panel rebuilds the row.
			defs := e.SheetSettings.Attributes.Clone()
			defs.Set["pool"].Increasing = !one.increasing
			e.SheetSettings.Attributes = defs
			e.Recalculate()
			DeepSync(root)
			c.Equal(fxp.Three, attr.Damage, "a change of direction keeps what the pool has lost or gained")
		})
	}
}

// TestAttrPanelNamesNamelessAttributeByID verifies that an attribute with neither a short nor a full name is labeled
// with its ID, that a point pool with only a full name is labeled with it rather than left to say it in a tooltip, and
// that a separator without a name stays a plain line.
func TestAttrPanelNamesNamelessAttributeByID(t *testing.T) {
	c := check.New(t)
	e := gurps.NewEntity()
	for _, def := range []*gurps.AttributeDef{
		{DefID: "sep", Type: attribute.PrimarySeparator},
		{DefID: "bare", Type: attribute.Integer, Placement: attribute.Primary, Base: "10"},
		{DefID: "barepool", Type: attribute.Pool, Base: "10"},
		{DefID: "sanity", Type: attribute.Pool, FullName: "Sanity", Base: "10"},
	} {
		def.Order = len(e.SheetSettings.Attributes.Set)
		e.SheetSettings.Attributes.Set[def.DefID] = def
		if !def.IsSeparator() {
			e.Attributes.Set[def.DefID] = gurps.NewAttribute(e, def.DefID, def.Order)
		}
	}
	e.Recalculate()

	primary := NewPrimaryAttrPanel(e, NewTargetMgr(unison.NewPanel()))
	c.Equal("bare", primary.nameLabels["bare"].String())
	c.Equal(1, len(uxtest.PanelsOfType[*unison.Separator](primary.AsPanel())),
		"a separator without a name is a line, not a title")

	pools := NewPointPoolsPanel(e, NewTargetMgr(unison.NewPanel()))
	c.Equal("barepool", pools.nameLabels["barepool"].String())
	c.Equal("Sanity", pools.nameLabels["sanity"].String())
	c.Nil(pools.nameLabels["sanity"].Tooltip, "the full name the label shows is not repeated in its tooltip")
}

// TestAttrPanelSeparatorShowsAndHidesItsSection verifies that a click on a separator's button hides the attributes that
// follow it, which start out shown, and that another click shows them again.
func TestAttrPanelSeparatorShowsAndHidesItsSection(t *testing.T) {
	c := check.New(t)
	screen, _ := uxtest.StartHeadlessWorkspace(t, c)
	e := gurps.NewEntity()
	e.SheetSettings.Attributes.Set["sep"] = &gurps.AttributeDef{
		DefID: "sep",
		Type:  attribute.SecondarySeparator,
		Name:  "Extras",
		Order: 1000,
	}
	e.SheetSettings.Attributes.Set["extra"] = &gurps.AttributeDef{
		DefID:     "extra",
		Type:      attribute.Integer,
		Placement: attribute.Secondary,
		Name:      "Extra",
		Base:      "10",
		Order:     1001,
	}
	e.Attributes.Set["extra"] = gurps.NewAttribute(e, "extra", 1001)
	e.Recalculate()
	var panel *AttrPanel
	screen.Do(func() {
		sheet := NewSheet("test"+gurps.SheetExt, e)
		DisplayNewDockable(sheet)
		for _, one := range uxtest.PanelsOfType[*AttrPanel](sheet.AsPanel()) {
			if one.kind == gurps.SecondaryAttrKind {
				panel = one
			}
		}
	})
	if panel == nil {
		t.Fatal("the sheet shows the secondary attributes")
	}
	// shown returns the IDs of the attributes the panel shows, of those around the separator.
	shown := func() []string {
		var ids []string
		screen.Do(func() {
			for _, id := range []string{"will", "extra"} {
				if _, ok := panel.nameLabels[id]; ok {
					ids = append(ids, id)
				}
			}
		})
		return ids
	}
	all := []string{"will", "extra"}
	c.Equal(all, shown(), "the attributes after the separator start out shown")
	for _, want := range [][]string{{"will"}, all} {
		screen.Do(func() {
			buttons := uxtest.PanelsOfType[*unison.Button](panel.AsPanel())
			c.Equal(1, len(buttons), "the separator alone has a button")
			if len(buttons) == 1 {
				buttons[0].ClickCallback()
			}
		})
		c.Equal(want, shown(), "a click on the separator's button shows or hides what follows it")
	}
}
