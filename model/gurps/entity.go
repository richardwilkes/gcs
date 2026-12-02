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
	"log/slog"
	"maps"
	"math"
	"slices"
	"strings"

	"github.com/richardwilkes/gcs/v5/model/criteria"
	"github.com/richardwilkes/gcs/v5/model/fxp"
	"github.com/richardwilkes/gcs/v5/model/gurps/enums/attribute"
	"github.com/richardwilkes/gcs/v5/model/gurps/enums/container"
	"github.com/richardwilkes/gcs/v5/model/gurps/enums/encumbrance"
	"github.com/richardwilkes/gcs/v5/model/gurps/enums/equipmentsel"
	"github.com/richardwilkes/gcs/v5/model/gurps/enums/feature"
	"github.com/richardwilkes/gcs/v5/model/gurps/enums/progression"
	"github.com/richardwilkes/gcs/v5/model/gurps/enums/selfctrl"
	"github.com/richardwilkes/gcs/v5/model/gurps/enums/skillsel"
	"github.com/richardwilkes/gcs/v5/model/gurps/enums/spellmatch"
	"github.com/richardwilkes/gcs/v5/model/gurps/enums/stlimit"
	"github.com/richardwilkes/gcs/v5/model/gurps/enums/traitsel"
	"github.com/richardwilkes/gcs/v5/model/gurps/enums/wsel"
	"github.com/richardwilkes/gcs/v5/model/jio"
	"github.com/richardwilkes/gcs/v5/model/kinds"
	"github.com/richardwilkes/rpgtools/dice"
	"github.com/richardwilkes/toolbox/v2/errs"
	"github.com/richardwilkes/toolbox/v2/i18n"
	"github.com/richardwilkes/toolbox/v2/tid"
	"github.com/richardwilkes/toolbox/v2/xbytes"
	"github.com/richardwilkes/toolbox/v2/xhash"
	"github.com/zeebo/xxh3"
)

var (
	_ ListProvider     = &Entity{}
	_ DataOwner        = &Entity{}
	_ Hashable         = &Entity{}
	_ PageInfoProvider = &Entity{}
)

// PointsBreakdown holds the points spent on a character.
type PointsBreakdown struct {
	Ancestry      fxp.Int
	Attributes    fxp.Int
	Advantages    fxp.Int
	Disadvantages fxp.Int
	Quirks        fxp.Int
	Skills        fxp.Int
	Spells        fxp.Int
}

// Total returns the total number of points spent on a character.
func (pb *PointsBreakdown) Total() fxp.Int {
	return pb.Ancestry + pb.Attributes + pb.Advantages + pb.Disadvantages + pb.Quirks + pb.Skills + pb.Spells
}

// EntityData holds the Entity data that is written to disk.
type EntityData struct {
	jio.Header
	ID               tid.TID                `json:"id"`
	TotalPoints      fxp.Int                `json:"total_points"`
	PointsRecord     []*PointsRecord        `json:"points_record,omitempty"`
	ShoppingRecord   []*ShoppingRecordEntry `json:"shopping_record,omitempty"`
	Profile          Profile                `json:"profile"`
	SheetSettings    *SheetSettings         `json:"settings,omitzero"`
	Attributes       *Attributes            `json:"attributes,omitzero"`
	Traits           []*Trait               `json:"traits,omitempty"`
	Skills           []*Skill               `json:"skills,omitempty"`
	Spells           []*Spell               `json:"spells,omitempty"`
	CarriedEquipment []*Equipment           `json:"equipment,omitempty"`
	OtherEquipment   []*Equipment           `json:"other_equipment,omitempty"`
	Notes            []*Note                `json:"notes,omitempty"`
	CreatedOn        jio.Time               `json:"created_date"`
	ModifiedOn       jio.Time               `json:"modified_date"`
	ThirdParty       map[string]any         `json:"third_party,omitempty"`
}

type features struct {
	attributeBonuses     []*AttributeBonus
	costReductions       []ownedCostReduction
	drBonuses            []*DRBonus
	maxUsesBonuses       []*EquipmentMaxUsesBonus
	skillBonuses         []*SkillBonus
	skillPointBonuses    []*SkillPointBonus
	spellBonuses         []*SpellBonus
	spellPointBonuses    []*SpellPointBonus
	traitBonuses         []*TraitBonus
	traitMaxLevelBonuses []*TraitMaxLevelBonus
	weaponBonuses        []*WeaponBonus
	selectorOverrides    []*SelectorOverride
	grants               map[*Grant]bool
	// currentAttributeBonuses holds the attribute bonuses that alter current values alone: every multiplier, and every
	// bonus of a pool's current threshold; attributeBonuses holds the rest. See currentAdjustment.
	currentAttributeBonuses []*AttributeBonus
	// grantedRows holds the items grants put on the sheet whose features were collected, which happens while their
	// grants are in effect as the last pass left them; see collectGrantedFeaturesAsJudged. plantedElsewhere holds those
	// of them that a grant not held by a pool's threshold gave something then, which is in effect and puts its item on
	// the sheet; see grantState.providers and rowsGrantedByThresholdsAlone.
	grantedRows      map[grantHolder]bool
	plantedElsewhere map[grantHolder]bool
}

// ownedCostReduction is a cost reduction along with the item it came from.
type ownedCostReduction struct {
	*CostReduction
	owner fmt.Stringer
}

// Owner returns the item the cost reduction came from.
func (c ownedCostReduction) Owner() fmt.Stringer {
	return c.owner
}

// Entity holds the base information for various types of entities: PC, NPC, Creature, etc.
type Entity struct {
	EntityData
	LiftingStrengthBonus  fxp.Int
	StrikingStrengthBonus fxp.Int
	ThrowingStrengthBonus fxp.Int
	DodgeBonus            fxp.Int
	// MoveBonus is the total of the bonuses the items in effect give Move while the sheet defines no move attribute;
	// see Move.
	MoveBonus           fxp.Int
	ParryBonus          fxp.Int
	ParryBonusTooltip   string
	BlockBonus          fxp.Int
	BlockBonusTooltip   string
	srcMatcher          *SrcMatcher
	features            features
	grantPlans          []grantPlan
	idleGrantPlans      []grantPlan
	grantHolders        []grantHolder
	grantCarriersJudged bool
	derivedCaches
	scriptResolvingDepth     int
	abandonedScripts         int64
	weaponResolutions        int  // The memoized weapon resolutions in progress; see resolveSlot
	circularWeaponResolution bool // Whether one of them came back around to a slot still being resolved
	derivedGeneration        uint64
	recalculating            int
	// unsettled records that the last recalculation found data that never settles (see Recalculate), so that it is
	// logged once rather than on every edit.
	unsettled bool
	// derivedStateChanged records whether the last recalculation left the derived state it stores other than it found
	// it; see DerivedStateChanged.
	derivedStateChanged bool
	// profileReadByScript records whether a script has read one of the profile's fields; see ProfileReadByScript.
	profileReadByScript bool
	// judging is the item whose prerequisites are being judged, while they are; see JudgingPrereqsOf.
	judging any
	// scriptsForPrereqs is the depth of the computations in progress whose scripts run as the prerequisites being
	// judged see the sheet while the item judged carries a grant, without which they see it whole: the attribute values
	// read for them (see attributeForPrereqs), the pool thresholds found for them (see Attribute.CurrentThreshold) and
	// the script prerequisites themselves (see ScriptPrereq.Evaluate); see resolveScript.
	scriptsForPrereqs int
	// judgedDefaults holds the defaults picked for the skills and spells, by item, excludes and view of the sheet, as
	// the prerequisites being judged see the sheet, while the item judged carries a grant, as an editor previews the
	// level of a skill or spell, and while a pool's base or thresholds are found without the features those thresholds
	// hold, until that ends (see untouchedByThresholdsWhile); see defaultExcept and judgedDefaultKey.
	judgedDefaults map[judgedDefaultKey]*SkillDefault
	// judgedThresholds holds the current thresholds of the pools, by attribute, as the prerequisites being judged see
	// them, while the item judged carries a grant; see Attribute.CurrentThreshold.
	judgedThresholds map[*Attribute]*PoolThreshold
	// judgedFeatures holds the feature lists the bonuses are read from as the prerequisites being judged see the sheet,
	// while the item judged carries a grant, by view: without the features of any threshold, for while the thresholds
	// are found, with those of the thresholds they see, without those again but with those of the items their grants
	// put in effect, for the view untouchedByThresholdsWhile enters, and without those of the items the thresholds'
	// grants alone put in effect either, for a computation at base; see bonusFeatures.
	judgedFeatures [featureViews]*features
	// judgedThresholdGrants holds the grants of the pools' thresholds that are in effect as the prerequisites being
	// judged see the thresholds, while the item judged carries a grant and they see one of those grants in effect where
	// the sheet does not, or the other way around, and is nil otherwise; judgedThresholdGrantsFound records that it has
	// been found while those prerequisites are judged. See thresholdGrantsAsJudged.
	judgedThresholdGrants      map[*Grant]bool
	judgedThresholdGrantsFound bool
	// judgedGrantStates holds what the grants give the items those grants touch, by item and view of the sheet, as the
	// prerequisites being judged see the thresholds, while judgedThresholdGrants is set, with nil for an item whose
	// state is the sheet's or is being found; see grantsAsJudged and judgedGrantStateKey.
	judgedGrantStates map[judgedGrantStateKey]*grantState
	// judgedPoints holds the points the level sets of grants give the skills and spells, by level set and view of the
	// sheet, priced afresh as the prerequisites being judged see the sheet, while the item judged carries a grant, as
	// an editor previews the level of a skill or spell, and while a pool's base or thresholds are found without the
	// features those thresholds hold, until that ends (see untouchedByThresholdsWhile); see grantReprice.pointsFor and
	// repriceKey.
	judgedPoints map[repriceKey]fxp.Int
	// levelCapsResolving holds the skills and spells whose level caps are being resolved, whose levels a reference is
	// computing, or for which the level of the skill they rest on is being computed, while they are, so that no cap
	// rests on the level of one of them; see capLevel and passOver. It guards the call stack rather than caching
	// anything, so discardCaches leaves it alone.
	levelCapsResolving map[any]bool
	// levelCapCandidates points at the list of the items matched while the innermost reference of the level caps being
	// resolved during a recalculation pass is, by it or by any reference resolved for it, or is nil when none is; see
	// ReferenceLevelCap.resolve.
	levelCapCandidates *[]any
	// levelCapEdit holds the skill or spell an editor previews the level of, with the copy of it holding the edits,
	// while that level is held to the level caps, so that the references match it as edited; see matchLevelCapsAs.
	levelCapEdit levelCapEdit
	// currentAdjustments holds what the current thresholds of the pools and the multipliers do to the sheet's values,
	// as processThresholdFeatures recorded it; a value with no entry is left alone.
	currentAdjustments map[adjustmentKey]currentAdjustment
	// judgedThresholdSearches is the depth of the searches in progress for a pool's threshold as the prerequisites
	// being judged see it. While one runs, nothing those prerequisites read carries a current adjustment but what the
	// items' multipliers do, as nothing the sheet reads does while its own thresholds are found; see
	// currentAdjustmentFor. It guards the call stack, so discardCaches leaves it alone.
	judgedThresholdSearches int
	// currentsDepth is the depth scriptResolvingDepth takes while the script giving the base of an attribute is run for
	// its current value as Attribute.maximumReadingCurrents runs it, or 0; see scriptReadsCurrents. It guards the call
	// stack, so discardCaches leaves it alone.
	currentsDepth int
	// atBase is the depth of the computations in progress at base, which see the sheet without what alters current
	// values alone; see atBaseWhile. It guards the call stack, so discardCaches leaves it alone. baseFeatures,
	// baseDefaults, basePoints, baseThresholdGrants and baseGrantStates hold what such a computation found, for it
	// alone to read, until the outermost one ends: the feature lists the bonuses are read from while the item judged,
	// if any, carries no grant (see bonusFeatures), the defaults picked for the skills and spells (see defaultExcept),
	// the points the level sets of grants give the skills and spells (see grantReprice.pointsFor), and what the grants
	// give the items they touch with none of the pools' thresholds' grants in effect (see thresholdGrantsAtBase and
	// grantsAsJudged), of which baseThresholdGrantsFound records that the first has been found.
	atBase                   int
	baseFeatures             *features
	baseDefaults             map[baseDefaultKey]*SkillDefault
	basePoints               map[repriceKey]fxp.Int
	baseThresholdGrants      map[*Grant]bool
	baseThresholdGrantsFound bool
	baseGrantStates          map[baseGrantStateKey]*grantState
	// baseLevelReads holds the skills and spells whose levels Skill.CurrentLevel and Spell.CurrentLevel are computing
	// at base, or while a pool's base or thresholds are found without the features those thresholds hold. It guards
	// the call stack, so discardCaches leaves it alone.
	baseLevelReads map[LeveledOwner]bool
	// untouchedByThresholds is set while the bonuses given a pool or the size modifier, which the pools' thresholds
	// never alter, are totalled, and while the scripts giving a pool its base and its thresholds run, so that anything
	// found meanwhile, such as the levels the per-level amounts of those bonuses read or the values those scripts read,
	// is found without the features of those thresholds; see untouchedByThresholdsWhile and thresholdFeaturesLeftOut.
	// untouchedFeatures holds the feature lists that view reads, once found while in it; see untouchedLists. Both guard
	// the call stack, so discardCaches leaves them alone.
	untouchedByThresholds bool
	untouchedFeatures     *features
	// untouchedAdjustments holds what the items' multipliers do to the sheet's values, without what the pools'
	// thresholds do, as processThresholdFeatures recorded it before finding those; see sheetAdjustment.
	untouchedAdjustments map[adjustmentKey]currentAdjustment
	// thresholdsBeingFound is set while processThresholdFeatures totals the bonuses of the items and finds the current
	// thresholds of the pools, collecting their features into the lists the bonuses are read from, which lack some or
	// all of those features meanwhile, while the values the previous pass recorded hold what those it found did; see
	// thresholdFeaturesLeftOut. It guards the call stack, so discardCaches leaves it alone.
	thresholdsBeingFound bool
}

// derivedCaches holds what Entity.discardCaches discards, so that setCachesAside can set all of it aside at once.
type derivedCaches struct {
	variableResolverExclusions     map[string]bool
	skillResolverExclusions        map[string]bool
	scriptCache                    map[scriptResolveKey]scriptResolveResult // not safe for concurrent use
	variableCache                  map[string]string
	basicLiftCache                 fxp.Weight
	encumbranceLevelCache          encumbrance.Level
	encumbranceLevelForSkillsCache encumbrance.Level
	weaponMemos                    map[*Weapon]*weaponMemo
	weightCarriedCache             [2]fxp.Weight
	weightCarriedCached            [2]bool
	weaponLists                    [8][]*Weapon // Indexed by weaponListIndex
	weaponListsCached              uint8        // Bit i set when weaponLists[i] is current
	// levelCapMemo holds what the references of the level caps resolved to during the recalculation pass in progress,
	// by reference and the view it was resolved with, when nothing matched while it was, at any depth, was passed over
	// for resolving before it began; see ReferenceLevelCap.resolve. It is cleared with the other caches at the start of
	// each pass, and before and after each round in which applyGrants applies the grants; see Entity.applyGrants.
	levelCapMemo map[levelCapMemoKey]levelCapMemoEntry
}

// atBaseWhile enters a computation at base and returns what leaves it. Such a computation sees the sheet without what
// alters current values alone: the current adjustments, and the features and grants of the pools' thresholds, along
// with the features of the items those grants alone put in effect (see currentAdjustmentFor, sheetAdjustment,
// bonusFeatures and grantsAsJudged), with the bonuses and cost reductions totalled afresh from what it sees (see
// Attribute.bonus and Attribute.PointCost), as what a level set on a skill or spell costs is found, so that its points
// don't change with the state the pools are in. Nothing it finds is taken from the caches or kept in them, unless kept
// apart from what is found otherwise, and the levels the skills and spells recorded are computed afresh, since they
// hold what it leaves out. e may be nil.
func (e *Entity) atBaseWhile() func() {
	if e == nil {
		return func() {}
	}
	if e.atBase == 0 {
		e.discardBaseCaches()
	}
	e.atBase++
	return func() {
		e.atBase--
		if e.atBase == 0 {
			e.discardBaseCaches()
		}
	}
}

// discardBaseCaches discards what the computations at base found; see atBaseWhile.
func (e *Entity) discardBaseCaches() {
	e.baseFeatures, e.baseDefaults, e.basePoints = nil, nil, nil
	e.baseThresholdGrants, e.baseThresholdGrantsFound, e.baseGrantStates = nil, false, nil
}

// NewEntityFromFile loads an Entity from a file.
func NewEntityFromFile(fileSystem fs.FS, filePath string) (*Entity, error) {
	return newEntityFromFile(fileSystem, filePath)
}

// NewEntityFromFileWithSavedCalc loads an Entity from a file without recalculating it. The derived values that the
// file's "calc" objects record for its traits and notes are kept instead (see Trait.StringWithSavedCalc and
// Note.StringWithSavedCalc), so a reader that only needs the text of the sheet -- the navigator's deep search, which
// indexes every sheet in the libraries -- is spared the cost of deriving them, which runs the scripts in the data. The
// entity it returns has not had its items attached, its skills leveled or its features processed, and is not fit for
// display, editing or saving.
func NewEntityFromFileWithSavedCalc(fileSystem fs.FS, filePath string) (*Entity, error) {
	return newEntityFromFile(fileSystem, filePath, json.WithUnmarshalers(savedCalcMarker))
}

func newEntityFromFile(fileSystem fs.FS, filePath string, opts ...json.Options) (*Entity, error) {
	var e Entity
	e.DiscardCaches()
	if err := jio.LoadVersionedFile(fileSystem, filePath, &e, CharacterDataKind, opts...); err != nil {
		return nil, err
	}
	return &e, nil
}

// NewEntity creates a new Entity.
func NewEntity() *Entity {
	settings := GlobalSettings().GeneralSettings()
	var e Entity
	e.DiscardCaches()
	e.ID = tid.MustNewTID(kinds.Entity)
	e.TotalPoints = settings.InitialPoints
	e.PointsRecord = append(e.PointsRecord, &PointsRecord{
		When:   jio.Now(),
		Points: settings.InitialPoints,
		Reason: i18n.Text("Initial points"),
	})
	e.CreatedOn = jio.Now()
	e.SheetSettings = GlobalSettings().SheetSettings().Clone(&e)
	e.Attributes = NewAttributes(&e)
	if settings.AutoFillProfile {
		e.Profile.AutoFill(&e)
	}
	if settings.AutoAddNaturalAttacks {
		e.Traits = append(e.Traits, NewNaturalAttacks(&e, nil))
	}
	e.ModifiedOn = e.CreatedOn
	e.Recalculate()
	return &e
}

