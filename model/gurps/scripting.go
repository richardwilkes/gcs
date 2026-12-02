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
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/dop251/goja"
	"github.com/dop251/goja/parser"
	"github.com/richardwilkes/gcs/v5/model/fxp"
	"github.com/richardwilkes/gcs/v5/model/jio"
	"github.com/richardwilkes/gcs/v5/model/nameable"
	"github.com/richardwilkes/toolbox/v2/errs"
	"github.com/richardwilkes/toolbox/v2/i18n"
	"github.com/richardwilkes/toolbox/v2/tid"
	"github.com/richardwilkes/toolbox/v2/xos"
)

var (
	scriptStart         = "<script>"
	scriptEnd           = "</script>"
	embeddedScriptRegex = regexp.MustCompile(`(?s)` + scriptStart + `.*?` + scriptEnd)
	vmPool              = sync.Pool{New: func() any { return newScriptVM() }}
)

// freezeBuiltInsProgram freezes every object reachable as a global, along with their prototype chains and the
// prototypes they hand to the instances they create. Runtimes are pooled and reused by unrelated scripts, and strict
// mode does nothing to stop a script from mutating the shared state it can reach (`Math.exp2 = null`,
// `Object.prototype.toString = ...`), which would silently alter every script that later ran on the same runtime,
// including those belonging to other documents. What is left writable — a property added to a built-in method's
// function object, say — cannot alter what any built-in does. Host objects (the Go-backed bindings) cannot be frozen,
// but goja already rejects adding to or replacing their fields.
//
// Freezing is not enough on its own, because the global bindings that name the built-ins are separate: goja creates
// them as writable, configurable properties of the global object, so `Math = null` or `delete globalThis.JSON` would
// leave a frozen-but-unreachable built-in behind. The second loop therefore pins every global binding that exists at
// this point as non-writable and non-configurable, making both a TypeError under the strict mode every script runs in.
// The global object itself is deliberately left extensible, since each run defines its arguments on it; those, and
// anything else a script leaves there, are removed again by scriptVM.restoreGlobals.
var freezeBuiltInsProgram = goja.MustCompile("", `(function() {
	'use strict';
	var seen = new Set();
	var freeze = function(obj) {
		while (obj !== null && (typeof obj === 'object' || typeof obj === 'function') && obj !== globalThis &&
			!seen.has(obj)) {
			seen.add(obj);
			try {
				Object.freeze(obj);
			} catch (err) {
				// Host objects cannot be frozen, but they reject mutation on their own.
			}
			if (obj.prototype !== obj) {
				freeze(obj.prototype);
			}
			obj = Object.getPrototypeOf(obj);
		}
	};
	var names = Object.getOwnPropertyNames(globalThis);
	for (var i = 0; i < names.length; i++) {
		var desc = Object.getOwnPropertyDescriptor(globalThis, names[i]);
		// Only data properties are considered; reading an accessor would run arbitrary code.
		if (desc && 'value' in desc) {
			freeze(desc.value);
		}
	}
	freeze(Object.getPrototypeOf(globalThis));
	var pin = function(obj, keys) {
		for (var i = 0; i < keys.length; i++) {
			var desc = Object.getOwnPropertyDescriptor(obj, keys[i]);
			if (!desc) {
				continue;
			}
			try {
				if ('value' in desc) {
					if (desc.writable || desc.configurable) {
						Object.defineProperty(obj, keys[i], {writable: false, configurable: false});
					}
				} else if (desc.configurable) {
					// An accessor has no value to pin, but making it non-configurable stops it being replaced.
					Object.defineProperty(obj, keys[i], {configurable: false});
				}
			} catch (err) {
				// A binding that refuses to be pinned is caught by scriptVM.restoreGlobals instead.
			}
		}
	};
	pin(globalThis, Object.getOwnPropertyNames(globalThis));
	pin(globalThis, Object.getOwnPropertySymbols(globalThis));
})();`, true)

// scriptVM pairs a goja runtime with the globals it was created with. Runtimes are pooled and reused, so
// restoreGlobals uses that baseline to strip anything a script left behind before the next script gets the runtime.
type scriptVM struct {
	runtime         *goja.Runtime
	listSymbols     goja.Callable
	baselineNames   map[string]goja.Value
	baselineSymbols map[*goja.Symbol]bool
}

func newScriptVM() *scriptVM {
	vm := goja.New()
	vm.SetFieldNameMapper(scriptNameMapper{})
	vm.SetParserOptions(parser.WithDisableSourceMaps)
	globals := vm.GlobalObject()
	mustSetMember(globals.Get("Math").ToObject(vm), "exp2", math.Exp2)
	mustDefineGlobal(vm, "console", scriptConsole{})
	mustDefineGlobal(vm, "dice", scriptDice{})
	mustDefineGlobal(vm, "iff", scriptIff)
	mustDefineGlobal(vm, "measure", scriptMeasurement{})
	mustDefineGlobal(vm, "signedValue", scriptSigned)
	mustDefineGlobal(vm, "formatNum", scriptFormatNum)
	if _, err := vm.RunProgram(freezeBuiltInsProgram); err != nil {
		panic(errs.NewWithCause("failed to freeze script built-ins", err))
	}
	// Object.getOwnPropertySymbols is captured while the runtime still holds nothing but the built-ins, so that
	// symbolGlobals cannot be handed a substitute by a script later on. See symbolGlobals for why goja's own
	// Object.Symbols() is not enough.
	listSymbols, ok := goja.AssertFunction(globals.Get("Object").ToObject(vm).Get("getOwnPropertySymbols"))
	if !ok {
		panic(errs.New("failed to obtain Object.getOwnPropertySymbols for script globals tracking"))
	}
	s := &scriptVM{
		runtime:         vm,
		listSymbols:     listSymbols,
		baselineNames:   make(map[string]goja.Value),
		baselineSymbols: make(map[*goja.Symbol]bool),
	}
	for _, name := range globals.GetOwnPropertyNames() {
		// The value is recorded, not just the name, so that restoreGlobals can tell a binding that still exists from
		// one that still holds what it was created with. Reading it is safe: nothing has run on this runtime yet.
		s.baselineNames[name] = globals.Get(name)
	}
	symbols, err := s.symbolGlobals()
	if err != nil {
		panic(errs.NewWithCause("failed to list the script symbol globals", err))
	}
	for _, sym := range symbols {
		s.baselineSymbols[sym] = true
	}
	return s
}

// symbolGlobals returns every symbol-keyed property of the global object, including the non-enumerable ones. goja's
// Object.Symbols() reports only the enumerable ones, so a symbol global hidden behind an Object.defineProperty with
// `enumerable: false` would be invisible to restoreGlobals and survive into every later script that reused the runtime,
// and the standard, non-enumerable Symbol.toStringTag would look like a global the script had deleted.
func (s *scriptVM) symbolGlobals() ([]*goja.Symbol, error) {
	result, err := s.listSymbols(goja.Undefined(), s.runtime.GlobalObject())
	if err != nil {
		return nil, errs.Wrap(err)
	}
	list := result.ToObject(s.runtime)
	count := list.Get("length").ToInteger()
	symbols := make([]*goja.Symbol, 0, count)
	for i := range count {
		if sym, ok := list.Get(strconv.FormatInt(i, 10)).(*goja.Symbol); ok {
			symbols = append(symbols, sym)
		}
	}
	return symbols, nil
}

