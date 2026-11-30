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
	"fmt"
	"strings"
	"testing"

	"github.com/richardwilkes/gcs/v5/model/criteria"
	"github.com/richardwilkes/gcs/v5/model/fxp"
	"github.com/richardwilkes/gcs/v5/model/gurps"
	"github.com/richardwilkes/gcs/v5/model/gurps/enums/picker"
	"github.com/richardwilkes/gcs/v5/ux/uxtest"
	"github.com/richardwilkes/toolbox/v2/check"
	"github.com/richardwilkes/unison"
)

// newKnightSession returns a session over a knight template's deeply nested class advantages, and its rows by name.
func newKnightSession() (s *pickerSession[*gurps.Trait], n map[string]*gurps.Trait) {
	n = make(map[string]*gurps.Trait)
	leaf := func(name string, points int) *gurps.Trait {
		trait := gurps.NewTrait(nil, nil, false)
		trait.Name = name
		trait.BasePoints = fxp.FromInteger(points)
		n[name] = trait
		return trait
	}
	pick := func(name string, pt picker.Type, qualifier int, children ...*gurps.Trait) *gurps.Trait {
		trait := gurps.NewTrait(nil, nil, true)
		trait.Name = name
		trait.TemplatePicker.Type = pt
		trait.TemplatePicker.Qualifier.Compare = criteria.EqualsNumber
		trait.TemplatePicker.Qualifier.Qualifier = fxp.FromInteger(qualifier)
		trait.Children = children
		SetParents(children, trait)
		n[name] = trait
		return trait
	}
	// Each option's name is its cost.
	mods := func(name string, choices ...[]string) *gurps.Trait {
		trait := leaf(name, 0)
		for _, costs := range choices {
			choice := newTraitModifierChoiceFor(nil, true, costs)
			for _, option := range choice.Children {
				option.CostAdj = option.Name
			}
			trait.AddModifiers(choice)
		}
		return trait
	}
	resPart := mods("resPart", []string{"+30", "+15", "+10", "+5"}, []string{"x1", "x0.5"})
	resPart.Preconfigured = true
	resPart.Modifiers[0].Children[2].SetDisabled(false)
	root := pick("root", picker.Points, 60,
		leaf("ea", 25), leaf("ep", 5),
		pick("fit", picker.Count, 1, leaf("fit1", 5), leaf("fit2", 15)),
		pick("order", picker.Count, 1,
			pick("rose", picker.Points, 20,
				pick("graces", picker.Count, 1, leaf("voice", 10), leaf("charisma", 5)),
				mods("res", []string{"+30", "+15", "+10", "+5"}, []string{"x1", "x0.5"}),
				leaf("honest", 1)),
			pick("lion", picker.Points, 25,
				pick("honors", picker.Count, 1, leaf("cr", 15), leaf("hpt", 10), leaf("htk", 4)),
				mods("wm", []string{"+20", "+25", "+30", "+35", "+40", "+45"}),
				leaf("fear2", 4)),
			leaf("tower", 5)),
		leaf("luck", 15), leaf("shield", 15), resPart)
	return newPickerSession(promptOperation{}, []*gurps.Trait{root}, true), n
}

func choose(s *pickerSession[*gurps.Trait], n map[string]*gurps.Trait, names ...string) {
	for _, name := range names {
		s.chosen[n[name]] = true
	}
}

// resolveRows asks about the choices among the rows as a run of their own, as processPickers does for a part, then
// returns the rows with each choice replaced by what was picked from it, or true for abort if a dialog was canceled.
func resolveRows[T gurps.Node[T]](s *pickerSession[T], rows []T) (revised []T, abort bool) {
	s.op.run = &promptRun{}
	if !s.op.run.ask(func() bool { return s.askRows(rows) }) {
		return nil, true
	}
	return s.processRows(rows), false
}

// pickerTurn is a dialog a test expects to come up next, named for its choice and how many dialogs it is stacked on, as
// in "root 0", with what is done in it and the response it is closed with.
type pickerTurn struct {
	dialog   string
	answer   func()
	response int
}

// pickerScript stands in for the dialogs of one or more sessions, and for the other prompts of their run, answering
// each with the next of its turns.
type pickerScript struct {
	c     check.Checker
	turns []pickerTurn
}

// take does the next turn, if it is for the dialog, and returns the response it closes with. One that comes up out of
// turn fails the test and is canceled.
func (p *pickerScript) take(dialog string) int {
	if len(p.turns) == 0 {
		p.c.True(false, "%s comes up after every dialog expected", dialog)
		return unison.ModalResponseCancel
	}
	turn := p.turns[0]
	p.turns = p.turns[1:]
	if turn.dialog != dialog {
		p.c.Equal(turn.dialog, dialog, "the dialogs come up in turn")
		return unison.ModalResponseCancel
	}
	if turn.answer != nil {
		turn.answer()
	}
	return turn.response
}

// followScript has the script stand in for the session's dialogs.
func followScript[T gurps.Node[T]](p *pickerScript, s *pickerSession[T]) {
	s.runPicker = func(row T, depth int) int { return p.take(fmt.Sprintf("%s %d", row.String(), depth)) }
}

// TestPickerSessionExpectsByTheRules verifies that a choice is expected to cost what its rules say, whatever is
// picked below it, and that what is picked rolls up to the top.
func TestPickerSessionExpectsByTheRules(t *testing.T) {
	c := check.New(t)
	s, n := newKnightSession()
	choose(s, n, "ea", "ep", "fit", "order")
	c.Equal("40~70 / 60", s.pillText(n["root"]), "an unpicked choice counts as its rules expect")
	c.Equal(pickerOpen, s.state(n["root"]))

	choose(s, n, "lion", "honors", "cr", "wm", "fear2")
	c.Equal("39~64 / 25", s.pillText(n["lion"]))
	c.Equal(pickerError, s.state(n["lion"]))
	c.Equal("5~25", s.expected[pickerMeasureKey[*gurps.Trait]{n["order"], picker.Points}].String())
	c.Equal("39~64", s.actual(n["order"], picker.Points).String(), "the overage shows on the line it is on")
	c.Equal("1 / 1", s.pillText(n["order"]))
	c.Equal(pickerWarning, s.state(n["order"]), "a child's error is a warning to its parent")
	c.Equal("74~109 / 60", s.pillText(n["root"]))
	c.Equal(pickerError, s.state(n["root"]))

	n["wm"].Modifiers[0].Children[4].SetDisabled(false)
	c.Equal("39~64", s.actual(n["lion"], picker.Points).String(), "a pick is only a default until answered")
	s.modsAnswered[n["wm"]] = true
	c.Equal("59", s.actual(n["lion"], picker.Points).String())
	c.Equal("94~104 / 60", s.pillText(n["root"]))
}

// TestPickerSessionStates verifies each of the four states a choice can be in.
func TestPickerSessionStates(t *testing.T) {
	c := check.New(t)
	s, n := newKnightSession()
	choose(s, n, "ea", "ep")
	c.Equal("30 / 60", s.pillText(n["root"]))
	c.Equal(pickerError, s.state(n["root"]))

	s, n = newKnightSession()
	root := n["root"]
	choose(s, n, "ea", "fit", "fit2", "order", "tower", "luck")
	c.Equal("60 / 60", s.pillText(root))
	c.Equal(pickerOK, s.state(root))
	root.TemplatePicker.Qualifier.Compare = criteria.AtLeastNumber
	choose(s, n, "ep")
	c.Equal("65 / ≥60", s.pillText(root))
	c.Equal(pickerOK, s.state(root))

	s, n = newKnightSession()
	choose(s, n, "ea", "fit", "fit1", "fit2", "luck")
	c.Equal("2 / 1", s.pillText(n["fit"]))
	c.Equal("20", s.actual(n["fit"], picker.Points).String(), "a count overridden past its number costs every pick")
	c.Equal("60 / 60", s.pillText(n["root"]))
	c.Equal(pickerWarning, s.state(n["root"]))

	s, n = newKnightSession()
	choose(s, n, "ea", "order", "rose", "luck")
	c.Equal("60 / 60", s.pillText(n["root"]), "an unpicked points choice counts as its target")
	c.Equal(pickerOpen, s.state(n["order"]), "but is still to be answered")
	c.Equal(pickerOpen, s.state(n["root"]))

	c.False(s.resolved(n["resPart"]), "a preconfigured row with a mandatory pick missing")
	n["resPart"].Modifiers[1].Children[0].SetDisabled(false)
	c.True(s.resolved(n["resPart"]))
	n["wm"].Modifiers[0].Children[0].SetDisabled(false)
	c.False(s.resolved(n["wm"]))
	s.modsAnswered[n["wm"]] = true
	c.True(s.resolved(n["wm"]))
}

