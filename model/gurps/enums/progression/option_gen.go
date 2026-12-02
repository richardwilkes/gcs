// Code generated from "enum.go.tmpl" - DO NOT EDIT.

// Copyright (c) 1998-2026 by Richard A. Wilkes. All rights reserved.
//
// This Source Code Form is subject to the terms of the Mozilla Public
// License, version 2.0. If a copy of the MPL was not distributed with
// this file, You can obtain one at http://mozilla.org/MPL/2.0/.
//
// This Source Code Form is "Incompatible With Secondary Licenses", as
// defined by the Mozilla Public License, version 2.0.

package progression

import (
	"strings"

	"github.com/richardwilkes/toolbox/v2/i18n"
)

// Possible values.
const (
	BasicSet Option = iota
	KnowingYourOwnStrength
	KnowingYourOwnStrengthNoLift
	NoSchoolGrognardDamage
	ThrustEqualsSwingMinus2
	SwingEqualsThrustPlus2
	Tbone1
	Tbone1Clean
	Tbone2
	Tbone2Clean
	PhoenixFlameD3
	ExtremeDamage
)

// DefaultOption is the default value.
const DefaultOption Option = BasicSet

// FirstOption is the first valid value.
const FirstOption Option = BasicSet

// LastOption is the last valid value.
const LastOption Option = ExtremeDamage

// Options holds all possible values.
var Options = []Option{
	BasicSet,
	KnowingYourOwnStrength,
	KnowingYourOwnStrengthNoLift,
	NoSchoolGrognardDamage,
	ThrustEqualsSwingMinus2,
	SwingEqualsThrustPlus2,
	Tbone1,
	Tbone1Clean,
	Tbone2,
	Tbone2Clean,
	PhoenixFlameD3,
	ExtremeDamage,
}

// Option controls how Thrust and Swing are calculated.
type Option byte

// EnsureValid returns this value if it is valid and DefaultOption otherwise.
func (enum Option) EnsureValid() Option {
	if enum >= FirstOption && enum <= LastOption {
		return enum
	}
	return DefaultOption
}

// Key returns the key used in serialization.
func (enum Option) Key() string {
	switch enum {
	case BasicSet:
		return "basic_set"
	case KnowingYourOwnStrength:
		return "knowing_your_own_strength"
	case KnowingYourOwnStrengthNoLift:
		return "knowing_your_own_strength_no_lift"
	case NoSchoolGrognardDamage:
		return "no_school_grognard_damage"
	case ThrustEqualsSwingMinus2:
		return "thrust_equals_swing_minus_2"
	case SwingEqualsThrustPlus2:
		return "swing_equals_thrust_plus_2"
	case Tbone1:
		return "tbone_1"
	case Tbone1Clean:
		return "tbone_1_clean"
	case Tbone2:
		return "tbone_2"
	case Tbone2Clean:
		return "tbone_2_clean"
	case PhoenixFlameD3:
		return "phoenix_flame_d3"
	case ExtremeDamage:
		return "extreme_damage"
	default:
		return DefaultOption.Key()
	}
}

// String implements fmt.Stringer.
func (enum Option) String() string {
	switch enum {
	case BasicSet:
		return i18n.Text(`Basic Set`)
	case KnowingYourOwnStrength:
		return i18n.Text(`Knowing Your Own Strength`)
	case KnowingYourOwnStrengthNoLift:
		return i18n.Text(`Knowing Your Own Strength (without Basic Lift adjustment)`)
	case NoSchoolGrognardDamage:
		return i18n.Text(`No School Grognard Damage`)
	case ThrustEqualsSwingMinus2:
		return i18n.Text(`Thrust = Swing-2`)
	case SwingEqualsThrustPlus2:
		return i18n.Text(`Swing = Thrust+2`)
	case Tbone1:
		return i18n.Text(`T Bone's New Damage for ST (option 1)`)
	case Tbone1Clean:
		return i18n.Text(`T Bone's New Damage for ST (option 1, cleaned)`)
	case Tbone2:
		return i18n.Text(`T Bone's New Damage for ST (option 2)`)
	case Tbone2Clean:
		return i18n.Text(`T Bone's New Damage for ST (option 2, cleaned)`)
	case PhoenixFlameD3:
		return i18n.Text(`Phoenix Flame D3`)
	case ExtremeDamage:
		return i18n.Text(`Extreme Damage`)
	default:
		return DefaultOption.String()
	}
}