// restoreGlobals removes everything the run that just finished left on the global object: the arguments defined for it,
// plus any globals the script created itself, which strict mode does not prevent. It also verifies that the baseline
// globals came through untouched, since removing what was added says nothing about what was replaced or deleted:
// freezeBuiltInsProgram pins those bindings so neither should be possible, but a runtime whose `JSON` is missing or
// whose `Math` is no longer the frozen built-in must never be handed to another script regardless of how it got that
// way. It reports whether the runtime was fully restored; if not, the caller must discard it rather than return it to
// the pool, since the residue would silently alter unrelated scripts run later.
func (s *scriptVM) restoreGlobals() bool {
	symbols, symErr := s.symbolGlobals()
	if symErr != nil {
		// Without the symbol list there is no way to establish that the runtime is clean, and the caller discards a
		// runtime that isn't, so there is nothing more to do here.
		errs.LogWithLevel(context.Background(), slog.LevelWarn, nil, symErr)
		return false
	}
	globals := s.runtime.GlobalObject()
	restored := true
	surviving := 0
	for _, name := range globals.GetOwnPropertyNames() {
		if baseline, isBaseline := s.baselineNames[name]; isBaseline {
			surviving++
			if !globals.Get(name).SameAs(baseline) {
				errs.LogWithLevel(context.Background(), slog.LevelWarn, nil,
					errs.New("script replaced a baseline global"), "name", name)
				restored = false
			}
			continue
		}
		if err := globals.Delete(name); err != nil {
			errs.LogWithLevel(context.Background(), slog.LevelWarn, nil, err, "name", name)
			restored = false
		}
	}
	if surviving != len(s.baselineNames) {
		errs.LogWithLevel(context.Background(), slog.LevelWarn, nil, errs.New("script deleted a baseline global"),
			"expected", len(s.baselineNames), "surviving", surviving)
		restored = false
	}
	survivingSymbols := 0
	for _, sym := range symbols {
		if s.baselineSymbols[sym] {
			survivingSymbols++
			continue
		}
		if err := globals.DeleteSymbol(sym); err != nil {
			errs.LogWithLevel(context.Background(), slog.LevelWarn, nil, err, "symbol", sym.String())
			restored = false
		}
	}
	if survivingSymbols != len(s.baselineSymbols) {
		errs.LogWithLevel(context.Background(), slog.LevelWarn, nil,
			errs.New("script deleted a baseline symbol global"), "expected", len(s.baselineSymbols), "surviving",
			survivingSymbols)
		restored = false
	}
	return restored
}

// scriptTimeout arms the interrupt that aborts a script which runs longer than it is permitted to. time.Timer.Stop does
// not wait for an AfterFunc that has already begun running, so a timeout firing just as its run ends could otherwise
// land on the runtime after another script picked it up, aborting that unrelated script. release closes that window.
type scriptTimeout struct {
	vm       *goja.Runtime
	timer    *time.Timer
	lock     sync.Mutex
	finished bool
}

// newScriptTimeout returns a scriptTimeout that interrupts the runtime once the timeout elapses. The caller must call
// release before the runtime is used for anything else.
func newScriptTimeout(vm *goja.Runtime, timeout time.Duration) *scriptTimeout {
	t := &scriptTimeout{vm: vm}
	t.timer = time.AfterFunc(timeout, t.interrupt)
	return t
}

func (t *scriptTimeout) interrupt() {
	t.lock.Lock()
	defer t.lock.Unlock()
	if !t.finished {
		t.vm.Interrupt("timeout")
	}
}

// release disarms the timeout. Once it returns, no interrupt from this timeout can reach the runtime; one delivered
// after the run finished, but before the timeout could be marked as done, is cleared here.
func (t *scriptTimeout) release() {
	t.timer.Stop()
	t.lock.Lock()
	defer t.lock.Unlock()
	t.finished = true
	t.vm.ClearInterrupt()
}

// ScriptSelfProvider is a provider for the "self" variable in scripts.
type ScriptSelfProvider struct {
	ID       string
	Provider func(r *goja.Runtime) any
}

// ResolveID returns the ID of the provider, or an empty string if the underlying Provider is nil.
func (s ScriptSelfProvider) ResolveID() string {
	if s.Provider == nil {
		return ""
	}
	return s.ID
}

// deferredScriptSelf returns the provider that presents item to a script as "self": its ID is the item's, and its
// wrapper is built by ctor only when a script actually runs. A zero item yields the empty provider, which has no self.
func deferredScriptSelf[T interface {
	comparable
	ID() tid.TID
}](item T, ctor func(*goja.Runtime, T) *goja.Object) ScriptSelfProvider {
	var zero T
	if item == zero {
		return ScriptSelfProvider{}
	}
	return ScriptSelfProvider{
		ID:       string(item.ID()),
		Provider: func(r *goja.Runtime) any { return ctor(r, item) },
	}
}

type scriptResolveKey struct {
	id   string
	text string
	// judged is the item whose prerequisites were being judged when the script ran as they see the sheet, and nil when
	// it ran as the rest of the sheet sees it; see resolveScript.
	judged any
	// currents is set when the script read each attribute other than a pool as "$id" for its current value; see
	// Entity.scriptReadsCurrents.
	currents bool
	// base is set when the script ran at base, which leaves out what alters current values alone; see
	// Entity.atBaseWhile.
	base bool
	// untouched is set when the script ran while a pool's base or thresholds were found without the features the
	// pools' thresholds hold; see Entity.thresholdFeaturesLeftOut.
	untouched bool
}

// scriptResolveResult is what a resolution produced, along with whether it produced it. A script GCS stopped part way
// through -- past the permitted execution time, or recursed too deeply -- never computed an answer, and the text stands
// in for one. That is recorded so a caller about to store a value derived from the resolution can decline to, since
// whether such a script is stopped depends on how busy the machine is rather than on the data. A script that ran to
// completion and threw is different: the data is simply wrong on every machine and every run, so its result is treated
// as any other. err is set for any resolution that produced no result of the script's own, whether it threw or was
// stopped, so that the text can be told apart from a result. at is the byte offset in the script of where an error
// arose, or -1 when it gives no position; the position is left out of the text, so that it can be given in whatever
// the script is shown in (see resolveScriptAfter).
type scriptResolveResult struct {
	text      string
	at        int
	abandoned bool
	err       bool
}

// ScriptArg is a named argument to be passed to runScript.
type ScriptArg struct {
	Name  string
	Value any
}

// maximumCachedScriptPrograms is how many compiled programs one generation of the script cache holds before it is
// retired, so the cache as a whole never holds more than twice this many.
const maximumCachedScriptPrograms = 1024

// scriptCache holds compiled programs keyed by their source text, so that a script resolved over and over — which is
// what recalculating a sheet does — is compiled only once. It is shared by every entity and every goroutine that
// resolves scripts, so all access is guarded by scriptCacheMutex.
//
// The cache has to be bounded, because the set of keys it sees is not: the item editors re-resolve the text being typed
// after every keystroke, so each syntactically valid intermediate is a distinct key an unbounded map would hold a
// program for until the process exited. The bound is generational. Entries go into the current generation; once it is
// full, it becomes oldScriptCache and a fresh generation takes its place, dropping whatever the generation before it
// still held. A lookup that misses the current generation but hits the old one promotes the entry, so anything still in
// use survives the turnover and only entries left untouched across two full generations are discarded.
var (
	scriptCacheMutex sync.Mutex
	scriptCache      = make(map[string]*goja.Program, maximumCachedScriptPrograms)
	oldScriptCache   map[string]*goja.Program
)

// discardScriptCache drops every compiled program the script cache holds, along with the syntax verdicts (see
// scriptSyntaxError). Both bound themselves, so this exists only for tests that need a known starting point.
func discardScriptCache() {
	scriptCacheMutex.Lock()
	clear(scriptCache)
	oldScriptCache = nil
	scriptCacheMutex.Unlock()
	syntaxVerdictsMutex.Lock()
	defer syntaxVerdictsMutex.Unlock()
	clear(syntaxVerdicts)
	oldSyntaxVerdicts = nil
}

// syntaxVerdicts holds what scriptSyntaxError found for each script text it was asked about, nil for one that
// compiles, since the rows of a table with no entity check their scripts afresh each time their cells are derived. It
// is bounded the way scriptCache is, with oldSyntaxVerdicts as its retiring generation, and is reached from several
// goroutines, so all access is guarded by syntaxVerdictsMutex.
var (
	syntaxVerdictsMutex sync.Mutex
	syntaxVerdicts      = make(map[string]*scriptError, maximumCachedScriptPrograms)
	oldSyntaxVerdicts   map[string]*scriptError
)

// scriptSyntaxError returns the error running the script text would report for a script that won't compile, with the
// same message and position, or nil when it compiles. None of the script is run.
func scriptSyntaxError(text string) *scriptError {
	syntaxVerdictsMutex.Lock()
	verdict, known := syntaxVerdicts[text]
	if !known {
		if verdict, known = oldSyntaxVerdicts[text]; known {
			addSyntaxVerdict(text, verdict)
		}
	}
	syntaxVerdictsMutex.Unlock()
	if known {
		return verdict
	}
	verdict = findSyntaxError(text)
	syntaxVerdictsMutex.Lock()
	defer syntaxVerdictsMutex.Unlock()
	addSyntaxVerdict(text, verdict)
	return verdict
}

