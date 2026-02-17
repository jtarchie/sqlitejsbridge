// Package jsbridge registers JavaScript/TypeScript functions as SQLite custom
// functions. Write standard ES module exports and call [Register]:
//
//	export function slugify(s) { … }               → deterministic scalar
//	export const agg = {init:0, step:fn, done:fn}  → aggregate
//	export const nondeterministic = { random, now } → marks scalars as volatile
//
// Usage:
//
//	jsbridge.Register(code)                          // export names = SQL names
//	jsbridge.Register(code, jsbridge.WithPrefix("js_"))  // "upper" → "js_upper"
//
// Call Register BEFORE sql.Open — SQLite functions must be registered before
// any connection is opened.
package sqlitejsbridge

import (
	"database/sql/driver"
	"fmt"
	"log"
	"sync"
	"time"

	"github.com/dop251/goja"
	esbuild "github.com/evanw/esbuild/pkg/api"
	"modernc.org/sqlite"
)

const exportsGlobal = "__exports"

// Bridge holds a pool of goja JavaScript runtimes.
// Goja is NOT goroutine-safe, so each SQL call borrows a runtime from the
// pool and returns it when done.
type Bridge struct {
	pool      *sync.Pool
	bundledJS string
	prefix    string
}

// Option configures a [Bridge].
type Option func(*Bridge)

// WithPrefix adds a prefix to every registered SQL function name.
// For example, WithPrefix("js_") turns export "upper" into SQL function "js_upper".
func WithPrefix(p string) Option {
	return func(b *Bridge) { b.prefix = p }
}

// Register bundles ESM JavaScript/TypeScript via esbuild (ESM → IIFE),
// discovers exported functions, and registers them with SQLite.
// Call BEFORE [sql.Open].
func Register(jsCode string, opts ...Option) (*Bridge, error) {
	res := esbuild.Transform(jsCode, esbuild.TransformOptions{
		Format:     esbuild.FormatIIFE,
		GlobalName: exportsGlobal,
		Loader:     esbuild.LoaderTS,
	})
	if len(res.Errors) > 0 {
		return nil, fmt.Errorf("esbuild: %s", res.Errors[0].Text)
	}
	bundled := string(res.Code)

	rt := goja.New()
	if _, err := rt.RunString(bundled); err != nil {
		return nil, fmt.Errorf("bundled JS: %w", err)
	}

	b := &Bridge{bundledJS: bundled}
	for _, o := range opts {
		o(b)
	}
	b.pool = &sync.Pool{
		New: func() any {
			r := goja.New()
			r.RunString(b.bundledJS) //nolint:errcheck
			return r
		},
	}
	return b, b.discoverAndRegister(rt)
}

func (b *Bridge) getRuntime() *goja.Runtime   { return b.pool.Get().(*goja.Runtime) }
func (b *Bridge) putRuntime(rt *goja.Runtime) { b.pool.Put(rt) }

// ── Type conversion ──────────────────────────────────────────────────────────

func sqlToJS(rt *goja.Runtime, v driver.Value) goja.Value {
	if v == nil {
		return goja.Null()
	}
	return rt.ToValue(v)
}

func jsToSQL(v goja.Value) (driver.Value, error) {
	if v == nil || goja.IsNull(v) || goja.IsUndefined(v) {
		return nil, nil
	}
	switch x := v.Export().(type) {
	case int64, float64, bool, string, []byte, time.Time:
		return x, nil
	case int:
		return int64(x), nil
	case int32:
		return int64(x), nil
	case float32:
		return float64(x), nil
	default:
		return fmt.Sprint(x), nil
	}
}

// ── Auto-discovery ───────────────────────────────────────────────────────────

func (b *Bridge) discoverAndRegister(rt *goja.Runtime) error {
	exportsVal := rt.Get(exportsGlobal)
	if !defined(exportsVal) {
		return fmt.Errorf("no exports found")
	}
	exports := exportsVal.ToObject(rt)

	var nScalar, nAgg int

	// Collect names from the "nondeterministic" export group.
	ndSet := map[string]bool{}
	if nd := exports.Get("nondeterministic"); defined(nd) {
		for _, key := range nd.ToObject(rt).Keys() {
			ndSet[key] = true
		}
	}

	// Register top-level exports.
	for _, key := range exports.Keys() {
		if key == "default" || key == "nondeterministic" {
			continue
		}
		val := exports.Get(key)
		if !defined(val) {
			continue
		}
		sqlName := b.prefix + key

		// Aggregates — objects with {init, step, done}.
		if isAggregate(rt, val) {
			det := boolProp(val.ToObject(rt), "deterministic", true)
			if err := b.registerAggregate(sqlName, key, det); err != nil {
				return fmt.Errorf("aggregate %s: %w", key, err)
			}
			nAgg++
			continue
		}

		// Scalar functions — non-deterministic if listed in the nondeterministic group.
		if _, ok := goja.AssertFunction(val); ok {
			det := !ndSet[key]
			if err := b.registerScalar(sqlName, key, det); err != nil {
				return fmt.Errorf("scalar %s: %w", key, err)
			}
			nScalar++
		}
	}

	log.Printf("✓ Registered %d scalar + %d aggregate functions", nScalar, nAgg)
	return nil
}