// TestPickerSessionProcessesRows verifies that choices already answered are applied without their dialog, that the
// rest are asked once what holds them has been, and that canceling any of them, however deep, cancels.
func TestPickerSessionProcessesRows(t *testing.T) {
	c := check.New(t)
	s, n := newKnightSession()
	var asked []string
	s.runPicker = func(row *gurps.Trait, _ int) int {
		asked = append(asked, row.Name)
		switch row.Name {
		case "root":
			choose(s, n, "ea", "fit", "order")
		case "order":
			choose(s, n, "tower")
		}
		return unison.ModalResponseOK
	}
	s.pickerAnswered[n["fit"]] = true
	choose(s, n, "fit2")
	rows, abort := resolveRows(s, []*gurps.Trait{n["root"]})
	c.False(abort)
	c.Equal([]string{"root", "order"}, asked)
	names := make([]string, 0, len(rows))
	for _, row := range rows {
		names = append(names, row.Name)
		c.Nil(row.Parent())
	}
	c.Equal([]string{"ea", "fit2", "tower"}, names)

	s, n = newKnightSession()
	s.runPicker = func(*gurps.Trait, int) int { return unison.ModalResponseCancel }
	_, abort = resolveRows(s, []*gurps.Trait{n["root"]})
	c.True(abort)

	s, n = newKnightSession()
	s.runPicker = func(*gurps.Trait, int) int { return unison.ModalResponseDiscard }
	_, abort = resolveRows(s, []*gurps.Trait{n["root"]})
	c.True(abort, "closing the dialog's window cancels too")

	// Once the remaining picks are to be made at random, only a choice that can't be met that way is asked.
	asked = nil
	s, n = newKnightSession()
	s.random.rest = true
	s.runPicker = func(row *gurps.Trait, _ int) int {
		asked = append(asked, row.Name)
		return unison.ModalResponseCancel
	}
	rows, abort = resolveRows(s, []*gurps.Trait{n["root"]})
	c.False(abort)
	c.Equal(0, len(asked))
	c.NotEqual(0, len(rows))

	s, n = newKnightSession()
	s.random.rest = true
	s.runPicker = func(row *gurps.Trait, _ int) int {
		asked = append(asked, row.Name)
		return unison.ModalResponseCancel
	}
	n["root"].TemplatePicker.Qualifier.Qualifier = fxp.FromInteger(1000)
	_, abort = resolveRows(s, []*gurps.Trait{n["root"]})
	c.True(abort)
	c.Equal([]string{"root"}, asked)
	c.True(strings.HasPrefix(s.hint(n["root"]).text, "No random picks meet this rule."))

	s, n = newKnightSession()
	s.runPicker = func(row *gurps.Trait, _ int) int {
		if row.Name == "root" {
			choose(s, n, "ea", "order")
			return unison.ModalResponseOK
		}
		return unison.ModalResponseCancel
	}
	_, abort = resolveRows(s, []*gurps.Trait{n["root"]})
	c.True(abort, "canceling a choice picked from another cancels")

	_, n = newKnightSession()
	pack := gurps.NewTrait(nil, nil, true)
	pack.Children = []*gurps.Trait{n["root"]}
	SetParents(pack.Children, pack)
	s = newPickerSession(promptOperation{}, []*gurps.Trait{pack}, true)
	s.runPicker = func(*gurps.Trait, int) int { return unison.ModalResponseCancel }
	_, abort = resolveRows(s, []*gurps.Trait{pack})
	c.True(abort, "canceling a choice inside a plain container cancels")
}

// TestPickerSessionBackReturnsToTheDialogBefore verifies that Back puts the dialog before back up as it was left, with
// its checks, a level edited in it, and the choice and modifiers answered from it, showing what it did then whatever
// was set in the choice below it that Back was pressed in, and that what was checked there is still checked when that
// dialog comes up again.
func TestPickerSessionBackReturnsToTheDialogBefore(t *testing.T) {
	c := check.New(t)
	uxtest.SwapForTest(t, &promptForTraitModifiers, func(_ *modifierPromptInfo, mods []*gurps.TraitModifier) (changed, canceled bool) {
		mods[0].Children[0].SetDisabled(false)
		return false, false
	})
	s, n := newKnightSession()
	ea, resPart, tower := n["ea"], n["resPart"], n["tower"]
	ea.CanLevel = true
	tower.CanLevel, tower.PointsPerLevel = true, fxp.Ten
	// shown is what root's dialog shows of itself and of order, a choice picked from it.
	shown := func() string {
		return fmt.Sprintf("%s%s; %s; %s", s.detail(n["order"]).text, s.cost(n["order"], picker.Points).text,
			s.pillText(n["root"]), s.hint(n["root"]).text)
	}
	var left string
	script := &pickerScript{c: c}
	followScript(script, s)
	script.turns = []pickerTurn{
		{"root 0", func() {
			choose(s, n, "ea", "fit", "order", "resPart")
			ea.Levels = fxp.Two
			s.choosePicks(n["fit"], 0)
			s.chooseModifiers(resPart)
			left = shown()
		}, unison.ModalResponseUserBase},
		{"fit 1", func() { choose(s, n, "fit1") }, unison.ModalResponseOK},
		{"order 0", func() {
			choose(s, n, "lion")
			tower.Levels = fxp.Two
		}, backResponse},
		{"root 0", func() {
			for _, name := range []string{"ea", "fit", "fit1", "order", "resPart"} {
				c.True(s.chosen[n[name]], "%s is still checked", name)
			}
			c.Equal(fxp.Two, ea.Levels, "the level edited is kept")
			c.True(s.pickerAnswered[n["fit"]], "the choice answered from it is still answered")
			c.True(s.modsAnswered[resPart], "the modifiers chosen from it are still answered")
			c.True(resPart.Modifiers[1].Children[0].Enabled(), "and still picked")
			c.Equal(left, shown(), "it shows what it did when left")
		}, unison.ModalResponseUserBase},
		{"order 0", func() {
			c.True(s.chosen[n["lion"]], "what was checked before Back is still checked")
		}, unison.ModalResponseOK},
		{"lion 0", func() { choose(s, n, "honors", "fear2") }, unison.ModalResponseUserBase},
		{"honors 0", func() { choose(s, n, "cr") }, unison.ModalResponseOK},
	}
	rows, abort := resolveRows(s, []*gurps.Trait{n["root"]})
	c.False(abort)
	c.Equal(0, len(script.turns), "every dialog expected came up")
	c.Equal("ea fit1 cr fear2 resPart", rowTree(rows))
}