// addSyntaxVerdict adds a verdict to the current generation of syntaxVerdicts, retiring that generation first if it is
// already full. syntaxVerdictsMutex must be held.
func addSyntaxVerdict(text string, verdict *scriptError) {
	if len(syntaxVerdicts) >= maximumCachedScriptPrograms {
		oldSyntaxVerdicts = syntaxVerdicts
		syntaxVerdicts = make(map[string]*scriptError, maximumCachedScriptPrograms)
	}
	syntaxVerdicts[text] = verdict
}

// findSyntaxError is scriptSyntaxError without the record of verdicts. A script that becomes a function is compiled as
// compiledProgram compiles it, which reports its syntax errors; any other script, by evalSyntaxError.
func findSyntaxError(text string) *scriptError {
	var err error
	if hasTopLevelReturn(text) {
		_, err = compiledProgram(text)
	} else {
		err = evalSyntaxError(text)
	}
	if err == nil {
		return nil
	}
	if scriptErr, ok := errors.AsType[*scriptError](err); ok {
		return scriptErr
	}
	return &scriptError{script: text, message: err.Error(), at: -1}
}

// syntaxCheckStart is put ahead of a script that evalSyntaxError has compiled, so that none of the script runs. It ends
// the line so that the script's first line, like the start of a source, may open with a `-->` comment; after a `;`, goja
// lexes the next token the same whether a line ends between them or not.
const syntaxCheckStart = "throw 0;\n"

// evalSyntaxError returns the error the eval that runs a script that does not become a function raises compiling it, or
// nil when it compiles. goja compiles the code a direct eval runs under declaration rules no other compile applies, so
// the same eval compiles it here, on a pooled runtime, with syntaxCheckStart ahead of it. A hashbang, which only the
// very start of a source may hold, becomes a line comment of the same length.
func evalSyntaxError(text string) error {
	checked := text
	if strings.HasPrefix(checked, "#!") {
		checked = "//" + checked[2:]
	}
	checked = syntaxCheckStart + checked
	src, err := evalWrapperSource(checked)
	if err != nil {
		return err
	}
	prg, err := goja.Parse(scriptEvalWrapperName, src, parser.WithDisableSourceMaps)
	if err != nil {
		return err
	}
	program, err := goja.CompileAST(prg, true)
	if err != nil {
		return err
	}
	s, ok := vmPool.Get().(*scriptVM)
	if !ok {
		return errors.New("failed to get VM from pool")
	}
	reusable := false
	defer func() {
		if reusable && s.restoreGlobals() {
			vmPool.Put(s)
		}
	}()
	var scriptErr *scriptError
	xos.SafeCall(func() {
		_, err = s.runtime.RunProgram(program)
		if ex, isEx := errors.AsType[*goja.Exception](err); isEx {
			err = nil
			// One raised at the eval call is from compiling the script; any other is that of syntaxCheckStart.
			if stack := ex.Stack(); len(stack) != 0 && stack[0].SrcName() == scriptEvalWrapperName {
				scriptErr = exceptionError(s.runtime, checked, ex)
			}
		}
		reusable = true
	}, func(panicErr error) { err = panicErr })
	if scriptErr == nil {
		return err
	}
	scriptErr.script = text
	if scriptErr.at >= 0 {
		scriptErr.at = max(scriptErr.at-len(syntaxCheckStart), 0)
	}
	return scriptErr
}

// globalResolveCache holds resolved results for scripts that have no associated entity. Unlike an entity's own
// scriptCache, which is only touched while recalculating that single entity, this may be reached from multiple
// goroutines, so all access is guarded by globalResolveMutex.
var (
	globalResolveMutex sync.Mutex
	globalResolveCache = make(map[scriptResolveKey]scriptResolveResult)
)

// DiscardGlobalResolveCache clears the global resolve cache, and with it the record of the failed resolutions that
// have been reported (see logScriptResolveFailure), so that a failure that persists is reported again after the next
// edit.
func DiscardGlobalResolveCache() {
	globalResolveMutex.Lock()
	defer globalResolveMutex.Unlock()
	clear(globalResolveCache)
	scriptResolveFailuresMutex.Lock()
	defer scriptResolveFailuresMutex.Unlock()
	clear(scriptResolveFailuresLogged)
}

// scriptResolveFailure identifies a failed resolution so that it is reported once; see logScriptResolveFailure.
type scriptResolveFailure struct {
	kind   string
	text   string
	result string
}

// maximumLoggedScriptResolveFailures bounds the record of reported failures; a library of broken data could otherwise
// grow it without limit. Reaching the bound starts the record over, which at worst repeats a report.
const maximumLoggedScriptResolveFailures = 256

// scriptResolveFailuresLogged records the failed resolutions reported since the global resolve cache was last
// discarded. Scripts resolve on more than one goroutine, so it is guarded by scriptResolveFailuresMutex.
var (
	scriptResolveFailuresMutex  sync.Mutex
	scriptResolveFailuresLogged = make(map[scriptResolveFailure]struct{})
)

// logScriptResolveFailure reports that a script's result could not be parsed as the given kind of value, unless the
// same failure has been reported since the global resolve cache was last discarded. A value that fails to resolve
// fails every time it is asked for, which for an equipment weight the sheet can't parse is once per draw of the
// sheet, and reporting it that often would fill the log with one line.
func logScriptResolveFailure(kind, result, text string) {
	key := scriptResolveFailure{kind: kind, text: text, result: result}
	scriptResolveFailuresMutex.Lock()
	if _, logged := scriptResolveFailuresLogged[key]; logged {
		scriptResolveFailuresMutex.Unlock()
		return
	}
	if len(scriptResolveFailuresLogged) >= maximumLoggedScriptResolveFailures {
		clear(scriptResolveFailuresLogged)
	}
	scriptResolveFailuresLogged[key] = struct{}{}
	scriptResolveFailuresMutex.Unlock()
	slog.Error("unable to resolve script result to a "+kind, "result", result, "script", text)
}

// scriptResolveErrorSuppression counts the active, possibly nested, SuppressScriptResolveErrorLogging calls. It is
// atomic since scripts resolve on more than one goroutine.
var scriptResolveErrorSuppression atomic.Int32

// SuppressScriptResolveErrorLogging runs f with the error logging that normally accompanies a failed script resolution
// (e.g. to a number or weight) suppressed. The item editors resolve partially-typed—and thus frequently invalid—scripts
// to build live previews as the user types, and logging every intermediate failure would flood the log. The suppression
// is process-wide, so failures on other goroutines while f runs go unlogged too.
func SuppressScriptResolveErrorLogging(f func()) {
	scriptResolveErrorSuppression.Add(1)
	defer scriptResolveErrorSuppression.Add(-1)
	f()
}

// scriptResolveErrorLoggingSuppressed reports whether failed-resolution error logging is currently suppressed.
func scriptResolveErrorLoggingSuppressed() bool {
	return scriptResolveErrorSuppression.Load() > 0
}

// intFromScript narrows a number supplied by a script to an int, saturating at the ends of the int range; NaN becomes
// 0. Go leaves the conversion of an out-of-range float64 to an integer implementation-defined, and the architectures
// GCS ships on disagree: arm64 saturates to MaxInt64 while amd64 produces MinInt64. goja performs exactly that
// conversion when it maps a JS number onto a Go int parameter — its own ToInteger saturates correctly, but the
// reflect-based ExportTo used for parameters does not — so a binding that takes an int would otherwise be handed a
// different value depending on the machine.
func intFromScript(value float64) int {
	switch {
	case math.IsNaN(value):
		return 0
	case value >= math.MaxInt:
		return math.MaxInt
	case value <= math.MinInt:
		return math.MinInt
	default:
		return int(value)
	}
}

// mustDefineGlobal defines a global binding that scripts may read but not replace. A plain Runtime.Set would create a
// writable global, which a script could overwrite (`dice = null`) for every script that later reused the pooled
// runtime.
func mustDefineGlobal(vm *goja.Runtime, name string, value any) {
	if err := vm.GlobalObject().DefineDataProperty(name, vm.ToValue(value), goja.FLAG_FALSE, goja.FLAG_FALSE,
		goja.FLAG_TRUE); err != nil {
		panic(errs.Newf("failed to set %s: %s", name, err.Error()))
	}
}