func isAggregate(rt *goja.Runtime, val goja.Value) bool {
	obj := val.ToObject(rt)
	if obj == nil {
		return false
	}
	for _, prop := range []string{"init", "step", "done"} {
		if !defined(obj.Get(prop)) {
			return false
		}
	}
	_, stepOK := goja.AssertFunction(obj.Get("step"))
	_, doneOK := goja.AssertFunction(obj.Get("done"))
	return stepOK && doneOK
}

// ── Registration ─────────────────────────────────────────────────────────────

func (b *Bridge) registerScalar(sqlName, jsName string, deterministic bool) error {
	impl := func(_ *sqlite.FunctionContext, args []driver.Value) (driver.Value, error) {
		rt := b.getRuntime()
		defer b.putRuntime(rt)
		exports := rt.Get(exportsGlobal).ToObject(rt)
		fn, ok := goja.AssertFunction(exports.Get(jsName))
		if !ok {
			return nil, fmt.Errorf("function %q not found in exports", jsName)
		}
		jsArgs := make([]goja.Value, len(args))
		for i, a := range args {
			jsArgs[i] = sqlToJS(rt, a)
		}
		res, err := fn(goja.Undefined(), jsArgs...)
		if err != nil {
			return nil, fmt.Errorf("%s: %v", sqlName, err)
		}
		return jsToSQL(res)
	}

	if deterministic {
		return sqlite.RegisterDeterministicScalarFunction(sqlName, -1, impl)
	}
	return sqlite.RegisterScalarFunction(sqlName, -1, impl)
}

func (b *Bridge) registerAggregate(sqlName, jsName string, deterministic bool) error {
	factory := func(_ sqlite.FunctionContext) (sqlite.AggregateFunction, error) {
		rt := b.getRuntime()
		exports := rt.Get(exportsGlobal).ToObject(rt)
		obj := exports.Get(jsName).ToObject(rt)
		stepFn, _ := goja.AssertFunction(obj.Get("step"))
		doneFn, _ := goja.AssertFunction(obj.Get("done"))
		initVal := obj.Get("init")
		if !defined(initVal) {
			initVal = goja.Null()
		}
		return &jsAggregator{
			bridge: b, name: sqlName, rt: rt,
			stepFn: stepFn, doneFn: doneFn, acc: initVal,
		}, nil
	}

	return sqlite.RegisterFunction(sqlName, &sqlite.FunctionImpl{
		NArgs:         -1,
		Deterministic: deterministic,
		MakeAggregate: factory,
	})
}

// ── jsAggregator implements sqlite.AggregateFunction ─────────────────────────

type jsAggregator struct {
	bridge         *Bridge
	name           string
	rt             *goja.Runtime
	stepFn, doneFn goja.Callable
	acc            goja.Value
}

func (a *jsAggregator) Step(_ *sqlite.FunctionContext, args []driver.Value) error {
	jsArgs := make([]goja.Value, 1+len(args))
	jsArgs[0] = a.acc
	for i, v := range args {
		jsArgs[i+1] = sqlToJS(a.rt, v)
	}
	res, err := a.stepFn(goja.Undefined(), jsArgs...)
	if err != nil {
		return fmt.Errorf("%s.step: %v", a.name, err)
	}
	a.acc = res
	return nil
}

func (a *jsAggregator) WindowInverse(*sqlite.FunctionContext, []driver.Value) error { return nil }

func (a *jsAggregator) WindowValue(_ *sqlite.FunctionContext) (driver.Value, error) {
	res, err := a.doneFn(goja.Undefined(), a.acc)
	if err != nil {
		return nil, fmt.Errorf("%s.done: %v", a.name, err)
	}
	return jsToSQL(res)
}

func (a *jsAggregator) Final(_ *sqlite.FunctionContext) {
	if a.rt != nil {
		a.bridge.putRuntime(a.rt)
		a.rt = nil
	}
}

// ── Helpers ──────────────────────────────────────────────────────────────────

func defined(v goja.Value) bool { return v != nil && !goja.IsUndefined(v) }

func boolProp(obj *goja.Object, key string, fallback bool) bool {
	v := obj.Get(key)
	if !defined(v) {
		return fallback
	}
	if b, ok := v.Export().(bool); ok {
		return b
	}
	return fallback
}