// DataOwner returns the data owner.
func (e *Entity) DataOwner() DataOwner {
	return e
}

// OwningEntity returns the Entity.
func (e *Entity) OwningEntity() *Entity {
	return e
}

// SourceMatcher returns the SourceMatcher.
func (e *Entity) SourceMatcher() *SrcMatcher {
	if e.srcMatcher == nil {
		e.srcMatcher = &SrcMatcher{}
	}
	return e.srcMatcher
}

// Entity implements EntityProvider.
func (e *Entity) Entity() *Entity {
	return e
}

// Save the Entity to a file as JSON.
func (e *Entity) Save(filePath string) error {
	e.Recalculate()
	AdjustEquipmentUsesForSave(e.CarriedEquipment)
	AdjustEquipmentUsesForSave(e.OtherEquipment)
	return jio.SaveToFile(filePath, e)
}

// MarshalJSONTo implements json.MarshalerTo.
//
// It does not recalculate first. Recalculating rewrites derived state, including each skill's and spell's
// "defaulted_from", which is written to disk, from script results that need not come out the same twice, so merely
// hashing an entity to ask whether it has unsaved changes would alter it. Callers that need the derived state current
// (Save, the exporters, and the sheet whenever anything changes) recalculate for themselves.
func (e *Entity) MarshalJSONTo(enc *jsontext.Encoder) error {
	if omitCalc(enc) {
		data := e.EntityData
		data.Header = jio.NewHeader(CharacterDataKind)
		return json.MarshalEncode(enc, &data)
	}
	type calc struct {
		Swing                 dice.Dice  `json:"swing"`
		Thrust                dice.Dice  `json:"thrust"`
		BasicLift             fxp.Weight `json:"basic_lift"`
		LiftingStrengthBonus  fxp.Int    `json:"lifting_st_bonus,omitzero"`
		StrikingStrengthBonus fxp.Int    `json:"striking_st_bonus,omitzero"`
		ThrowingStrengthBonus fxp.Int    `json:"throwing_st_bonus,omitzero"`
		DodgeBonus            fxp.Int    `json:"dodge_bonus,omitzero"`
		MoveBonus             fxp.Int    `json:"move_bonus,omitzero"`
		ParryBonus            fxp.Int    `json:"parry_bonus,omitzero"`
		BlockBonus            fxp.Int    `json:"block_bonus,omitzero"`
		Move                  []int      `json:"move"`
		Dodge                 []int      `json:"dodge"`
	}
	data := struct {
		EntityData
		Calc calc `json:"calc"`
	}{
		EntityData: e.EntityData,
		Calc: calc{
			Swing:                 e.Swing(),
			Thrust:                e.Thrust(),
			BasicLift:             e.BasicLift(),
			LiftingStrengthBonus:  e.LiftingStrengthBonus,
			StrikingStrengthBonus: e.StrikingStrengthBonus,
			ThrowingStrengthBonus: e.ThrowingStrengthBonus,
			DodgeBonus:            e.DodgeBonus,
			MoveBonus:             e.MoveBonus,
			ParryBonus:            e.ParryBonus,
			BlockBonus:            e.BlockBonus,
			Move:                  make([]int, len(encumbrance.Levels)),
			Dodge:                 make([]int, len(encumbrance.Levels)),
		},
	}
	for i, one := range encumbrance.Levels {
		data.Calc.Move[i] = e.Move(one)
		data.Calc.Dodge[i] = e.Dodge(one)
	}
	data.Header = jio.NewHeader(CharacterDataKind)
	return json.MarshalEncode(enc, &data)
}

// UnmarshalJSONFrom implements json.UnmarshalerFrom. The entity is recalculated once loaded, unless the unmarshal is
// one that keeps the saved "calc" values instead (see NewEntityFromFileWithSavedCalc).
func (e *Entity) UnmarshalJSONFrom(dec *jsontext.Decoder) error {
	var content struct {
		EntityData
		OldTraits []*Trait `json:"advantages"`
	}
	if err := json.UnmarshalDecode(dec, &content); err != nil {
		return err
	}
	e.EntityData = content.EntityData
	if e.Traits == nil && content.OldTraits != nil {
		e.Traits = content.OldTraits
	}
	e.Traits = dropNilNodes(e.Traits)
	e.Skills = dropNilNodes(e.Skills)
	e.Spells = dropNilNodes(e.Spells)
	e.CarriedEquipment = dropNilNodes(e.CarriedEquipment)
	e.OtherEquipment = dropNilNodes(e.OtherEquipment)
	e.Notes = dropNilNodes(e.Notes)
	if !tid.IsKindAndValid(e.ID, kinds.Entity) {
		e.ID = tid.MustNewTID(kinds.Entity)
	}
	// Only a template may hold template picker data or the flag to pick from a group separately, so any a character
	// sheet carries is removed, and the preconfigured mark means nothing on a sheet, so any an older version left behind
	// is cleared.
	ClearTemplatePickerData(e.Traits...)
	ClearTemplatePickerData(e.Skills...)
	ClearTemplatePickerData(e.Spells...)
	ClearTemplatePickerData(e.CarriedEquipment...)
	ClearTemplatePickerData(e.OtherEquipment...)
	ClearPreconfigured(e.Traits...)
	ClearPreconfigured(e.Skills...)
	ClearPreconfigured(e.Spells...)
	ClearPreconfigured(e.CarriedEquipment...)
	ClearPreconfigured(e.OtherEquipment...)
	ClearPreconfigured(e.Notes...)
	// The clone comes from the published snapshot rather than the live global settings, since unmarshaling may be
	// running on a background goroutine (the deep search content cache) while the UI thread mutates the live settings.
	if e.SheetSettings == nil {
		e.SheetSettings = globalSheetSettingsClone(e)
	} else if e.Version < noNeedForRewrapVersion {
		// Only the file's own body type can need rewrapping, not the global one cloned in its absence.
		e.SheetSettings.BodyType.Rewrap()
	}
	if e.Attributes == nil {
		e.Attributes = NewAttributes(e)
	}
	// A file may hold attributes without their definitions, or definitions without some of their attributes.
	e.MatchAttributesToDefs()
	e.PointsRecord = slices.DeleteFunc(e.PointsRecord, func(rec *PointsRecord) bool { return rec == nil })
	var total fxp.Int
	for _, rec := range e.PointsRecord {
		total += rec.Points
	}
	if total != e.TotalPoints {
		e.PointsRecord = append(e.PointsRecord, &PointsRecord{
			Points: e.TotalPoints - total,
			When:   jio.Now(),
			Reason: i18n.Text("Reconciliation"),
		})
		SortPointsRecordList(e.PointsRecord)
	}
	e.ShoppingRecord = normalizeShoppingRecord(e.ShoppingRecord)
	if !keepSavedCalc(dec) {
		e.Recalculate()
	}
	return nil
}

// DiscardCaches discards the internal caches. The caches hold values derived from the entity's data: script results,
// resolved variables, the carried weight, the encumbrance level, everything resolved about each weapon and the lists
// of weapons. They are discarded here, at the start of every recalculation and of each of its passes, and by the item
// editors when they rebuild, so a derived value is current once the data has been recalculated. Code that changes the
// data and then reads derived values without recalculating must call this first, or it reads what was derived before
// the change.
func (e *Entity) DiscardCaches() {
	e.discardCaches(false)
}

// DerivedStateGeneration returns a number that changes with every recalculation and every discarding of the caches,
// setting them aside for ResolveApart and putting them back included, and at no other time. Anything that caches what
// it derives from the entity can key its cache on this, but like the entity's own caches (see DiscardCaches), it then
// sees a change to the data only once one of those follows it. That holds for derived values updated outside a
// recalculation too, such as the level Skill.SetRawPoints sets.
func (e *Entity) DerivedStateGeneration() uint64 {
	return e.derivedGeneration
}

// DerivedStateChanged returns whether the last recalculation left the derived state the entity stores -- the levels of
// the skills and spells and the verdicts on the traits' prerequisites -- other than it found it. Whatever shows the
// entity can tell by it whether a change to data only a script reads, such as the character's weight, reached the
// lists derived from that state, such as the weapons of the traits the verdicts enable.
func (e *Entity) DerivedStateChanged() bool {
	return e.derivedStateChanged
}

// ProfileReadByScript returns whether a script has read one of the profile's fields, such as the character's weight,
// since the entity was created or ClearProfileReadByScript was last called. The rows of the entity's lists depend on
// those fields only through scripts, and a script whose result is on show has run, so while this returns false, a
// change to one of them leaves the rows as they were.
func (e *Entity) ProfileReadByScript() bool {
	return e.profileReadByScript
}

// ClearProfileReadByScript forgets the reads ProfileReadByScript reports. It is for whatever shows the entity to call
// once it has recalculated the entity and before it derives everything it shows afresh. The recalculation discarded
// every script's result (see DiscardCaches), so each script the derivation needs runs then, unless the recalculation
// ran it, in which case the next recalculation runs it again; either way ProfileReadByScript, read after that next
// recalculation, tells whether what is on show depends on the profile rather than whether anything ever did.
func (e *Entity) ClearProfileReadByScript() {
	e.profileReadByScript = false
}

// discardCaches discards the internal caches. With keepAbandonedScripts set, the results recorded for scripts that
// were stopped before they could produce an answer are kept, as a recalculation wants between its passes: such a
// script would almost certainly be stopped again, and running it on every pass would make a recalculation that is
// repeated on every edit take seconds. The kept result is still reported as abandoned to whatever reads it, and the
// next recalculation runs the script again. The cost is that a script stopped once stays stopped for the rest of that
// recalculation, so a skill or spell whose level it feeds keeps the level it had, since Skill.UpdateLevel and
// Spell.UpdateLevel keep what was there rather than record a level computed from a stand-in, and the passes settle
// with that level in place.
func (e *Entity) discardCaches(keepAbandonedScripts bool) {
	scriptCache := make(map[scriptResolveKey]scriptResolveResult)
	if keepAbandonedScripts {
		for key, result := range e.scriptCache {
			if result.abandoned {
				scriptCache[key] = result
			}
		}
	}
	e.derivedCaches = derivedCaches{
		variableResolverExclusions:     make(map[string]bool),
		skillResolverExclusions:        make(map[string]bool),
		scriptCache:                    scriptCache,
		variableCache:                  make(map[string]string),
		basicLiftCache:                 -1,
		encumbranceLevelCache:          encumbrance.LastLevel + 1,
		encumbranceLevelForSkillsCache: encumbrance.LastLevel + 1,
	}
	e.derivedGeneration++
}

// setCachesAside sets the caches aside, leaving the entity with fresh ones that hold only the results recorded for
// scripts that were stopped before they could produce an answer, as discardCaches leaves them between the passes of a
// recalculation, and returns what puts them back. Whatever is derived in between is discarded then, and the generation
// moves on both times (see DerivedStateGeneration), so that nothing cached against it in between is read afterward.
func (e *Entity) setCachesAside() (restore func()) {
	saved := e.derivedCaches
	e.discardCaches(true)
	return func() {
		e.derivedCaches = saved
		e.derivedGeneration++
	}
}

// maxRecalculationPasses caps the passes one round of recalculation makes before concluding that the sheet's data will
// never settle. Legitimate data settles in a handful of passes: a pass carries each change one link along the chain of
// things that depend on it, so a chain of n dependent traits settles in n+2 passes, one to disable each link in turn,
// one for the levels to lose the features of the last, and one that finds nothing left to change, and the chains on a
// real sheet are a few links long. Data that contradicts itself is normally caught sooner, when the passes repeat a
// state, so the cap matters only for data that never repeats one, such as a prerequisite script that consults a random
// number, and for a chain of more links than the cap allows for, which is stopped short and reported as data that
// never settles; see recalculateUntilSettled for how the two are told apart. Every pass runs every script again, so
// the cost of the cap is the cost of a pass on the sheet times this many, times the rounds the recalculation makes,
// which maxRecalculationPassesInAll bounds.
const maxRecalculationPasses = 32

// maxRecalculationPassesInAll caps the passes all the rounds of one recalculation make between them; see Recalculate
// for the rounds. Each round is capped by maxRecalculationPasses on its own, but a round that marks a trait as caught
// in a contradiction is followed by another, so the rounds alone would let data that never repeats a state, such as
// prerequisite scripts that consult a random number, cost a round for every trait it flips. A legitimate contradiction
// is caught within a few passes per round and unwound in a few rounds, so this is only ever reached by such data, and
// the round it stops is treated as one stopped at its own cap.
const maxRecalculationPassesInAll = 4 * maxRecalculationPasses

// Recalculate the statistics.
//
// The derived values depend on one another in cycles: the features in effect depend on which traits are enabled, the
// attributes and the skill & spell levels depend on the features, the prerequisites depend on the levels and the
// attributes, and when the sheet enforces trait prerequisites, which traits are enabled depends on the prerequisites.
// Scripts may read any of it from anywhere. Rather than track those dependencies, the recalculation repeats passes
// over everything until a pass changes nothing, at which point every derived value agrees with every other.
//
// Which traits the sheet disables is re-derived from the sheet's data alone: every trait the user has enabled starts
// out contributing its features, whatever the previous recalculation decided. Starting from the previous decisions
// would let history leak in: a trait whose own features are what satisfy its prerequisites would stay disabled once it
// had been, while the same sheet loaded afresh would enable it. The skill and spell levels do start from those the
// previous recalculation left, which are normally already right after an edit, since legitimate data settles at the
// same levels from any start.
//
// Each pass judges the prerequisites of every trait against the same state of the sheet and applies the verdicts only
// once all have been judged, so the outcome does not depend on the order in which the traits are listed.
//
// Data that contradicts itself, such as a trait that requires the absence of a trait that requires it, never settles:
// the passes cycle through the same states. The traits whose enablement flips within that cycle are taken to be caught
// in the contradiction, marked as such, and left enabled as the user set them, with any unmet prerequisite still
// shown, since no choice among them satisfies the data. A trait whose prerequisites turn on one of those flips along
// with it and is swept up too, since the passes cannot tell a trait the contradiction runs through from one that
// merely follows it; a child of a flipping container is the exception, since it is judged only while the container is
// enabled and so is not seen to flip (see markContradictedTraits). A further round then follows, in which the marked
// traits stay enabled and every other trait is judged as usual against the traits in effect. A round that cycles again
// marks the traits that flipped in it too, and the rounds end once one settles or marks nothing further. A cycle need
// not involve any trait: two skills whose prerequisites each cap the other's level, and are each penalized while
// unmet, cycle between both penalized and neither. The sheet is then left in a state of the cycle chosen by the cycle
// alone, so that the same data comes out the same on every recalculation. Data that never repeats a state either, such
// as a prerequisite script that consults a random number, is stopped at a cap, and the traits that flipped back and
// forth over the later passes are treated the same way. The rounds such data prompts are stopped at a cap of their own
// on the passes they make between them; see maxRecalculationPassesInAll. Whether the data settled is reported by
// Unsettled.
func (e *Entity) Recalculate() {
	e.recalculate(maxRecalculationPassesInAll)
}

// recalculate is Recalculate with the cap on the passes all of its rounds make between them given rather than fixed,
// and returns how many passes they made. Recalculate gives it maxRecalculationPassesInAll; a test may give it less to
// see the rounds stopped short. A recalculation that finds a fraction in the adjustment of an attribute that doesn't
// allow decimals makes it whole and is made again under a cap of its own, whose passes are counted too; see
// makeAdjustmentsWhole.
func (e *Entity) recalculate(passBudget int) int {
	if e == nil {
		return 0
	}
	// The derived state is captured before the traits' verdicts are reset, so that it is the state the last
	// recalculation left; see DerivedStateChanged.
	before := e.derivedState(0)
	// No weapon resolution or weapon list is kept while the passes run; see weaponCachesUsable. Anything cached against
	// the generation in the meantime holds a value from partway through, so the generation moves on once they are done.
	e.recalculating++
	defer func() {
		e.recalculating--
		e.derivedGeneration++
	}()
	e.reconcileGrants()
	e.EnsureAttachments()
	e.dropPoolDamageFractions()
	e.DiscardCaches()
	e.SourceMatcher().PrepareHashes(e)
	Traverse(func(t *Trait) bool {
		t.resetPrereqVerdict()
		return false
	}, false, false, e.Traits...)
	contradicted := false
	made := 0
	// Each round hands the state it leaves the sheet in to the next, and the last to the comparison below, which spares
	// each of them hashing the state it is given.
	state := e.derivedState(len(before))
	for made < passBudget {
		settled, newlyContradicted, passes, end := e.recalculateUntilSettled(state, min(passBudget-made, maxRecalculationPasses))
		state = end
		made += passes
		if settled {
			break
		}
		contradicted = true
		if !newlyContradicted {
			break
		}
	}
	if contradicted && !e.unsettled {
		slog.Warn("the sheet's data never settles: no state of the sheet satisfies all of its prerequisites, "+
			"defaults, features and scripts at once", "name", e.Profile.Name)
	}
	e.unsettled = contradicted
	if e.makeAdjustmentsWhole() {
		// The attributes' maximums are as they were but their point costs are not, so the sheet is recalculated again.
		// That finds every adjustment whole, so this recurses once at most.
		made += e.recalculate(passBudget)
		state = e.derivedState(len(before))
	}
	e.derivedStateChanged = !slices.Equal(before, state)
	return made
}

// Unsettled returns true if the last recalculation found that the sheet's data never settles: no state of the sheet
// satisfies all of its prerequisites, defaults, features and scripts at once, so the sheet was left in one state of
// the cycle they run through; see Recalculate. A trait caught in a contradiction among the prerequisites is marked as
// such (see Trait.ContradictedPrereqs), but a cycle need not involve any trait, so this is the only sign of one that
// does not.
func (e *Entity) Unsettled() bool {
	return e != nil && e.unsettled
}