// mustSetMember sets a member on an existing object (e.g. adding a function to the built-in Math object). Unlike
// Runtime.Set, this sets a property on the object rather than creating a top-level global with a dotted name.
func mustSetMember(obj *goja.Object, name string, value any) {
	if err := obj.Set(name, value); err != nil {
		panic(errs.Newf("failed to set %s: %s", name, err.Error()))
	}
}

// ResolveText replaces each embedded <script>...</script> section in the text with the result of resolving it. An
// error in a section gives its position in the whole text.
func ResolveText(entity *Entity, selfProvider ScriptSelfProvider, text string) string {
	return resolveFieldText(entity, selfProvider, text, nil)
}

// resolveFieldText is ResolveText for the text a field's scripts run in, positioning an error in the text the field
// shows.
func resolveFieldText(entity *Entity, selfProvider ScriptSelfProvider, text string, field *scriptField) string {
	result, _ := resolveText(entity, selfProvider, text, field)
	return result
}

// resolveText is resolveFieldText, also returning true when any section could not produce a result.
func resolveText(entity *Entity, selfProvider ScriptSelfProvider, text string, field *scriptField) (result string,
	failed bool,
) {
	result = replaceScriptSections(text, func(before, script string) string {
		one, sectionFailed := resolveScriptAfter(entity, selfProvider, before, script, field)
		failed = failed || sectionFailed
		return one
	})
	return result, failed
}

// replaceScriptSections replaces each embedded <script>...</script> section in the text with what replace returns for
// its script, which it is handed along with the text ahead of the script, so that a position in the script can be given
// in the whole text.
func replaceScriptSections(text string, replace func(before, script string) string) string {
	// Most text holds no script, and the expression can't match any that doesn't hold the opening tag.
	if !strings.Contains(text, scriptStart) {
		return text
	}
	matches := embeddedScriptRegex.FindAllStringIndex(text, -1)
	if len(matches) == 0 {
		return text
	}
	var buffer strings.Builder
	pos := 0
	for _, match := range matches {
		bodyStart := match[0] + len(scriptStart)
		buffer.WriteString(text[pos:match[0]])
		buffer.WriteString(replace(text[:bodyStart], text[bodyStart:match[1]-len(scriptEnd)]))
		pos = match[1]
	}
	buffer.WriteString(text[pos:])
	return buffer.String()
}

// textFieldScripts returns what the script sections of a text field are resolved with: the text, along with the
// entity, self and field that runWith gives. Text with no script section needs none of those, and finding them costs
// an allocation and more for every row of every table, so runWith is only asked for when the text holds a section.
func textFieldScripts(text string, runWith func() (*Entity, ScriptSelfProvider, *scriptField)) (entity *Entity,
	self ScriptSelfProvider, result string, field *scriptField,
) {
	if strings.Contains(text, scriptStart) {
		entity, self, field = runWith()
	}
	return entity, self, text, field
}

// scriptField is the text a script field shows, along with the replacements and links nameable.ApplyLinked applies to
// it to make the text its scripts run in, so that an error can be positioned in the text shown.
type scriptField struct {
	shown        string
	replacements map[string]string
	links        map[string]string
}

// errorAt is errorAt for a script in the text the field's scripts run in, giving the position in the text the field
// shows. A nil field shows the text its scripts run in.
func (f *scriptField) errorAt(message string, at int, before, script string) string {
	if f == nil || at < 0 {
		return errorAt(message, at, before, script)
	}
	return message + " at " +
		shownPosition(f.shown[:nameable.SourceOffset(f.shown, f.replacements, f.links, len(before)+at)])
}

// textScriptError returns what stopped each script section in the text from producing a result (see scriptProblem),
// one per line and positioned in the whole text as the field shows it, or "" when nothing did.
func textScriptError(entity *Entity, selfProvider ScriptSelfProvider, text string, field *scriptField) string {
	var problems []string
	replaceScriptSections(text, func(before, script string) string {
		if _, problem := scriptProblem(entity, selfProvider, before, script, field); problem != "" {
			problems = append(problems, problem)
		}
		return ""
	})
	return strings.Join(problems, "\n")
}

// ResolveToNumber resolves the text to a fixed-point number. Text that already parses as a number is used directly;
// otherwise it is evaluated as Javascript and the result parsed as a number, yielding 0 if that fails.
func ResolveToNumber(entity *Entity, selfProvider ScriptSelfProvider, text string) fxp.Int {
	return resolveScriptAs(entity, selfProvider, text, fxp.FromString, "number")
}

// NumberScriptError returns what stops the text from resolving to a number as ResolveToNumber resolves it, or "" when
// nothing does. Without an entity, the script is only compiled, so only a syntax error is reported.
func NumberScriptError(entity *Entity, selfProvider ScriptSelfProvider, text string) string {
	return numberScriptError(entity, selfProvider, text, nil)
}

// numberScriptError is NumberScriptError for the text a field's scripts run in, positioning an error in the text the
// field shows.
func numberScriptError(entity *Entity, selfProvider ScriptSelfProvider, text string, field *scriptField) string {
	return valueScriptError(entity, selfProvider, text, fxp.FromString,
		i18n.Text("The script's result, %q, is not a number"), field)
}

// ResolveToWeight resolves the text to a weight, using defUnits for a value that carries no units. Text that already
// parses as a weight is used directly; otherwise it is evaluated as Javascript and the result parsed as a weight,
// yielding 0 if that fails.
func ResolveToWeight(entity *Entity, selfProvider ScriptSelfProvider, text string, defUnits fxp.WeightUnit) fxp.Weight {
	return resolveScriptAs(entity, selfProvider, text, weightParser(defUnits), "weight")
}

// weightScriptError is numberScriptError for ResolveToWeight.
func weightScriptError(entity *Entity, selfProvider ScriptSelfProvider, text string, defUnits fxp.WeightUnit,
	field *scriptField,
) string {
	return valueScriptError(entity, selfProvider, text, weightParser(defUnits),
		i18n.Text("The script's result, %q, is not a weight"), field)
}

// weightParser returns a parser of weights that uses defUnits for a value that carries no units.
func weightParser(defUnits fxp.WeightUnit) func(string) (fxp.Weight, error) {
	return func(s string) (fxp.Weight, error) { return fxp.WeightFromString(s, defUnits) }
}

// resolveScriptAs resolves the text to a T. Text that needs no script (see plainValue) is returned directly; otherwise
// it is evaluated as Javascript and the result handed to parse. A result that parse rejects yields the zero T, with an
// error logged unless logging is suppressed (see SuppressScriptResolveErrorLogging). kind names T in that log message.
func resolveScriptAs[T any](entity *Entity, selfProvider ScriptSelfProvider, text string, parse func(string) (T, error),
	kind string,
) T {
	if v, ok := plainValue(text, parse); ok {
		return v
	}
	result := ResolveScript(entity, selfProvider, text)
	v, err := parse(result)
	if err != nil {
		if !scriptResolveErrorLoggingSuppressed() {
			logScriptResolveFailure(kind, result, text)
		}
		var zero T
		return zero
	}
	return v
}

// plainValue returns the T the text stands for without running it as a script: the zero T for blank text, or what
// parse makes of the trimmed text. ok is false when the text has to be run as a script instead.
func plainValue[T any](text string, parse func(string) (T, error)) (value T, ok bool) {
	trimmed := strings.TrimSpace(text)
	if trimmed == "" {
		return value, true
	}
	if v, err := parse(trimmed); err == nil {
		return v, true
	}
	return value, false
}

// valueScriptError returns what stops the text from resolving to a T as resolveScriptAs resolves it, or "" when nothing
// does: what stopped its script from producing a result (see scriptProblem) or, when there is an entity to run it
// against, a result that parse rejects, described by notA, a format that takes the result. A problem is positioned in
// the text the field shows.
func valueScriptError[T any](entity *Entity, selfProvider ScriptSelfProvider, text string,
	parse func(string) (T, error), notA string, field *scriptField,
) string {
	if _, ok := plainValue(text, parse); ok {
		return ""
	}
	result, problem := scriptProblem(entity, selfProvider, "", text, field)
	if problem != "" || entity == nil {
		return problem
	}
	if _, err := parse(result); err != nil {
		return fmt.Sprintf(notA, result)
	}
	return ""
}

