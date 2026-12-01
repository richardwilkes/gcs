// Copyright (c) 1998-2026 by Richard A. Wilkes. All rights reserved.
//
// This Source Code Form is subject to the terms of the Mozilla Public
// License, version 2.0. If a copy of the MPL was not distributed with
// this file, You can obtain one at http://mozilla.org/MPL/2.0/.
//
// This Source Code Form is "Incompatible With Secondary Licenses", as
// defined by the Mozilla Public License, version 2.0.

package export

import (
	"bufio"
	"cmp"
	"encoding/base64"
	htmltmpl "html/template"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	texttmpl "text/template"

	"github.com/richardwilkes/gcs/v5/model/fxp"
	"github.com/richardwilkes/gcs/v5/model/gurps"
	"github.com/richardwilkes/gcs/v5/model/gurps/attack"
	"github.com/richardwilkes/gcs/v5/model/gurps/enums/encumbrance"
	"github.com/richardwilkes/gcs/v5/model/gurps/enums/frequency"
	"github.com/richardwilkes/gcs/v5/model/gurps/enums/selfctrl"
	"github.com/richardwilkes/toolbox/v2/errs"
	"github.com/richardwilkes/toolbox/v2/i18n"
	"github.com/richardwilkes/toolbox/v2/tid"
	"github.com/richardwilkes/toolbox/v2/xbytes"
	"github.com/richardwilkes/toolbox/v2/xfilepath"
)

type exportedMeleeWeapon struct {
	Description   string
	Notes         string
	Usage         string
	Level         fxp.Int
	Damage        string
	Parry         string
	ParryParts    attack.Parry
	Block         string
	BlockParts    attack.Block
	Reach         string
	ReachParts    attack.Reach
	Strength      string
	StrengthParts attack.Strength
}

type exportedRangedWeapon struct {
	Description     string
	Notes           string
	Usage           string
	Level           fxp.Int
	Accuracy        string
	AccuracyParts   attack.Accuracy
	Range           string
	RangeParts      attack.Range
	Damage          string
	RateOfFire      string
	RateOfFireParts attack.RoF
	Shots           string
	ShotsParts      attack.Shots
	Bulk            string
	BulkParts       attack.Bulk
	Recoil          string
	RecoilParts     attack.Recoil
	Strength        string
	StrengthParts   attack.Strength
}

type exportedHitLocation struct {
	RollRange string
	Where     string
	Penalty   int
	DR        string
	Notes     string
	Depth     int
}

type exportedBodyType struct {
	Name      string
	Locations []*exportedHitLocation
}

type exportedNote struct {
	ID          tid.TID
	ParentID    tid.TID
	Type        string
	Description string
	Tags        []string
	PageRef     string
	Depth       int
}

type exportedMana struct {
	Cast     string
	Maintain string
}

type exportedSpell struct {
	ID                tid.TID
	ParentID          tid.TID
	Type              string
	Points            fxp.Int
	Level             string
	RelativeLevel     string
	Difficulty        string
	Class             string
	Colleges          []string
	Mana              exportedMana
	TimeToCast        string
	Duration          string
	Resist            string
	Description       string
	ModifierNotes     string
	Notes             string
	Rituals           string
	UnsatisfiedReason string
	PageRef           string
	Tags              []string
	Depth             int
}

type exportedEquipment struct {
	ID                tid.TID
	ParentID          tid.TID
	Type              string
	Quantity          fxp.Int
	Description       string
	ModifierNotes     string
	Notes             string
	TechLevel         string
	LegalityClass     string
	UnsatisfiedReason string
	PageRef           string
	Tags              []string
	Depth             int
	Uses              int
	MaxUses           int
	Cost              fxp.Int
	ExtendedCost      fxp.Int
	Weight            string
	ExtendedWeight    string
	Equipped          bool
}

type exportedAllEquipment struct {
	Carried       []*exportedEquipment
	CarriedValue  fxp.Int
	CarriedWeight string
	Other         []*exportedEquipment
	OtherValue    fxp.Int
}

type exportedSkill struct {
	ID                tid.TID
	ParentID          tid.TID
	Type              string
	Points            fxp.Int
	Level             string
	RelativeLevel     string
	Difficulty        string
	Description       string
	ModifierNotes     string
	Notes             string
	UnsatisfiedReason string
	PageRef           string
	Tags              []string
	Depth             int
}