// recalculateUntilSettled makes recalculation passes until one leaves the derived state as it found it and returns
// settled. Otherwise the passes are found to be repeating a state, or the limit on them is reached first, and either
// way the traits whose enablement flipped back and forth are marked as caught in a contradiction, with
// newlyContradicted reporting whether any trait not already marked was, since a further round may then settle; see
// Recalculate. passes is how many passes were made. A cycle is left in its canonical state, whatever state the passes
// were in when it was found; see settleOnCanonicalCycleState. The limit is maxRecalculationPasses, or what is left of
// maxRecalculationPassesInAll when that is less; see recalculate. start is the derived state as the passes find it,
// which the caller has in hand, and end is the state they leave the sheet in, for the caller to hand to the next round
// or compare with the state the recalculation began from without hashing it again.
//
// Whether a pass changed anything is judged by comparing the derived state before and after it rather than by what
// the pass itself saw change, since a script evaluated during the pass may recompute a level as it reads it, leaving
// the pass to find that level already in place. A prerequisite judged against the level before the script ran would
// otherwise be left standing, with nothing to prompt the pass that would judge it again.
func (e *Entity) recalculateUntilSettled(start []uint64, limit int) (settled, newlyContradicted bool, passes int, end []uint64) {
	// The state the passes begin from is kept along with those they reach, so that a pass that comes back to it is
	// seen to, whether the data has settled or has cycled back.
	states := [][]uint64{start}
	var verdicts [][]traitPrereqVerdict
	traitCount := 0
	for passes < limit {
		passes++
		e.recalculationPass()
		passVerdicts := e.traitPrereqVerdicts(traitCount)
		traitCount = len(passVerdicts)
		verdicts = append(verdicts, passVerdicts)
		state := e.derivedState(len(start))
		if slices.Equal(states[len(states)-1], state) {
			return true, false, passes, state
		}
		if i := slices.IndexFunc(states, func(seen []uint64) bool { return slices.Equal(seen, state) }); i >= 0 {
			// The cycle is the states from index i on, and the verdicts of the passes made from them sit at the same
			// indices, since a pass's verdicts are recorded at the index of the state it began from. The sheet is moved
			// to the cycle's canonical state before any trait is marked, since marking one changes what the passes do.
			e.settleOnCanonicalCycleState(states[i:])
			newlyContradicted = e.markContradictedTraits(verdicts[i:], true)
			// The state is hashed afresh, since moving the sheet to the canonical state hashed nothing and marking a
			// trait leaves it enabled; a round that found a cycle is rare enough for that.
			return false, newlyContradicted, passes, e.derivedState(len(start))
		}
		states = append(states, state)
	}
	// No state repeated, so the passes were stopped at the limit. Legitimate data has long since settled by the second
	// half of them, so a trait that flipped back and forth over that half is taken to be caught in a contradiction. A
	// trait that flipped only once over it is not: it is a link of a chain longer than the cap allows for, still
	// settling, and is left as its last verdict had it, so that the chain is stopped short rather than given the wrong
	// answer; see maxRecalculationPasses. A limit cut short by maxRecalculationPassesInAll is judged the same way, for
	// want of anything better, and only ever falls to data that has been found never to settle already.
	newlyContradicted = e.markContradictedTraits(verdicts[len(verdicts)/2:], false)
	// Marking a trait leaves it enabled, so the state is hashed afresh; a round stopped at the limit is rare enough for
	// that.
	return false, newlyContradicted, passes, e.derivedState(len(start))
}

// traitPrereqVerdicts returns the verdict the last pass reached for each trait, in traversal order. The capacity is a
// hint for the length and may be zero.
func (e *Entity) traitPrereqVerdicts(capacity int) []traitPrereqVerdict {
	verdicts := make([]traitPrereqVerdict, 0, capacity)
	Traverse(func(t *Trait) bool {
		verdicts = append(verdicts, t.prereqVerdict)
		return false
	}, false, false, e.Traits...)
	return verdicts
}

// markContradictedTraits marks as caught in a contradiction every trait that the verdicts, one set per pass in
// traversal order, flipped back and forth, that is, changed more than once between disabling it and leaving it
// enabled, and returns whether any trait not already marked was. With cyclic set, the verdicts are those of a cycle of
// passes, so the change from the last set back to the first counts too. A trait is judged only while it is enabled,
// itself and by way of the containers above it, so the verdict that it was not judged says nothing about it and is
// passed over: a child of a container that flips is not itself flipping. A marked trait is left enabled from here on,
// so that the next pass judges the others against it.
func (e *Entity) markContradictedTraits(verdicts [][]traitPrereqVerdict, cyclic bool) bool {
	marked := false
	index := 0
	Traverse(func(t *Trait) bool {
		flips := 0
		var first, last traitPrereqVerdict // prereqsNotJudged until a judged verdict is seen
		for _, pass := range verdicts {
			verdict := pass[index]
			if verdict == prereqsNotJudged {
				continue
			}
			if first == prereqsNotJudged {
				first = verdict
			} else if verdict != last {
				flips++
			}
			last = verdict
		}
		if cyclic && last != first {
			flips++
		}
		index++
		if flips > 1 && !t.prereqContradicted {
			t.prereqContradicted = true
			t.setPrereqVerdict(prereqsLeaveEnabled)
			marked = true
		}
		return false
	}, false, false, e.Traits...)
	return marked
}

// recalculationPass recomputes every derived value once, each in turn from those it is built on: the features in
// effect, along with what the grants give (see collectFeaturesAndApplyGrants) and the missing-equipment penalties that
// the previous pass's judgment of the skill and spell prerequisites earned; the prerequisites of the skills and spells,
// which decide the penalties for the next pass; the skill and spell levels; and the prerequisites of the traits and
// equipment, which read those levels. Whatever reads a value before the pass has recomputed it, such as a skill default
// resolved against the other skills' levels or a script reading a level from anywhere, sees the previous pass's and is
// a pass behind until the next one, which is why passes repeat until one changes nothing; see recalculateUntilSettled.
// The penalties are put in place before anything in the pass is judged, rather than as each skill or spell is judged,
// so that everything in the pass sees the same set of them: a script computes the level it reads from the penalties in
// place as it runs, so one judged early in the walk would otherwise see fewer than one judged late, with nothing to
// prompt a further pass to put that right.
func (e *Entity) recalculationPass() {
	e.collectFeaturesAndApplyGrants()
	e.applyEquipmentPenalties()
	e.processSkillAndSpellPrereqs()
	e.UpdateSkills()
	e.UpdateSpells()
	e.processTraitPrereqs()
	e.processEquipmentPrereqs()
}

// maxFeatureSweeps caps the sweeps collectFeaturesAndApplyGrants makes without coming back to what an earlier one left.
const maxFeatureSweeps = 8

// collectFeaturesAndApplyGrants collects the features in effect and applies the grants, sweeping again while applying
// them changes what they give, so that the pass collects the features of the items its grants put in effect, and not
// those of the items they take out of it. A grant a pool's threshold holds is in effect while the pool is at the
// threshold, which rests on the features collected, so collecting those of its item a pass late would have the
// prerequisites judged in between see the pool at the threshold without them, or away from it with them, as no settled
// sheet does, and their verdicts could then cycle where the data settles. The sweeps end once one leaves what the
// grants give as it found it. Where none does, as with a threshold granting an item that lifts the pool out of it, one
// more sweep follows the first to come back to what an earlier one left, or the sweeps stop at maxFeatureSweeps having
// come back to none, either way leaving what the grants give other than the pass found it, so that the passes see the
// data never settle; see recalculateUntilSettled. Every sweep counts the carriers' prerequisites as met or not as the
// first does, since they are judged only later in the pass; see grantCarrierUnmet. The caches are discarded before
// each sweep, so that nothing in it is computed from a variable, lift or script result the previous pass or sweep
// cached, except for the results kept for the reason discardCaches gives, and again once the features of the pools'
// thresholds are in place; see processThresholdFeatures.
func (e *Entity) collectFeaturesAndApplyGrants() {
	carriersJudged := e.grantCarriersJudged
	seen := []uint64{e.grantsFingerprint()}
	repeated := false
	for {
		e.grantCarriersJudged = carriersJudged
		e.discardCaches(true)
		e.processFeatures()
		e.applyGrants()
		fingerprint := e.grantsFingerprint()
		if repeated || fingerprint == seen[len(seen)-1] {
			return
		}
		repeated = slices.Contains(seen, fingerprint)
		if !repeated && len(seen) == maxFeatureSweeps {
			return
		}
		seen = append(seen, fingerprint)
	}
}

// grantsFingerprint fingerprints what the grants gave every trait, skill and spell, as derivedState does.
func (e *Entity) grantsFingerprint() uint64 {
	h := xxh3.New()
	Traverse(func(t *Trait) bool {
		t.grant.hash(h)
		hashGrantDetails(h, t)
		return false
	}, false, false, e.Traits...)
	Traverse(func(s *Skill) bool {
		s.grant.hash(h)
		hashGrantDetails(h, s)
		return false
	}, false, true, e.Skills...)
	Traverse(func(s *Spell) bool {
		s.grant.hash(h)
		hashGrantDetails(h, s)
		return false
	}, false, true, e.Spells...)
	return h.Sum64()
}

// settleOnCanonicalCycleState makes further passes until the sheet is in the canonical state of a cycle the passes
// have been found to be repeating, given the states of the cycle in order, the first being the one the sheet is in.
// Which state the passes are found repeating in depends on the levels they began from, which the previous
// recalculation left, so a sheet whose levels cycle would otherwise change on every edit. The canonical state is chosen
// by the parts of the derived state that differ within the cycle alone, so that it is the same whatever else is on the
// sheet, with their values sorted, so that it depends on the identities of those parts rather than the order they are
// listed in: it is the state whose sorted values come first. Two states sort alike only if fingerprints collide, in
// which case the earlier state in the cycle is taken. Which state it is has no meaning beyond that, since no state of
// the cycle satisfies the data.
func (e *Entity) settleOnCanonicalCycleState(cycle [][]uint64) {
	keys := make([][]uint64, len(cycle))
	for i, first := range cycle[0] {
		if slices.ContainsFunc(cycle[1:], func(state []uint64) bool { return state[i] != first }) {
			for j, state := range cycle {
				keys[j] = append(keys[j], state[i])
			}
		}
	}
	canonical := 0
	for j, key := range keys {
		slices.Sort(key)
		if slices.Compare(key, keys[canonical]) < 0 {
			canonical = j
		}
	}
	for range canonical {
		e.recalculationPass()
	}
}

// derivedState fingerprints the derived state that one recalculation pass hands to the next, one fingerprint per trait,
// skill and spell in traversal order: whether the sheet has disabled the trait, and whether it would have, had the
// grant giving its details checked its prerequisites (see Trait.disabledIfChecked), or would not have, had the one
// giving them as a carrier's prerequisites see it given them (see Trait.enabledAsJudged), the maximum level the sheet
// enforces for the trait (see Trait.enforcedMaxLevels), the level of the skill or spell and whether it takes the
// missing-equipment penalty, the default of the skill, or of the spell when it has one along with whether its level
// rests on it (see Spell.restingDefault), and what the grants gave each, the details takeGrantDetails gives a granted
// item included, each along with the ID of what it describes, followed by one fingerprint of whether each grant's
// carrier has its prerequisites met, which the next pass's applyGrants reads (see grantCarrierUnmet). Everything else a
// pass reads is either the sheet's data or recomputed from these before it is read, so two passes that begin from the
// same state end in the same one, and a state seen before means the passes have entered a cycle they will never leave.
// Whether a trait was judged at all is left out, since of its verdict the next pass reads only whether it disables the
// trait. The capacity is a hint for the length and may be zero.
func (e *Entity) derivedState(capacity int) []uint64 {
	state := make([]uint64, 0, capacity)
	h := xxh3.New()
	fingerprint := func(id tid.TID, hashContents func()) {
		h.Reset()
		xhash.StringWithLen(h, string(id))
		hashContents()
		state = append(state, h.Sum64())
	}
	Traverse(func(t *Trait) bool {
		fingerprint(t.TID, func() {
			xhash.Bool(h, t.prereqVerdict == prereqsDisable)
			xhash.Bool(h, t.disabledIfChecked)
			xhash.Bool(h, t.enabledAsJudged)
			xhash.Num64(h, t.enforcedMaxLevels)
			t.grant.hash(h)
			hashGrantDetails(h, t)
		})
		return false
	}, false, false, e.Traits...)
	Traverse(func(s *Skill) bool {
		fingerprint(s.TID, func() {
			s.LevelData.Hash(h)
			xhash.Bool(h, s.takesEquipmentPenalty)
			s.grant.hash(h)
			hashGrantDetails(h, s)
			xhash.Bool(h, s.DefaultedFrom != nil)
			if s.DefaultedFrom != nil {
				s.DefaultedFrom.Hash(h)
				xhash.Num64(h, s.DefaultedFrom.Level)
				xhash.Num64(h, s.DefaultedFrom.Points)
				xhash.Num64(h, s.DefaultedFrom.AdjLevel)
			}
		})
		return false
	}, false, true, e.Skills...)
	Traverse(func(s *Spell) bool {
		fingerprint(s.TID, func() {
			s.LevelData.Hash(h)
			xhash.Bool(h, s.takesEquipmentPenalty)
			s.grant.hash(h)
			hashGrantDetails(h, s)
			// A spell with no default adds nothing, so that the fingerprints of the sheets from before spells had
			// defaults, which settle cycling levels by comparing them, are unchanged.
			if s.DefaultedFrom != nil {
				s.DefaultedFrom.Hash(h)
				xhash.Num64(h, s.DefaultedFrom.Level)
				xhash.Num64(h, s.DefaultedFrom.Points)
				xhash.Num64(h, s.DefaultedFrom.AdjLevel)
				xhash.Bool(h, s.restingDefault() != nil)
			}
		})
		return false
	}, false, true, e.Spells...)
	// Until a pass has judged the carriers, they all count as met, which this records too, so that the first pass is
	// not called settled for reproducing the state the carriers' verdicts were about to change.
	h.Reset()
	for _, plan := range e.grantPlans {
		xhash.Bool(h, e.grantCarrierUnmet(plan.source.owner))
	}
	state = append(state, h.Sum64())
	return state
}

// EnsureAttachments ensures that all attachments have their owning entity set to the Entity.
func (e *Entity) EnsureAttachments() {
	e.SheetSettings.SetOwningEntity(e)
	for _, attr := range e.Attributes.Set {
		attr.Entity = e
	}
	SetDataOwnerAll(e, e.Traits)
	SetDataOwnerAll(e, e.Skills)
	SetDataOwnerAll(e, e.Spells)
	SetDataOwnerAll(e, e.CarriedEquipment)
	SetDataOwnerAll(e, e.OtherEquipment)
	SetDataOwnerAll(e, e.Notes)
}

// dropPoolDamageFractions drops any fraction from what each pool has lost or gained, since a pool holds whole numbers
// but a sheet file may give it one; see makeAdjustmentsWhole for the adjustments.
func (e *Entity) dropPoolDamageFractions() {
	for _, attr := range e.Attributes.Set {
		if def := attr.AttributeDef(); def != nil && (def.Type == attribute.Pool || def.Type == attribute.PoolRef) {
			attr.Damage = attr.Damage.Floor()
		}
	}
}

// makeAdjustmentsWhole replaces the fractional adjustment of each attribute that doesn't allow decimals, which a sheet
// file or a change of its type from a decimal one may leave, with its maximum less the rounded-down sum of its base and
// bonus, as SetMaximum sets it, and returns whether it replaced any. Being whole, the new adjustment leaves the
// maximum, the rounded-down sum of base, adjustment and bonus, as it is. The base and bonus are final only once the
// passes are over, so it runs after them; see recalculate.
func (e *Entity) makeAdjustmentsWhole() bool {
	changed := false
	for _, attr := range e.Attributes.Set {
		if def := attr.AttributeDef(); def != nil && !def.IsSeparator() && !def.AllowsDecimal() &&
			attr.Adjustment != attr.Adjustment.Floor() {
			attr.Adjustment = attr.Maximum() - (def.BaseValue(attr) + attr.Bonus).Floor()
			changed = true
		}
	}
	return changed
}

// processFeatures collects the features in effect and records what they do to the attributes, the size modifier and
// the defenses: first those of the items, then, from the thresholds the pools are found at with those in place, those
// of the thresholds; see processThresholdFeatures.
func (e *Entity) processFeatures() {
	e.features = features{}
	e.currentAdjustments = nil
	e.untouchedAdjustments = nil
	e.forEachActiveFeatureList(func(owner, mod fmt.Stringer, leveled LeveledOwner, list Features) {
		for _, f := range list {
			e.processFeature(&e.features, owner, mod, f, leveled)
		}
		if holder, ok := owner.(grantHolder); ok && IsGranted(owner) {
			if e.features.grantedRows == nil {
				e.features.grantedRows = make(map[grantHolder]bool)
			}
			e.features.grantedRows[holder] = true
			if slices.ContainsFunc(holder.grants().providers, func(provider any) bool {
				_, threshold := provider.(*PoolThreshold)
				return !threshold
			}) {
				if e.features.plantedElsewhere == nil {
					e.features.plantedElsewhere = make(map[grantHolder]bool)
				}
				e.features.plantedElsewhere[holder] = true
			}
		}
	})
	// A trait the sheet disabled that the prerequisites of a carrier see enabled (see Trait.enabledForPrereqsOf) has
	// its features collected too, for those prerequisites alone to read (see hiddenFromPrereqs), all but its DR
	// bonuses, which nothing hides from the sheet.
	var judgedOnly []*Trait
	Traverse(func(t *Trait) bool {
		t.featuresJudgedOnly = t.enabledForPrereqsOf(t.grant.judgedFor) && (t.parent == nil || t.parent.Enabled())
		if t.featuresJudgedOnly {
			judgedOnly = append(judgedOnly, t)
			forEachActiveTraitFeatureList(t, func(mod fmt.Stringer, leveled LeveledOwner, list Features) {
				for _, f := range list {
					if _, ok := f.(*DRBonus); !ok {
						e.processFeature(&e.features, t, mod, f, leveled)
					}
				}
			})
		}
		return false
	}, false, false, e.Traits...)
	// Self-control-derived features are generated after the full walk, since resolving a trait's self-control roll
	// and adjustment through a selector override requires every override to have been collected first.
	Traverse(func(t *Trait) bool {
		e.collectMerchantPenalty(&e.features, t)
		return false
	}, true, false, e.Traits...)
	for _, t := range judgedOnly {
		e.collectMerchantPenalty(&e.features, t)
	}
	e.processThresholdFeatures()
}