// TestPickerSessionBackFollowsChangedAnswers verifies that once Back has led to an earlier answer being changed, the
// dialogs that follow, and the picks made at random in their place, are those of the answers as they now stand, with
// nothing set in a dialog left with Back counting until that dialog comes up again, nor then if its choice was changed
// since, and that the rows come to what going straight through with the final answers does, organizing groups
// included.
func TestPickerSessionBackFollowsChangedAnswers(t *testing.T) {
	c := check.New(t)
	type session = pickerSession[*gurps.Trait]
	type turns = func(s *session, n map[string]*gurps.Trait) []pickerTurn
	set := func(s *session, n map[string]*gurps.Trait, names map[string]bool) func() {
		return func() {
			for name, on := range names {
				s.chosen[n[name]] = on
			}
		}
	}
	// autoPickAll makes the checks, then has root's picks still open and every pick still to come made at random, as
	// Auto Pick All in root's dialog does.
	autoPickAll := func(s *session, n map[string]*gurps.Trait, names map[string]bool) func() {
		return func() {
			set(s, n, names)()
			s.random.rest = true
			c.True(s.pickRandomly(n["root"]))
		}
	}
	// levelUp sets the trait's level, as its pencil in a picker does.
	levelUp := func(trait *gurps.Trait) {
		trait.CanLevel = true
		trait.Levels = fxp.Two
	}
	ok, back, override := unison.ModalResponseOK, backResponse, unison.ModalResponseUserBase
	for _, tc := range []struct {
		name     string
		backed   turns
		straight turns
		want     string
	}{
		{
			name: "what was checked in a dialog left with Back isn't checked again once its choice was changed since",
			backed: func(s *session, n map[string]*gurps.Trait) []pickerTurn {
				return []pickerTurn{
					{"root 0", set(s, n, map[string]bool{"fear": true, "honors": true}), ok},
					{"honors 0", set(s, n, map[string]bool{"hpt": true}), back},
					{"root 0", func() { s.choosePicks(n["honors"], 0) }, ok},
					{"honors 1", func() {
						c.False(s.chosen[n["hpt"]], "one opened from a button starts without what was left in it")
						levelUp(n["cr"])
					}, override},
					{"honors 0", set(s, n, map[string]bool{"cr": true}), ok},
					{"extra 0", set(s, n, map[string]bool{"e1": true}), ok},
				}
			},
			straight: func(s *session, n map[string]*gurps.Trait) []pickerTurn {
				return []pickerTurn{
					{"root 0", func() {
						set(s, n, map[string]bool{"fear": true, "honors": true})()
						s.choosePicks(n["honors"], 0)
					}, ok},
					{"honors 1", func() { levelUp(n["cr"]) }, override},
					{"honors 0", set(s, n, map[string]bool{"cr": true}), ok},
					{"extra 0", set(s, n, map[string]bool{"e1": true}), ok},
				}
			},
			want: "martial[fear cr] e1; groups martial",
		},
		{
			name: "what was checked in a dialog left with Back is checked again once its choice was opened since and left as it was",
			backed: func(s *session, n map[string]*gurps.Trait) []pickerTurn {
				return []pickerTurn{
					{"root 0", set(s, n, map[string]bool{"fear": true, "honors": true}), ok},
					{"honors 0", set(s, n, map[string]bool{"hpt": true}), back},
					{"root 0", func() { s.choosePicks(n["honors"], 0) }, ok},
					{"honors 1", func() {
						set(s, n, map[string]bool{"cr": true})()
						set(s, n, map[string]bool{"cr": false})()
					}, override},
					{"honors 0", func() { c.True(s.chosen[n["hpt"]], "what was left in it is checked again") }, ok},
					{"extra 0", set(s, n, map[string]bool{"e1": true}), ok},
				}
			},
			straight: func(s *session, n map[string]*gurps.Trait) []pickerTurn {
				return []pickerTurn{
					{"root 0", set(s, n, map[string]bool{"fear": true, "honors": true}), ok},
					{"honors 0", set(s, n, map[string]bool{"hpt": true}), ok},
					{"extra 0", set(s, n, map[string]bool{"e1": true}), ok},
				}
			},
			want: "martial[fear hpt] e1; groups martial",
		},
		{
			name: "picks made at random in place of a dialog left with Back don't build on what was checked in it",
			backed: func(s *session, n map[string]*gurps.Trait) []pickerTurn {
				return []pickerTurn{
					{"root 0", set(s, n, map[string]bool{"fear": true, "status": true}), ok},
					{"extra 0", set(s, n, map[string]bool{"e2": true}), back},
					{"root 0", autoPickAll(s, n, nil), ok},
				}
			},
			straight: func(s *session, n map[string]*gurps.Trait) []pickerTurn {
				return []pickerTurn{
					{"root 0", autoPickAll(s, n, map[string]bool{"fear": true, "status": true}), ok},
				}
			},
			want: "martial[fear] social[inner[status]] e1; groups martial inner social",
		},
		{
			name: "picks made at random in place of a dialog left with Back don't build on its answer taken back",
			backed: func(s *session, n map[string]*gurps.Trait) []pickerTurn {
				return []pickerTurn{
					{"root 0", set(s, n, map[string]bool{"fear": true, "honors": true}), ok},
					{"honors 0", set(s, n, map[string]bool{"hpt": true}), ok},
					{"extra 0", nil, back},
					{"honors 0", nil, back},
					{"root 0", autoPickAll(s, n, nil), ok},
				}
			},
			straight: func(s *session, n map[string]*gurps.Trait) []pickerTurn {
				return []pickerTurn{
					{"root 0", autoPickAll(s, n, map[string]bool{"fear": true, "honors": true}), ok},
				}
			},
			want: "martial[fear cr] e1; groups martial",
		},
		{
			name: "a nested choice no longer picked isn't asked about",
			backed: func(s *session, n map[string]*gurps.Trait) []pickerTurn {
				return []pickerTurn{
					{"root 0", set(s, n, map[string]bool{"fear": true, "honors": true}), ok},
					{"honors 0", set(s, n, map[string]bool{"cr": true}), ok},
					{"extra 0", set(s, n, map[string]bool{"e1": true}), back},
					{"honors 0", nil, back},
					{"root 0", set(s, n, map[string]bool{"honors": false, "status": true}), ok},
					{"extra 0", nil, ok},
				}
			},
			straight: func(s *session, n map[string]*gurps.Trait) []pickerTurn {
				return []pickerTurn{
					{"root 0", set(s, n, map[string]bool{"fear": true, "status": true}), ok},
					{"extra 0", set(s, n, map[string]bool{"e1": true}), ok},
				}
			},
			want: "martial[fear] social[inner[status]] e1; groups martial inner social",
		},
		{
			name: "a nested choice newly picked is asked about",
			backed: func(s *session, n map[string]*gurps.Trait) []pickerTurn {
				return []pickerTurn{
					{"root 0", set(s, n, map[string]bool{"fear": true, "status": true}), ok},
					{"extra 0", set(s, n, map[string]bool{"e1": true}), back},
					{"root 0", set(s, n, map[string]bool{"status": false, "honors": true}), ok},
					{"honors 0", set(s, n, map[string]bool{"hpt": true}), ok},
					{"extra 0", nil, ok},
				}
			},
			straight: func(s *session, n map[string]*gurps.Trait) []pickerTurn {
				return []pickerTurn{
					{"root 0", set(s, n, map[string]bool{"fear": true, "honors": true}), ok},
					{"honors 0", set(s, n, map[string]bool{"hpt": true}), ok},
					{"extra 0", set(s, n, map[string]bool{"e1": true}), ok},
				}
			},
			want: "martial[fear hpt] e1; groups martial",
		},
	} {
		for _, run := range []struct {
			name  string
			turns turns
		}{{"with Back", tc.backed}, {"straight through", tc.straight}} {
			_, n := newOrganizedSession()
			extra := newChoiceTrait("extra", "e1", "e2")
			n["e1"], n["e2"] = extra.Children[0], extra.Children[1]
			rows := []*gurps.Trait{n["root"], extra}
			s := newPickerSession(promptOperation{}, rows, true)
			s.random.rnd = firstPick{}
			script := &pickerScript{c: c}
			followScript(script, s)
			script.turns = run.turns(s, n)
			rows, abort := resolveRows(s, rows)
			c.False(abort, "%s, %s", tc.name, run.name)
			c.Equal(0, len(script.turns), "%s, %s: every dialog expected came up", tc.name, run.name)
			groups := make([]string, len(s.groups))
			for i, group := range s.groups {
				groups[i] = group.Name
			}
			c.Equal(tc.want, rowTree(rows)+"; groups "+strings.Join(groups, " "), "%s, %s", tc.name, run.name)
			c.True(parentsHold(rows, nil), "%s, %s: each row's parent is the row it is in", tc.name, run.name)
		}
	}
}

// parentsHold returns true if each of the rows, and each row below them, has as its parent the row it is in.
func parentsHold(rows []*gurps.Trait, parent *gurps.Trait) bool {
	for _, row := range rows {
		if row.Parent() != parent || !parentsHold(row.Children, row) {
			return false
		}
	}
	return true
}

// TestPickerSessionBackPassesOverRandomPicks verifies that Back returns to the dialog before, not to a choice settled
// at random since, which it puts back as it was, and that going back to the dialog closed with Auto Pick All shows the
// picks it made and takes back the picks still to come being made at random.
func TestPickerSessionBackPassesOverRandomPicks(t *testing.T) {
	c := check.New(t)
	x1, y1, y2, z1 := newRandomChoiceTrait("x1", 1), newRandomChoiceTrait("y1", 1), newRandomChoiceTrait("y2", 1),
		newRandomChoiceTrait("z1", 1)
	first := newRandomChoice(picker.Count, criteria.EqualsNumber, 1, x1, newRandomChoiceTrait("x2", 1))
	first.Name = "first"
	second := newRandomChoice(picker.Count, criteria.EqualsNumber, 1, y1, y2)
	second.Name = "second"
	third := newRandomChoice(picker.Count, criteria.EqualsNumber, 3, z1, newRandomChoiceTrait("z2", 1))
	third.Name = "third"
	rows := []*gurps.Trait{first, second, third}
	s := newPickerSession(promptOperation{}, rows, false)
	s.random.rnd = firstPick{}
	script := &pickerScript{c: c}
	followScript(script, s)
	script.turns = []pickerTurn{
		{"first 0", func() {
			// As Auto Pick All does.
			s.random.rest = true
			c.True(s.pickRandomly(first))
		}, unison.ModalResponseOK},
		{"third 0", func() { c.True(s.chosen[y1], "second was settled at random") }, backResponse},
		{"first 0", func() {
			c.True(s.chosen[x1], "the picks Auto Pick All made are shown")
			c.False(s.random.rest, "the picks still to come are no longer made at random")
			c.False(s.chosen[y1], "what was picked at random since is taken back")
		}, unison.ModalResponseOK},
		{"second 0", func() { s.chosen[y2] = true }, unison.ModalResponseOK},
		{"third 0", func() { s.chosen[z1] = true }, unison.ModalResponseUserBase},
	}
	rows, abort := resolveRows(s, rows)
	c.False(abort)
	c.Equal(0, len(script.turns), "every dialog expected came up")
	c.Equal("x1 y2 z1", rowTree(rows))
}

// lastPick is the opposite of firstPick: it always draws the last of what it picks from.
type lastPick struct{}

func (lastPick) Intn(n int) int { return n - 1 }

// TestPickerSessionBackPutsUpTheDialogWhilePickingRandomly verifies that the dialog Back returns to is put up again
// while the picks still to come are made at random, although the draws that failed before it was first put up would
// now succeed.
func TestPickerSessionBackPutsUpTheDialogWhilePickingRandomly(t *testing.T) {
	c := check.New(t)
	a, y1 := newRandomChoiceTrait("a", 1), newRandomChoiceTrait("y1", 1)
	// Drawn at random with lastPick, it takes both options, which its rule forbids; with firstPick, it takes neither.
	first := newRandomChoice(picker.Count, criteria.NotEqualsNumber, 2, a, newRandomChoiceTrait("b", 1))
	first.Name = "first"
	second := newRandomChoice(picker.Count, criteria.EqualsNumber, 3, y1, newRandomChoiceTrait("y2", 1))
	second.Name = "second"
	rows := []*gurps.Trait{first, second}
	s := newPickerSession(promptOperation{}, rows, false)
	s.random.rnd = lastPick{}
	// As Auto Pick All in an earlier part does.
	s.random.rest = true
	script := &pickerScript{c: c}
	followScript(script, s)
	script.turns = []pickerTurn{
		{"first 0", func() {
			s.chosen[a] = true
			// From here on its draws succeed, as a real randomizer's can.
			s.random.rnd = firstPick{}
		}, unison.ModalResponseOK},
		{"second 0", nil, backResponse},
		{"first 0", func() { c.True(s.chosen[a], "the dialog is as it was left") }, unison.ModalResponseOK},
		{"second 0", func() { s.chosen[y1] = true }, unison.ModalResponseUserBase},
	}
	rows, abort := resolveRows(s, rows)
	c.False(abort)
	c.Equal(0, len(script.turns), "every dialog expected came up")
	c.Equal("a y1", rowTree(rows))
}