type exportedTrait struct {
	ID                   tid.TID
	ParentID             tid.TID
	Type                 string
	Points               fxp.Int
	Description          string
	UserDescription      string
	Level                fxp.Int
	CR                   int
	CRFull               string
	FR                   int
	FRFull               string
	ModifierNotes        string
	ModifierNotesNoCR    string
	ModifierNotesNoFR    string
	ModifierNotesNoRolls string
	Notes                string
	UnsatisfiedReason    string
	// PrereqContradiction explains why a trait whose own prerequisites are met is nonetheless caught in a contradiction
	// among the prerequisites; see gurps.Trait.PrereqStatus. At most one of it and UnsatisfiedReason is set.
	PrereqContradiction string
	PageRef             string
	Tags                []string
	Depth               int
}

type exportedSource struct {
	Source string
	Amount fxp.Int
}

type exportedConditionalModifier struct {
	ID        tid.TID
	Total     fxp.Int
	Situation string
	Group     string
	Sources   []*exportedSource
}

type exportedLift struct {
	Basic         string
	OneHanded     string
	TwoHanded     string
	Shove         string
	RunningShove  string
	CarryOnBack   string
	ShiftSlightly string
}

type exportedEncumbrance struct {
	Name      string
	Level     int
	Penalty   int
	Move      int
	Dodge     int
	MaxLoad   string
	IsCurrent bool
}

// exportedAttribute is an attribute as the templates see it. Value is the maximum, which the points buy, and Current is
// the value in play as gurps.Attribute.Current works it out: a pool's maximum less what it has lost, or for one that
// counts up, its value plus what it has gained, or another attribute's maximum as the bonuses of the pools' current
// thresholds and any multiplying attribute bonus alter it.
type exportedAttribute struct {
	ID           string
	Name         string
	FullName     string
	CombinedName string
	Value        fxp.Int
	Current      fxp.Int
	Points       fxp.Int
	order        int
}

// exportedPool is a pool as the templates see it. Increasing is set for one that counts up from Maximum, the value it
// starts from, rather than down from it.
type exportedPool struct {
	*exportedAttribute
	Maximum    fxp.Int
	Increasing bool
}

type exportedAttributes struct {
	Primary       []*exportedAttribute
	PrimaryByID   map[string]*exportedAttribute
	Secondary     []*exportedAttribute
	SecondaryByID map[string]*exportedAttribute
	Pools         []*exportedPool
	PoolsByID     map[string]*exportedPool
}

type exportedPoints struct {
	Total   fxp.Int
	Unspent fxp.Int
	gurps.PointsBreakdown
}

type exportedMargins struct {
	Top    string
	Left   string
	Bottom string
	Right  string
}

type exportedPage struct {
	Width   string
	Height  string
	Margins exportedMargins
}

type exportedEntity struct {
	Name                    string
	EmbeddedPortraitDataURL htmltmpl.URL
	Player                  string
	CreatedOn               string
	ModifiedOn              string
	Title                   string
	Organization            string
	Religion                string
	TechLevel               string
	SizeModifier            int
	Age                     string
	Birthday                string
	Eyes                    string
	Hair                    string
	Skin                    string
	Handedness              string
	Gender                  string
	Height                  string
	Weight                  string
	Thrust                  string
	Swing                   string
	Encumbrance             []*exportedEncumbrance
	Lift                    exportedLift
	Points                  exportedPoints
	Attributes              exportedAttributes
	BodyType                exportedBodyType
	Reactions               []*exportedConditionalModifier
	ConditionalModifiers    []*exportedConditionalModifier
	Traits                  []*exportedTrait
	Skills                  []*exportedSkill
	Spells                  []*exportedSpell
	Equipment               exportedAllEquipment
	Notes                   []*exportedNote
	MeleeWeapons            []*exportedMeleeWeapon
	RangedWeapons           []*exportedRangedWeapon
	GridTemplate            htmltmpl.CSS
	Page                    exportedPage
}