// totalBonuses records the totals of the bonuses the items in effect give the attributes, the limited STs, the size
// modifier and, while the sheet defines no attribute standing in for them, Dodge and Move, along with those they give
// the defenses and the attributes' cost reductions.
func (e *Entity) totalBonuses() {
	e.LiftingStrengthBonus = e.AttributeBonusFor(StrengthID, stlimit.LiftingOnly, nil).Floor()
	e.StrikingStrengthBonus = e.AttributeBonusFor(StrengthID, stlimit.StrikingOnly, nil).Floor()
	e.ThrowingStrengthBonus = e.AttributeBonusFor(StrengthID, stlimit.ThrowingOnly, nil).Floor()
	for _, attr := range e.Attributes.Set {
		if def := attr.AttributeDef(); def != nil {
			attr.Bonus = e.AttributeBonusFor(attr.AttrID, stlimit.None, nil)
			if !def.AllowsDecimal() {
				attr.Bonus = attr.Bonus.Floor()
			}
			attr.CostReduction = e.CostReductionFor(attr.AttrID)
		} else {
			attr.Bonus = 0
			attr.CostReduction = 0
		}
	}
	e.Profile.Update(e)
	if e.ResolveAttribute(DodgeID) == nil {
		e.DodgeBonus = e.AttributeBonusFor(DodgeID, stlimit.None, nil).Floor()
	} else {
		e.DodgeBonus = 0
	}
	if e.ResolveAttribute(MoveID) == nil {
		e.MoveBonus = e.AttributeBonusFor(MoveID, stlimit.None, nil).Floor()
	} else {
		e.MoveBonus = 0
	}
	e.ParryBonus = e.AttributeBonusFor(ParryID, stlimit.None, nil).Floor()
	e.BlockBonus = e.AttributeBonusFor(BlockID, stlimit.None, nil).Floor()
}

// collectMerchantPenalty collects into the feature lists the Merchant penalty the trait's self-control adjustment may
// call for. The penalty reads the roll and adjustment again whenever it is read, so that they are the ones the
// prerequisites being judged see, and so is generated for every trait whose adjustment they might see call for it; see
// SkillBonus.AdjustedAmount and SkillBonus.applies.
func (e *Entity) collectMerchantPenalty(into *features, t *Trait) {
	if t.mayTakeMerchantPenalty() {
		for _, f := range FeaturesForSelfControlRoll(t.ResolvedSelfControl(nil), selfctrl.MajorCostOfLivingIncrease) {
			if bonus, ok := f.(*SkillBonus); ok {
				bonus.selfControlOf = t
			}
			e.processFeature(into, t, nil, f, t)
		}
	}
}

// forEachActiveFeatureList calls fn with each list of features currently in effect on the entity: those of every
// enabled, non-container trait, of every enabled, non-container skill and spell, of every carried piece of equipment
// that is really equipped, and of the enabled modifiers of every enabled trait, containers included, and of that
// equipment. Switchable features, whether on an item or on one of its modifiers, only take effect while the switch of
// the primary item is on. The owner is the primary item and mod is the modifier carrying the list, or nil when the list
// is the item's own. The leveled owner is the node whose level drives a per-level amount: the modifier itself for trait
// modifiers, which can have levels of their own, and the equipment for equipment modifiers, which cannot. Everything
// that gathers features from the entity goes through this walk, so they all agree on which features are in effect.
// processFeatures also adds those of a trait that only the prerequisites of a carrier see enabled, for them to read,
// and, like gatherConditionalModifiers, those of the pools' current thresholds; see forEachThresholdFeatureList.
func (e *Entity) forEachActiveFeatureList(fn func(owner, mod fmt.Stringer, leveled LeveledOwner, list Features)) {
	Traverse(func(t *Trait) bool {
		forEachActiveTraitFeatureList(t, func(mod fmt.Stringer, leveled LeveledOwner, list Features) {
			fn(t, mod, leveled, list)
		})
		return false
	}, true, false, e.Traits...)
	Traverse(func(s *Skill) bool {
		fn(s, nil, s, s.ActiveFeatures())
		return false
	}, true, true, e.Skills...)
	Traverse(func(s *Spell) bool {
		fn(s, nil, s, s.ActiveFeatures())
		return false
	}, true, true, e.Spells...)
	Traverse(func(eqp *Equipment) bool {
		if eqp.ReallyEquipped() {
			forEachActiveEquipmentFeatureList(eqp, func(mod fmt.Stringer, list Features) {
				fn(eqp, mod, eqp, list)
			})
		}
		return false
	}, false, false, e.CarriedEquipment...)
}

// forEachActiveTraitFeatureList calls fn with the trait's own active features, unless it is a container, and then with
// those of each of its enabled modifiers, subject to the trait's switch. mod is the modifier carrying the list, or nil
// for the trait's own, and leveled is the node whose level drives a per-level amount. Whether the trait is enabled is
// not consulted.
func forEachActiveTraitFeatureList(t *Trait, fn func(mod fmt.Stringer, leveled LeveledOwner, list Features)) {
	if !t.Container() {
		fn(nil, t, t.ActiveFeatures())
	}
	Traverse(func(mod *TraitModifier) bool {
		fn(mod, mod, mod.Features.Active(t.SwitchedOn))
		return false
	}, true, true, t.Modifiers...)
}

// forEachActiveEquipmentFeatureList calls fn with the equipment's own active features and then with those of each of
// its enabled modifiers, subject to the equipment's switch. mod is the modifier carrying the list, or nil for the
// equipment's own. Whether the equipment is equipped is not consulted.
func forEachActiveEquipmentFeatureList(eqp *Equipment, fn func(mod fmt.Stringer, list Features)) {
	fn(nil, eqp.ActiveFeatures())
	Traverse(func(mod *EquipmentModifier) bool {
		fn(mod, mod.Features.Active(eqp.SwitchedOn))
		return false
	}, true, true, eqp.Modifiers...)
}

// processFeature collects a feature into the feature lists, which are the entity's own but for the view of them
// bonusFeatures builds. The owner is the primary item the feature came from (a trait, skill, spell, or piece of
// equipment) and the sub-owner, when present, is the modifier of that item carrying the feature, or the owner is the
// threshold of a pool and the sub-owner the pool's definition; together they name the source in tooltips. The leveled
// owner is the node whose level drives a per-level amount: the modifier itself for trait modifiers, which can have
// levels of their own, and the primary item for equipment modifiers, which cannot; a threshold has none.
func (e *Entity) processFeature(into *features, owner, subOwner fmt.Stringer, f Feature, leveledOwner LeveledOwner) {
	if bonus, ok := f.(Bonus); ok {
		bonus.SetOwner(owner)
		bonus.SetSubOwner(subOwner)
		bonus.SetLeveledOwner(leveledOwner)
	}
	if override, ok := f.(Override); ok {
		override.SetOwner(owner)
		override.SetSubOwner(subOwner)
	}
	switch actual := f.(type) {
	case *AttributeBonus:
		if _, fromThreshold := owner.(*PoolThreshold); fromThreshold || actual.Multiply {
			into.currentAttributeBonuses = append(into.currentAttributeBonuses, actual)
		} else {
			into.attributeBonuses = append(into.attributeBonuses, actual)
		}
	case *CostReduction:
		into.costReductions = append(into.costReductions, ownedCostReduction{CostReduction: actual, owner: owner})
	case *EquipmentMaxUsesBonus:
		into.maxUsesBonuses = append(into.maxUsesBonuses, actual)
	case *DRBonus:
		if len(actual.Locations) == 0 { // "this armor"
			e.expandThisArmorDRBonus(into, owner, subOwner, leveledOwner, actual)
		} else {
			into.drBonuses = append(into.drBonuses, actual)
		}
	case *SkillBonus:
		into.skillBonuses = append(into.skillBonuses, actual)
	case *SkillPointBonus:
		into.skillPointBonuses = append(into.skillPointBonuses, actual)
	case *SpellBonus:
		into.spellBonuses = append(into.spellBonuses, actual)
	case *SpellPointBonus:
		into.spellPointBonuses = append(into.spellPointBonuses, actual)
	case *TraitBonus:
		into.traitBonuses = append(into.traitBonuses, actual)
	case *TraitMaxLevelBonus:
		into.traitMaxLevelBonuses = append(into.traitMaxLevelBonuses, actual)
	case *WeaponBonus:
		into.weaponBonuses = append(into.weaponBonuses, actual)
	case *SelectorOverride:
		into.selectorOverrides = append(into.selectorOverrides, actual)
	case *Grant:
		if into.grants == nil {
			into.grants = make(map[*Grant]bool)
		}
		into.grants[actual] = true
	case *ConditionalModifierBonus, *ContainedWeightReduction, *TitleNote, *ReactionBonus:
		// Not collected at this stage
	case *UnknownFeature:
		// A feature this version of GCS doesn't understand. It is preserved on save, but has no effect.
	default:
		errs.Log(errs.New("unhandled feature"), "type", f.FeatureType())
	}
}

// defenseAdjustment returns what the entity does to the parry or block defenseID names, and nothing for any other ID:
// the bonus the items in effect give it, along with what the current thresholds and multipliers do to it. While the
// prerequisites of an item carrying a grant are judged, it is what they see, without the bonuses from what the grant
// put on the sheet (see JudgingPrereqsOf), in a computation at base, what it sees (see atBaseWhile), and while a pool's
// base or thresholds are found, what they see (see thresholdFeaturesLeftOut).
func (e *Entity) defenseAdjustment(defenseID string) currentAdjustment {
	if defenseID != ParryID && defenseID != BlockID {
		return currentAdjustment{}
	}
	adj := e.adjustmentFor(defenseID, stlimit.None)
	switch {
	case e.carriesGrant(e.judging) || e.atBase > 0 || e.thresholdFeaturesLeftOut():
		adj.bonus += e.AttributeBonusFor(defenseID, stlimit.None, nil).Floor()
	case defenseID == ParryID:
		adj.bonus += e.ParryBonus
	default:
		adj.bonus += e.BlockBonus
	}
	return adj
}

// defenseLevel returns the level of the parry or block defenseID names that a skill at skillLevel provides: the level
// defenseLevelFromSkill gives it, with defenseAdjustment's bonus added and its multipliers applied, rounded to whole. A
// weapon's parry or block adds amounts of its own before those multipliers apply, and so applies defenseAdjustment
// itself; see Weapon.resolveDefenseModifier.
func (e *Entity) defenseLevel(defenseID string, skillLevel fxp.Int) fxp.Int {
	return e.defenseAdjustment(defenseID).apply(defenseLevelFromSkill(skillLevel), true)
}

// expandThisArmorDRBonus handles a DR bonus that specifies no locations (a "this armor" bonus). Such a bonus applies to
// whatever locations the owning piece of equipment already grants DR to, so a single copy of it, carrying the
// original's specialization, is emitted covering the union of the locations named by the equipment's other DR bonuses
// and those of its enabled modifiers -- a hood that adds DR to the skull makes the skull part of what "this armor"
// covers, no matter which of the two the bonus itself came from. Exactly one copy is emitted, so a location named by
// more than one of those DR bonuses still receives the amount just once. If the owner isn't a piece of equipment, the
// bonus is dropped, since there is nothing for it to attach to. The copy is collected into the feature lists given.
func (e *Entity) expandThisArmorDRBonus(into *features, owner, subOwner fmt.Stringer, leveledOwner LeveledOwner, src *DRBonus) {
	eqp, ok := owner.(*Equipment)
	if !ok {
		return
	}
	// Keyed by the lowercased location, since matching is case-insensitive; the value is the first spelling seen.
	locations := make(map[string]string)
	forEachActiveEquipmentFeatureList(eqp, func(_ fmt.Stringer, list Features) {
		for _, f := range list {
			drBonus, ok2 := f.(*DRBonus)
			if !ok2 || len(drBonus.Locations) == 0 {
				continue
			}
			for _, loc := range drBonus.Locations {
				key := strings.ToLower(loc)
				if _, exists := locations[key]; !exists {
					locations[key] = loc
				}
			}
		}
	})
	if len(locations) == 0 {
		return
	}
	// The switch flag is carried over so that the copy still describes itself the way the original does. It plays no
	// part in whether the copy applies, since the original has already passed the switch gate to get here.
	bonus := &DRBonus{
		Type:           feature.DRBonus,
		FeatureSwitch:  src.FeatureSwitch,
		Locations:      slices.Sorted(maps.Values(locations)),
		Specialization: src.Specialization,
		LeveledAmount:  src.LeveledAmount,
	}
	bonus.SetOwner(owner)
	bonus.SetSubOwner(subOwner)
	bonus.SetLeveledOwner(leveledOwner)
	into.drBonuses = append(into.drBonuses, bonus)
}

// unsatisfiedReasonPrefix separates the individual reasons within an UnsatisfiedReason.
const unsatisfiedReasonPrefix = "\n- "

// applyEquipmentPenalties adds to the collected features the missing-equipment penalty of every skill and spell that
// processSkillAndSpellPrereqs last found unsatisfied on account of equipment they require to be equipped. It runs
// before the prerequisites are judged again, so that every level computed during the pass counts the same penalties;
// see recalculationPass. A skill's penalty matches the skill's optional specialization, and a skill's or spell's
// penalty applies, as the prerequisites being judged see the skill or spell; see SkillBonus.applies and
// SpellBonus.applies.
func (e *Entity) applyEquipmentPenalties() {
	Traverse(func(s *Skill) bool {
		if s.takesEquipmentPenalty {
			penalty := NewSkillBonus()
			penalty.NameCriteria.Qualifier = s.NameWithReplacements()
			penalty.SpecializationCriteria.Compare = criteria.IsText
			penalty.SpecializationCriteria.Qualifier = s.SpecializationWithReplacements()
			penalty.equipmentPenaltyOf = s
			penalty.Amount = missingEquipmentPenalty(s.TechLevel)
			penalty.SetOwner(s)
			e.features.skillBonuses = append(e.features.skillBonuses, penalty)
		}
		return false
	}, true, true, e.Skills...)
	Traverse(func(s *Spell) bool {
		if s.takesEquipmentPenalty {
			penalty := NewSpellBonus()
			penalty.SpellMatchType = spellmatch.Name
			penalty.NameCriteria.Qualifier = s.NameWithReplacements()
			penalty.equipmentPenaltyOf = s
			penalty.Amount = missingEquipmentPenalty(s.TechLevel)
			penalty.SetOwner(s)
			e.features.spellBonuses = append(e.features.spellBonuses, penalty)
		}
		return false
	}, true, true, e.Spells...)
}

// processSkillAndSpellPrereqs evaluates the prerequisites of every skill and spell, recording the reason each is
// unsatisfied. A skill or spell left unsatisfied by equipment it requires to be equipped is noted as taking the
// missing-equipment penalty to its level, which applyEquipmentPenalties adds to the collected features in the next
// pass. A technique or ritual magic spell whose prerequisites are met must also have the skill it is based on, which,
// like its prerequisites, is looked for without what its own grants put on the sheet (see JudgingPrereqsOf). A
// disabled one is not judged, and has any reason recorded before it was disabled cleared, as does one put on the sheet
// by a grant that bypasses its prerequisites. Such a one is still judged for the penalty alone when the prerequisites
// of a carrier see it given by a grant that checks them (see grantState.prereqsChecked), since the penalty then applies
// as those prerequisites see it.
func (e *Entity) processSkillAndSpellPrereqs() {
	Traverse(func(s *Skill) bool {
		if s.Container() || !s.Enabled() || !s.grant.prereqsChecked() {
			s.UnsatisfiedReason = ""
			s.takesEquipmentPenalty = false
			return false
		}
		s.UnsatisfiedReason = e.evaluatePrereqs(s.Prereq, s, &s.takesEquipmentPenalty)
		if s.grant.bypass {
			s.UnsatisfiedReason = ""
			return false
		}
		if s.UnsatisfiedReason == "" && s.IsTechnique() {
			e.JudgingPrereqsOf(s, func() {
				s.UnsatisfiedReason = unsatisfiedReason(func(tooltip *xbytes.InsertBuffer) bool {
					return s.TechniqueSatisfied(tooltip, unsatisfiedReasonPrefix)
				})
			})
		}
		return false
	}, false, false, e.Skills...)
	Traverse(func(s *Spell) bool {
		if s.Container() || !s.Enabled() || !s.grant.prereqsChecked() {
			s.UnsatisfiedReason = ""
			s.takesEquipmentPenalty = false
			return false
		}
		s.UnsatisfiedReason = e.evaluatePrereqs(s.Prereq, s, &s.takesEquipmentPenalty)
		if s.grant.bypass {
			s.UnsatisfiedReason = ""
			return false
		}
		if s.UnsatisfiedReason == "" && s.IsRitualMagic() {
			e.JudgingPrereqsOf(s, func() {
				s.UnsatisfiedReason = unsatisfiedReason(func(tooltip *xbytes.InsertBuffer) bool {
					return s.RitualMagicSatisfied(tooltip, unsatisfiedReasonPrefix)
				})
			})
		}
		return false
	}, false, false, e.Spells...)
}

// processEquipmentPrereqs evaluates the prerequisites of every piece of equipment, recording the reason each is
// unsatisfied. A disabled one is not judged, and has any reason recorded before it was disabled cleared.
func (e *Entity) processEquipmentPrereqs() {
	equipmentFunc := func(eqp *Equipment) bool {
		if eqp.Enabled() {
			eqp.UnsatisfiedReason = e.evaluatePrereqs(eqp.Prereq, eqp, nil)
		} else {
			eqp.UnsatisfiedReason = ""
		}
		return false
	}
	Traverse(equipmentFunc, false, false, e.CarriedEquipment...)
	Traverse(equipmentFunc, false, false, e.OtherEquipment...)
}