// TestPickerSessionChoosesModifiers verifies that modifiers chosen from the picker count as answered and check the
// row, that canceling puts everything back, and that the later prompt asks only about what is still open.
func TestPickerSessionChoosesModifiers(t *testing.T) {
	c := check.New(t)
	var answer func(mods []*gurps.TraitModifier) (canceled bool)
	var asked []string
	uxtest.SwapForTest(t, &promptForTraitModifiers, func(info *modifierPromptInfo, mods []*gurps.TraitModifier) (changed, canceled bool) {
		text := fmt.Sprintf("%s (%d of %d) %d", info.name, info.step, info.steps, len(mods))
		if info.early != nil {
			text += " " + info.early.cost()
		}
		asked = append(asked, text)
		return false, answer(mods)
	})
	s, n := newKnightSession()
	wm, res := n["wm"], n["res"]
	answer = func(mods []*gurps.TraitModifier) bool {
		mods[0].Children[1].SetDisabled(false)
		return false
	}
	s.chooseModifiers(wm)
	c.True(s.chosen[wm], "confirming checks the row")
	c.True(s.resolved(wm))
	c.Equal("25", s.actual(wm, picker.Points).String())

	s.chosen[wm] = false
	answer = func(mods []*gurps.TraitModifier) bool {
		mods[0].Children[1].SetDisabled(true)
		mods[0].Children[2].SetDisabled(false)
		return true
	}
	s.chooseModifiers(wm)
	c.False(s.chosen[wm], "canceling leaves the row as it was")
	c.True(wm.Modifiers[0].Children[1].Enabled(), "and puts the picks back")
	c.False(wm.Modifiers[0].Children[2].Enabled())
	c.True(s.modsAnswered[wm])

	// A partial answer narrows the row, which is asked about the rest later.
	answer = func(mods []*gurps.TraitModifier) bool {
		mods[0].Children[3].SetDisabled(false)
		return false
	}
	s.chooseModifiers(res)
	c.False(s.resolved(res))
	c.Equal([]string{"wm (1 of 1) 1 wm: 20~45 points", "wm (1 of 1) 1 wm: 25 points", "res (1 of 1) 2 res: 3~30 points"},
		asked)
	c.Equal("3~5", s.actual(res, picker.Points).String())
	rows := []*gurps.Trait{wm, res, n["resPart"]}
	targets := modifierTargets(rows, true, s.modsAnswered)
	c.Equal([]*gurps.Trait{res, n["resPart"]}, targets, "an answered row isn't asked about again")
	asked = nil
	answer = func([]*gurps.TraitModifier) bool { return false }
	c.True(promptForModifierTargets(promptOperation{}, targets, &modifierPromptCount{total: len(targets)}, true,
		s.modsAnswered, nil, &modifierAnswers[*gurps.Trait]{}))
	c.Equal([]string{"res (1 of 2) 1", "resPart (2 of 2) 1"}, asked, "only the choice left open is asked about")
}

// TestPickerSessionPreconfiguredModifiers verifies that a preconfigured row gets the modifier prompt from the picker
// only while a mandatory pick is missing, and then only for that choice.
func TestPickerSessionPreconfiguredModifiers(t *testing.T) {
	c := check.New(t)
	var early *earlyModifierPrompt
	var asked [][]*gurps.TraitModifier
	var locked []string
	uxtest.SwapForTest(t, &promptForTraitModifiers, func(info *modifierPromptInfo, mods []*gurps.TraitModifier) (changed, canceled bool) {
		early = info.early
		asked = append(asked, mods)
		locked = info.locked
		return false, false
	})
	_, n := newKnightSession()
	resPart := n["resPart"]
	for _, name := range []string{"Fixed", "Off"} {
		mod := gurps.NewTraitModifier(nil, nil, false)
		mod.Name = name
		mod.SetDisabled(name != "Fixed")
		resPart.AddModifiers(mod)
	}
	s := newPickerSession(promptOperation{}, []*gurps.Trait{n["root"]}, true)
	c.Equal([]*gurps.Trait{resPart}, s.modTargets(resPart))
	s.chooseModifiers(resPart)
	c.NotNil(early)
	c.True(early.preconfigured)
	c.Equal([][]*gurps.TraitModifier{{resPart.Modifiers[1]}}, asked)
	c.Equal([]string{"+10", "Fixed"}, locked, "the enabled modifiers it doesn't ask about follow the name")

	resPart.Modifiers[1].Children[0].SetDisabled(false)
	s = newPickerSession(promptOperation{}, []*gurps.Trait{n["root"]}, true)
	c.Equal(0, len(s.modTargets(resPart)), "fully picked, it has nothing to ask")
	c.True(s.resolved(resPart))
}

// TestPickerSessionInheritedModifierChoice verifies that a choice inherited from a container above the choice counts
// as it stands until the later prompt, which still asks about it.
func TestPickerSessionInheritedModifierChoice(t *testing.T) {
	c := check.New(t)
	outer := gurps.NewTrait(nil, nil, true)
	outer.AddModifiers(newTraitModifierChoiceFor(nil, true, []string{"+1", "+3"}))
	choice := gurps.NewTrait(nil, outer, true)
	choice.TemplatePicker.Type = picker.Count
	choice.TemplatePicker.Qualifier.Compare = criteria.EqualsNumber
	choice.TemplatePicker.Qualifier.Qualifier = fxp.One
	outer.Children = []*gurps.Trait{choice}
	option := gurps.NewTrait(nil, choice, false)
	option.BasePoints = fxp.FromInteger(10)
	choice.Children = []*gurps.Trait{option}
	s := newPickerSession(promptOperation{}, []*gurps.Trait{outer}, true)
	s.chosen[option] = true
	c.True(s.resolved(option))
	c.Equal("10", s.actual(option, picker.Points).String())
	c.Equal(pickerOK, s.state(choice))
	c.Equal(0, len(s.modTargets(option)))
	c.Equal([]*gurps.Trait{outer}, modifierTargets([]*gurps.Trait{outer}, true, s.modsAnswered))
}

// TestPickerSessionPlainContainerModifiers verifies that a plain container picked from a choice is open while a row
// below it has a mandatory modifier choice to make, and that its prompt leaves out a choice below it.
func TestPickerSessionPlainContainerModifiers(t *testing.T) {
	c := check.New(t)
	root := gurps.NewTrait(nil, nil, true)
	root.TemplatePicker.Type = picker.Count
	root.TemplatePicker.Qualifier.Qualifier = fxp.One
	pack := gurps.NewTrait(nil, root, true)
	root.Children = []*gurps.Trait{pack}
	open := gurps.NewTrait(nil, pack, false)
	open.AddModifiers(newTraitModifierChoiceFor(nil, true, []string{"+1", "+3"}))
	sub := gurps.NewTrait(nil, pack, true)
	sub.TemplatePicker.Type = picker.Count
	sub.TemplatePicker.Qualifier.Qualifier = fxp.One
	pack.Children = []*gurps.Trait{open, sub}
	later := gurps.NewTrait(nil, sub, false)
	later.AddModifiers(newTraitModifierChoiceFor(nil, true, []string{"+1", "+3"}))
	sub.Children = []*gurps.Trait{later}
	s := newPickerSession(promptOperation{}, []*gurps.Trait{root}, true)
	s.chosen[pack] = true
	c.Equal([]*gurps.Trait{open}, s.modTargets(pack), "a choice below is answered in its own dialog")
	c.False(s.resolved(pack), "a mandatory pick is still to be made below it")
	c.Equal(pickerOpen, s.state(root))
}

// TestPickerSessionOwnChoiceAboveAChoice verifies that an option holding a choice has its own modifier choice asked
// about, while the rows inside take it as it stands.
func TestPickerSessionOwnChoiceAboveAChoice(t *testing.T) {
	c := check.New(t)
	root := gurps.NewTrait(nil, nil, true)
	root.TemplatePicker.Type = picker.Count
	root.TemplatePicker.Qualifier.Compare = criteria.EqualsNumber
	root.TemplatePicker.Qualifier.Qualifier = fxp.One
	pack := gurps.NewTrait(nil, root, true)
	root.Children = []*gurps.Trait{pack}
	choice := newTraitModifierChoiceFor(nil, true, []string{"+0%", "+100%"}, "+0%")
	for _, option := range choice.Children {
		option.CostAdj = option.Name
	}
	pack.AddModifiers(choice)
	sub := gurps.NewTrait(nil, pack, true)
	sub.TemplatePicker.Type = picker.Count
	sub.TemplatePicker.Qualifier.Compare = criteria.EqualsNumber
	sub.TemplatePicker.Qualifier.Qualifier = fxp.One
	pack.Children = []*gurps.Trait{sub}
	option := gurps.NewTrait(nil, sub, false)
	option.BasePoints = fxp.FromInteger(10)
	sub.Children = []*gurps.Trait{option}
	s := newPickerSession(promptOperation{}, []*gurps.Trait{root}, true)
	s.chosen[pack], s.chosen[option] = true, true
	c.True(s.modsOpen(pack), "its own choice is still to be asked about")
	c.Equal("10~20", s.actual(pack, picker.Points).String())
	c.True(s.resolved(option), "the rows inside take it as it stands")
	c.Equal("10", s.actual(option, picker.Points).String())
	s.modsAnswered[pack] = true
	c.False(s.modsOpen(pack))
	c.Equal("10", s.actual(pack, picker.Points).String())
}