// Sheets exports each exportable file in fileList using the template found at templatePath, writing each result
// beside its source file.
func Sheets(templatePath string, fileList []string) error {
	var exported int
	for _, one := range fileList {
		if gurps.FileInfoFor(one).IsExportable {
			// Only one file type is exportable today. If that changes, the right loader must be chosen here.
			entity, err := gurps.NewEntityFromFile(os.DirFS(filepath.Dir(one)), filepath.Base(one))
			if err != nil {
				return err
			}
			if err = Export(entity, templatePath, xfilepath.TrimExtension(one)+filepath.Ext(templatePath)); err != nil {
				return err
			}
			exported++
		} else {
			errs.Log(errs.New("not exportable, skipping"), "file", one)
		}
	}
	if exported == 0 {
		return errs.New(i18n.Text("No exportable files were provided"))
	}
	return nil
}

// Export writes the entity to exportPath using the template found at templatePath.
func Export(entity *gurps.Entity, templatePath, exportPath string) error {
	tmpl, err := os.ReadFile(templatePath)
	if err != nil {
		return errs.Wrap(err)
	}
	// A byte order mark or whitespace around the format line, which some editors add, must not keep the line from being
	// recognized.
	tmpl = xbytes.StripBOM(tmpl)
	var advance int
	var line []byte
	if advance, line, err = bufio.ScanLines(tmpl, true); err != nil {
		return errs.Wrap(err)
	}
	entity.Recalculate()
	switch strings.TrimSpace(string(line)) {
	case "GCS HTML Template v1":
		var t *htmltmpl.Template
		if t, err = htmltmpl.New("").Funcs(createTemplateFuncs()).Parse(string(tmpl[advance:])); err != nil {
			return errs.Wrap(err)
		}
		return export(entity, t, exportPath)
	case "GCS Text Template v1":
		var t *texttmpl.Template
		if t, err = texttmpl.New("").Funcs(createTemplateFuncs()).Parse(string(tmpl[advance:])); err != nil {
			return errs.Wrap(err)
		}
		return export(entity, t, exportPath)
	default: // Legacy text export
		return legacyTextExport(entity, tmpl, exportPath)
	}
}

func createTemplateFuncs() texttmpl.FuncMap {
	return texttmpl.FuncMap{
		"caselessEqual": strings.EqualFold,
		"contains":      strings.Contains,
		"hasPrefix":     strings.HasPrefix,
		"hasSuffix":     strings.HasSuffix,
		"htmlLines":     htmlLines,
		"indexStr":      strings.Index,
		"join":          strings.Join,
		"lastIndexStr":  strings.LastIndex,
		"lower":         strings.ToLower,
		"numberFrom":    numberFrom,
		"numberToFloat": fxp.Int.AsFloat[float64],
		"numberToInt":   fxp.Int.AsInteger[int],
		"repeat":        strings.Repeat,
		"replace":       strings.ReplaceAll,
		"split":         strings.Split,
		"splitN":        strings.SplitN,
		"trim":          strings.TrimSpace,
		"trimPrefix":    strings.TrimPrefix,
		"trimSuffix":    strings.TrimSuffix,
		"upper":         strings.ToUpper,
	}
}

// htmlLines escapes the text and turns each newline into a <br>, marking the result safe so that a "GCS HTML Template
// v1" template emits those line breaks rather than escaping them again.
func htmlLines(text string) htmltmpl.HTML {
	//nolint:gosec // G203: the text is escaped above, so the only markup in the result is the line breaks added here.
	return htmltmpl.HTML(strings.ReplaceAll(htmltmpl.HTMLEscapeString(text), "\n", "<br>\n"))
}

func numberFrom(value any) (fxp.Int, error) {
	switch v := value.(type) {
	case int:
		return fxp.FromInteger(v), nil
	case float64:
		return fxp.FromFloat(v), nil
	case string:
		// Intentionally allow parsing of things that start with a number, but aren't fully a number
		result, _ := fxp.Extract(v)
		return result, nil
	default:
		return 0, errs.New("incompatible value")
	}
}

type exporter interface {
	Execute(wr io.Writer, data any) error
}