// processTraitPrereqs evaluates the prerequisites and maximum level of every trait, recording the reason each is
// unsatisfied. When the sheet enforces trait prerequisites, a trait whose prerequisites are unmet is disabled, unless
// it has been marked as caught in a contradiction, and one the sheet had disabled is re-enabled once its prerequisites
// are met. Every trait is judged against the traits as they stood when the walk began, and the verdicts are applied
// only after it, so the outcome does not depend on the order the traits are listed in; what one trait's disabling
// means for another is discovered in the next pass.
func (e *Entity) processTraitPrereqs() {
	// Traverse all traits, not just the enabled ones, so that a trait that becomes disabled has any previously
	// recorded unsatisfied reason cleared. Prerequisites are only judged for traits the user has enabled that are not
	// inside a disabled container. That the sheet disabled a trait does not exempt it: the verdict is what this pass
	// computes, and honoring the previous one would keep the trait disabled after its prerequisites are met. The
	// reason is kept for a trait disabled this way, so the sheet can show why it is disabled. A trait put on the sheet
	// by a grant not in effect is not judged either, and one put there by a grant that bypasses its prerequisites is
	// treated as having them met. Such a one is still judged when a carrier's prerequisites see it given by a grant
	// that checks them (see grantState.prereqsChecked), for whether the sheet would disable it were they checked, which
	// is how the prerequisites that see it given by such a grant see it; see Trait.disabledForPrereqsOf. A trait the
	// sheet disables is likewise found whether the sheet would leave it enabled, were it given its details by the grant
	// giving them as a carrier's prerequisites see it, which is how those prerequisites see it; see
	// Trait.enabledForPrereqsOf. The maximum level the sheet enforces is kept for the prerequisites that see a grant
	// give the trait another level than it has; see Trait.disabledForPrereqsOf. A granted trait whose grant is not in
	// effect, which a pool threshold's grant gives, is judged as well while the sheet enforces trait prerequisites,
	// since a carrier's prerequisites may see the pool at that threshold (see Entity.grantsAsJudged), but only for
	// whether the sheet would disable it, were its prerequisites checked, and for the maximum level it enforces, which
	// is how those prerequisites see it; it gets no verdict or reason of its own.
	enforce := e.SheetSettings.EnforceTraitPrereqs
	var thresholdGranted map[grantHolder]bool
	if enforce {
		for i := range e.grantPlans {
			if _, ok := e.grantPlans[i].source.owner.(*PoolThreshold); ok {
				if thresholdGranted == nil {
					thresholdGranted = make(map[grantHolder]bool)
				}
				thresholdGranted[e.grantPlans[i].row()] = true
			}
		}
	}
	var verdicts []traitPrereqVerdict
	var disabledIfChecked, enabledAsJudged []bool
	var enforcedMaxLevels []fxp.Int
	Traverse(func(t *Trait) bool {
		t.UnsatisfiedReason = ""
		t.prereqsUnmet = false
		verdict := prereqsNotJudged
		ifChecked := false
		asJudged := false
		var enforcedMax fxp.Int
		judgeable := !t.IsDisabled() && (t.parent == nil || t.parent.Enabled())
		if judgeable && !t.grantNotInEffect() {
			unmet := false
			if t.grant.prereqsChecked() {
				t.UnsatisfiedReason = e.evaluatePrereqs(t.Prereq, t, nil)
				unmet = t.UnsatisfiedReason != ""
				if t.grant.bypass {
					ifChecked = enforce && unmet
					t.UnsatisfiedReason = ""
				}
				t.prereqsUnmet = t.UnsatisfiedReason != ""
			}
			maximum := t.ResolvedMaxLevels()
			if enforce {
				enforcedMax = maximum
			}
			if maximum > 0 && t.Levels > maximum {
				reason := levelExceedsMaximumReason(maximum)
				if t.UnsatisfiedReason == "" {
					t.UnsatisfiedReason = reason
				} else {
					t.UnsatisfiedReason += unsatisfiedReasonPrefix + reason
				}
			}
			verdict = prereqsLeaveEnabled
			if enforce && t.UnsatisfiedReason != "" && !t.prereqContradicted {
				verdict = prereqsDisable
				if judged := t.grant.judged; judged != nil {
					asJudged = (judged.bypass || !unmet) && (maximum <= 0 || judged.detail.amount() <= maximum)
				}
			}
		} else if judgeable && thresholdGranted[t] {
			ifChecked = e.evaluatePrereqs(t.Prereq, t, nil) != ""
			enforcedMax = t.ResolvedMaxLevels()
		}
		verdicts = append(verdicts, verdict)
		disabledIfChecked = append(disabledIfChecked, ifChecked)
		enabledAsJudged = append(enabledAsJudged, asJudged)
		enforcedMaxLevels = append(enforcedMaxLevels, enforcedMax)
		return false
	}, false, false, e.Traits...)
	index := 0
	Traverse(func(t *Trait) bool {
		t.setPrereqVerdict(verdicts[index])
		t.disabledIfChecked = disabledIfChecked[index]
		t.enabledAsJudged = enabledAsJudged[index]
		t.enforcedMaxLevels = enforcedMaxLevels[index]
		index++
		return false
	}, false, false, e.Traits...)
}

func levelExceedsMaximumReason(maximum fxp.Int) string {
	return i18n.Text("Level exceeds the maximum of ") + maximum.String()
}

// evaluatePrereqs evaluates the prerequisites, which may be nil, of the node given as exclude and returns the reason to
// record when they are not met, or "" when they are. hasEquipmentPenalty, if non-nil, is set to whether they are unmet
// on account of equipment they require to be equipped, which is what earns a skill or spell the missing-equipment
// penalty.
func (e *Entity) evaluatePrereqs(prereq *PrereqList, exclude any, hasEquipmentPenalty *bool) string {
	if hasEquipmentPenalty != nil {
		*hasEquipmentPenalty = false
	}
	return unsatisfiedReason(func(tooltip *xbytes.InsertBuffer) bool {
		return prereq == nil || prereq.Satisfied(e, exclude, tooltip, unsatisfiedReasonPrefix, hasEquipmentPenalty)
	})
}

// unsatisfiedReason runs check, which appends its reasons to the tooltip when it fails, and returns the reason to
// record when it fails, or "" when it passes.
func unsatisfiedReason(check func(tooltip *xbytes.InsertBuffer) bool) string {
	var tooltip xbytes.InsertBuffer
	if check(&tooltip) {
		return ""
	}
	return i18n.Text("Prerequisites have not been met:") + tooltip.String()
}

// missingEquipmentPenalty returns the penalty a skill or spell suffers when its equipment prerequisite is unmet: -10
// when it has a tech level, since it depends on that equipment, and -5 otherwise.
func missingEquipmentPenalty(techLevel *string) fxp.Int {
	if techLevel != nil && *techLevel != "" {
		return -fxp.Ten
	}
	return -fxp.Five
}

// UpdateSkills updates the levels of all skills.
func (e *Entity) UpdateSkills() {
	Traverse(func(s *Skill) bool {
		s.UpdateLevel()
		return false
	}, false, true, e.Skills...)
}

// UpdateSpells updates the levels of all spells.
func (e *Entity) UpdateSpells() {
	Traverse(func(s *Spell) bool {
		s.UpdateLevel()
		return false
	}, false, true, e.Spells...)
}

// UnspentPoints returns the number of unspent points.
func (e *Entity) UnspentPoints() fxp.Int {
	return e.TotalPoints - e.PointsBreakdown().Total()
}

// SetUnspentPoints sets the number of unspent points.
func (e *Entity) SetUnspentPoints(unspent fxp.Int) {
	if unspent != e.UnspentPoints() {
		e.TotalPoints = unspent + e.PointsBreakdown().Total()
	}
}

// PointsBreakdown returns the point breakdown for spent points.
func (e *Entity) PointsBreakdown() *PointsBreakdown {
	var pb PointsBreakdown
	for _, attr := range e.Attributes.Set {
		pb.Attributes += attr.PointCost()
	}
	for _, one := range e.Traits {
		calculateSingleTraitPoints(one, &pb)
	}
	Traverse(func(s *Skill) bool {
		pb.Skills += s.Points
		return false
	}, true, true, e.Skills...)
	Traverse(func(s *Spell) bool {
		pb.Spells += s.Points
		return false
	}, true, true, e.Spells...)
	return &pb
}

func calculateSingleTraitPoints(t *Trait, pb *PointsBreakdown) {
	if t.selfDisabled() {
		return
	}
	if t.Container() {
		switch t.ContainerType {
		case container.Group:
			for _, child := range t.Children {
				calculateSingleTraitPoints(child, pb)
			}
			return
		case container.Ancestry:
			pb.Ancestry += t.AdjustedPoints(nil)
			return
		case container.Attributes:
			pb.Attributes += t.AdjustedPoints(nil)
			return
		default:
		}
	}
	pts := t.AdjustedPoints(nil)
	switch {
	case pts == -fxp.One:
		pb.Quirks += pts
	case pts > 0:
		pb.Advantages += pts
	case pts < 0:
		pb.Disadvantages += pts
	}
}

// WealthCarried returns the current wealth being carried.
func (e *Entity) WealthCarried() fxp.Int {
	var value fxp.Int
	for _, one := range e.CarriedEquipment {
		if one.Enabled() {
			value += one.ExtendedValue()
		}
	}
	return value
}

// WealthNotCarried returns the current wealth not being carried.
func (e *Entity) WealthNotCarried() fxp.Int {
	var value fxp.Int
	for _, one := range e.OtherEquipment {
		if one.Enabled() {
			value += one.ExtendedValue()
		}
	}
	return value
}

// StrikingStrength returns the adjusted ST for striking purposes. While the prerequisites of an item carrying a grant
// are judged, it is the ST they see; see strengthFor.
func (e *Entity) StrikingStrength() fxp.Int {
	return e.strengthFor(StrikingStrengthID, stlimit.StrikingOnly, true)
}

// LiftingStrength returns the adjusted ST for lifting purposes. While the prerequisites of an item carrying a grant are
// judged, it is the ST they see; see strengthFor.
//
// The thresholds' lifting-only ST multipliers, such as the ×0.5 the Tired threshold holds and the old halve_st flag
// converts to (see featuresForLegacyOps), are built into this value on purpose, where the flag halved only Basic Lift:
// lifting thrust and swing, weapons whose damage uses lifting ST, the minimum-ST check of non-muscle-powered ranged
// weapons, the jumping calculator and the liftingStrength script value are meant to see the halved ST as well. Note
// that nothing in GURPS rules-as-written uses lifting thrust or swing damage, so its inclusion was a judgement call.
func (e *Entity) LiftingStrength() fxp.Int {
	return e.strengthFor(LiftingStrengthID, stlimit.LiftingOnly, true)
}

// ThrowingStrength returns the adjusted ST for throwing purposes. While the prerequisites of an item carrying a grant
// are judged, it is the ST they see; see strengthFor.
func (e *Entity) ThrowingStrength() fxp.Int {
	return e.strengthFor(ThrowingStrengthID, stlimit.ThrowingOnly, true)
}

// strengthFor returns the adjusted ST that StrikingStrength, LiftingStrength or ThrowingStrength returns, given the ID
// of the attribute standing in for it and the limitation of the ST bonuses it takes: the current value of that
// attribute, which takes them (see Attribute.Current), or, when the sheet doesn't define it, ST's current value, never
// less than 0, with them applied as limitedStrength applies them, as they are to a pool standing in for it. With
// amounts unset, the amounts among them are left out and the multipliers alone applied. While the prerequisites of an
// item carrying a grant are judged, it is the ST they see, without the bonuses from what the grant put on the sheet;
// see JudgingPrereqsOf.
func (e *Entity) strengthFor(attrID string, limitation stlimit.Option, amounts bool) fxp.Int {
	forPrereqs := e.carriesGrant(e.judging)
	attr := e.ResolveAttribute(attrID)
	var st fxp.Int
	switch {
	case attr == nil:
		if forPrereqs {
			st = e.resolveAttributeCurrentForPrereqs(StrengthID)
		} else {
			st = e.ResolveAttributeCurrent(StrengthID)
		}
		st = st.Max(0)
	case forPrereqs:
		st = e.readAttributeForPrereqs(attr, func(bonus fxp.Int) fxp.Int {
			return attr.currentWith(bonus, true, amounts)
		})
	default:
		st = attr.currentWith(attr.bonus(), false, amounts)
	}
	if attr != nil && attr.strengthLimitation() != stlimit.None {
		return st
	}
	return e.limitedStrength(st, limitation, forPrereqs, amounts)
}

// limitedStrength returns the ST under the limitation, which is not stlimit.None, worked out from the given value, the
// current value of ST or, before it takes them, of the attribute standing in for ST under the limitation: the ST
// bonuses under the limitation are added and the sum floored, and then what the current thresholds and multipliers
// given ST under it do is applied; see currentAdjustment. With amounts unset, the multipliers alone are applied. With
// forPrereqs set, those bonuses are the ones the prerequisites being judged see (see JudgingPrereqsOf), in a
// computation at base, the ones it sees (see atBaseWhile), and while a pool's base or thresholds are found, those
// without what the features those thresholds hold add (see thresholdFeaturesLeftOut).
func (e *Entity) limitedStrength(value fxp.Int, limitation stlimit.Option, forPrereqs, amounts bool) fxp.Int {
	var adj currentAdjustment
	if forPrereqs {
		adj = e.currentAdjustmentFor(StrengthID, limitation, nil)
	} else {
		adj = e.sheetAdjustment(StrengthID, limitation)
	}
	var bonus fxp.Int
	switch {
	case !amounts:
		adj.bonus = 0
	case forPrereqs || e.atBase > 0 || e.thresholdFeaturesLeftOut():
		bonus = e.AttributeBonusFor(StrengthID, limitation, nil).Floor()
	case limitation == stlimit.StrikingOnly:
		bonus = e.StrikingStrengthBonus
	case limitation == stlimit.LiftingOnly:
		bonus = e.LiftingStrengthBonus
	default:
		bonus = e.ThrowingStrengthBonus
	}
	return adj.apply((value + bonus).Floor(), true)
}

// LiftingStrengthForThrowing returns the lifting ST a throw's distance is worked out from: LiftingStrength without the
// amounts limited to lifting added to it, from items or thresholds, but with the multipliers limited to lifting applied.
// While the prerequisites of an item carrying a grant are judged, it is the ST they see.
func (e *Entity) LiftingStrengthForThrowing() fxp.Int {
	return e.strengthFor(LiftingStrengthID, stlimit.LiftingOnly, false)
}

// sizeModifier returns the adjusted size modifier: as the profile has it, but with the bonuses totalled afresh while the
// prerequisites of an item carrying a grant are judged, which leaves out those from what its grants put on the sheet
// (see JudgingPrereqsOf), and in a computation at base, which leaves out those from what alters current values alone
// (see atBaseWhile).
func (e *Entity) sizeModifier() int {
	if e.carriesGrant(e.judging) || e.atBase > 0 {
		return e.Profile.SizeModifier + e.AttributeBonusFor(SizeModifierID, stlimit.None, nil).AsInteger[int]()
	}
	return e.Profile.AdjustedSizeModifier()
}

// TelekineticStrength returns the total telekinetic strength.
func (e *Entity) TelekineticStrength() fxp.Int {
	levels, _ := e.TraitLevels("telekinesis")
	return levels.Floor()
}

// TraitLevels returns the sum of the current levels of every enabled, leveled trait whose name matches the given one,
// ignoring case, along with whether any such trait exists. A trait hidden from the prerequisites being judged, such as
// one a grant of the item whose prerequisites they are put on the sheet, is left out; see excludedWhileJudging.
func (e *Entity) TraitLevels(name string) (levels fxp.Int, found bool) {
	Traverse(func(t *Trait) bool {
		if t.IsLeveled() && strings.EqualFold(t.NameWithReplacements(), name) && !e.excludedWhileJudging(t) {
			levels += t.CurrentLevel()
			found = true
		}
		return false
	}, true, false, e.Traits...)
	return levels, found
}

// Thrust returns the thrust value for the current strength.
func (e *Entity) Thrust() dice.Dice {
	return e.ThrustFor(e.StrikingStrength().AsInteger[int]())
}

// LiftingThrust returns the lifting thrust value for the current strength.
func (e *Entity) LiftingThrust() dice.Dice {
	return e.ThrustFor(e.LiftingStrength().AsInteger[int]())
}

// IQThrust returns the IQ thrust value for the current intelligence.
func (e *Entity) IQThrust() dice.Dice {
	return e.ThrustFor(e.ResolveAttributeCurrent(IntelligenceID).AsInteger[int]())
}

// TelekineticThrust returns the telekinetic thrust value for the current telekinesis level.
func (e *Entity) TelekineticThrust() dice.Dice {
	return e.ThrustFor(e.TelekineticStrength().AsInteger[int]())
}

// ThrustFor returns the thrust value for the provided strength.
func (e *Entity) ThrustFor(st int) dice.Dice {
	return e.SheetSettings.DamageProgression.Thrust(st)
}

// Swing returns the swing value for the current strength.
func (e *Entity) Swing() dice.Dice {
	return e.SwingFor(e.StrikingStrength().AsInteger[int]())
}

// LiftingSwing returns the lifting swing value for the current strength.
func (e *Entity) LiftingSwing() dice.Dice {
	return e.SwingFor(e.LiftingStrength().AsInteger[int]())
}

// IQSwing returns the IQ swing value for the current intelligence.
func (e *Entity) IQSwing() dice.Dice {
	return e.SwingFor(e.ResolveAttributeCurrent(IntelligenceID).AsInteger[int]())
}

// TelekineticSwing returns the telekinetic swing value for the current telekinesis level.
func (e *Entity) TelekineticSwing() dice.Dice {
	return e.SwingFor(e.TelekineticStrength().AsInteger[int]())
}

// SwingFor returns the swing value for the provided strength.
func (e *Entity) SwingFor(st int) dice.Dice {
	return e.SheetSettings.DamageProgression.Swing(st)
}

// AttributeBonusFor returns the total of the amounts the items in effect add to the given attribute, which make up its
// maximum, as the prerequisites being judged see them, if any; see bonusFeatures and bonusExcluded. Multipliers and the
// bonuses of the pools' thresholds alter only its current value and are left out; see currentAdjustmentFor. For a pool
// or the size modifier, which those thresholds never alter, a per-level amount reads the level of its owner without
// the features they hold, as does everything a pool's base and thresholds read, so that a pool's threshold never feeds
// back into the pool; see untouchedByThresholdsWhile.
func (e *Entity) AttributeBonusFor(attributeID string, limitation stlimit.Option, tooltip *xbytes.InsertBuffer) fxp.Int {
	if def := e.ResolveAttributeDef(attributeID); attributeID == SizeModifierID ||
		(def != nil && (def.Type == attribute.Pool || def.Type == attribute.PoolRef)) {
		defer e.untouchedByThresholdsWhile()()
	}
	var total fxp.Int
	for _, one := range e.bonusFeatures().attributeBonuses {
		if one.ActualLimitation() == limitation && one.Attribute == attributeID && !e.bonusExcluded(one) {
			total += one.AdjustedAmount()
			one.AddToTooltip(tooltip)
		}
	}
	return total
}