// scriptProblem returns the result of the script, which follows the text before it in the text the field's scripts run
// in, and what stopped it from producing one, positioned in the text the field shows, or "" for the problem when
// nothing did. This is the one place that decides what the checks of the script fields report. Without an entity, which
// is how library items and settings are shown, the script is only compiled, so only a syntax error is reported and the
// result is always "". With one, the script is resolved as the sheet resolves it, sharing the results the sheet caches,
// so whatever stopped it is reported, a timeout or a reference too deep included.
func scriptProblem(entity *Entity, selfProvider ScriptSelfProvider, before, script string,
	field *scriptField,
) (result, problem string) {
	if entity == nil {
		if err := scriptSyntaxError(script); err != nil {
			return "", field.errorAt(err.message, err.at, before, script)
		}
		return "", ""
	}
	resolved := resolveScriptResult(entity, selfProvider, script)
	if resolved.err {
		return "", field.errorAt(resolved.text, resolved.at, before, script)
	}
	return resolved.text, ""
}

const maximumAllowedResolvingDepth = 20

const entityScriptArgName = "entity"

// entitylessResolvingDepths guards entity-less script resolution against runaway or circular references. Entity-scoped
// resolution uses the entity's own scriptResolvingDepth field instead (see enterScriptResolution); only scripts with no
// associated entity (e.g. nodes in a standalone library file) fall back to this map, which holds the depth of every
// goroutine currently inside such a resolution, keyed by goroutine ID.
//
// The depth has to be per-goroutine, not process-wide: resolution recurses synchronously on the goroutine that started
// it, so a goroutine's own depth is the only measure of whether it is chasing a circular reference. Entity-less
// resolution happens on many goroutines at once (the deep search content cache parses library files on a worker per CPU
// while the UI thread draws library lists and editors), and a shared counter would add all of their depths together and
// refuse a resolution that had nothing to do with any of them -- a refusal that is then baked into that worker's cached
// search text. Go has no goroutine-local storage, so the key is the ID currentGoroutineID reads from the runtime;
// entries exist only while their goroutine is inside a resolution.
var (
	entitylessResolvingDepthsMutex sync.Mutex
	entitylessResolvingDepths      = make(map[uint64]int)
)

// globalAbandonedScripts counts the scripts abandoned during entity-less resolution; entity-scoped resolution uses the
// entity's own abandonedScripts field. Unlike the resolving depth this is deliberately process-wide, since only
// differences between two readings mean anything and counting another goroutine's abandonment is harmless (see
// anyScriptAbandonedDuring).
var globalAbandonedScripts atomic.Int64

// noteAbandonedScript records that a script was stopped before it could produce an answer.
func noteAbandonedScript(entity *Entity) {
	if entity != nil {
		entity.abandonedScripts++
		return
	}
	globalAbandonedScripts.Add(1)
}

// abandonedScripts returns the running count of scripts stopped before they could produce an answer. Only differences
// between two readings mean anything.
func abandonedScripts(entity *Entity) int64 {
	if entity != nil {
		return entity.abandonedScripts
	}
	return globalAbandonedScripts.Load()
}

// anyScriptAbandonedDuring runs f and reports whether any script was stopped before it could produce an answer while it
// ran. Callers about to store a value they computed from a script use this to decline to store one arrived at without
// the script's real result; see scriptResolveResult for why that matters.
//
// For a nil entity the count is the package-global one, so an entity-less resolution abandoned on another goroutine
// while f runs is reported here too. That costs the caller nothing beyond keeping the value it already had for one more
// pass, which is what it would have done had the abandonment been its own.
func anyScriptAbandonedDuring(entity *Entity, f func()) bool {
	before := abandonedScripts(entity)
	f()
	return abandonedScripts(entity) != before
}

// enterScriptResolution increments the appropriate recursion-depth counter and returns the new depth along with a
// function that restores it. Resolution recurses through the goja boundary on the calling goroutine (resolving one
// script can read a value whose own script must be resolved); tracking the depth per-entity, or per-goroutine when
// there is no entity, keeps that count accurate when unrelated resolutions run concurrently. An entity is only ever
// resolved on one goroutine at a time, so its field needs no locking.
func enterScriptResolution(entity *Entity) (depth int, leave func()) {
	if entity != nil {
		entity.scriptResolvingDepth++
		return entity.scriptResolvingDepth, func() { entity.scriptResolvingDepth-- }
	}
	id := currentGoroutineID()
	entitylessResolvingDepthsMutex.Lock()
	entitylessResolvingDepths[id]++
	depth = entitylessResolvingDepths[id]
	entitylessResolvingDepthsMutex.Unlock()
	return depth, func() {
		entitylessResolvingDepthsMutex.Lock()
		if entitylessResolvingDepths[id] > 1 {
			entitylessResolvingDepths[id]--
		} else {
			delete(entitylessResolvingDepths, id)
		}
		entitylessResolvingDepthsMutex.Unlock()
	}
}

// scriptExecTimeLimitOverride, when non-zero, takes the place of the per-script execution time limit from the general
// settings. Only SetScriptExecTimeLimitForTesting sets it.
var scriptExecTimeLimitOverride atomic.Int64

// SetScriptExecTimeLimitForTesting overrides the number of seconds a script may run before ResolveScript interrupts it;
// passing 0 restores the limit from the general settings. Users may only configure that limit between
// PermittedScriptExecTimeMin and PermittedScriptExecTimeMax, but some CI runners are slow enough that legitimate
// scripts exceed even the maximum. The override lives outside the settings so that nothing which validates them (see
// GeneralSettings.EnsureValidity) can quietly reset it.
func SetScriptExecTimeLimitForTesting(seconds fxp.Int) {
	scriptExecTimeLimitOverride.Store(int64(seconds))
}

// scriptExecTimeLimitMirror mirrors GlobalSettings().General.PermittedPerScriptExecTime. Scripts execute on background
// goroutines as well as the UI thread (the deep search content cache parses sheets and templates in the background),
// but the settings dialog mutates the GeneralSettings struct in place on the UI thread -- including wholesale copies of
// it on load and reset -- so reading the field from another goroutine is a data race. The UI thread publishes the value
// here instead via SyncScriptExecTimeLimit.
var scriptExecTimeLimitMirror atomic.Int64

// SyncScriptExecTimeLimit publishes the current GlobalSettings().General.PermittedPerScriptExecTime for use on any
// goroutine. GlobalSettings() calls this when the settings are first loaded; any code that changes the value afterward
// must call it again.
func SyncScriptExecTimeLimit() {
	syncScriptExecTimeLimit(GlobalSettings().General)
}

func syncScriptExecTimeLimit(s *GeneralSettings) {
	scriptExecTimeLimitMirror.Store(int64(s.PermittedPerScriptExecTime))
}

// scriptExecTimeLimit returns the number of seconds a script may run before it is interrupted.
func scriptExecTimeLimit() fxp.Int {
	if limit := scriptExecTimeLimitOverride.Load(); limit != 0 {
		return fxp.Int(limit)
	}
	GlobalSettings() // Makes sure the mirror has been initialized.
	return fxp.Int(scriptExecTimeLimitMirror.Load())
}

// ResolveScript evaluates the script text and returns its result, or a message describing why no result could be
// produced.
func ResolveScript(entity *Entity, selfProvider ScriptSelfProvider, text string) string {
	result, _ := resolveScript(entity, selfProvider, text)
	return result
}

// resolveScript is ResolveScript, also returning true when the text is a message describing why no result could be
// produced rather than the script's result.
func resolveScript(entity *Entity, selfProvider ScriptSelfProvider, text string) (result string, failed bool) {
	return resolveScriptAfter(entity, selfProvider, "", text, nil)
}

// resolveScriptAfter is resolveScript for a script that follows the given text, such as the text before a script
// section, in the text the field's scripts run in, so that an error gives its position in the text the field shows.
func resolveScriptAfter(entity *Entity, selfProvider ScriptSelfProvider, before, text string,
	field *scriptField,
) (string, bool) {
	resolved := resolveScriptResult(entity, selfProvider, text)
	if resolved.err {
		return field.errorAt(resolved.text, resolved.at, before, text), true
	}
	return resolved.text, false
}