func export(entity *gurps.Entity, tmpl exporter, exportPath string) (err error) {
	var f *os.File
	f, err = os.Create(exportPath)
	if err != nil {
		return errs.Wrap(err)
	}
	buffer := bufio.NewWriter(f)
	defer func() {
		if flushErr := buffer.Flush(); flushErr != nil && err == nil {
			err = errs.Wrap(flushErr)
		}
		if closeErr := f.Close(); closeErr != nil && err == nil {
			err = errs.Wrap(closeErr)
		}
	}()
	pb := entity.PointsBreakdown()
	data := &exportedEntity{
		Name:         entity.Profile.Name,
		Player:       entity.Profile.PlayerName,
		CreatedOn:    entity.CreatedOn.String(),
		ModifiedOn:   entity.ModifiedOn.String(),
		Title:        entity.Profile.Title,
		Organization: entity.Profile.Organization,
		Religion:     entity.Profile.Religion,
		TechLevel:    entity.Profile.TechLevel,
		SizeModifier: entity.Profile.AdjustedSizeModifier(),
		Age:          entity.Profile.Age,
		Birthday:     entity.Profile.Birthday,
		Eyes:         entity.Profile.Eyes,
		Hair:         entity.Profile.Hair,
		Skin:         entity.Profile.Skin,
		Handedness:   entity.Profile.Handedness,
		Gender:       entity.Profile.Gender,
		Height:       entity.SheetSettings.DefaultLengthUnits.Format(entity.Profile.Height),
		Weight:       entity.SheetSettings.DefaultWeightUnits.Format(entity.Profile.Weight),
		Thrust:       gurps.Roller.Format(entity.Thrust()),
		Swing:        gurps.Roller.Format(entity.Swing()),
		Lift: exportedLift{
			Basic:         entity.SheetSettings.DefaultWeightUnits.Format(entity.BasicLift()),
			OneHanded:     entity.SheetSettings.DefaultWeightUnits.Format(entity.OneHandedLift()),
			TwoHanded:     entity.SheetSettings.DefaultWeightUnits.Format(entity.TwoHandedLift()),
			Shove:         entity.SheetSettings.DefaultWeightUnits.Format(entity.ShoveAndKnockOver()),
			RunningShove:  entity.SheetSettings.DefaultWeightUnits.Format(entity.RunningShoveAndKnockOver()),
			CarryOnBack:   entity.SheetSettings.DefaultWeightUnits.Format(entity.CarryOnBack()),
			ShiftSlightly: entity.SheetSettings.DefaultWeightUnits.Format(entity.ShiftSlightly()),
		},
		Points: exportedPoints{
			Total:           entity.TotalPoints,
			Unspent:         entity.UnspentPoints(),
			PointsBreakdown: *pb,
		},
		BodyType: exportedBodyType{
			Name:      entity.SheetSettings.BodyType.Name,
			Locations: addToHitLocations(entity, nil, 0, entity.SheetSettings.BodyType.Locations),
		},
		Reactions:            newExportedConditionalModifiers(entity.Reactions()),
		ConditionalModifiers: newExportedConditionalModifiers(entity.ConditionalModifiers()),
		Equipment: exportedAllEquipment{
			Carried:       newExportedEquipment(entity, entity.CarriedEquipment, true),
			CarriedValue:  entity.WealthCarried(),
			CarriedWeight: entity.SheetSettings.DefaultWeightUnits.Format(entity.WeightCarried(false)),
			Other:         newExportedEquipment(entity, entity.OtherEquipment, false),
			OtherValue:    entity.WealthNotCarried(),
		},
		GridTemplate: htmltmpl.CSS(entity.SheetSettings.Layout.HTMLGridTemplate()), //nolint:gosec // This is safe
		Page:         newExportedPage(entity.SheetSettings.Page),
	}
	if entity.SheetSettings.ExcludeUnspentPointsFromTotal {
		data.Points.Total = pb.Total()
	}
	if len(entity.Profile.PortraitData) != 0 {
		data.EmbeddedPortraitDataURL = htmltmpl.URL("data:" + http.DetectContentType(entity.Profile.PortraitData) + ";base64," + base64.StdEncoding.EncodeToString(entity.Profile.PortraitData)) //nolint:gosec // This is a valid data URL
	}
	data.Attributes.PrimaryByID = make(map[string]*exportedAttribute)
	data.Attributes.SecondaryByID = make(map[string]*exportedAttribute)
	data.Attributes.PoolsByID = make(map[string]*exportedPool)
	for _, def := range entity.SheetSettings.Attributes.List(true) {
		if attr, ok := entity.Attributes.Set[def.DefID]; ok {
			switch def.Kind(entity) {
			case gurps.PrimaryAttrKind:
				a := newExportedAttribute(def, attr)
				data.Attributes.Primary = append(data.Attributes.Primary, a)
				data.Attributes.PrimaryByID[def.DefID] = a
			case gurps.SecondaryAttrKind:
				a := newExportedAttribute(def, attr)
				data.Attributes.Secondary = append(data.Attributes.Secondary, a)
				data.Attributes.SecondaryByID[def.DefID] = a
			case gurps.PoolAttrKind:
				p := &exportedPool{
					exportedAttribute: newExportedAttribute(def, attr),
					Maximum:           attr.Maximum(),
					Increasing:        def.Increasing,
				}
				data.Attributes.Pools = append(data.Attributes.Pools, p)
				data.Attributes.PoolsByID[def.DefID] = p
			}
		}
	}
	slices.SortFunc(data.Attributes.Primary, func(a, b *exportedAttribute) int { return cmp.Compare(a.order, b.order) })
	slices.SortFunc(data.Attributes.Secondary, func(a, b *exportedAttribute) int { return cmp.Compare(a.order, b.order) })
	slices.SortFunc(data.Attributes.Pools, func(a, b *exportedPool) int { return cmp.Compare(a.order, b.order) })
	currentEnc := entity.EncumbranceLevel(false)
	for _, enc := range encumbrance.Levels {
		penalty := enc.Penalty().AsInteger[int]()
		data.Encumbrance = append(data.Encumbrance, &exportedEncumbrance{
			Name:      enc.String(),
			Level:     -penalty,
			Penalty:   penalty,
			Move:      entity.Move(enc),
			Dodge:     entity.Dodge(enc),
			MaxLoad:   entity.SheetSettings.DefaultWeightUnits.Format(entity.MaximumCarry(enc)),
			IsCurrent: enc == currentEnc,
		})
	}
	gurps.Traverse(func(t *gurps.Trait) bool {
		resolvedSelfControl := t.ResolvedSelfControl(nil)
		resolvedFrequency := t.ResolvedFrequency(nil)
		unsatisfiedReason, contradiction := t.PrereqStatus()
		trait := &exportedTrait{
			ID:                   t.TID,
			Points:               t.AdjustedPoints(nil),
			Description:          t.String(),
			UserDescription:      t.UserDescWithReplacements(),
			CR:                   resolvedSelfControl.Number(),
			FR:                   resolvedFrequency.Number(),
			ModifierNotes:        t.ModifierNotes(),
			ModifierNotesNoCR:    t.ModifierNotesIncluding(false, true),
			ModifierNotesNoFR:    t.ModifierNotesIncluding(true, false),
			ModifierNotesNoRolls: t.ModifierNotesIncluding(false, false),
			Notes:                t.Notes(),
			UnsatisfiedReason:    unsatisfiedReason,
			PrereqContradiction:  contradiction,
			PageRef:              t.PageRef,
			Tags:                 slices.Clone(t.Tags),
			Depth:                t.Depth(),
		}
		if t.IsLeveled() {
			trait.Level = t.CurrentLevel()
		} else {
			trait.Level = fxp.NegOne
		}
		if resolvedSelfControl != selfctrl.None {
			trait.CRFull = resolvedSelfControl.String()
		}
		if resolvedFrequency != frequency.None {
			trait.FRFull = resolvedFrequency.String()
		}
		if parent := t.Parent(); parent != nil {
			trait.ParentID = parent.TID
		}
		if t.Container() {
			trait.Type = t.ContainerType.Key()
		} else {
			trait.Type = groupOrItem(false)
		}
		data.Traits = append(data.Traits, trait)
		return false
	}, true, false, entity.Traits...)
	gurps.Traverse(func(s *gurps.Skill) bool {
		skill := &exportedSkill{
			ID:                s.TID,
			Type:              groupOrItem(s.Container()),
			Points:            s.PointsCost(),
			Level:             s.CalculateLevel(nil).LevelAsString(s.Container()),
			RelativeLevel:     s.RelativeLevel(),
			Description:       s.String(),
			ModifierNotes:     s.ModifierNotes(),
			Notes:             s.Notes(),
			UnsatisfiedReason: s.UnsatisfiedReason,
			PageRef:           s.PageRef,
			Tags:              slices.Clone(s.Tags),
			Depth:             s.Depth(),
		}
		if parent := s.Parent(); parent != nil {
			skill.ParentID = parent.TID
		}
		if !s.Container() {
			skill.Difficulty = s.Difficulty.Description(entity)
		}
		data.Skills = append(data.Skills, skill)
		return false
	}, true, false, entity.Skills...)
	gurps.Traverse(func(s *gurps.Spell) bool {
		spell := &exportedSpell{
			ID:            s.TID,
			Type:          groupOrItem(s.Container()),
			Points:        s.PointsCost(),
			Level:         s.CalculateLevel().LevelAsString(s.Container()),
			RelativeLevel: s.RelativeLevel(),
			Class:         s.ClassWithReplacements(),
			Colleges:      slices.Clone(s.CollegeWithReplacements()),
			Mana: exportedMana{
				Cast:     s.CastingCostWithReplacements(),
				Maintain: s.MaintenanceCostWithReplacements(),
			},
			TimeToCast:        s.CastingTimeWithReplacements(),
			Duration:          s.DurationWithReplacements(),
			Resist:            s.ResistWithReplacements(),
			Description:       s.String(),
			ModifierNotes:     s.ModifierNotes(),
			Notes:             s.Notes(),
			Rituals:           s.Rituals(),
			UnsatisfiedReason: s.UnsatisfiedReason,
			PageRef:           s.PageRef,
			Tags:              slices.Clone(s.Tags),
			Depth:             s.Depth(),
		}
		if parent := s.Parent(); parent != nil {
			spell.ParentID = parent.TID
		}
		if !s.Container() {
			spell.Difficulty = s.Difficulty.Description(entity)
		}
		data.Spells = append(data.Spells, spell)
		return false
	}, true, false, entity.Spells...)
	gurps.Traverse(func(n *gurps.Note) bool {
		note := &exportedNote{
			ID:          n.TID,
			Type:        groupOrItem(n.Container()),
			Description: n.String(),
			Tags:        slices.Clone(n.Tags),
			PageRef:     n.PageRef,
			Depth:       n.Depth(),
		}
		if parent := n.Parent(); parent != nil {
			note.ParentID = parent.TID
		}
		data.Notes = append(data.Notes, note)
		return false
	}, true, false, entity.Notes...)
	for _, w := range entity.Weapons(true, entity.SheetSettings.ShowAllWeapons, true) {
		weaponST := w.ResolvedStrength(nil)
		parry := w.ResolvedParry(nil)
		block := w.ResolvedBlock(nil)
		reach := w.ResolvedReach(nil)
		data.MeleeWeapons = append(data.MeleeWeapons, &exportedMeleeWeapon{
			Description:   w.String(),
			Notes:         w.Notes(),
			Usage:         w.UsageWithReplacements(),
			Level:         w.SkillLevel(nil),
			Parry:         parry.String(),
			ParryParts:    parry,
			Block:         block.String(),
			BlockParts:    block,
			Damage:        w.Damage.ResolvedDamage(nil),
			Reach:         reach.String(),
			ReachParts:    reach,
			Strength:      weaponST.String(),
			StrengthParts: weaponST,
		})
	}
	for _, w := range entity.Weapons(false, entity.SheetSettings.ShowAllWeapons, true) {
		accuracy := w.ResolvedAccuracy(nil)
		weaponRange := w.ResolvedRange(nil)
		rof := w.ResolvedRateOfFire(nil)
		shots := w.ResolvedShots(nil)
		bulk := w.ResolvedBulk(nil)
		recoil := w.ResolvedRecoil(nil)
		weaponST := w.ResolvedStrength(nil)
		data.RangedWeapons = append(data.RangedWeapons, &exportedRangedWeapon{
			Description:     w.String(),
			Notes:           w.Notes(),
			Usage:           w.UsageWithReplacements(),
			Level:           w.SkillLevel(nil),
			Accuracy:        accuracy.String(),
			AccuracyParts:   accuracy,
			Range:           weaponRange.String(true),
			RangeParts:      weaponRange,
			Damage:          w.Damage.ResolvedDamage(nil),
			RateOfFire:      rof.String(),
			RateOfFireParts: rof,
			Shots:           shots.String(),
			ShotsParts:      shots,
			Bulk:            bulk.String(),
			BulkParts:       bulk,
			Recoil:          recoil.String(),
			RecoilParts:     recoil,
			Strength:        weaponST.String(),
			StrengthParts:   weaponST,
		})
	}
	if err = tmpl.Execute(buffer, data); err != nil {
		err = errs.Wrap(err)
		return err
	}
	return nil
}