// CostReductionFor returns the total cost reduction for the given ID. The reductions excludedWhileJudging leaves out,
// such as those from what the grants of the item whose prerequisites are being judged put on the sheet, are passed
// over; see JudgingPrereqsOf.
func (e *Entity) CostReductionFor(attributeID string) fxp.Int {
	var total fxp.Int
	for _, one := range e.bonusFeatures().costReductions {
		if one.Attribute == attributeID && !e.excludedWhileJudging(one.owner) {
			total += one.Percentage
		}
	}
	if total > fxp.Eighty {
		total = fxp.Eighty
	}
	return total.Max(0)
}

// JudgingPrereqsOf runs fn while the prerequisites of exclude are judged: what the grants exclude carries put on the
// sheet is left out of the bonuses, attributes and skill defaults they read, as the rows themselves are left out (see
// excludedFromPrereqs), and what those grants merged into the items on the sheet is left out of every level and point
// total read, whatever reads them (see judgingOr), so that an item never meets its own prerequisites with what it
// grants. When exclude carries a grant, the bonuses of the pools' thresholds are those of the thresholds as those
// prerequisites see the pools, and so is what the thresholds' grants give; see bonusFeatures and grantsAsJudged.
// Scripts see the sheet whole, since what they compute is kept for the rest of the pass (see resolveScript), except,
// when exclude carries a grant, the script prerequisites themselves and the scripts giving the attributes their bases
// and the pools their thresholds while the prerequisites read them, which run afresh, with the rows left out hidden
// from them too (see excludedWhileJudging), unless already stopped once for running too long as those prerequisites see
// the sheet; see ScriptPrereq.Evaluate, attributeForPrereqs and Attribute.CurrentThreshold.
func (e *Entity) JudgingPrereqsOf(exclude any, fn func()) {
	if e == nil || exclude == e.judging {
		// Judging the same item again, as its script prerequisites do inside its list, shares the defaults picked and
		// the thresholds found so far; see defaultExcept and Attribute.CurrentThreshold.
		fn()
		return
	}
	saved, savedDefaults, savedThresholds, savedPoints := e.judging, e.judgedDefaults, e.judgedThresholds, e.judgedPoints
	savedFeatures := e.judgedFeatures
	savedGrants, savedGrantsFound, savedStates := e.judgedThresholdGrants, e.judgedThresholdGrantsFound,
		e.judgedGrantStates
	e.judging, e.judgedDefaults, e.judgedThresholds, e.judgedPoints = exclude, nil, nil, nil
	e.judgedFeatures = [featureViews]*features{}
	e.judgedThresholdGrants, e.judgedThresholdGrantsFound, e.judgedGrantStates = nil, false, nil
	defer func() {
		e.judging, e.judgedDefaults, e.judgedThresholds, e.judgedPoints = saved, savedDefaults, savedThresholds,
			savedPoints
		e.judgedFeatures = savedFeatures
		e.judgedThresholdGrants, e.judgedThresholdGrantsFound, e.judgedGrantStates = savedGrants, savedGrantsFound,
			savedStates
	}()
	fn()
}

// judgingOr returns exclude, or, when that is nil, the item whose prerequisites are being judged, if any, so that a
// level or point total read while they are judged leaves out what that item's grants merged in, wherever the reading
// starts: a per-level bonus reading its owner's level, a technique reading the skill it is based on, or a default
// reading another skill; see JudgingPrereqsOf.
func (e *Entity) judgingOr(exclude any) any {
	if exclude == nil && e != nil {
		return e.judging
	}
	return exclude
}

// bonusExcluded returns true if the bonus is left out, being carried by an item hidden from the prerequisites being
// judged, such as one a grant of the item judged put on the sheet, or, while none are, from the rest of the sheet; see
// hiddenFromPrereqs and JudgingPrereqsOf.
func (e *Entity) bonusExcluded(bonus Bonus) bool {
	return hiddenFromPrereqs(e.judging, bonus.Owner())
}

// excludedWhileJudging returns true if the node is left out, being an item hidden from the prerequisites being judged,
// such as one a grant of the item judged put on the sheet, which a script run for those prerequisites must not see
// either, or, while none are, from the rest of the sheet; see hiddenFromPrereqs and JudgingPrereqsOf. e may be nil,
// which leaves nothing out.
func (e *Entity) excludedWhileJudging(node any) bool {
	return e != nil && hiddenFromPrereqs(e.judging, node)
}

// sumBonuses returns the total adjusted amount of the bonuses in the list that match, adding each of them to the
// tooltip, which may be nil. match receives the bonus along with the nameable replacements of its owner. The bonuses
// bonusExcluded leaves out are passed over.
func sumBonuses[T Bonus](e *Entity, list []T, tooltip *xbytes.InsertBuffer, match func(bonus T, replacements map[string]string) bool) fxp.Int {
	var total fxp.Int
	for _, bonus := range list {
		if !e.bonusExcluded(bonus) && match(bonus, bonusReplacements(bonus)) {
			total += bonus.AdjustedAmount()
			bonus.AddToTooltip(tooltip)
		}
	}
	return total
}

// collectBonuses returns the bonuses in the list that match, adding each of them to the tooltip, which may be nil.
// match receives the bonus along with the nameable replacements of its owner. The bonuses bonusExcluded leaves out are
// passed over.
func collectBonuses[T Bonus](e *Entity, list []T, tooltip *xbytes.InsertBuffer, match func(bonus T, replacements map[string]string) bool) []T {
	var result []T
	for _, bonus := range list {
		if !e.bonusExcluded(bonus) && match(bonus, bonusReplacements(bonus)) {
			result = append(result, bonus)
			bonus.AddToTooltip(tooltip)
		}
	}
	return result
}

// TraitMaxLevelBonusesFor returns the "traits whose name" max-level bonuses that match the given name and tags.
func (e *Entity) TraitMaxLevelBonusesFor(name string, tags []string, tooltip *xbytes.InsertBuffer) []*TraitMaxLevelBonus {
	return collectBonuses(e, e.bonusFeatures().traitMaxLevelBonuses, tooltip,
		func(bonus *TraitMaxLevelBonus, replacements map[string]string) bool {
			return bonus.SelectionType == traitsel.TraitWithName &&
				bonus.NameCriteria.Matches(replacements, name) &&
				bonus.TagsCriteria.MatchesList(replacements, tags...)
		})
}

// EquipmentMaxUsesBonusesFor returns the "equipment whose name" max-uses bonuses that match the given name and tags.
func (e *Entity) EquipmentMaxUsesBonusesFor(name string, tags []string, tooltip *xbytes.InsertBuffer) []*EquipmentMaxUsesBonus {
	return collectBonuses(e, e.bonusFeatures().maxUsesBonuses, tooltip,
		func(bonus *EquipmentMaxUsesBonus, replacements map[string]string) bool {
			return bonus.SelectionType == equipmentsel.EquipmentWithName &&
				bonus.NameCriteria.Matches(replacements, name) &&
				bonus.TagsCriteria.MatchesList(replacements, tags...)
		})
}

// AddDRBonusesFor adds the active DR bonuses for the location to drMap, creating it if nil, and returns it.
func (e *Entity) AddDRBonusesFor(locationID string, tooltip *xbytes.InsertBuffer, drMap map[string]int) map[string]int {
	return e.addDRBonusesFor(locationID, tooltip, drMap, false)
}

// AddArmorDRBonusesFor adds the active DR bonuses for the location that come from worn armor to drMap, creating it if
// nil, and returns it.
//
// The falling rules (BX431) count all armor DR as flexible for the purpose of blunt trauma, while innate DR -- a hit
// location's own DR, or DR granted by a trait, skill or spell -- does not stop a fall that way at all, so the two have
// to be told apart. A DR bonus counts as armor when the item it came from is a piece of equipment.
func (e *Entity) AddArmorDRBonusesFor(locationID string, drMap map[string]int) map[string]int {
	return e.addDRBonusesFor(locationID, nil, drMap, true)
}

func (e *Entity) addDRBonusesFor(locationID string, tooltip *xbytes.InsertBuffer, drMap map[string]int, armorOnly bool) map[string]int {
	if drMap == nil {
		drMap = make(map[string]int)
	}
	isTopLevel := false
	for _, one := range e.SheetSettings.BodyType.Locations {
		if one.LocID == locationID {
			isTopLevel = true
			break
		}
	}
	for _, one := range e.bonusFeatures().drBonuses {
		if armorOnly {
			if _, ok := one.Owner().(*Equipment); !ok {
				continue
			}
		}
		for _, loc := range one.Locations {
			if (loc == AllID && isTopLevel) || strings.EqualFold(loc, locationID) {
				drMap[strings.ToLower(one.SpecializationWithReplacements())] += one.AdjustedAmount().AsInteger[int]()
				one.AddToTooltip(tooltip)
				break
			}
		}
	}
	return drMap
}

// SkillBonusFor returns the total bonus for the matching skill bonuses that apply; see SkillBonus.applies.
func (e *Entity) SkillBonusFor(name, specialization, optionalSpecialization string, tags []string, tooltip *xbytes.InsertBuffer) fxp.Int {
	return sumBonuses(e, e.bonusFeatures().skillBonuses, tooltip, func(bonus *SkillBonus, replacements map[string]string) bool {
		return bonus.SelectionType == skillsel.Name &&
			bonus.NameCriteria.Matches(replacements, name) &&
			bonus.SpecializationCriteria.Matches(replacements, specialization) &&
			bonus.matchesOptionalSpecialization(replacements, optionalSpecialization) &&
			bonus.TagsCriteria.MatchesList(replacements, tags...) &&
			bonus.applies()
	})
}

// SkillPointBonusFor returns the total point bonus for the matching skill point bonuses.
func (e *Entity) SkillPointBonusFor(name, specialization, optionalSpecialization string, tags []string, tooltip *xbytes.InsertBuffer) fxp.Int {
	return sumBonuses(e, e.bonusFeatures().skillPointBonuses, tooltip,
		func(bonus *SkillPointBonus, replacements map[string]string) bool {
			return bonus.NameCriteria.Matches(replacements, name) &&
				bonus.SpecializationCriteria.Matches(replacements, specialization) &&
				bonus.OptionalSpecializationCriteria.Matches(replacements, optionalSpecialization) &&
				bonus.TagsCriteria.MatchesList(replacements, tags...)
		})
}

// spellMatcher is implemented by the bonuses that select spells by name, power source, college or tag.
type spellMatcher interface {
	Bonus
	MatchesSpell(replacements map[string]string, name, powerSource string, colleges, tags []string) bool
}

// sumSpellBonuses returns the total adjusted amount of the bonuses in the list that match the given spell, adding each
// of them to the tooltip, which may be nil.
func sumSpellBonuses[T spellMatcher](e *Entity, list []T, name, powerSource string, colleges, tags []string, tooltip *xbytes.InsertBuffer) fxp.Int {
	return sumBonuses(e, list, tooltip, func(bonus T, replacements map[string]string) bool {
		return bonus.MatchesSpell(replacements, name, powerSource, colleges, tags)
	})
}

// SpellBonusFor returns the total bonus for the matching spell bonuses that apply; see SpellBonus.applies.
func (e *Entity) SpellBonusFor(name, powerSource string, colleges, tags []string, tooltip *xbytes.InsertBuffer) fxp.Int {
	return sumBonuses(e, e.bonusFeatures().spellBonuses, tooltip, func(bonus *SpellBonus, replacements map[string]string) bool {
		return bonus.MatchesSpell(replacements, name, powerSource, colleges, tags) && bonus.applies()
	})
}

// SpellPointBonusFor returns the total point bonus for the matching spell point bonuses.
func (e *Entity) SpellPointBonusFor(name, powerSource string, colleges, tags []string, tooltip *xbytes.InsertBuffer) fxp.Int {
	return sumSpellBonuses(e, e.bonusFeatures().spellPointBonuses, name, powerSource, colleges, tags, tooltip)
}

// TraitBonusFor returns the total bonus for the matching trait bonuses.
func (e *Entity) TraitBonusFor(name string, tags []string, tooltip *xbytes.InsertBuffer) fxp.Int {
	return sumBonuses(e, e.bonusFeatures().traitBonuses, tooltip, func(bonus *TraitBonus, replacements map[string]string) bool {
		return bonus.NameCriteria.Matches(replacements, name) &&
			bonus.TagsCriteria.MatchesList(replacements, tags...)
	})
}

// addWeaponWithSkillBonusesFor hands the weapon bonuses that select weapons by the skill they are used with and match
// the given skill, or spell, usage, damage type and tags to add. An empty name means the weapon uses no skill, which
// only a name criterion that would select any skill matches. The bonuses bonusExcluded leaves out are passed over.
func (e *Entity) addWeaponWithSkillBonusesFor(required requiredSkill, usage, damageType string, tags []string, add func(*WeaponBonus)) {
	// The relative skill level takes a walk of the skills to find, so it is only found once a bonus that cares about
	// it has matched on everything else.
	var rsl fxp.Int
	rslResolved := false
	for _, bonus := range e.bonusFeatures().weaponBonuses {
		if bonus.SelectionType != wsel.WithRequiredSkill || e.bonusExcluded(bonus) {
			continue
		}
		replacements := bonusReplacements(bonus)
		if !matchesRequiredSkillName(bonus.NameCriteria, replacements, required.name) ||
			!bonus.SpecializationCriteria.Matches(replacements, required.specialization) ||
			!bonus.UsageCriteria.Matches(replacements, usage) ||
			!bonus.DamageTypeCriteria.MatchesList(replacements, damageType) ||
			!bonus.TagsCriteria.MatchesList(replacements, tags...) {
			continue
		}
		if bonus.RelativeLevelCriteria.Compare != criteria.AnyNumber {
			if !rslResolved {
				rsl = required.relativeLevel(e)
				rslResolved = true
			}
			if !bonus.RelativeLevelCriteria.Matches(rsl) {
				continue
			}
		}
		add(bonus)
	}
}

// hasWeaponBonusesBySkill reports whether any of the entity's weapon bonuses selects weapons by the skill they are
// used with, which is the only reason to find out what skill that is.
func (e *Entity) hasWeaponBonusesBySkill() bool {
	for _, bonus := range e.bonusFeatures().weaponBonuses {
		if bonus.SelectionType == wsel.WithRequiredSkill {
			return true
		}
	}
	return false
}

// relativeSkillLevel returns the best relative level among the skills with the given name and specialization, or
// fxp.Min when there are none. While the prerequisites of an item carrying a grant are judged, each is computed as they
// see it, since the recorded one holds what the grant gave (see JudgingPrereqsOf), at base, as it is there, since the
// recorded one holds what alters current values alone (see atBaseWhile), and while a pool's base or thresholds are
// found, as they see it, since the recorded one holds what the features those thresholds hold add (see
// thresholdFeaturesLeftOut).
func (e *Entity) relativeSkillLevel(name, specialization string) fxp.Int {
	rsl := fxp.Min
	afresh := e.carriesGrant(e.judging) || e.atBase > 0 || e.thresholdFeaturesLeftOut()
	for _, sk := range e.SkillNamed(name, specialization, true, nil) {
		level := sk.LevelData.RelativeLevel
		if afresh {
			level = sk.CalculateLevel(nil).RelativeLevel
		}
		if rsl < level {
			rsl = level
		}
	}
	return rsl
}

// addNamedWeaponBonusesFor hands the weapon bonuses that select weapons by name and match the given weapon, usage,
// damage type and tags to add. The bonuses bonusExcluded leaves out are passed over.
func (e *Entity) addNamedWeaponBonusesFor(w *Weapon, usageQualifier, damageType string, tagsQualifier []string, add func(*WeaponBonus)) {
	for _, bonus := range e.bonusFeatures().weaponBonuses {
		if bonus.SelectionType == wsel.WithName && !e.bonusExcluded(bonus) {
			replacements := bonusReplacements(bonus)
			if w.matchesName(bonus.NameCriteria, &bonus.WeaponOwnerCriteria, replacements) &&
				bonus.SpecializationCriteria.Matches(replacements, usageQualifier) &&
				bonus.DamageTypeCriteria.MatchesList(replacements, damageType) &&
				bonus.TagsCriteria.MatchesList(replacements, tagsQualifier...) {
				add(bonus)
			}
		}
	}
}

// NamedWeaponSkillBonusesFor returns the skill bonuses that select weapons by name and match the given weapon, usage,
// damage type and tags.
func (e *Entity) NamedWeaponSkillBonusesFor(w *Weapon, usage, damageType string, tags []string, tooltip *xbytes.InsertBuffer) []*SkillBonus {
	return collectBonuses(e, e.bonusFeatures().skillBonuses, tooltip, func(bonus *SkillBonus, replacements map[string]string) bool {
		return bonus.SelectionType == skillsel.WeaponsWithName &&
			w.matchesName(bonus.NameCriteria, &bonus.WeaponOwnerCriteria, replacements) &&
			bonus.SpecializationCriteria.Matches(replacements, usage) &&
			bonus.DamageTypeCriteria.MatchesList(replacements, damageType) &&
			bonus.TagsCriteria.MatchesList(replacements, tags...)
	})
}

// Move returns the current Move value for the given Encumbrance: the current value of the sheet's move attribute,
// whose base reads Basic Move's current value as "$basic_move" (see Attribute.Current), with what the current
// thresholds and multipliers do to Move applied when that is a pool, which takes none of them itself, or, without one,
// the current Basic Move (never below 0) plus MoveBonus with those applied (see currentAdjustment), then reduced for
// the encumbrance, which leaves at least 1 while the move is above 0. In a computation at base, the bonus is the one it
// sees, and while a pool's base or thresholds are found, the one they see; see atBaseWhile and
// thresholdFeaturesLeftOut.
func (e *Entity) Move(enc encumbrance.Level) int {
	var initialMove fxp.Int
	if attr := e.ResolveAttribute(MoveID); attr != nil {
		initialMove = e.ResolveAttributeCurrent(MoveID)
		if def := attr.AttributeDef(); def != nil && (def.Type == attribute.Pool || def.Type == attribute.PoolRef) {
			initialMove = e.sheetAdjustment(MoveID, stlimit.None).apply(initialMove, true)
		}
	} else {
		bonus := e.MoveBonus
		if e.atBase > 0 || e.thresholdFeaturesLeftOut() {
			bonus = e.AttributeBonusFor(MoveID, stlimit.None, nil).Floor()
		}
		initialMove = e.sheetAdjustment(MoveID, stlimit.None).apply((e.ResolveAttributeCurrent(BasicMoveID).Max(0) +
			bonus).Max(0), true)
	}
	move := initialMove.Mul(fxp.Ten + fxp.Two.Mul(enc.Penalty())).Div(fxp.Ten).Floor()
	if move < fxp.One {
		if initialMove > 0 {
			return 1
		}
		return 0
	}
	return move.AsInteger[int]()
}