// TestPickerSessionPlainContainerHoldingAChoice verifies that a plain container picked from a choice costs what the
// picks of a choice inside it come to, is open until that choice is made, and can have it made from its row.
func TestPickerSessionPlainContainerHoldingAChoice(t *testing.T) {
	c := check.New(t)
	newChoice := func(parent *gurps.Trait, pt picker.Type, qualifier int) *gurps.Trait {
		choice := gurps.NewTrait(nil, parent, true)
		choice.TemplatePicker.Type = pt
		choice.TemplatePicker.Qualifier.Compare = criteria.EqualsNumber
		choice.TemplatePicker.Qualifier.Qualifier = fxp.FromInteger(qualifier)
		return choice
	}
	newLeaf := func(parent *gurps.Trait, points int) *gurps.Trait {
		leaf := gurps.NewTrait(nil, parent, false)
		leaf.BasePoints = fxp.FromInteger(points)
		parent.Children = append(parent.Children, leaf)
		return leaf
	}
	root := newChoice(nil, picker.Points, 20)
	pack := gurps.NewTrait(nil, root, true)
	sub := newChoice(pack, picker.Count, 1)
	pack.Children = []*gurps.Trait{sub}
	newLeaf(sub, 5)
	ten := newLeaf(sub, 10)
	root.Children = append(root.Children, pack)
	x := newLeaf(root, 10)
	s := newPickerSession(promptOperation{}, []*gurps.Trait{root}, true)
	s.chosen[pack], s.chosen[x] = true, true
	c.Equal("15~20 / 20", s.pillText(root))
	c.False(s.resolved(pack), "the choice inside it is still to be made")
	var asked []*gurps.Trait
	s.runPicker = func(row *gurps.Trait, _ int) int {
		asked = append(asked, row)
		s.chosen[ten] = true
		return unison.ModalResponseOK
	}
	s.chosen[pack] = false
	s.chooseWithin(pack, 0)
	c.Equal([]*gurps.Trait{sub}, asked)
	c.True(s.chosen[pack], "confirming checks the row")
	c.True(s.resolved(pack))
	c.Equal("20 / 20", s.pillText(root))
	c.Equal(pickerOK, s.state(root))
}

// TestPickerSessionPillTip verifies that the pill says when the rule is met but choices below are still to be made.
func TestPickerSessionPillTip(t *testing.T) {
	c := check.New(t)
	s, n := newKnightSession()
	choose(s, n, "ea", "order", "rose", "luck")
	c.Equal("The rule is met; choices below are still to be made.", s.pillTip(n["root"]))

	s, n = newKnightSession()
	choose(s, n, "ea", "ep", "fit", "order")
	c.Equal(pickerOpen.tip(), s.pillTip(n["root"]), "its own rule could still be met")
	choose(s, n, "fit2", "tower", "luck")
	s.chosen[n["ep"]] = false
	c.Equal(pickerOK.tip(), s.pillTip(n["root"]))
}

// TestPickerSessionAnsweredWithNothingPicked verifies that a choice answered with nothing picked costs nothing, rather
// than what its rules expect.
func TestPickerSessionAnsweredWithNothingPicked(t *testing.T) {
	c := check.New(t)
	root := gurps.NewTrait(nil, nil, true)
	root.TemplatePicker.Type = picker.Points
	root.TemplatePicker.Qualifier.Compare = criteria.EqualsNumber
	root.TemplatePicker.Qualifier.Qualifier = fxp.FromInteger(20)
	a := gurps.NewTrait(nil, root, false)
	a.BasePoints = fxp.FromInteger(20)
	optional := gurps.NewTrait(nil, root, true)
	optional.TemplatePicker.Type = picker.Points
	optional.TemplatePicker.Qualifier.Compare = criteria.AtMostNumber
	optional.TemplatePicker.Qualifier.Qualifier = fxp.FromInteger(10)
	for _, points := range []int{5, 10} {
		option := gurps.NewTrait(nil, optional, false)
		option.BasePoints = fxp.FromInteger(points)
		optional.Children = append(optional.Children, option)
	}
	root.Children = []*gurps.Trait{a, optional}
	s := newPickerSession(promptOperation{}, []*gurps.Trait{root}, true)
	s.chosen[a], s.chosen[optional] = true, true
	c.Equal("20~30 / 20", s.pillText(root))
	s.pickerAnswered[optional] = true
	c.Equal("20 / 20", s.pillText(root))
}

// TestPickerSessionChoosesEquipmentModifiers verifies that equipment modifiers can be chosen from the picker too, the
// prompt showing the value and weight and the row then showing the modifier picked.
func TestPickerSessionChoosesEquipmentModifiers(t *testing.T) {
	c := check.New(t)
	var cost string
	uxtest.SwapForTest(t, &promptForEquipmentModifiers, func(info *modifierPromptInfo, mods []*gurps.EquipmentModifier) (changed, canceled bool) {
		cost = info.early.cost()
		mods[0].Children[1].SetDisabled(false)
		return false, false
	})
	choice := gurps.NewEquipmentChoiceContainer(nil, nil)
	choice.TemplatePicker.Type = picker.Value
	sword, _ := newEditorEquipmentWithChoice([2]string{"+50", "+1 lb"}, [2]string{"+100", "+2 lb"})
	sword.Name = "Sword"
	sword.Modifiers[0].Children[1].Name = "Fine"
	sword.SetParent(choice)
	choice.Children = []*gurps.Equipment{sword}
	s := newPickerSession(promptOperation{}, []*gurps.Equipment{choice}, true)
	c.Equal("$150~200", formatPickerTotal(sword, picker.Value, s.actual(sword, picker.Value)))
	s.chooseModifiers(sword)
	c.Equal("Sword: $150~200, 3~4 lb", cost)
	c.True(s.chosen[sword])
	c.Equal("$200", formatPickerTotal(sword, picker.Value, s.actual(sword, picker.Value)))
	c.Equal(pickerText{text: " [Fine]"}, s.detail(sword), "the modifier picked follows the name")
}

// TestPickerSessionChoosesPicks verifies that a choice picked from another can be answered from its row, however deep,
// and is then applied without being asked again, while those left unanswered are still asked.
func TestPickerSessionChoosesPicks(t *testing.T) {
	c := check.New(t)
	s, n := newKnightSession()
	var asked []string
	answers := map[string]func(depth int) int{
		"order": func(depth int) int {
			choose(s, n, "rose")
			s.choosePicks(n["rose"], depth)
			return unison.ModalResponseOK
		},
		"rose": func(depth int) int {
			choose(s, n, "honest")
			s.choosePicks(n["graces"], depth)
			return unison.ModalResponseUserBase
		},
		"graces": func(int) int {
			choose(s, n, "voice")
			return unison.ModalResponseOK
		},
		"root": func(int) int {
			choose(s, n, "ea", "fit", "order")
			return unison.ModalResponseOK
		},
		"fit": func(int) int {
			choose(s, n, "fit1")
			return unison.ModalResponseOK
		},
	}
	s.runPicker = func(row *gurps.Trait, depth int) int {
		asked = append(asked, fmt.Sprintf("%s %d", row.Name, depth))
		return answers[row.Name](depth)
	}
	s.choosePicks(n["order"], 0)
	c.Equal([]string{"order 1", "rose 2", "graces 3"}, asked)
	for _, name := range []string{"order", "rose", "graces"} {
		c.True(s.chosen[n[name]], "confirming checks the row")
		c.True(s.pickerAnswered[n[name]])
	}
	c.Equal("11 / 20", s.pillText(n["rose"]), "Override keeps picks that miss the rule")

	asked = nil
	rows, abort := resolveRows(s, []*gurps.Trait{n["root"]})
	c.False(abort)
	c.Equal([]string{"root 0", "fit 0"}, asked, "only the choice left unanswered is asked")
	names := make([]string, 0, len(rows))
	for _, row := range rows {
		names = append(names, row.Name)
	}
	c.Equal([]string{"ea", "fit1", "voice", "honest"}, names)
}

// TestPickerSessionChoosesPicksBacksOut verifies that canceling a choice put up from its row puts back everything
// changed under it, and that Override with nothing picked leaves it to be asked later.
func TestPickerSessionChoosesPicksBacksOut(t *testing.T) {
	c := check.New(t)
	uxtest.SwapForTest(t, &promptForTraitModifiers, func(_ *modifierPromptInfo, mods []*gurps.TraitModifier) (changed, canceled bool) {
		mods[0].Children[4].SetDisabled(false)
		return false, false
	})
	s, n := newKnightSession()
	wm := n["wm"]
	s.runPicker = func(row *gurps.Trait, depth int) int {
		switch row.Name {
		case "order":
			choose(s, n, "lion")
			s.choosePicks(n["lion"], depth)
			return unison.ModalResponseCancel
		case "lion":
			s.chooseModifiers(wm)
			n["fear2"].Levels = fxp.Two
			choose(s, n, "honors", "cr")
			s.pickerAnswered[n["honors"]] = true
		}
		return unison.ModalResponseOK
	}
	s.choosePicks(n["order"], 0)
	for _, name := range []string{"order", "lion", "honors", "cr", "wm"} {
		c.False(s.chosen[n[name]], name)
	}
	c.Equal(0, len(s.pickerAnswered))
	c.False(s.modsAnswered[wm])
	c.False(wm.Modifiers[0].Children[4].Enabled())
	c.Equal(fxp.Int(0), n["fear2"].Levels)

	s.runPicker = func(*gurps.Trait, int) int { return unison.ModalResponseUserBase }
	s.choosePicks(n["fit"], 0)
	c.False(s.chosen[n["fit"]], "Override with nothing picked backs out")
	c.False(s.pickerAnswered[n["fit"]])

	// Taking back every pick of an answered choice leaves it to be asked later too.
	s, n = newKnightSession()
	fit := n["fit"]
	var asked []string
	answer := func(row *gurps.Trait, _ int) int {
		asked = append(asked, row.Name)
		switch row.Name {
		case "root":
			choose(s, n, "ea", "fit")
		case "fit":
			choose(s, n, "fit1")
		}
		return unison.ModalResponseOK
	}
	s.runPicker = answer
	s.choosePicks(fit, 0)
	c.True(s.pickerAnswered[fit])
	s.runPicker = func(*gurps.Trait, int) int {
		s.clear(fit)
		return unison.ModalResponseUserBase
	}
	s.choosePicks(fit, 0)
	c.True(s.chosen[fit], "the row stays as it was")
	c.False(s.pickerAnswered[fit])
	s.chosen[fit] = false
	s.runPicker, asked = answer, nil
	_, abort := resolveRows(s, []*gurps.Trait{n["root"]})
	c.False(abort)
	c.Equal([]string{"root", "fit"}, asked)

	kit := gurps.NewEquipmentChoiceContainer(nil, nil)
	torch := gurps.NewEquipment(nil, kit, false)
	torch.Quantity = fxp.One
	kit.Children = []*gurps.Equipment{torch}
	es := newPickerSession(promptOperation{}, []*gurps.Equipment{kit}, false)
	es.runPicker = func(*gurps.Equipment, int) int {
		torch.Quantity = fxp.Two
		return unison.ModalResponseCancel
	}
	es.choosePicks(kit, 0)
	c.Equal(fxp.One, torch.Quantity, "a quantity changed under it is put back")
	skills := gurps.NewSkillChoiceContainer(nil, nil)
	skill := gurps.NewSkill(nil, skills, false)
	skill.SetRawPoints(fxp.One)
	skills.Children = []*gurps.Skill{skill}
	ss := newPickerSession(promptOperation{}, []*gurps.Skill{skills}, false)
	ss.runPicker = func(*gurps.Skill, int) int {
		skill.SetRawPoints(fxp.Four)
		return unison.ModalResponseCancel
	}
	ss.choosePicks(skills, 0)
	c.Equal(fxp.One, skill.RawPoints(), "as are points")
}

