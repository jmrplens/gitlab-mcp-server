// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package sdk

import (
	"cmp"
	"go/ast"
	"go/types"
	"maps"
	"slices"
	"strings"

	"golang.org/x/tools/go/packages"

	"github.com/jmrplens/gitlab-mcp-server/v3/cmd/audit_1to1/internal/shared"
)

// The reasons a call of toolutil.SendUnmodeledParams cannot be read, which
// R-PARAM reports instead of judging a wait it cannot place.
const (
	problemUncalled      = "the function is used other than in a call the walk reads, so nothing says what is sent through it"
	problemNotHanded     = "its option is not an argument of a client-go service method, so nothing says which request carries it"
	problemComputedKey   = "a key is not a constant"
	problemOutside       = "the params come from outside the function"
	problemHandedOn      = "the params are handed to another function, which may add to them"
	problemKeptElsewhere = "the params are kept under another name as well, which may add to them"
	problemUnreadable    = "the params are built in a way the walk does not read"
)

// keylessBuiltins are the builtins that take a map, add no key to it and give
// it no other name.
var keylessBuiltins = []string{"clear", "delete", "len"}

// UnmodeledSend is one call of toolutil.SendUnmodeledParams: the params a
// handler adds to the request a client-go method builds because no field of
// its options carries them. R-PARAM holds each to a wait and to the pinned
// client-go. A use of the function that is no call the walk reads is one as
// well, with nothing but its Problem.
type UnmodeledSend struct {
	// Site is the function that makes the call, spelled package.Function, or
	// the package variable whose value does.
	Site string
	// Method is the client-go method whose request carries the params,
	// spelled Service.Method, and empty when the option is handed to none.
	Method string
	// Params are the keys the call can add, sorted.
	Params []string
	// Problem says why the call cannot be read in full, and is empty for one
	// that is.
	Problem string
}

// unmodeledSends lists every call of toolutil.SendUnmodeledParams the tool
// packages make, and every other use of the function, sorted by site and
// method.
func unmodeledSends(pkgs []*packages.Package) []UnmodeledSend {
	var sends []UnmodeledSend
	for _, pkg := range pkgs {
		bodies := functionBodies(pkg)
		byObject := map[types.Object]funcBody{}
		for _, fn := range bodies {
			// A variable that holds a literal can be assigned another, so
			// only a function's own body says what a call of it returns.
			if _, isFunc := fn.object.(*types.Func); isFunc {
				byObject[fn.object] = fn
			}
		}
		called := map[*ast.Ident]bool{}
		for _, fn := range bodies {
			site := shared.ShortPackage(pkg.PkgPath) + "." + fn.name
			sends = append(sends, sendsIn(pkg.TypesInfo, byObject, fn, site, called)...)
		}
		for _, site := range uncalledUses(pkg, sendUnmodeledName, called) {
			sends = append(sends, UnmodeledSend{Site: site, Problem: problemUncalled})
		}
	}
	slices.SortStableFunc(sends, func(a, b UnmodeledSend) int {
		return cmp.Or(strings.Compare(a.Site, b.Site), strings.Compare(a.Method, b.Method))
	})
	return sends
}

// uncalledUses lists the site of each place of pkg that uses the toolutil
// function called name other than in the calls a walk of the function bodies
// read, whose names called holds. The function under another name, in a field,
// handed to a function, returned or converted is reached through a call that
// no longer names it, and a call inside a literal that no function body and no
// variable of the package holds whole is in no body such a walk is given.
func uncalledUses(pkg *packages.Package, name string, called map[*ast.Ident]bool) []string {
	var sites []string
	report := func(holder string, within ast.Node) {
		ast.Inspect(within, func(node ast.Node) bool {
			ident, isIdent := node.(*ast.Ident)
			if isIdent && !called[ident] && isToolutilFunc(pkg.TypesInfo.Uses[ident], name) {
				sites = append(sites, shared.ShortPackage(pkg.PkgPath)+"."+holder)
			}
			return true
		})
	}
	for _, file := range pkg.Syntax {
		for _, decl := range file.Decls {
			switch typed := decl.(type) {
			case *ast.FuncDecl:
				report(functionName(typed), typed)
			case *ast.GenDecl:
				for _, spec := range typed.Specs {
					// Only a variable's value can hold a function.
					values, _ := spec.(*ast.ValueSpec)
					if values == nil {
						continue
					}
					for i, value := range values.Values {
						report(values.Names[i].Name, value)
					}
				}
			}
		}
	}
	return sites
}