func newExportedAttribute(def *gurps.AttributeDef, attr *gurps.Attribute) *exportedAttribute {
	return &exportedAttribute{
		ID:           def.DefID,
		Name:         def.ResolveName(),
		FullName:     def.ResolveFullName(),
		CombinedName: def.CombinedName(),
		Value:        attr.Maximum(),
		Current:      attr.Current(),
		Points:       attr.PointCost(),
		order:        def.Order,
	}
}

// newExportedConditionalModifiers returns the modifiers flat: the group containers are skipped and the modifiers they
// hold take their place, each naming its group, so that templates written before groups existed keep working.
func newExportedConditionalModifiers(list []*gurps.ConditionalModifier) []*exportedConditionalModifier {
	result := make([]*exportedConditionalModifier, 0, len(list))
	gurps.Traverse(func(one *gurps.ConditionalModifier) bool {
		r := &exportedConditionalModifier{
			ID:        one.TID,
			Situation: one.From,
			Group:     one.GroupName(),
			Total:     one.Total(),
		}
		r.Sources = make([]*exportedSource, 0, len(one.Sources))
		for i := range one.Sources {
			r.Sources = append(r.Sources, &exportedSource{
				Source: one.Sources[i],
				Amount: one.Amounts[i],
			})
		}
		result = append(result, r)
		return false
	}, false, true, list...)
	return result
}