// TestPickerSessionClear verifies that clearing a choice takes back only its own picks.
func TestPickerSessionClear(t *testing.T) {
	c := check.New(t)
	s, n := newKnightSession()
	choose(s, n, "rose", "graces", "voice", "honest")
	s.pickerAnswered[n["graces"]] = true
	s.clear(n["rose"])
	c.False(s.chosen[n["graces"]])
	c.False(s.chosen[n["honest"]])
	c.True(s.chosen[n["rose"]])
	c.True(s.chosen[n["voice"]], "the answers below are kept")
	c.True(s.pickerAnswered[n["graces"]])
}

// TestPickerSessionRowText verifies what follows each row's name, what it costs, and the line under the list, with the
// state that colors them and the tooltip saying why.
func TestPickerSessionRowText(t *testing.T) {
	c := check.New(t)
	type session = pickerSession[*gurps.Trait]
	detail := (*session).detail
	cost := func(s *session, row *gurps.Trait) pickerText { return s.cost(row, picker.Points) }
	hint := (*session).hint
	start := []string{"ea", "ep", "fit", "order"}
	over := []string{"ea", "ep", "fit", "order", "lion", "honors", "cr", "wm", "fear2"}
	misses := []string{"fit1", "fit2", "rose", "honest", "graces", "voice"}
	for _, tc := range []struct {
		picks []string
		row   string
		text  func(*session, *gurps.Trait) pickerText
		want  pickerText
	}{
		{start, "fit", detail, pickerText{text: " (pick 1)"}},
		{start, "fit", cost, pickerText{text: " [5~15 points]", state: pickerOpen}},
		{start, "ea", detail, pickerText{}},
		{start, "ea", cost, pickerText{text: " [25 points]"}},
		{start, "resPart", detail, pickerText{text: " [+10]", tip: "Preconfigured"}},
		{start, "root", hint, pickerText{text: "2 picks still depend on choices below. Choose them now to fix the " +
			"cost, or Override to answer them when the template is applied.", state: pickerOpen}},
		{[]string{"ea", "order", "rose", "luck"}, "root", hint, pickerText{
			text: "1 pick still depends on choices below. Choose it now to fix its cost, or Override to answer it " +
				"when the template is applied.",
			state: pickerOpen,
		}},
		{over, "lion", detail, pickerText{
			text: " (pick 25 points worth)", state: pickerError,
			tip: "The picks come to 39~64 points, but this asks for 25 points.",
		}},
		{over, "lion", cost, pickerText{text: " [39~64 points]", tip: "Over: expected 25 points.", state: pickerError}},
		{over, "order", detail, pickerText{
			text: ": lion", state: pickerWarning,
			tip: "Something picked below needs attention: lion.",
		}},
		{over, "order", cost, pickerText{text: " [39~64 points]", tip: "Over: expected 5~25 points.", state: pickerError}},
		{over, "honors", detail, pickerText{text: ": cr"}},
		{over, "root", hint, pickerText{text: "Over by 14~49 points. Needs attention below: order. Override to keep " +
			"it anyway.", state: pickerError}},
		{over, "order", hint, pickerText{
			text:  "Needs attention below: lion. Override to keep it anyway.",
			state: pickerWarning,
		}},
		{misses, "fit", detail, pickerText{text: " (pick 1)", tip: "2 picked, but this asks for 1.", state: pickerError}},
		{misses, "fit", hint, pickerText{
			text:  "2 picked, but this asks for 1. Override to keep it anyway.",
			state: pickerError,
		}},
		{misses, "rose", cost, pickerText{text: " [11 points]", tip: "Under: expected 20 points.", state: pickerError}},
		{misses, "rose", hint, pickerText{text: "9 points short. Override to keep it anyway.", state: pickerError}},
		{misses, "graces", hint, pickerText{text: "Every pick has a fixed cost."}},
	} {
		s, n := newKnightSession()
		choose(s, n, tc.picks...)
		c.Equal(tc.want, tc.text(s, n[tc.row]), tc.row)
	}

	// Every enabled modifier shows, picked in a choice or not, answered or not, even with another choice still open.
	s, n := newKnightSession()
	wm := n["wm"]
	for _, name := range []string{"Fixed", "Off"} {
		mod := gurps.NewTraitModifier(nil, nil, false)
		mod.Name = name
		wm.AddModifiers(mod)
	}
	wm.Modifiers[2].SetDisabled(true)
	open := newTraitModifierChoiceFor(nil, true, []string{"x1", "x2"})
	wm.AddModifiers(open)
	c.Equal(pickerText{text: " [Fixed]"}, s.detail(wm))
	wm.Modifiers[0].Children[1].SetDisabled(false)
	c.Equal(pickerText{text: " [+25, Fixed]"}, s.detail(wm), "the pick shows while the other choice is open")
	s.modsAnswered[wm] = true
	c.Equal(pickerText{text: " [+25, Fixed]"}, s.detail(wm))
	c.Equal(pickerText{}, s.detail(n["ea"]), "no modifiers, nothing to show")

	// A rule asking for anything but its number says so when the picks come to it.
	s, n = newKnightSession()
	n["root"].TemplatePicker.Qualifier.Compare = criteria.NotEqualsNumber
	n["fit"].TemplatePicker.Qualifier.Compare = criteria.NotEqualsNumber
	choose(s, n, "ea", "ep", "luck", "shield", "fit1")
	c.Equal("60 / ≠60", s.pillText(n["root"]))
	c.Equal(pickerText{
		text:  "The picks come to 60 points, but this asks for anything but 60 points. Override to keep it anyway.",
		state: pickerError,
	}, s.hint(n["root"]))
	c.Equal(pickerText{
		text:  "1 picked, but this asks for anything but 1. Override to keep it anyway.",
		state: pickerError,
	}, s.hint(n["fit"]))
}

// newDisadvantageSession returns a session over "Pick -30 points worth" of a -10 point disadvantage and a choice of
// "Pick -15 points worth" or "Pick -5 points worth" of disadvantages, and its rows by name.
func newDisadvantageSession() (s *pickerSession[*gurps.Trait], n map[string]*gurps.Trait) {
	n = make(map[string]*gurps.Trait)
	row := func(name string, points int, children ...*gurps.Trait) *gurps.Trait {
		trait := gurps.NewTrait(nil, nil, len(children) != 0)
		trait.Name = name
		trait.BasePoints = fxp.FromInteger(points)
		trait.Children = children
		SetParents(children, trait)
		n[name] = trait
		return trait
	}
	pick := func(trait *gurps.Trait, pt picker.Type, qualifier int) *gurps.Trait {
		trait.TemplatePicker.Type = pt
		trait.TemplatePicker.Qualifier.Compare = criteria.EqualsNumber
		trait.TemplatePicker.Qualifier.Qualifier = fxp.FromInteger(qualifier)
		return trait
	}
	root := pick(row("root", 0,
		pick(row("either", 0,
			pick(row("major", 0, row("bad15", -15), row("bad20", -20), row("bad5", -5)), picker.Points, -15),
			pick(row("minor", 0, row("quirk1", -1), row("quirk5", -5)), picker.Points, -5)), picker.Count, 1),
		row("bad10", -10)), picker.Points, -30)
	return newPickerSession(promptOperation{}, []*gurps.Trait{root}, true), n
}

