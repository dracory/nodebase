package function

import (
	"context"
	"testing"
	"time"

	"github.com/dop251/goja"
	nodestore "github.com/dracory/nodestore"
)

// TestTopLevelFunctionDeclsParamSkip guards a regression where the
// parameter-list skipper never advanced on ordinary characters —
// `function f(){}` (empty params) spun forever inside global.set,
// hanging the whole function-node execution.
func TestTopLevelFunctionDeclsParamSkip(t *testing.T) {
	cases := map[string]int{
		"function uid(){ return 1; }":                 1,
		"function f(a, b){ return a + b; }":           1,
		"function f(a = 'x{y') { return a; }":         1,
		"function f(){}; function g(){ return f(); }": 2,
		"global.set('x', 1); return msg;":             0,
		"const re = /function fake() {/; return msg;": 1,
		"// function commented() {}\nreturn msg;":     0,
	}
	for src, want := range cases {
		got := topLevelDecls(src)
		if len(got) != want {
			t.Errorf("topLevelDecls(%q) = %d decls, want %d", src, len(got), want)
		}
	}
}

// TestTopLevelDeclsCapturesConst guards the strtotime regression:
// locutus-style ports keep their lookup tables in top-level const
// declarations that a stored function closes over.
func TestTopLevelDeclsCapturesConst(t *testing.T) {
	src := `const formats = {
  'F': 'Monday',
  'Y': [1970, 2038]
};
const reSpace = '[ \\t]+';
function strtotime(text, now) {
  var parsed, match, today, year, date, days, ranges, len, times, regex;
  regex = new RegExp(reSpace, 'gi');
  text = text.replace(regex, ' ');
  if (formats['F'] && match) { parsed = 1; }
  return formats;
}
global.set('strtotime', strtotime);`
	decls := topLevelDecls(src)
	if len(decls) != 3 {
		t.Fatalf("topLevelDecls = %d decls, want 3: %+v", len(decls), decls)
	}
	if decls[0].name != "formats" || decls[1].name != "reSpace" || decls[2].name != "strtotime" {
		t.Fatalf("decl names = %q, %q, %q", decls[0].name, decls[1].name, decls[2].name)
	}
	// Recompile through the same IIFE path contextStoredValue uses:
	// the returned function must see the const helpers.
	vm := goja.New()
	fv := contextStoredValue(vm, map[string]interface{}{
		contextFuncMarker:     decls[2].src,
		contextFuncHelpersKey: []interface{}{decls[0].src, decls[1].src, decls[2].src},
	})
	fn, ok := goja.AssertFunction(fv)
	if !ok {
		t.Fatal("recompiled value is not a function")
	}
	res, err := fn(goja.Undefined(), vm.ToValue("2024-01-02"))
	if err != nil {
		t.Fatalf("calling recompiled strtotime failed (helpers lost): %v", err)
	}
	if res == nil || goja.IsUndefined(res) || goja.IsNull(res) {
		t.Fatal("strtotime returned no value")
	}
}

// TestDeclaredFuncGlobalSet verifies the full path that hung in
// production: a script storing a top-level function declaration via
// global.set must complete and persist the function wrapper.
func TestDeclaredFuncGlobalSet(t *testing.T) {
	host := newFakeHost()
	n := NewFunctionNode(nodestore.NewNode("n1", "function").SetWorkflowID("wf"), &FunctionConfig{
		Func: "function uid(){ return 1; }\nglobal.set('uid', uid);\nreturn msg;",
	}, host)

	done := make(chan error, 1)
	go func() {
		_, err := n.Execute(context.Background(), nodestore.NewMessage())
		done <- err
	}()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Execute error: %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("Execute hung on global.set of a declared function")
	}

	v, ok, err := host.store.GetContext("global", "", "uid")
	if err != nil || !ok {
		t.Fatalf("uid not stored: ok=%v err=%v", ok, err)
	}
	m, ok := v.(map[string]interface{})
	if !ok {
		t.Fatalf("stored value is %T, want function wrapper map", v)
	}
	if m[contextFuncMarker] == "" {
		t.Fatal("stored wrapper missing function source marker")
	}
	helpers, ok := m[contextFuncHelpersKey].([]interface{})
	if !ok || len(helpers) == 0 {
		t.Fatal("stored wrapper missing helper declarations")
	}
}