// sendsIn lists the calls one function makes, and marks in called the name
// each calls by. A call is read where it is an argument of a client-go service
// method, which is met before the call itself, so one met on its own is handed
// to nothing the walk can name.
func sendsIn(info *types.Info, byObject map[types.Object]funcBody, fn funcBody, site string, called map[*ast.Ident]bool) []UnmodeledSend {
	var sends []UnmodeledSend
	methodOf := map[*ast.CallExpr]string{}
	ast.Inspect(fn.body, func(node ast.Node) bool {
		call, isCall := node.(*ast.CallExpr)
		if !isCall {
			return true
		}
		sel, _ := ast.Unparen(call.Fun).(*ast.SelectorExpr)
		if method := serviceMethod(info, sel); method != nil {
			named, _ := shared.ClientGoServiceInterface(info.TypeOf(sel.X))
			for _, arg := range call.Args {
				if option, isOption := ast.Unparen(arg).(*ast.CallExpr); isOption {
					methodOf[option] = shared.ServiceName(named) + "." + method.Name()
				}
			}
		}
		if !isToolutilFunc(calledObject(info, call), sendUnmodeledName) {
			return true
		}
		called[calledIdent(call)] = true
		read := &paramsRead{info: info, byObject: byObject, keys: map[string]bool{}, problems: map[string]bool{}, results: map[resultOf]bool{}}
		reader := read.reader(fn, sentHere)
		reader.read(call.Args[0], 0)
		reader.finish()
		if methodOf[call] == "" {
			read.problems[problemNotHanded] = true
		}
		sends = append(sends, UnmodeledSend{
			Site: site, Method: methodOf[call],
			Params:  slices.Sorted(maps.Keys(read.keys)),
			Problem: strings.Join(slices.Sorted(maps.Keys(read.problems)), "; "),
		})
		return true
	})
	return sends
}

// paramsRead is what reading the params of one send has come to, whichever
// functions of the package they are built in.
type paramsRead struct {
	info     *types.Info
	byObject map[types.Object]funcBody
	keys     map[string]bool
	problems map[string]bool
	// results are the results of functions already read, which ends a function
	// that calls itself.
	results map[resultOf]bool
}

// resultOf is one result of a function, whose other results are read on their
// own.
type resultOf struct {
	function types.Object
	index    int
}

// sentHere is the result asked of the function that makes the send: the place
// of none, since the send takes the params from inside it. Every result that
// holds them is then another way out for the map.
const sentHere = -1

// paramsReader reads the keys an UnmodeledParams value can hold in one
// function: the keys of a literal, the ones assigned into a variable, and
// those of what a function of the same package returns, which a reader of its
// own reads. Whatever else it meets is a problem, so a key it cannot see is
// reported rather than missed.
type paramsReader struct {
	*paramsRead
	fn funcBody
	// asked is the place of the result a call of fn is read for, or sentHere.
	// The map read leaves fn there and nowhere else, or the caller holds it
	// under a second name this reading says nothing of.
	asked int
	// variables are the ones already read.
	variables map[*types.Var]bool
	// uses are the places that name a variable read, and accounted the ones
	// that give its map no other name.
	uses      []*ast.Ident
	accounted map[*ast.Ident]bool
}

// reader returns a reader of fn that has met no variable yet and adds what it
// finds to p.
func (p *paramsRead) reader(fn funcBody, asked int) *paramsReader {
	return &paramsReader{paramsRead: p, fn: fn, asked: asked, variables: map[*types.Var]bool{}, accounted: map[*ast.Ident]bool{}}
}

// read adds the keys of the value expr has, the result at index when expr is
// a call that returns several.
func (r *paramsReader) read(expr ast.Expr, index int) {
	switch typed := ast.Unparen(expr).(type) {
	case *ast.CompositeLit:
		for _, elt := range typed.Elts {
			// The elements of a map literal are key and value pairs, which
			// the compiler holds every one to.
			pair, _ := elt.(*ast.KeyValueExpr)
			r.addKey(pair.Key)
		}
	case *ast.Ident:
		r.account(typed)
		if r.info.Types[typed].IsNil() {
			return
		}
		r.readVariable(identVar(r.info, typed))
	case *ast.CallExpr:
		callee, isLocal := r.byObject[calledObject(r.info, typed)]
		if !isLocal {
			r.problems[problemUnreadable] = true
			return
		}
		from := resultOf{function: callee.object, index: index}
		if r.results[from] {
			return
		}
		r.results[from] = true
		called := r.reader(callee, index)
		called.readVariable(callee.signature.Results().At(index))
		called.finish()
	default:
		r.problems[problemUnreadable] = true
	}
}

// readReturns adds the keys of the value the function returns at index,
// whichever return it leaves by.
func (r *paramsReader) readReturns(index int) {
	ast.Inspect(r.fn.body, func(node ast.Node) bool {
		switch typed := node.(type) {
		case *ast.FuncLit:
			return false
		case *ast.ReturnStmt:
			r.readAssigned(typed.Results, index)
		}
		return true
	})
}