// TestPickerSessionNegativeTargets verifies that a choice asking for negative points is judged by how many points of
// disadvantages it asks for: a total nearer zero falls short of it, and one further from zero goes over it.
func TestPickerSessionNegativeTargets(t *testing.T) {
	c := check.New(t)
	type session = pickerSession[*gurps.Trait]
	cost := func(s *session, row *gurps.Trait) pickerText { return s.cost(row, picker.Points) }
	hint := (*session).hint
	for _, tc := range []struct {
		compare criteria.NumericComparison
		picks   []string
		row     string
		text    func(*session, *gurps.Trait) pickerText
		want    pickerText
	}{
		{criteria.EqualsNumber, nil, "major", hint, pickerText{
			text: "15 points short. Override to keep it anyway.", state: pickerError,
		}},
		{criteria.EqualsNumber, []string{"bad15"}, "major", hint, pickerText{
			text: "Every pick has a fixed cost.", state: pickerOK,
		}},
		{criteria.EqualsNumber, []string{"bad20"}, "major", hint, pickerText{
			text: "Over by 5 points. Override to keep it anyway.", state: pickerError,
		}},
		{criteria.AtLeastNumber, []string{"bad20"}, "major", hint, pickerText{
			text: "Over by 5 points. Override to keep it anyway.", state: pickerError,
		}},
		{criteria.AtMostNumber, []string{"bad5"}, "major", hint, pickerText{
			text: "10 points short. Override to keep it anyway.", state: pickerError,
		}},
		{criteria.EqualsNumber, []string{"either", "major", "bad20"}, "either", cost, pickerText{
			text: " [-20 points]", tip: "Over: expected -15~-5 points.", state: pickerError,
		}},
		{criteria.EqualsNumber, []string{"either", "minor", "quirk1"}, "either", cost, pickerText{
			text: " [-1 points]", tip: "Under: expected -15~-5 points.", state: pickerError,
		}},
		{criteria.AtLeastNumber, []string{"bad20"}, "major", cost, pickerText{
			text: " [-20 points]", tip: "Over: expected -15~0 points.", state: pickerError,
		}},
		{criteria.AtMostNumber, []string{"bad5"}, "major", cost, pickerText{
			text: " [-5 points]", tip: "Under: expected ≤-15 points.", state: pickerError,
		}},
		{criteria.EqualsNumber, []string{"either", "bad10"}, "root", hint, pickerText{
			text: "5~15 points short. Override to keep it anyway.", state: pickerError,
		}},
	} {
		_, n := newDisadvantageSession()
		n["major"].TemplatePicker.Qualifier.Compare = tc.compare
		s := newPickerSession(promptOperation{}, []*gurps.Trait{n["root"]}, true)
		choose(s, n, tc.picks...)
		c.Equal(tc.want, tc.text(s, n[tc.row]), tc.row)
	}
}

// newOrganizedSession returns a session over "Pick 2" of fear and a choice of honors in the martial group, rank and
// status in the social group, whose open modifier choice they inherit, the latter nested again, and luck.
func newOrganizedSession() (s *pickerSession[*gurps.Trait], n map[string]*gurps.Trait) {
	n = make(map[string]*gurps.Trait)
	row := func(name string, points int, children ...*gurps.Trait) *gurps.Trait {
		trait := gurps.NewTrait(nil, nil, len(children) != 0)
		trait.Name = name
		trait.BasePoints = fxp.FromInteger(points)
		trait.Children = children
		SetParents(children, trait)
		n[name] = trait
		return trait
	}
	group := func(name string, children ...*gurps.Trait) *gurps.Trait {
		trait := row(name, 0, children...)
		trait.PickSeparately = true
		return trait
	}
	pick := func(trait *gurps.Trait, count int) *gurps.Trait {
		trait.TemplatePicker.Type = picker.Count
		trait.TemplatePicker.Qualifier.Compare = criteria.EqualsNumber
		trait.TemplatePicker.Qualifier.Qualifier = fxp.FromInteger(count)
		return trait
	}
	social := group("social", row("rank", 5), group("inner", row("status", 10)))
	choice := newTraitModifierChoiceFor(nil, true, []string{"+0%", "+100%"})
	for _, option := range choice.Children {
		option.CostAdj = option.Name
	}
	social.AddModifiers(choice)
	root := pick(row("root", 0, group("martial", row("fear", 5), pick(row("honors", 0, row("cr", 15), row("hpt", 10)), 1)),
		social, row("luck", 15)), 2)
	return newPickerSession(promptOperation{}, []*gurps.Trait{root}, true), n
}

// rowTree describes the rows as "name[children]".
func rowTree(rows []*gurps.Trait) string {
	names := make([]string, len(rows))
	for i, row := range rows {
		names[i] = row.Name
		if row.HasChildren() {
			names[i] += "[" + rowTree(row.Children) + "]"
		}
	}
	return strings.Join(names, " ")
}

// TestPickerSessionOrganizingGroups verifies that the options in organizing groups are picked one by one, and that the
// groups reach the sheet holding only what was picked from them.
func TestPickerSessionOrganizingGroups(t *testing.T) {
	c := check.New(t)
	s, n := newOrganizedSession()
	root := n["root"]
	c.Equal("10~35", root.PointsRange(nil).String(), "outside the picker, social's choice is still to be made")
	c.Equal("10~30", s.expected[pickerMeasureKey[*gurps.Trait]{root, picker.Points}].String(),
		"the picker counts it as it stands")
	c.Equal("0 / 2", s.pillText(root))
	choose(s, n, "fear", "status")
	c.Equal("2 / 2", s.pillText(root))
	c.Equal(pickerOK, s.state(root))
	c.Equal("5", s.actual(n["rank"], picker.Points).String(), "a group's open modifier choice counts as it stands")
	s.clear(root)
	c.False(s.hasPicks(root), "clearing reaches into the groups")

	choose(s, n, "fear", "honors", "cr", "status")
	s.pickerAnswered[root], s.pickerAnswered[n["honors"]] = true, true
	rows, abort := resolveRows(s, []*gurps.Trait{root})
	c.False(abort)
	c.Equal("martial[fear cr] social[inner[status]]", rowTree(rows), "a nested choice dissolves into its group")
	c.Nil(rows[0].Parent())
	c.Equal(rows[0], n["cr"].Parent())
	c.Equal([]*gurps.Trait{n["martial"], n["inner"], n["social"]}, s.groups, "inner groups first")

	s, n = newOrganizedSession()
	choose(s, n, "luck")
	s.pickerAnswered[n["root"]] = true
	rows, _ = resolveRows(s, []*gurps.Trait{n["root"]})
	c.Equal("luck", rowTree(rows), "a group with nothing picked is dropped")
}

// TestPickerSessionOrganizingGroupsRollUp verifies that a plain container holding a choice with organizing groups
// comes to what is picked from the options in them.
func TestPickerSessionOrganizingGroupsRollUp(t *testing.T) {
	c := check.New(t)
	_, n := newOrganizedSession()
	outer := gurps.NewTrait(nil, nil, true)
	outer.Children = []*gurps.Trait{n["root"]}
	SetParents(outer.Children, outer)
	s := newPickerSession(promptOperation{}, []*gurps.Trait{outer}, true)
	c.True(s.rollsUp(outer))
	c.Equal("10~30", s.actual(outer, picker.Points).String())
	c.False(s.resolved(outer))
	choose(s, n, "fear", "status")
	c.Equal("15", s.actual(outer, picker.Points).String())
	c.True(s.resolved(outer))
}

// TestPickerSessionUnansweredChoiceCostsLive verifies that a choice with nothing picked is costed as the modifier
// choices above it now stand, not as they stood when the dialog opened.
func TestPickerSessionUnansweredChoiceCostsLive(t *testing.T) {
	c := check.New(t)
	uxtest.SwapForTest(t, &promptForTraitModifiers, func(_ *modifierPromptInfo, mods []*gurps.TraitModifier) (changed, canceled bool) {
		mods[0].Children[0].SetDisabled(true)
		mods[0].Children[1].SetDisabled(false)
		return false, false
	})
	root := gurps.NewTrait(nil, nil, true)
	root.TemplatePicker.Type = picker.Points
	root.TemplatePicker.Qualifier.Compare = criteria.EqualsNumber
	root.TemplatePicker.Qualifier.Qualifier = fxp.FromInteger(40)
	pack := gurps.NewTrait(nil, root, true)
	root.Children = []*gurps.Trait{pack}
	choice := newTraitModifierChoiceFor(nil, true, []string{"+0%", "+100%"}, "+0%")
	for _, option := range choice.Children {
		option.CostAdj = option.Name
	}
	pack.AddModifiers(choice)
	sub := gurps.NewTrait(nil, pack, true)
	sub.TemplatePicker.Type = picker.Count
	sub.TemplatePicker.Qualifier.Compare = criteria.EqualsNumber
	sub.TemplatePicker.Qualifier.Qualifier = fxp.One
	pack.Children = []*gurps.Trait{sub}
	for _, points := range []int{10, 20} {
		option := gurps.NewTrait(nil, sub, false)
		option.BasePoints = fxp.FromInteger(points)
		sub.Children = append(sub.Children, option)
	}
	s := newPickerSession(promptOperation{}, []*gurps.Trait{root}, true)
	s.runPicker = func(*gurps.Trait, int) int { return unison.ModalResponseCancel }
	s.chooseWithin(pack, 0)
	c.True(s.modsAnswered[pack])
	c.Equal("20~40 / 40", s.pillText(root))
	c.Equal(pickerOpen, s.state(root))
}

// TestPickerSessionExpectedFollowsModifiers verifies that what a choice below a row is expected to come to follows the
// row's modifiers once they are chosen, and goes back with them when the dialog they were chosen in is canceled.
func TestPickerSessionExpectedFollowsModifiers(t *testing.T) {
	c := check.New(t)
	uxtest.SwapForTest(t, &promptForTraitModifiers, func(_ *modifierPromptInfo, mods []*gurps.TraitModifier) (changed, canceled bool) {
		mods[0].Children[0].SetDisabled(true)
		mods[0].Children[1].SetDisabled(false)
		return false, false
	})
	pick := func(trait *gurps.Trait, children ...*gurps.Trait) *gurps.Trait {
		trait.TemplatePicker.Type = picker.Count
		trait.TemplatePicker.Qualifier.Compare = criteria.EqualsNumber
		trait.TemplatePicker.Qualifier.Qualifier = fxp.One
		trait.Children = children
		SetParents(children, trait)
		return trait
	}
	a, b := gurps.NewTrait(nil, nil, false), gurps.NewTrait(nil, nil, false)
	a.BasePoints, b.BasePoints = fxp.FromInteger(10), fxp.FromInteger(20)
	n3 := pick(gurps.NewTrait(nil, nil, true), a, b)
	n := pick(gurps.NewTrait(nil, nil, true), n3)
	plain := gurps.NewTrait(nil, nil, true)
	choice := newTraitModifierChoiceFor(nil, true, []string{"+0%", "+100%"}, "+0%")
	for _, option := range choice.Children {
		option.CostAdj = option.Name
	}
	plain.AddModifiers(choice)
	plain.Children = []*gurps.Trait{n}
	SetParents(plain.Children, plain)
	root := pick(gurps.NewTrait(nil, nil, true), plain)
	s := newPickerSession(promptOperation{}, []*gurps.Trait{root}, true)
	s.runPicker = func(row *gurps.Trait, _ int) int {
		if row == root {
			s.chooseWithin(plain, 1)
		}
		return unison.ModalResponseCancel
	}
	key := pickerMeasureKey[*gurps.Trait]{n3, picker.Points}
	s.choosePicks(root, 0)
	c.Equal("10~20", s.expected[key].String(), "canceling puts it back")
	c.True(choice.Children[0].Enabled())

	s.chooseWithin(plain, 0)
	c.Equal("20~40", s.expected[key].String())
	s.chosen[n3], s.chosen[b] = true, true
	c.Equal(pickerText{text: " [40 points]"}, s.cost(n3, picker.Points), "not over")
}