func newExportedEquipment(entity *gurps.Entity, list []*gurps.Equipment, carried bool) []*exportedEquipment {
	var result []*exportedEquipment
	gurps.Traverse(func(e *gurps.Equipment) bool {
		equipment := &exportedEquipment{
			ID:                e.TID,
			Type:              groupOrItem(false),
			Quantity:          e.Quantity,
			Description:       e.String(),
			ModifierNotes:     e.ModifierNotes(),
			Notes:             e.Notes(),
			TechLevel:         e.TechLevel,
			LegalityClass:     e.LegalityClass,
			UnsatisfiedReason: e.UnsatisfiedReason,
			PageRef:           e.PageRef,
			Tags:              slices.Clone(e.Tags),
			Depth:             e.Depth(),
			Uses:              e.ResolvedUses(),
			MaxUses:           e.ResolvedMaxUses(),
			Cost:              e.AdjustedValue(),
			ExtendedCost:      e.ExtendedValue(),
			Weight:            entity.SheetSettings.DefaultWeightUnits.Format(e.AdjustedWeight(false, entity.SheetSettings.DefaultWeightUnits)),
			ExtendedWeight:    entity.SheetSettings.DefaultWeightUnits.Format(e.ExtendedWeight(false, entity.SheetSettings.DefaultWeightUnits)),
			Equipped:          carried && e.ReallyEquipped(),
		}
		if parent := e.Parent(); parent != nil {
			equipment.ParentID = parent.TID
		}
		if e.Container() {
			equipment.Type = e.ContainerType.Key()
		}
		result = append(result, equipment)
		return false
	}, true, false, list...)
	return result
}