// BestSkillNamed returns the best skill that matches.
func (e *Entity) BestSkillNamed(name, specialization string, requirePoints bool, excludes map[string]bool) *Skill {
	var best *Skill
	level := fxp.Min
	for _, sk := range e.SkillNamed(name, specialization, requirePoints, excludes) {
		skillLevel := sk.CalculateLevel(excludes).Level
		if best == nil || level < skillLevel {
			best = sk
			level = skillLevel
		}
	}
	return best
}

// SkillNamed returns the skills whose name matches, ignoring case, and whose specialization or optional specialization
// does too when one is given. The name is tested first, since it rules out nearly every skill and is the cheapest
// test; the others, which cost a walk of the skill's features or build its full name, only run for the few that pass.
// The skill an editor previews the level of is found as edited, the rows applying the edits takes off the sheet are
// not found, and those it puts there are, after the others; see matchLevelCapsAs.
func (e *Entity) SkillNamed(name, specialization string, requirePoints bool, excludes map[string]bool) []*Skill {
	var list []*Skill
	onSheet, edited := e.skillEdit()
	visit := func(sk *Skill) bool {
		if sk == onSheet {
			sk = edited
		} else if e.takenOffByEdit(sk) {
			return false
		}
		if !strings.EqualFold(sk.NameWithReplacements(), name) || grantedFor(e.judging, sk) {
			return false
		}
		if specialization != "" && !strings.EqualFold(sk.SpecializationWithReplacements(), specialization) &&
			!strings.EqualFold(sk.OptionalSpecializationWithReplacements(), specialization) {
			return false
		}
		if requirePoints && !sk.IsTechnique() && sk.AdjustedPoints(nil) <= 0 {
			return false
		}
		if len(excludes) != 0 && excludes[sk.String()] {
			return false
		}
		list = append(list, sk)
		return false
	}
	Traverse(visit, true, true, e.Skills...)
	if len(e.levelCapEdit.plantedSkills) != 0 {
		Traverse(visit, true, true, e.levelCapEdit.plantedSkills...)
	}
	return list
}

// skillSpecializationMatches reports whether a specialization criteria matches a skill that has the given required and
// optional specializations. A skill with a required specialization may be matched by either it or its optional
// specialization. A skill with no required specialization is matched by its optional specialization (which is the empty
// string for a fully unspecialized skill) - this keeps an unspecialized skill distinct from a sibling that carries an
// optional specialization, so e.g. an "is empty" criteria matches only the truly unspecialized skill.
func skillSpecializationMatches(specializationCriteria criteria.Text, replacements map[string]string, requiredSpecialization, optionalSpecialization string) bool {
	return skillSpecializationMatcherMatches(specializationCriteria.Matcher(replacements), requiredSpecialization,
		optionalSpecialization)
}

// skillSpecializationMatcherMatches is skillSpecializationMatches for a criteria whose replacements have already been
// applied, which spares applying them again for every skill in a walk.
func skillSpecializationMatcherMatches(specialization criteria.TextMatcher, requiredSpecialization, optionalSpecialization string) bool {
	if requiredSpecialization != "" {
		return specialization.Matches(requiredSpecialization) ||
			(optionalSpecialization != "" && specialization.Matches(optionalSpecialization))
	}
	return specialization.Matches(optionalSpecialization)
}

// SkillMatching returns a list of skills whose name and specialization match the given criteria. The tests run in
// the order SkillNamed runs them, and for the same reason. Both leave out the skills the grants of the item whose
// prerequisites are being judged put on the sheet (see JudgingPrereqsOf), and both find the skill an editor previews
// the level of as edited, without the rows applying the edits takes off the sheet and with those it puts there.
func (e *Entity) SkillMatching(nameCriteria, specializationCriteria criteria.Text, replacements map[string]string, requirePoints bool, excludes map[string]bool) []*Skill {
	var list []*Skill
	name := nameCriteria.Matcher(replacements)
	specialization := specializationCriteria.Matcher(replacements)
	onSheet, edited := e.skillEdit()
	visit := func(sk *Skill) bool {
		if sk == onSheet {
			sk = edited
		} else if e.takenOffByEdit(sk) {
			return false
		}
		if !name.Matches(sk.NameWithReplacements()) || grantedFor(e.judging, sk) {
			return false
		}
		if !skillSpecializationMatcherMatches(specialization, sk.SpecializationWithReplacements(),
			sk.OptionalSpecializationWithReplacements()) {
			return false
		}
		if requirePoints && !sk.IsTechnique() && sk.AdjustedPoints(nil) <= 0 {
			return false
		}
		if len(excludes) != 0 && excludes[sk.String()] {
			return false
		}
		list = append(list, sk)
		return false
	}
	Traverse(visit, true, true, e.Skills...)
	if len(e.levelCapEdit.plantedSkills) != 0 {
		Traverse(visit, true, true, e.levelCapEdit.plantedSkills...)
	}
	return list
}

// spellsMatching returns the spells whose name and power source match the given criteria, found as SkillMatching
// finds the skills: leaving out the spells the grants of the item whose prerequisites are being judged put on the
// sheet, finding the spell an editor previews the level of as edited, without the rows applying the edits takes off
// the sheet and with those it puts there, passing over those the excludes hold (see Spell.excludeKey) and, when points
// are required, those without them other than a Ritual Magic spell, as SkillMatching does a technique.
func (e *Entity) spellsMatching(nameCriteria, powerSourceCriteria criteria.Text, replacements map[string]string, requirePoints bool, excludes map[string]bool) []*Spell {
	var list []*Spell
	name := nameCriteria.Matcher(replacements)
	powerSource := powerSourceCriteria.Matcher(replacements)
	onSheet, edited := e.spellEdit()
	visit := func(sp *Spell) bool {
		if sp == onSheet {
			sp = edited
		} else if e.takenOffByEdit(sp) {
			return false
		}
		if !name.Matches(sp.NameWithReplacements()) || grantedFor(e.judging, sp) {
			return false
		}
		if !powerSource.Matches(sp.PowerSourceWithReplacements()) {
			return false
		}
		if requirePoints && !sp.IsRitualMagic() && sp.AdjustedPoints(nil) <= 0 {
			return false
		}
		if len(excludes) != 0 && excludes[sp.excludeKey()] {
			return false
		}
		list = append(list, sp)
		return false
	}
	Traverse(visit, true, true, e.Spells...)
	if len(e.levelCapEdit.plantedSpells) != 0 {
		Traverse(visit, true, true, e.levelCapEdit.plantedSpells...)
	}
	return list
}

// Dodge returns the current Dodge value for the given Encumbrance: the current value of the sheet's dodge attribute,
// whose base reads Basic Speed's current value as "$basic_speed" (see Attribute.Current), with what the current
// thresholds and multipliers do to Dodge applied when that is a pool, which takes none of them itself, or, without one,
// the current Basic Speed (never below 0) plus 3 and DodgeBonus, dropping any fraction, with those applied (see
// currentAdjustment), then less the encumbrance penalty, but never below 1. While the prerequisites of an item carrying
// a grant are judged, it is the Dodge they see, without the bonuses from what the grant put on the sheet and with the
// thresholds as they see them (see JudgingPrereqsOf), in a computation at base, the Dodge it sees (see atBaseWhile),
// and while a pool's base or thresholds are found, the Dodge they see (see thresholdFeaturesLeftOut).
func (e *Entity) Dodge(enc encumbrance.Level) int {
	current, bonus := e.ResolveAttributeCurrent, e.DodgeBonus
	if e.carriesGrant(e.judging) {
		current, bonus = e.resolveAttributeCurrentForPrereqs, e.AttributeBonusFor(DodgeID, stlimit.None, nil).Floor()
	} else if e.atBase > 0 || e.thresholdFeaturesLeftOut() {
		bonus = e.AttributeBonusFor(DodgeID, stlimit.None, nil).Floor()
	}
	var dodge fxp.Int
	if attr := e.ResolveAttribute(DodgeID); attr != nil {
		// The dodge attribute carries the bonuses to Dodge itself.
		dodge = current(DodgeID)
		if def := attr.AttributeDef(); def != nil && (def.Type == attribute.Pool || def.Type == attribute.PoolRef) {
			dodge = e.adjustmentFor(DodgeID, stlimit.None).apply(dodge, true)
		}
	} else {
		dodge = e.adjustmentFor(DodgeID, stlimit.None).apply((current(BasicSpeedID).Max(0) + fxp.Three + bonus).Floor(),
			true)
	}
	return (dodge + enc.Penalty()).Max(fxp.One).AsInteger[int]()
}

// EncumbranceLevel returns the current Encumbrance level. While the prerequisites of an item carrying a grant are
// judged, it is the level they see, from the Basic Lift they see (see BasicLift), at base, the level from the Basic
// Lift there (see atBaseWhile), and while a pool's base or thresholds are found, the level from the Basic Lift they
// see (see thresholdFeaturesLeftOut), none of which is taken from the cache or kept in it.
func (e *Entity) EncumbranceLevel(forSkills bool) encumbrance.Level {
	if e.carriesGrant(e.judging) || e.atBase > 0 || e.thresholdFeaturesLeftOut() {
		return e.encumbranceLevelCarrying(e.WeightCarried(forSkills))
	}
	if forSkills {
		if e.encumbranceLevelForSkillsCache != encumbrance.LastLevel+1 {
			return e.encumbranceLevelForSkillsCache
		}
	} else if e.encumbranceLevelCache != encumbrance.LastLevel+1 {
		return e.encumbranceLevelCache
	}
	level := e.encumbranceLevelCarrying(e.WeightCarried(forSkills))
	if forSkills {
		e.encumbranceLevelForSkillsCache = level
	} else {
		e.encumbranceLevelCache = level
	}
	return level
}

// encumbranceLevelCarrying returns the Encumbrance level of carrying the given weight.
func (e *Entity) encumbranceLevelCarrying(carried fxp.Weight) encumbrance.Level {
	basicLift := e.BasicLift()
	for _, one := range encumbrance.Levels {
		if carried <= maximumCarry(basicLift, one) {
			return one
		}
	}
	return encumbrance.ExtraHeavy
}

// WeightUnit returns the weight unit that should be used for display.
func (e *Entity) WeightUnit() fxp.WeightUnit {
	return e.SheetSettings.DefaultWeightUnits
}

// WeightCarried returns the carried weight. It is cached until the caches are discarded, since finding it resolves the
// weight of every carried item and the encumbrance block asks for it whenever it is synced, but like the encumbrance
// level derived from it, it is neither taken from the cache nor kept in it while the prerequisites of an item carrying
// a grant are judged, as a weight script run for a script prerequisite then sees the sheet as those prerequisites do
// (see resolveScript), nor at base, as a weight script then sees the sheet there (see atBaseWhile), nor while a pool's
// base or thresholds are found, as a weight script then sees the sheet as they do (see thresholdFeaturesLeftOut).
func (e *Entity) WeightCarried(forSkills bool) fxp.Weight {
	i := 0
	if forSkills {
		i = 1
	}
	afresh := e.carriesGrant(e.judging) || e.atBase > 0 || e.thresholdFeaturesLeftOut()
	if !afresh && e.weightCarriedCached[i] {
		return e.weightCarriedCache[i]
	}
	var total fxp.Weight
	for _, one := range e.CarriedEquipment {
		if one.Enabled() {
			total += one.ExtendedWeight(forSkills, e.SheetSettings.DefaultWeightUnits)
		}
	}
	if !afresh {
		e.weightCarriedCache[i] = total
		e.weightCarriedCached[i] = true
	}
	return total
}

// MaximumCarry returns the maximum amount the Entity can carry for the specified encumbrance level.
func (e *Entity) MaximumCarry(enc encumbrance.Level) fxp.Weight {
	return maximumCarry(e.BasicLift(), enc)
}

// maximumCarry returns the maximum amount a character with the given Basic Lift can carry for the specified encumbrance
// level.
func maximumCarry(basicLift fxp.Weight, enc encumbrance.Level) fxp.Weight {
	return fxp.Weight(fxp.Int(basicLift).Mul(enc.WeightMultiplier()))
}

// OneHandedLift returns the one-handed lift value.
func (e *Entity) OneHandedLift() fxp.Weight {
	return fxp.Weight(fxp.Int(e.BasicLift()).Mul(fxp.Two))
}

// TwoHandedLift returns the two-handed lift value.
func (e *Entity) TwoHandedLift() fxp.Weight {
	return fxp.Weight(fxp.Int(e.BasicLift()).Mul(fxp.Eight))
}

// ShoveAndKnockOver returns the shove & knock over value.
func (e *Entity) ShoveAndKnockOver() fxp.Weight {
	return fxp.Weight(fxp.Int(e.BasicLift()).Mul(fxp.Twelve))
}

// RunningShoveAndKnockOver returns the running shove & knock over value.
func (e *Entity) RunningShoveAndKnockOver() fxp.Weight {
	return fxp.Weight(fxp.Int(e.BasicLift()).Mul(fxp.TwentyFour))
}

// CarryOnBack returns the carry on back value.
func (e *Entity) CarryOnBack() fxp.Weight {
	return fxp.Weight(fxp.Int(e.BasicLift()).Mul(fxp.Fifteen))
}

// ShiftSlightly returns the shift slightly value.
func (e *Entity) ShiftSlightly() fxp.Weight {
	return fxp.Weight(fxp.Int(e.BasicLift()).Mul(fxp.Fifty))
}

// BasicLift returns the entity's Basic Lift. While the prerequisites of an item carrying a grant are judged, it is the
// Basic Lift they see, from the lifting ST without the bonuses from what the grant put on the sheet (see
// JudgingPrereqsOf), at base, the one from the lifting ST there (see atBaseWhile), and while a pool's base or
// thresholds are found, the one from the lifting ST they see (see thresholdFeaturesLeftOut), none of which is
// taken from the cache or kept in it.
func (e *Entity) BasicLift() fxp.Weight {
	if e.carriesGrant(e.judging) || e.atBase > 0 || e.thresholdFeaturesLeftOut() {
		return e.BasicLiftForST(e.LiftingStrength())
	}
	if e.basicLiftCache != -1 {
		return e.basicLiftCache
	}
	e.basicLiftCache = e.BasicLiftForST(e.LiftingStrength())
	return e.basicLiftCache
}

// BasicLiftForST returns the entity's Basic Lift as if their lifting ST was the given value, under the sheet's damage
// progression. It applies no multiplier, since LiftingStrength already carries those limited to lifting.
func (e *Entity) BasicLiftForST(st fxp.Int) fxp.Weight {
	return BasicLiftForST(st, e.SheetSettings.DamageProgression)
}

// BasicLiftForST returns the Basic Lift for the given ST under the given damage progression (BX17).
func BasicLiftForST(st fxp.Int, damageProgression progression.Option) fxp.Weight {
	st = st.Floor()
	if st < fxp.One {
		return 0
	}
	var v fxp.Int
	if damageProgression == progression.KnowingYourOwnStrength {
		var diff fxp.Int
		if st > fxp.Nineteen {
			diff = st.Div(fxp.Ten).Floor() - fxp.One
			st -= diff.Mul(fxp.Ten)
		}
		v = fxp.FromFloat(math.Pow(10, st.AsFloat[float64]()/10)).Mul(fxp.Two)
		if st <= fxp.Six {
			v = v.Mul(fxp.Ten).Round().Div(fxp.Ten)
		} else {
			v = v.Round()
		}
		v = v.Mul(fxp.FromFloat(math.Pow(10, diff.AsFloat[float64]())))
	} else {
		v = st.Mul(st).Div(fxp.Five)
	}
	if v >= fxp.Ten {
		v = v.Round()
	}
	return fxp.Weight(v.Mul(fxp.Ten).Floor().Div(fxp.Ten))
}

func (e *Entity) isSkillLevelResolutionExcluded(name, specialization, optionalSpecialization string) bool {
	if e.skillResolverExclusions[e.skillLevelResolutionKey(name, specialization, optionalSpecialization)] {
		args := []any{"name", name}
		if specialization != "" {
			args = append(args, "specialization", specialization)
		}
		if optionalSpecialization != "" {
			args = append(args, "optionalSpecialization", optionalSpecialization)
		}
		slog.Error("attempt to resolve skill level via itself", args...)
		return true
	}
	return false
}

func (e *Entity) registerSkillLevelResolutionExclusion(name, specialization, optionalSpecialization string) {
	e.skillResolverExclusions[e.skillLevelResolutionKey(name, specialization, optionalSpecialization)] = true
}

func (e *Entity) unregisterSkillLevelResolutionExclusion(name, specialization, optionalSpecialization string) {
	delete(e.skillResolverExclusions, e.skillLevelResolutionKey(name, specialization, optionalSpecialization))
}

func (e *Entity) skillLevelResolutionKey(name, specialization, optionalSpecialization string) string {
	return name + "\u0000" + specialization + "\u0000" + optionalSpecialization
}

// ResolveVariable resolves a variable to a value: an attribute's ID to its maximum and its ID followed by ".current" to
// its current value (see Attribute.Current).
func (e *Entity) ResolveVariable(variableName string) string {
	if e.variableResolverExclusions[variableName] {
		slog.Error("attempt to resolve variable via itself", "name", variableName)
		return ""
	}
	// An attribute read as the prerequisites being judged see it is neither taken from the cache nor kept in it, since
	// it leaves out what the attribute has at any other time (see attributeForPrereqs and ScriptPrereq.Evaluate), nor
	// is one read at base, which leaves out what alters its current value alone (see atBaseWhile), nor one read while
	// a pool's base or thresholds are found without the features those thresholds hold (see thresholdFeaturesLeftOut).
	forPrereqs := e.scriptsForPrereqs > 0
	cacheable := !forPrereqs && e.atBase == 0 && !e.thresholdFeaturesLeftOut()
	if v, ok := e.variableCache[variableName]; ok && cacheable {
		return v
	}
	e.variableResolverExclusions[variableName] = true
	defer func() { delete(e.variableResolverExclusions, variableName) }()
	parts := strings.SplitN(variableName, ".", 2)
	attr := e.Attributes.Set[parts[0]]
	if attr == nil {
		slog.Error("no such variable", "name", variableName)
		return ""
	}
	def := attr.AttributeDef()
	if def == nil {
		slog.Error("no such variable definition", "name", variableName)
		return ""
	}
	current := len(parts) > 1 && parts[1] == "current"
	if forPrereqs {
		return e.attributeForPrereqs(attr, current).String()
	}
	var result string
	if current {
		result = attr.Current().String()
	} else {
		result = attr.Maximum().String()
	}
	if cacheable {
		e.variableCache[variableName] = result
	}
	return result
}