// AltString returns the alternate string.
func (enum Option) AltString() string {
	switch enum {
	case BasicSet:
		return i18n.Text(`*The standard damage progression*`)
	case KnowingYourOwnStrength:
		return i18n.Text(`*From [Pyramid 3-83, pages 16-19](PY83:16)*`)
	case KnowingYourOwnStrengthNoLift:
		return i18n.Text(`*From [Pyramid 3-83, pages 16-19](PY83:16)*`)
	case NoSchoolGrognardDamage:
		return i18n.Text(`*From [Adjusting Swing Damage in Dungeon Fantasy](https://noschoolgrognard.blogspot.com/2013/04/adjusting-swing-damage-in-dungeon.html)*`)
	case ThrustEqualsSwingMinus2:
		return i18n.Text(`*From [Alternate Damage Scheme (Thr = Sw-2)](https://github.com/richardwilkes/gcs/issues/97)*`)
	case SwingEqualsThrustPlus2:
		return i18n.Text(`*From a [house rule](https://gamingballistic.com/2020/12/04/df-eastmarch-boss-fight-and-house-rules/) originating with Kevin Smyth*`)
	case Tbone1:
		return i18n.Text(`*Thrust is 1d per 10 ST and swing is 3d per 20 ST (1d and 1d+2 at ST 10), the Medium and Large columns from [T Bone's Games Diner](https://www.gamesdiner.com/rules-nugget-gurps-new-damage-for-st/)*`)
	case Tbone1Clean:
		return i18n.Text(`*Option 1 with 2d-2 replaced by 1d+1 and 1d+3 by 2d-1, and likewise for more dice. From [T Bone's Games Diner](https://www.gamesdiner.com/rules-nugget-gurps-new-damage-for-st/)*`)
	case Tbone2:
		return i18n.Text(`*Thrust is 1d per 15 ST and swing is 1d per 10 ST (1d-2 and 1d at ST 10), the Small and Medium columns from [T Bone's Games Diner](https://www.gamesdiner.com/rules-nugget-gurps-new-damage-for-st/)*`)
	case Tbone2Clean:
		return i18n.Text(`*Option 2 with 2d-2 replaced by 1d+1 and 1d+3 by 2d-1, and likewise for more dice. From [T Bone's Games Diner](https://www.gamesdiner.com/rules-nugget-gurps-new-damage-for-st/)*`)
	case PhoenixFlameD3:
		return i18n.Text(`*From a [house rule](https://github.com/richardwilkes/gcs/pull/393) that uses d3s instead of d6s for damage*`)
	case ExtremeDamage:
		return i18n.Text(`*From [Pyramid 3-34, page 24](PY34:24)*`)
	default:
		return DefaultOption.AltString()
	}
}

// MarshalText implements encoding.TextMarshaler.
func (enum Option) MarshalText() (text []byte, err error) {
	return []byte(enum.Key()), nil
}

// UnmarshalText implements encoding.TextUnmarshaler.
func (enum *Option) UnmarshalText(text []byte) error {
	*enum = ExtractOption(string(text))
	return nil
}

// ExtractOption returns the value whose key matches str, ignoring case, or DefaultOption if none does.
func ExtractOption(str string) Option {
	for _, enum := range Options {
		if strings.EqualFold(enum.Key(), str) {
			return enum
		}
	}
	return DefaultOption
}

// ExtractKnownOption is like ExtractOption, but also reports whether str was recognized, so a caller can tell an
// unknown key from the default.
func ExtractKnownOption(str string) (value Option, known bool) {
	for _, enum := range Options {
		if strings.EqualFold(enum.Key(), str) {
			return enum, true
		}
	}
	return DefaultOption, false
}