// errorAt returns the message of an error that arose at the byte offset at in the script, which is shown after the text
// before it, followed by its position in the two together, or the message alone when at is negative.
func errorAt(message string, at int, before, script string) string {
	if at < 0 {
		return message
	}
	return message + " at " + shownPosition(before+script[:at])
}

// resolveScriptResult is resolveScript, giving what the resolution produced.
func resolveScriptResult(entity *Entity, selfProvider ScriptSelfProvider, text string) scriptResolveResult {
	depth, leave := enterScriptResolution(entity)
	defer leave()
	if depth > maximumAllowedResolvingDepth {
		noteAbandonedScript(entity)
		return scriptResolveResult{
			text: "script resolution exceeded maximum depth (possible circular reference)",
			at:   -1,
			err:  true,
		}
	}
	// A script run as the prerequisites being judged see the sheet, which is a script prerequisite of an item carrying
	// a grant or one giving an attribute's base or a pool's threshold as those prerequisites see them, sees the item
	// judged. Its result is kept apart from those of the runs that see the sheet otherwise, and only when the script
	// was stopped before it could answer, since what it reads leaves out what the sheet has at any other time, whereas
	// a script stopped once would almost certainly be stopped again (see Entity.discardCaches); see
	// ScriptPrereq.Evaluate and Entity.attributeForPrereqs.
	forPrereqs := entity != nil && entity.scriptsForPrereqs > 0
	if entity != nil && entity.judging != nil && !forPrereqs {
		// Any other script sees the sheet whole, since its result is kept for the rest of the pass; see
		// JudgingPrereqsOf.
		judging := entity.judging
		entity.judging = nil
		defer func() { entity.judging = judging }()
	}
	key := scriptResolveKey{id: selfProvider.ResolveID(), text: text}
	if entity != nil {
		key.currents = entity.scriptReadsCurrents()
		key.base = entity.atBase > 0
		key.untouched = entity.thresholdFeaturesLeftOut()
	}
	if forPrereqs {
		key.judged = entity.judging
	}
	if cached, exists := lookupResolvedScript(entity, key); exists {
		if cached.abandoned {
			// A cached abandonment has to be reported again, or only the first caller to ask for this script would know
			// not to trust what it got back.
			noteAbandonedScript(entity)
		}
		return cached
	}
	maxTime := scriptExecTimeLimit()
	args := []ScriptArg{{
		Name:  entityScriptArgName,
		Value: func(r *goja.Runtime) any { return newScriptEntity(r, entity) },
	}}
	if selfProvider.Provider != nil {
		args = append(args, ScriptArg{
			Name:  "self",
			Value: selfProvider.Provider,
		})
	}
	if entity != nil {
		list := entity.Attributes.List()
		for _, attr := range list {
			if def := attr.AttributeDef(); def != nil {
				if def.IsSeparator() {
					continue
				}
				args = append(args, ScriptArg{
					Name:  "$" + attr.AttrID,
					Value: func(r *goja.Runtime) any { return newScriptAttribute(r, attr) },
				})
			}
		}
	}
	var result string
	var err error
	xos.SafeCall(func() { result, err = runScript(fxp.SecondsToDuration(maxTime), text, args...) },
		func(panicErr error) { err = panicErr })
	resolved := scriptResolveResult{text: result, at: -1, err: err != nil}
	if err != nil {
		// No script code may run here to turn the error into text, since the runtime may already be running another
		// script and the timeout has been released; runScript has done that for any error that needs it.
		//nolint:errcheck // we don't care about the error value here, just the type
		if _, ok := errors.AsType[*goja.InterruptedError](err); ok {
			resolved.text = fmt.Sprintf("script execution timed out (limited to %v seconds)", maxTime)
			resolved.abandoned = true
			noteAbandonedScript(entity)
		} else if scriptErr, isScriptErr := errors.AsType[*scriptError](err); isScriptErr {
			resolved.text, resolved.at = scriptErr.message, scriptErr.at
		} else {
			resolved.text = err.Error()
		}
	}
	if !forPrereqs || resolved.abandoned {
		storeResolvedScript(entity, key, resolved)
	}
	return resolved
}

// scriptError is an error a script ran into. Its text is taken while the runtime the script ran on is still held, since
// taking it can run the script's own code; see runScript.
type scriptError struct {
	script  string
	message string
	// at is the byte offset in script of where the error arose, or -1 when the error gives no position.
	at int
}

// Error implements error, giving the error's position in the script.
func (e *scriptError) Error() string {
	return errorAt(e.message, e.at, "", e.script)
}

// scriptUnconvertibleThrow stands in for the text of a value a script threw whose conversion to text threw in turn.
const scriptUnconvertibleThrow = "script threw a value that cannot be shown as text"

// exceptionError returns the error for an exception raised while running the script text on vm. Turning a thrown object
// into text runs its code, so this must be called while vm is held and the timeout armed, and panics, as any code run
// there does, if that code is interrupted.
func exceptionError(vm *goja.Runtime, text string, ex *goja.Exception) *scriptError {
	message, named, ok := thrownText(vm, ex.Value())
	if !ok {
		message = scriptUnconvertibleThrow
	}
	var parts []string
	if named {
		parts = evalSyntaxErrorRegex.FindStringSubmatch(message)
	}
	if stack := ex.Stack(); len(stack) == 0 || stack[0].SrcName() != scriptEvalWrapperName {
		// A SyntaxError raised for code the script hands to an eval or Function ends with a position in that code, which
		// is not shown, so the position of the script's call is given instead.
		if parts != nil {
			message = parts[1]
		}
		return &scriptError{script: text, message: message, at: frameOffset(text, stack)}
	}
	// The eval that runs the script raised it, since the script won't compile, and its message ends with the position.
	if parts != nil {
		line, lineErr := strconv.Atoi(parts[2])
		column, columnErr := strconv.Atoi(parts[3])
		if lineErr == nil && columnErr == nil {
			return &scriptError{script: text, message: parts[1], at: gojaOffset(text, line, column, 0)}
		}
	}
	return &scriptError{script: text, message: message, at: -1}
}

// thrownText returns the text of a value a script threw, or false for ok if converting it threw in turn. An error whose
// message already starts with its name, as that of a SyntaxError goja raises for code that won't compile does, is not
// given the name twice, and named is true for it.
func thrownText(vm *goja.Runtime, value goja.Value) (text string, named, ok bool) {
	if vm.Try(func() { text = value.String() }) != nil {
		return "", false, false
	}
	if obj, isObj := value.(*goja.Object); isObj {
		var prefix string
		// A name or message that can't be read leaves the text as it is.
		if vm.Try(func() {
			if name, message := obj.Get("name"), obj.Get("message"); name != nil && message != nil {
				if p := name.String() + ": "; strings.HasPrefix(message.String(), p) {
					prefix = p
				}
			}
		}) == nil && prefix != "" {
			return strings.TrimPrefix(text, prefix), true, true
		}
	}
	return text, false, true
}

// compileError returns the error for one raised compiling the source made from the script text, of which start is
// the number of bytes ahead of the text.
func compileError(text string, start int, err error) error {
	syntaxErr, ok := errors.AsType[*goja.CompilerSyntaxError](err)
	if !ok {
		return err
	}
	at := -1
	if syntaxErr.File != nil {
		at = min(max(syntaxErr.Offset-start, 0), len(text))
	}
	return &scriptError{script: text, message: "SyntaxError: " + syntaxErr.Message, at: at}
}

// frameOffset returns the byte offset in the script text of the innermost of the stack's frames that lies in it, or -1
// when none does. Those are the frames of the function the script became, if it became one, and otherwise those of the
// eval that ran it; see compiledProgram. goja gives the code the script hands to an eval or Function the source name it
// gives the script, so in the second case the outermost frame of that name is the script's, as is each one further in
// up to the first that runs such code: one reached through a call of eval, which leaves a native frame unless the
// script calls eval by name, or one of a function Function made, which goja names "anonymous".
func frameOffset(text string, stack []goja.StackFrame) int {
	for i := range stack {
		if stack[i].SrcName() == scriptFunctionSourceName {
			pos := stack[i].Position()
			return gojaOffset(text, pos.Line, pos.Column, len(scriptFunctionStart))
		}
	}
	at := -1
	for i := len(stack) - 1; i >= 0; i-- {
		switch {
		case stack[i].SrcName() != scriptSourceName:
			if at >= 0 && stack[i].SrcName() == nativeSourceName && stack[i].FuncName() == "eval" {
				return at
			}
		case at >= 0 && (stack[i].FuncName() == "anonymous" || callsEvalByName(text, at)):
			return at
		default:
			pos := stack[i].Position()
			at = gojaOffset(text, pos.Line, pos.Column, 0)
		}
	}
	return at
}