func newExportedPage(settings *gurps.PageSettings) exportedPage {
	adjustedWidth, adjustedHeight := settings.Orientation.Dimensions(gurps.MustParsePageSize(settings.Size))
	return exportedPage{
		Width:  adjustedWidth.CSSString(),
		Height: adjustedHeight.CSSString(),
		Margins: exportedMargins{
			Top:    settings.TopMargin.CSSString(),
			Left:   settings.LeftMargin.CSSString(),
			Bottom: settings.BottomMargin.CSSString(),
			Right:  settings.RightMargin.CSSString(),
		},
	}
}

func groupOrItem(isContainer bool) string {
	if isContainer {
		return "group"
	}
	return "item"
}

func addToHitLocations(entity *gurps.Entity, locations []*exportedHitLocation, depth int, hitLocations []*gurps.HitLocation) []*exportedHitLocation {
	for _, location := range hitLocations {
		loc := &exportedHitLocation{
			RollRange: location.RollRange,
			Where:     location.TableName,
			Penalty:   location.HitPenalty,
			Depth:     depth,
		}
		var tooltip xbytes.InsertBuffer
		loc.DR = location.DisplayDR(entity, &tooltip)
		loc.Notes = tooltip.String()
		locations = append(locations, loc)
		if location.SubTable != nil {
			locations = addToHitLocations(entity, locations, depth+1, location.SubTable.Locations)
		}
	}
	return locations
}