// readVariable adds what the function writes into variable, the first time it
// is met: each value it is assigned whole and each key assigned into it. One
// handed to another function may gain keys there, and one kept under another
// name may gain them through it, so each is a problem. What the variable holds
// besides is for [paramsReader.readOrigin] to say.
func (r *paramsReader) readVariable(variable *types.Var) {
	if r.variables[variable] {
		return
	}
	r.variables[variable] = true
	declared := false
	ast.Inspect(r.fn.body, func(node ast.Node) bool {
		switch typed := node.(type) {
		case *ast.AssignStmt:
			for i, target := range typed.Lhs {
				if r.readTarget(target, variable) {
					r.readAssigned(typed.Rhs, i)
				}
			}
		case *ast.IndexExpr:
			r.account(typed.X)
		case *ast.RangeStmt:
			r.account(typed.X)
			key, value := r.readTarget(typed.Key, variable), r.readTarget(typed.Value, variable)
			if key || value {
				// What a range hands over is held by the list it reads.
				r.problems[problemUnreadable] = true
			}
		case *ast.BinaryExpr:
			r.account(typed.X, typed.Y)
		case *ast.Ident:
			declared = declared || r.info.Defs[typed] == variable
			if identVar(r.info, typed) == variable {
				r.uses = append(r.uses, typed)
			}
		case *ast.ValueSpec:
			for i, name := range typed.Names {
				if r.info.Defs[name] == variable {
					r.readAssigned(typed.Values, i)
				}
			}
		case *ast.CallExpr:
			r.readHandedOn(typed, variable)
		}
		return true
	})
	r.readOrigin(variable, declared)
}

// readOrigin adds what variable can hold that no assignment in the function
// says, which is decided by what declares it and not by an assignment beside
// it: a parameter, a closure's as well, and a variable of the package hold
// what a caller or the rest of the package put there. A result of the function
// holds what each return hands it, and a closure's result the same of returns
// the walk does not follow. A result other than the one a call is read for
// hands the caller the same map a second time, where it can gain keys this
// call says nothing of. Any result of the function that makes the send is one:
// a closure it returns or a goroutine it starts can send the map once the
// caller has written to it. A local variable holds nothing else, but for the
// one a type switch binds, which no identifier declares.
func (r *paramsReader) readOrigin(variable *types.Var, declared bool) {
	switch variable.Kind() {
	case types.LocalVar:
		if !declared {
			r.problems[problemUnreadable] = true
		}
	case types.ResultVar:
		index := slices.Index(slices.Collect(r.fn.signature.Results().Variables()), variable)
		if index < 0 {
			r.problems[problemUnreadable] = true
			return
		}
		if r.asked != index {
			r.problems[problemKeptElsewhere] = true
		}
		r.readReturns(index)
	default:
		r.problems[problemOutside] = true
	}
}

// readTarget reads one target of an assignment or of a range: an element of
// variable adds its key, and variable itself is reported as assigned.
func (r *paramsReader) readTarget(target ast.Expr, variable *types.Var) (assigned bool) {
	if index, isIndex := ast.Unparen(target).(*ast.IndexExpr); isIndex && assignedVar(r.info, index.X) == variable {
		r.addKey(index.Index)
	}
	if assignedVar(r.info, target) != variable {
		return false
	}
	r.account(target)
	return true
}

// readAssigned adds the keys of the value at place i of an assignment or a
// return: the value written there, a result of the one call that fills every
// place, or, with no values, nothing.
func (r *paramsReader) readAssigned(values []ast.Expr, i int) {
	if len(values) == 0 {
		return
	}
	if i < len(values) {
		r.read(values[i], 0)
		return
	}
	r.read(values[0], i)
}

// readHandedOn reports a call that is handed variable whole, but for the send
// itself and for a builtin that is done with the map once it answers. Any
// other builtin keeps it: append in the list it answers, new behind the
// pointer, panic for the recover that ends it. Those account for nothing, so
// [paramsReader.finish] reports them.
func (r *paramsReader) readHandedOn(call *ast.CallExpr, variable *types.Var) {
	callee := calledObject(r.info, call)
	builtin, isBuiltin := callee.(*types.Builtin)
	if isBuiltin && !slices.Contains(keylessBuiltins, builtin.Name()) {
		return
	}
	r.account(call.Args...)
	if isBuiltin || isToolutilFunc(callee, sendUnmodeledName) {
		return
	}
	for _, arg := range call.Args {
		if assignedVar(r.info, arg) == variable {
			r.problems[problemHandedOn] = true
		}
	}
}

// account marks the places among exprs that name a variable and nothing more
// as ones that give its map no other name.
func (r *paramsReader) account(exprs ...ast.Expr) {
	for _, expr := range exprs {
		if ident, isIdent := ast.Unparen(expr).(*ast.Ident); isIdent {
			r.accounted[ident] = true
		}
	}
}

// finish reports a variable read that is also used where nothing accounts for
// it: assigned to a variable the reader does not follow, or kept in a struct,
// a list or a pointer. It runs once everything is read, since the place that
// hands one variable to another is accounted for when the other is read.
func (r *paramsReader) finish() {
	for _, use := range r.uses {
		if !r.accounted[use] {
			r.problems[problemKeptElsewhere] = true
		}
	}
}

// addKey adds one key, or reports one whose text only the run knows.
func (r *paramsReader) addKey(expr ast.Expr) {
	key := constantString(r.info, expr)
	if key == "" {
		r.problems[problemComputedKey] = true
		return
	}
	r.keys[key] = true
}