// nativeSourceName is the source name goja gives the frame of a function implemented in Go.
const nativeSourceName = "<native>"

// callsEvalByName reports whether the byte offset in the script text, the position goja gives a frame that is making a
// call, is that of the arguments of a call of eval by name, which runs the code it is handed as a direct eval.
func callsEvalByName(text string, at int) bool {
	if at >= len(text) || text[at] != '(' {
		return false
	}
	before, found := strings.CutSuffix(strings.TrimRightFunc(text[:at], unicode.IsSpace), "eval")
	if !found {
		return false
	}
	r, _ := utf8.DecodeLastRuneInString(before)
	return before == "" || (r != '.' && r != '_' && r != '$' && r != '\\' && !unicode.IsLetter(r) && !unicode.IsDigit(r))
}

// gojaOffset returns the byte offset in the script text of a position goja gives, clamped to the text. goja ends a line
// at "\r\n", "\r", "\n", U+2028 or U+2029 and counts columns in bytes, both from 1; start is the number of bytes of the
// source compiled that are ahead of the text on its first line.
func gojaOffset(text string, line, column, start int) int {
	lineStart := 0
	for range line - 1 {
		i := strings.IndexAny(text[lineStart:], "\r\n\u2028\u2029")
		if i < 0 {
			return len(text)
		}
		lineStart += i
		if strings.HasPrefix(text[lineStart:], "\r\n") {
			lineStart += 2
		} else {
			_, size := utf8.DecodeRuneInString(text[lineStart:])
			lineStart += size
		}
	}
	if line == 1 {
		column -= start
	}
	return min(max(lineStart+column-1, 0), len(text))
}

// shownPosition returns, as "line:column", the position at the end of the given text as a text field shows it, where
// only "\n" ends a line and each character is a column, apart from those below a space other than tab, which it drops.
func shownPosition(text string) string {
	column := 1
	for _, ch := range text[strings.LastIndexByte(text, '\n')+1:] {
		if ch >= ' ' || ch == '\t' {
			column++
		}
	}
	return strconv.Itoa(strings.Count(text, "\n")+1) + ":" + strconv.Itoa(column)
}

// lookupResolvedScript returns a previously resolved result for the given key. Entity-scoped results live in the
// entity's own cache, only touched while recalculating that entity; entity-less results live in the package-global
// cache and are read under globalResolveMutex, unless the calling goroutine is inside ResolveApart, which keeps them
// apart, finding only an abandoned result there.
func lookupResolvedScript(entity *Entity, key scriptResolveKey) (scriptResolveResult, bool) {
	if entity != nil {
		cached, exists := entity.scriptCache[key]
		return cached, exists
	}
	apart := entitylessResultsApart()
	if apart != nil {
		if cached, exists := apart[key]; exists {
			return cached, true
		}
	}
	globalResolveMutex.Lock()
	defer globalResolveMutex.Unlock()
	cached, exists := globalResolveCache[key]
	if apart != nil && !cached.abandoned {
		return scriptResolveResult{}, false
	}
	return cached, exists
}

// storeResolvedScript records a resolved result for the given key. See lookupResolvedScript for where each is kept.
func storeResolvedScript(entity *Entity, key scriptResolveKey, result scriptResolveResult) {
	if entity != nil {
		entity.scriptCache[key] = result
		return
	}
	if apart := entitylessResultsApart(); apart != nil {
		apart[key] = result
		return
	}
	globalResolveMutex.Lock()
	defer globalResolveMutex.Unlock()
	globalResolveCache[key] = result
}

// ResolveApart returns what f returns, run with the results of the scripts it resolves kept apart from those resolved
// otherwise, so that it neither finds those nor leaves its own for anything else to find. For an entity, all of its
// caches are set aside while f runs (see Entity.DiscardCaches), so that whatever f reads is derived afresh and nothing
// it derives is kept; without one, the results of the scripts resolved without one on the calling goroutine are kept
// apart. Either way, a result recorded for a script that was stopped before it could produce one is still found, as a
// recalculation finds it between its passes. An editor reads a copy of the item it edits that holds its pending changes
// this way: the copy keeps the item's ID, which keys the results of the item's scripts along with their text.
func ResolveApart[T any](entity *Entity, f func() T) T {
	if entity != nil {
		defer entity.setCachesAside()()
	} else {
		defer keepEntitylessResultsApart()()
	}
	return f()
}

// entitylessApart holds, by goroutine ID, the results of the scripts resolved without an entity on each goroutine
// inside ResolveApart, which are kept from globalResolveCache, and entitylessApartScopes counts the ResolveApart calls
// in progress that put them there, so that a resolution needn't look while there are none. An entry is only reached
// from its own goroutine, but the map is reached from many, so access to it is guarded by entitylessApartMutex.
var (
	entitylessApartMutex  sync.Mutex
	entitylessApart       = make(map[uint64]map[scriptResolveKey]scriptResolveResult)
	entitylessApartScopes atomic.Int32
)

// keepEntitylessResultsApart keeps the results of the scripts resolved without an entity on the calling goroutine apart
// from globalResolveCache, in a fresh set, until the returned func is called, which discards them.
func keepEntitylessResultsApart() (restore func()) {
	id := currentGoroutineID()
	entitylessApartMutex.Lock()
	outer := entitylessApart[id]
	entitylessApart[id] = make(map[scriptResolveKey]scriptResolveResult)
	entitylessApartMutex.Unlock()
	entitylessApartScopes.Add(1)
	return func() {
		entitylessApartScopes.Add(-1)
		entitylessApartMutex.Lock()
		defer entitylessApartMutex.Unlock()
		if outer != nil {
			entitylessApart[id] = outer
		} else {
			delete(entitylessApart, id)
		}
	}
}

// entitylessResultsApart returns the results of the scripts resolved without an entity that are kept apart for the
// calling goroutine, or nil when it is not inside ResolveApart.
func entitylessResultsApart() map[scriptResolveKey]scriptResolveResult {
	if entitylessApartScopes.Load() == 0 {
		return nil
	}
	id := currentGoroutineID()
	entitylessApartMutex.Lock()
	defer entitylessApartMutex.Unlock()
	return entitylessApart[id]
}

// scriptSourceName is the source name goja gives the code an eval runs, such as a script that compiledProgram does not
// make a function.
const scriptSourceName = "<eval>"

// scriptEvalWrapperName is the source name of the code that evals a script, which lets exceptionError tell an error
// raised by the eval call from one raised by the script.
const scriptEvalWrapperName = "gcs-eval"

// evalSyntaxErrorRegex matches the text thrownText gives a SyntaxError goja raises for code an eval or Function won't
// compile, capturing the text without the position in that code it ends with and the line and column of that position.
var evalSyntaxErrorRegex = regexp.MustCompile(
	`(?s)^(SyntaxError: .*) at ` + regexp.QuoteMeta(scriptSourceName) + `:(\d+):(\d+)$`,
)

// scriptFunctionSourceName is the source name of the function a script with a top-level return becomes.
const scriptFunctionSourceName = "gcs-script"

// scriptFunctionStart is the code ahead of a script that becomes a function.
const scriptFunctionStart = "(function(){"