// scriptReadsCurrents reports whether the script running reads each attribute other than a pool as "$id" for its
// current value rather than its maximum, which only the script giving the base of an attribute standing in for Striking
// ST, Lifting ST, Throwing ST, Dodge or Move does, while that base is evaluated for the attribute's current value; see
// Attribute.maximumReadingCurrents.
func (e *Entity) scriptReadsCurrents() bool {
	return e.currentsDepth != 0 && e.currentsDepth == e.scriptResolvingDepth
}

// ResolveAttributeDef resolves the given attribute ID to its AttributeDef, or nil.
func (e *Entity) ResolveAttributeDef(attrID string) *AttributeDef {
	if e != nil {
		if a, ok := e.Attributes.Set[attrID]; ok {
			return a.AttributeDef()
		}
	}
	return nil
}

// ResolveAttributeName resolves the given attribute ID to its name, or to its full name or ID when it has none (see
// AttributeDef.ResolveName), or <unknown>.
func (e *Entity) ResolveAttributeName(attrID string) string {
	if def := e.ResolveAttributeDef(attrID); def != nil {
		return def.ResolveName()
	}
	return i18n.Text("<unknown>")
}

// ResolveAttribute resolves the given attribute ID to its Attribute, or nil.
func (e *Entity) ResolveAttribute(attrID string) *Attribute {
	if e != nil {
		if a, ok := e.Attributes.Set[attrID]; ok {
			return a
		}
	}
	return nil
}

// ResolveAttributeCurrent resolves the given attribute ID to its current value, or fxp.Min.
func (e *Entity) ResolveAttributeCurrent(attrID string) fxp.Int {
	if e != nil {
		return e.Attributes.Current(attrID)
	}
	return fxp.Min
}

// resolveAttributeCurrentForPrereqs is ResolveAttributeCurrent as the prerequisites being judged see the attribute:
// with the bonuses from what the grants of the item judged put on the sheet left out (see JudgingPrereqsOf), where its
// own bonus holds them until the next pass, and with the pools' thresholds as those prerequisites see them. The skill
// and spell levels read it as well, so that a level computed while prerequisites are judged leaves those bonuses out
// too, and it is ResolveAttributeCurrent at any other time.
func (e *Entity) resolveAttributeCurrentForPrereqs(attrID string) fxp.Int {
	if e == nil || !e.carriesGrant(e.judging) {
		return e.ResolveAttributeCurrent(attrID)
	}
	attr, ok := e.Attributes.Set[attrID]
	if !ok {
		return e.ResolveAttributeCurrent(attrID)
	}
	return e.attributeForPrereqs(attr, true)
}

// resolveAttributeMaximumForPrereqs is resolveAttributeCurrentForPrereqs for the attribute's maximum, its base, rather
// than its current value: the value the given ID resolves to (see Attributes.Maximum), or, while the prerequisites of
// an item carrying a grant are judged, the attribute's maximum as they see it (see attributeForPrereqs).
func (e *Entity) resolveAttributeMaximumForPrereqs(attrID string) fxp.Int {
	if e == nil {
		return fxp.Min
	}
	attr, ok := e.Attributes.Set[attrID]
	if !ok || !e.carriesGrant(e.judging) {
		return e.Attributes.Maximum(attrID)
	}
	return e.attributeForPrereqs(attr, false)
}

// attributeForPrereqs returns the attribute's current value, or its maximum, as the prerequisites being judged see it:
// with the bonuses from what the grants of the item judged put on the sheet left out, of it and of every attribute its
// base is derived from, which the script giving its base reads this way through ResolveVariable while this runs, and
// with the pools' thresholds as those prerequisites see them (see currentAdjustmentFor). The script sees the item
// judged and its result is not kept, since it is computed with those bonuses left out, unless the script was stopped
// before it could answer, which is kept apart from the result the rest of the sheet gets from it; see resolveScript.
func (e *Entity) attributeForPrereqs(attr *Attribute, current bool) fxp.Int {
	return e.readAttributeForPrereqs(attr, func(bonus fxp.Int) fxp.Int {
		if current {
			return attr.currentWith(bonus, true, true)
		}
		return attr.maximumWithBonus(bonus)
	})
}

// readAttributeForPrereqs returns what read finds in the attribute, given the attribute's bonus, as the prerequisites
// being judged see them both; see attributeForPrereqs.
func (e *Entity) readAttributeForPrereqs(attr *Attribute, read func(bonus fxp.Int) fxp.Int) fxp.Int {
	e.scriptsForPrereqs++
	defer func() { e.scriptsForPrereqs-- }()
	bonus := e.AttributeBonusFor(attr.AttrID, stlimit.None, nil)
	if def := attr.AttributeDef(); def != nil && !def.AllowsDecimal() {
		bonus = bonus.Floor()
	}
	return read(bonus)
}

// Ancestry returns the current Ancestry.
func (e *Entity) Ancestry() *Ancestry {
	var anc *Ancestry
	Traverse(func(t *Trait) bool {
		if t.Container() && t.ContainerType == container.Ancestry && t.Enabled() {
			if anc = LookupAncestry(t.Ancestry, GlobalSettings().Libraries); anc != nil {
				return true
			}
		}
		return false
	}, true, false, e.Traits...)
	if anc == nil {
		if anc = LookupAncestry(DefaultAncestry, GlobalSettings().Libraries); anc == nil {
			// The default ancestry couldn't be loaded (e.g. a library file with the same name contains invalid data),
			// so fall back to an empty ancestry rather than crash, which still gives randomization sane defaults.
			errs.Log(errs.New("unable to load default ancestry (Human); using built-in defaults"))
			anc = &Ancestry{Name: DefaultAncestry}
		}
	}
	return anc
}

// WeaponOwner implements WeaponListProvider. It returns nil, since an entity's weapons come from its components and
// can't be created directly.
func (e *Entity) WeaponOwner() WeaponOwner {
	return nil
}

// Weapons implements WeaponListProvider. Building a list resolves every weapon on it, and the tables ask for their
// lists often, so each list is kept until the caches are discarded (see DiscardCaches). The caller always gets a slice
// of its own.
func (e *Entity) Weapons(melee, includeUnequipped, excludeHidden bool) []*Weapon {
	// Nothing is kept or served from what was kept while the caches can't be used; see weaponCachesUsable.
	if !e.weaponCachesUsable() {
		return e.collectWeapons(melee, includeUnequipped, excludeHidden)
	}
	index := weaponListIndex(melee, includeUnequipped, excludeHidden)
	if e.weaponListsCached&(1<<index) != 0 {
		return slices.Clone(e.weaponLists[index])
	}
	// A list built while a resolution comes back around (see resolveSlot), or from a script stopped short, isn't kept
	// either, since which weapons it tells apart depends on how far each resolution got. A circle through a memoized
	// field shows as the former only to a list asked for from inside the resolution, since resolveSlot clears the flag
	// when the outermost one finishes; a top-level build is then kept, and rightly so, since the script cache holds the
	// values it used, so building it again would give the same list. A circle through text that isn't memoized, such
	// as usage notes, shows only as the latter.
	var list []*Weapon
	if anyScriptAbandonedDuring(e, func() { list = e.collectWeapons(melee, includeUnequipped, excludeHidden) }) ||
		e.circularWeaponResolution {
		return list
	}
	e.weaponLists[index] = list
	e.weaponListsCached |= 1 << index
	return slices.Clone(list)
}

// weaponListIndex returns the index into Entity.weaponLists of the list Weapons builds for the given arguments.
func weaponListIndex(melee, includeUnequipped, excludeHidden bool) uint8 {
	var index uint8
	if melee {
		index |= 1
	}
	if includeUnequipped {
		index |= 2
	}
	if excludeHidden {
		index |= 4
	}
	return index
}

// collectWeapons is Weapons without the cache. The weapons of a trait or piece of equipment include those of its
// enabled modifiers, so an enabled trait container takes part for the sake of its modifiers, as it does for its
// features. As it goes, it marks the weapons of equipment that isn't equipped or carried as such, which their names
// report.
func (e *Entity) collectWeapons(melee, includeUnequipped, excludeHidden bool) []*Weapon {
	m := make(map[uint64]*Weapon)
	Traverse(func(t *Trait) bool {
		for _, w := range t.weaponsInPlay() {
			if w.IsMelee() == melee && (!excludeHidden || !w.Hide) {
				m[w.HashDisplayedState()] = w
			}
		}
		return false
	}, true, false, e.Traits...)
	Traverse(func(eqp *Equipment) bool {
		if hasQuantityThroughAncestors(eqp) && (includeUnequipped || eqp.ReallyEquipped()) {
			for _, w := range eqp.weaponsInPlay() {
				if w.IsMelee() == melee && (!excludeHidden || !w.Hide) {
					w.NotEquipped = !eqp.ReallyEquipped()
					w.NotCarried = false
					m[w.HashDisplayedState()] = w
				}
			}
		}
		return false
	}, true, false, e.CarriedEquipment...)
	if includeUnequipped {
		Traverse(func(eqp *Equipment) bool {
			if hasQuantityThroughAncestors(eqp) {
				for _, w := range eqp.weaponsInPlay() {
					if w.IsMelee() == melee && (!excludeHidden || !w.Hide) {
						w.NotEquipped = true
						w.NotCarried = true
						m[w.HashDisplayedState()] = w
					}
				}
			}
			return false
		}, true, false, e.OtherEquipment...)
	}
	Traverse(func(s *Skill) bool {
		for _, w := range s.Weapons {
			if w.IsMelee() == melee && (!excludeHidden || !w.Hide) {
				m[w.HashDisplayedState()] = w
			}
		}
		return false
	}, true, true, e.Skills...)
	Traverse(func(s *Spell) bool {
		for _, w := range s.Weapons {
			if w.IsMelee() == melee && (!excludeHidden || !w.Hide) {
				m[w.HashDisplayedState()] = w
			}
		}
		return false
	}, true, true, e.Spells...)
	list := make([]*Weapon, 0, len(m))
	for _, v := range m {
		list = append(list, v)
	}
	slices.SortFunc(list, func(a, b *Weapon) int { return a.Compare(b) })
	return list
}

// SetWeapons implements WeaponListProvider.
func (e *Entity) SetWeapons(_ bool, _ []*Weapon) {
	// Not permitted
}

// gatherConditionalModifiers walks the entity's active features and those of the pools' current thresholds, collecting
// conditional modifiers (or reactions) into the root rows of the table that shows them. namespace is that table's block
// key. collectFromList extracts the relevant bonuses from a feature list into the collector, and perTrait, if non-nil,
// contributes any additional modifiers for each enabled trait (used for self-control reaction penalties). keep, if
// non-nil, selects the modifiers to retain; it is applied before they are filed under their groups, so that a group
// emptied by it is dropped too. Reactions and ConditionalModifiers share this so their selection of nodes and merge
// ordering stay identical.
func (e *Entity) gatherConditionalModifiers(
	namespace string,
	collectFromList func(source string, features Features, c *condModCollector),
	perTrait func(source string, t *Trait, c *condModCollector),
	keep func(*ConditionalModifier) bool,
) []*ConditionalModifier {
	collector := newCondModCollector(e.ID, namespace)
	e.forEachActiveFeatureList(func(owner, _ fmt.Stringer, _ LeveledOwner, list Features) {
		collectFromList(conditionalModifierSource(owner), list, collector)
	})
	e.forEachThresholdFeatureList(func(t *PoolThreshold, def *AttributeDef, list Features) {
		collectFromList(i18n.Text("from %s (%s)", t.State, def), list, collector)
	})
	if perTrait != nil {
		Traverse(func(t *Trait) bool {
			perTrait(conditionalModifierSource(t), t, collector)
			return false
		}, true, false, e.Traits...)
	}
	return collector.rows(keep)
}

// conditionalModifierSource returns the text that names the owner of a conditional modifier or reaction in the list
// of sources that contributed to it.
func conditionalModifierSource(owner fmt.Stringer) string {
	switch actual := owner.(type) {
	case *Trait:
		return i18n.Text("from trait ") + actual.String()
	case *Skill:
		return i18n.Text("from skill ") + actual.String()
	case *Spell:
		return i18n.Text("from spell ") + actual.String()
	case *Equipment:
		return i18n.Text("from equipment ") + actual.NameWithReplacements()
	default:
		return i18n.Text("from ") + owner.String()
	}
}

// Reactions returns the current set of reactions. Those filed under a group are returned as the children of a container
// row named for the group.
func (e *Entity) Reactions() []*ConditionalModifier {
	return e.gatherConditionalModifiers(BlockReactionsKey, situationModifiersFromFeatureList[*ReactionBonus],
		func(source string, t *Trait, c *condModCollector) {
			resolvedSelfControl := t.ResolvedSelfControl(nil)
			if resolvedSelfControl != selfctrl.None && t.ResolvedSelfControlAdjustment(nil) == selfctrl.ReactionPenalty {
				// The self-control penalty is derived from the trait rather than from a bonus the user wrote, so there
				// is no group for it to be filed under.
				c.add(source, "", i18n.Text("from others when %s is triggered", t.String()),
					fxp.FromInteger(selfctrl.ReactionPenalty.Adjustment(resolvedSelfControl)))
			}
		}, nil)
}

// ConditionalModifiers returns the current set of conditional modifiers. Those filed under a group are returned as the
// children of a container row named for the group. If the sheet settings have HideZeroValueConditionalMods enabled,
// modifiers whose amounts total to zero are omitted, and a group left with no members by that is omitted along with
// them.
func (e *Entity) ConditionalModifiers() []*ConditionalModifier {
	var keep func(*ConditionalModifier) bool
	if SheetSettingsFor(e).HideZeroValueConditionalMods {
		keep = func(c *ConditionalModifier) bool { return c.Total() != 0 }
	}
	return e.gatherConditionalModifiers(BlockConditionalModifiersKey,
		situationModifiersFromFeatureList[*ConditionalModifierBonus], nil, keep)
}

// TraitList implements ListProvider.
func (e *Entity) TraitList() []*Trait {
	return e.Traits
}

// HasTraitNamed returns true if the entity has an enabled trait whose name matches the given name, ignoring case and
// surrounding whitespace. Returns false if the entity is nil or the name is empty.
func (e *Entity) HasTraitNamed(name string) bool {
	if e == nil {
		return false
	}
	name = strings.TrimSpace(name)
	if name == "" {
		return false
	}
	found := false
	// onlyEnabled=true also skips traits nested under a disabled container.
	Traverse(func(t *Trait) bool {
		if strings.EqualFold(strings.TrimSpace(t.NameWithReplacements()), name) {
			found = true
			return true
		}
		return false
	}, true, false, e.Traits...)
	return found
}

// SetTraitList implements ListProvider.
func (e *Entity) SetTraitList(list []*Trait) {
	SetDataOwnerAll(e, list)
	e.Traits = list
}

// CarriedEquipmentList implements ListProvider.
func (e *Entity) CarriedEquipmentList() []*Equipment {
	return e.CarriedEquipment
}

// SetCarriedEquipmentList implements ListProvider.
func (e *Entity) SetCarriedEquipmentList(list []*Equipment) {
	SetDataOwnerAll(e, list)
	e.CarriedEquipment = list
}

// OtherEquipmentList implements ListProvider.
func (e *Entity) OtherEquipmentList() []*Equipment {
	return e.OtherEquipment
}

// SetOtherEquipmentList implements ListProvider.
func (e *Entity) SetOtherEquipmentList(list []*Equipment) {
	SetDataOwnerAll(e, list)
	e.OtherEquipment = list
}

// SkillList implements ListProvider.
func (e *Entity) SkillList() []*Skill {
	return e.Skills
}

// SetSkillList implements ListProvider.
func (e *Entity) SetSkillList(list []*Skill) {
	SetDataOwnerAll(e, list)
	e.Skills = list
}

// SpellList implements ListProvider.
func (e *Entity) SpellList() []*Spell {
	return e.Spells
}

// SetSpellList implements ListProvider.
func (e *Entity) SetSpellList(list []*Spell) {
	SetDataOwnerAll(e, list)
	e.Spells = list
}

// NoteList implements ListProvider.
func (e *Entity) NoteList() []*Note {
	return e.Notes
}

// SetNoteList implements ListProvider.
func (e *Entity) SetNoteList(list []*Note) {
	SetDataOwnerAll(e, list)
	e.Notes = list
}

// Hash writes this object's contents into the hasher.
func (e *Entity) Hash(h hash.Hash) {
	saved := e.ModifiedOn
	e.ModifiedOn = jio.Time{}
	defer func() { e.ModifiedOn = saved }()
	HashJSON(h, e)
}

// SetPointsRecord sets a new points record list, adjusting the total points.
func (e *Entity) SetPointsRecord(record []*PointsRecord) {
	e.PointsRecord = ClonePointsRecordList(record)
	SortPointsRecordList(e.PointsRecord)
	e.TotalPoints = 0
	for _, rec := range record {
		e.TotalPoints += rec.Points
	}
}

// SyncWithLibrarySources syncs the entity with the library sources.
func (e *Entity) SyncWithLibrarySources() {
	syncWithLibrarySources(e)
}

// PageSettings implements PageInfoProvider.
func (e *Entity) PageSettings() *PageSettings {
	return e.SheetSettings.Page
}

// PageTitle implements PageInfoProvider.
func (e *Entity) PageTitle() string {
	if e.SheetSettings.UseTitleInFooter {
		return e.Profile.Title
	}
	return e.Profile.Name
}

// ModifiedOnString implements PageInfoProvider.
func (e *Entity) ModifiedOnString() string {
	return e.ModifiedOn.String()
}

// PageKeywords implements PageInfoProvider.
func (e *Entity) PageKeywords() string {
	return "GCS Character Sheet"
}