// TestPickerSessionPhysicalContainerHoldingAChoice verifies that a physical container picked from a choice comes to its
// own value and weight plus what is picked inside it, less the weight it takes off what it holds.
func TestPickerSessionPhysicalContainerHoldingAChoice(t *testing.T) {
	c := check.New(t)
	root := gurps.NewEquipmentChoiceContainer(nil, nil)
	root.TemplatePicker.Type = picker.Value
	root.TemplatePicker.Qualifier.Compare = criteria.EqualsNumber
	root.TemplatePicker.Qualifier.Qualifier = fxp.FromInteger(70)
	backpack := gurps.NewEquipment(nil, root, true)
	backpack.BaseValue = "50"
	backpack.BaseWeight = "2 lb"
	reduction := gurps.NewContainedWeightReduction()
	reduction.Reduction = "50%"
	backpack.Features = gurps.Features{reduction}
	root.Children = []*gurps.Equipment{backpack}
	sub := gurps.NewEquipmentChoiceContainer(nil, backpack)
	sub.TemplatePicker.Type = picker.Count
	sub.TemplatePicker.Qualifier.Compare = criteria.EqualsNumber
	sub.TemplatePicker.Qualifier.Qualifier = fxp.One
	backpack.Children = []*gurps.Equipment{sub}
	for _, one := range [][2]string{{"10", "4 lb"}, {"20", "8 lb"}} {
		option := gurps.NewEquipment(nil, sub, false)
		option.BaseValue, option.BaseWeight = one[0], one[1]
		sub.Children = append(sub.Children, option)
	}
	s := newPickerSession(promptOperation{}, []*gurps.Equipment{root}, true)
	s.chosen[backpack] = true
	c.Equal("$60~70 / $70", s.pillText(root))
	s.chosen[sub.Children[1]], s.pickerAnswered[sub] = true, true
	c.Equal("$70 / $70", s.pillText(root))
	c.Equal(pickerOK, s.state(root))
	c.Equal("6 lb", formatPickerTotal(backpack, picker.Weight, s.actual(backpack, picker.Weight)))
	backpack.Quantity = fxp.Two
	c.Equal("$140", formatPickerTotal(backpack, picker.Value, s.actual(backpack, picker.Value)))
	c.Equal("12 lb", formatPickerTotal(backpack, picker.Weight, s.actual(backpack, picker.Weight)))
}

// TestPickerSessionTroubleInsidePlainContainer verifies that a choice overridden with picks missing its rule inside a
// plain container picked from another choice needs attention there, directly or through an organizing group.
func TestPickerSessionTroubleInsidePlainContainer(t *testing.T) {
	c := check.New(t)
	for _, grouped := range []bool{false, true} {
		root := gurps.NewTrait(nil, nil, true)
		root.TemplatePicker.Type = picker.Count
		root.TemplatePicker.Qualifier.Compare = criteria.EqualsNumber
		root.TemplatePicker.Qualifier.Qualifier = fxp.One
		parent := root
		if grouped {
			parent = gurps.NewTrait(nil, root, true)
			parent.PickSeparately = true
			root.Children = []*gurps.Trait{parent}
		}
		pack := gurps.NewTrait(nil, parent, true)
		pack.Name = "pack"
		parent.Children = []*gurps.Trait{pack}
		sub := gurps.NewTrait(nil, pack, true)
		sub.TemplatePicker.Type = picker.Count
		sub.TemplatePicker.Qualifier.Compare = criteria.EqualsNumber
		sub.TemplatePicker.Qualifier.Qualifier = fxp.One
		pack.Children = []*gurps.Trait{sub}
		s := newPickerSession(promptOperation{}, []*gurps.Trait{root}, true)
		s.chosen[pack], s.pickerAnswered[sub] = true, true
		for range 2 {
			option := gurps.NewTrait(nil, sub, false)
			sub.Children = append(sub.Children, option)
			s.chosen[option] = true
		}
		c.Equal(pickerWarning, s.state(root))
		c.Equal([]*gurps.Trait{pack}, s.troubled(root))
	}
}

// TestPickerSessionChooseWithinSkipsAnsweredModifiers verifies that choosing within a row again goes straight to a
// choice inside it still to be made once its modifiers are answered, asks everything again once nothing is left, and
// puts up none of the choices inside once its modifier prompt is canceled.
func TestPickerSessionChooseWithinSkipsAnsweredModifiers(t *testing.T) {
	c := check.New(t)
	var asked []string
	cancel := false
	uxtest.SwapForTest(t, &promptForTraitModifiers, func(info *modifierPromptInfo, mods []*gurps.TraitModifier) (changed, canceled bool) {
		asked = append(asked, info.name)
		mods[0].Children[1].SetDisabled(false)
		return false, cancel
	})
	root := gurps.NewTrait(nil, nil, true)
	root.TemplatePicker.Type = picker.Count
	root.TemplatePicker.Qualifier.Compare = criteria.EqualsNumber
	root.TemplatePicker.Qualifier.Qualifier = fxp.One
	pack := gurps.NewTrait(nil, root, true)
	pack.Name = "pack"
	pack.AddModifiers(newTraitModifierChoiceFor(nil, true, []string{"+1", "+3"}))
	root.Children = []*gurps.Trait{pack}
	sub := gurps.NewTrait(nil, pack, true)
	sub.Name = "sub"
	sub.TemplatePicker.Type = picker.Count
	sub.TemplatePicker.Qualifier.Compare = criteria.EqualsNumber
	sub.TemplatePicker.Qualifier.Qualifier = fxp.One
	// A choice already made comes before it.
	done := gurps.NewTrait(nil, pack, true)
	done.Name = "done"
	done.TemplatePicker = sub.TemplatePicker
	pack.Children = []*gurps.Trait{done, sub}
	option := gurps.NewTrait(nil, sub, false)
	sub.Children = []*gurps.Trait{option}
	made := gurps.NewTrait(nil, done, false)
	done.Children = []*gurps.Trait{made}
	s := newPickerSession(promptOperation{}, []*gurps.Trait{root}, true)
	s.chosen[made], s.pickerAnswered[done] = true, true
	response := unison.ModalResponseCancel
	s.runPicker = func(row *gurps.Trait, _ int) int {
		asked = append(asked, row.Name)
		if response == unison.ModalResponseOK {
			s.chosen[option] = true
		}
		return response
	}
	s.chooseWithin(pack, 0)
	c.Equal([]string{"pack", "sub"}, asked, "a choice already made isn't put up before one still to be made")
	c.True(s.modsAnswered[pack], "canceling a later popup keeps what an earlier one answered")
	asked, response = nil, unison.ModalResponseOK
	s.chooseWithin(pack, 0)
	c.Equal([]string{"sub"}, asked, "the answered modifiers aren't asked again")
	c.True(s.resolved(pack))
	asked = nil
	s.chooseWithin(pack, 0)
	c.Equal([]string{"pack", "done", "sub"}, asked, "with nothing left, everything is asked again")
	asked, cancel = nil, true
	s.chooseWithin(pack, 0)
	c.Equal([]string{"pack"}, asked, "canceling the modifier prompt stops there")
}

// TestPickerCostsSheetRowsAsPrompted verifies that when the modifier prompt follows, the picker costs a row headed for
// a sheet as that prompt will see it, rather than at the picks it happens to have.
func TestPickerCostsSheetRowsAsPrompted(t *testing.T) {
	c := check.New(t)
	entity := gurps.NewEntity()
	trait := gurps.NewTrait(entity, nil, false)
	trait.BasePoints = fxp.FromInteger(10)
	choice := newTraitModifierChoiceFor(entity, true, []string{"A", "B"}, "A")
	choice.Children[0].CostAdj = "+5"
	choice.Children[1].CostAdj = "+10"
	trait.AddModifiers(choice)
	c.Equal("15", gurps.PickerMeasureRange(trait, picker.Points, false, nil).String())
	c.Equal("15~20", gurps.PickerMeasureRange(trait, picker.Points, true, nil).String())

	sword, _ := newEditorEquipmentWithChoice([2]string{"+50", "+1 lb"}, [2]string{"+100", "+2 lb"})
	sword.SetDataOwner(entity)
	sword.Modifiers[0].Children[0].SetDisabled(false)
	for prompted, want := range map[bool][2]string{false: {"$150", "3 lb"}, true: {"$150~200", "3~4 lb"}} {
		s := newPickerSession(promptOperation{}, []*gurps.Equipment{sword}, prompted)
		c.Equal(want, [2]string{s.cost(sword, picker.Value).text, s.cost(sword, picker.Weight).text})
	}
}