// compiledProgram returns the compiled program for the given script text, compiling and caching it on first use. The
// text is evaluated by an eval call inside an anonymous strict-mode function, so the script's value is that of its last
// expression and any variables it declares are confined to that function. A text that instead hands back its value
// with a top-level `return`, which eval rejects as a syntax error, becomes the body of that function, so its value is
// whatever it returns and is undefined if it runs off the end. This does not sandbox the script: strict mode only
// rejects assignment to undeclared names, so a script can still reach shared state via globalThis and the built-ins.
// Keeping the pooled runtimes clean is handled instead by freezeBuiltInsProgram and scriptVM.restoreGlobals.
func compiledProgram(text string) (*goja.Program, error) {
	if program := lookupCompiledProgram(text); program != nil {
		return program, nil
	}
	var name, src string
	start := 0
	if hasTopLevelReturn(text) {
		// The text starts on the wrapper's first line so that the lines of an error's position match the text; only
		// columns on that line are offset. A hashbang, which only the very start of a source may hold, becomes a line
		// comment of the same length. The program is compiled strict below, which makes the function strict too.
		body := text
		if strings.HasPrefix(body, "#!") {
			body = "//" + body[2:]
		}
		name = scriptFunctionSourceName
		start = len(scriptFunctionStart)
		src = scriptFunctionStart + body + "\n})();"
	} else {
		var err error
		if src, err = evalWrapperSource(text); err != nil {
			return nil, err
		}
		name = scriptEvalWrapperName
	}
	// Source maps are disabled as they are for the runtimes in the pool, since loading one reads a file or URL named by
	// the script. The eval form always parses, as the text is a string literal there; a syntax error in a function-body
	// text surfaces here instead, and is returned with its position in the text, as eval would have raised it.
	prg, err := goja.Parse(name, src, parser.WithDisableSourceMaps)
	if err != nil {
		return nil, compileError(text, start, err)
	}
	var program *goja.Program
	if program, err = goja.CompileAST(prg, true); err != nil {
		return nil, compileError(text, start, err)
	}
	return storeCompiledProgram(text, program), nil
}

// evalWrapperSource returns the code that evals the script text; see compiledProgram.
func evalWrapperSource(text string) (string, error) {
	jsBytes, err := jio.Marshal(text)
	if err != nil {
		return "", fmt.Errorf("failed to marshal script text: %w", err)
	}
	return "(function() { 'use strict'; return eval(" + string(jsBytes) + "); })();", nil
}

// illegalReturnMessage is the message goja's parser gives a `return` found outside of any function.
const illegalReturnMessage = "Illegal return statement"

// hasTopLevelReturn reports whether the text uses `return` outside of any function, the one thing a function body
// accepts that a script does not. The parser decides, so a return inside a nested function does not count. A text with
// other syntax errors as well still counts, so that compiling it as a function body reports those rather than the
// return.
func hasTopLevelReturn(text string) bool {
	_, err := parser.ParseFile(nil, "", text, 0, parser.WithDisableSourceMaps)
	list, ok := errors.AsType[parser.ErrorList](err)
	if !ok {
		return false
	}
	for _, e := range list {
		if e.Message == illegalReturnMessage {
			return true
		}
	}
	return false
}

// lookupCompiledProgram returns the cached program for the given text, or nil if there isn't one. A program found in
// the retiring generation is promoted into the current one so that it survives the next turnover.
func lookupCompiledProgram(text string) *goja.Program {
	scriptCacheMutex.Lock()
	defer scriptCacheMutex.Unlock()
	if program, ok := scriptCache[text]; ok {
		return program
	}
	if program, ok := oldScriptCache[text]; ok {
		addToScriptCache(text, program)
		return program
	}
	return nil
}

// storeCompiledProgram records the program compiled for the given text and returns the program the caller should use.
// That is the one already cached for the same text if another goroutine compiled and stored it while this caller was
// compiling, so that all callers share a single program instance.
func storeCompiledProgram(text string, program *goja.Program) *goja.Program {
	scriptCacheMutex.Lock()
	defer scriptCacheMutex.Unlock()
	if existing, ok := scriptCache[text]; ok {
		return existing
	}
	if existing, ok := oldScriptCache[text]; ok {
		addToScriptCache(text, existing)
		return existing
	}
	addToScriptCache(text, program)
	return program
}

// addToScriptCache adds an entry to the current generation of the script cache, retiring that generation first if it is
// already full. scriptCacheMutex must be held.
func addToScriptCache(text string, program *goja.Program) {
	if len(scriptCache) >= maximumCachedScriptPrograms {
		oldScriptCache = scriptCache
		scriptCache = make(map[string]*goja.Program, maximumCachedScriptPrograms)
	}
	scriptCache[text] = program
}

// runScript compiles and runs a script with the provided arguments, returning the string form of its result. A timeout
// of 0 or less means no timeout. The script text is evaluated as a JavaScript expression or sequence of statements (see
// compiledProgram), so its value is that of its last expression, unless it uses a top-level `return`, in which case its
// value is what it returns. The arguments are exposed as globals for the duration of the run and removed again
// afterwards. The result is converted to a string here, rather than by the caller, because that conversion can itself
// run script code — an object's `toString` or `valueOf` — which must happen while the runtime is still checked out of
// the pool and still covered by the timeout. So is the text of an error the script runs into, which is returned as a
// *scriptError; a timeout is returned as a *goja.InterruptedError.
func runScript(timeout time.Duration, text string, args ...ScriptArg) (string, error) {
	program, err := compiledProgram(text)
	if err != nil {
		return "", err
	}
	s, ok := vmPool.Get().(*scriptVM)
	if !ok {
		return "", errors.New("failed to get VM from pool")
	}
	vm := s.runtime
	globals := vm.GlobalObject()
	reusable := false
	defer func() {
		// Only return the VM to the pool if the run completed without panicking and every global it touched could be
		// restored. A panic (e.g. from a Go function invoked by the script) can leave the VM in an inconsistent state,
		// and a global that could not be removed would alter later scripts, so in either case the VM is discarded and
		// the pool creates a fresh one.
		if reusable && s.restoreGlobals() {
			vmPool.Put(s)
		}
	}()
	for _, arg := range args {
		if valueProvider, ok2 := arg.Value.(func(r *goja.Runtime) any); ok2 {
			var cachedResult goja.Value
			if err = globals.DefineAccessorProperty(arg.Name, vm.ToValue(func(_ goja.FunctionCall) goja.Value {
				if cachedResult == nil {
					cachedResult = vm.ToValue(valueProvider(vm))
				}
				return cachedResult
			}), nil, goja.FLAG_TRUE, goja.FLAG_TRUE); err != nil {
				return "", fmt.Errorf("failed to define accessor for argument %q: %w", arg.Name, err)
			}
			continue
		}
		if err = vm.Set(arg.Name, arg.Value); err != nil {
			return "", fmt.Errorf("failed to set argument %q: %w", arg.Name, err)
		}
	}
	if timeout > 0 {
		defer newScriptTimeout(vm, timeout).release()
	}
	// A returned error (a timeout interrupt or a script exception) leaves the VM reusable, as does a conversion that
	// throws, which Try unwinds; only a panic, such as that of a conversion that is interrupted, prevents reaching the
	// lines that say so and marks it as corrupt.
	value, err := vm.RunProgram(program)
	if err != nil {
		if ex, isEx := errors.AsType[*goja.Exception](err); isEx {
			err = exceptionError(vm, text, ex)
		}
		reusable = true
		return "", err
	}
	var result string
	if ex := vm.Try(func() { result = value.String() }); ex != nil {
		err = exceptionError(vm, text, ex)
		reusable = true
		return "", err
	}
	reusable = true
	return result, nil
}

// scriptLevel converts a computed level for consumption by a script, clamping it to 0 as the weapon wrapper does, so
// the fxp.Min sentinel stored for an uncomputable level is not handed to scripts as a nonsensical -922337203685477.
func scriptLevel(level Level) int {
	return level.Level.Max(0).AsInteger[int]()
}

// scriptRelativeLevel converts a computed relative level for consumption by a script. The relative level is meaningless
// when the level itself couldn't be computed, so report 0 rather than leaking a sentinel value.
func scriptRelativeLevel(level Level) int {
	if level.Level == fxp.Min || level.RelativeLevel == fxp.Min {
		return 0
	}
	return level.RelativeLevel.AsInteger[int]()
}

func callArgAsTrimmedString(call goja.FunctionCall, index int) string {
	return strings.TrimSpace(callArgAsString(call, index))
}

func callArgAsString(call goja.FunctionCall, index int) string {
	if arg := call.Argument(index); !goja.IsUndefined(arg) {
		return arg.String()
	}
	return ""
}

func scriptIff(condition bool, trueValue, falseValue any) any {
	if condition {
		return trueValue
	}
	return falseValue
}

func scriptSigned(value float64) string {
	return fxp.FromFloat(value).StringWithSign()
}

func scriptFormatNum(value float64, withCommas, withSign bool) string {
	v := fxp.FromFloat(value)
	if withSign {
		if withCommas {
			return v.CommaWithSign()
		}
		return v.StringWithSign()
	}
	if withCommas {
		return v.Comma()
	}
	return v.String()
}
