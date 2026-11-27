// pkg/pack/compiler/symbol/table.go
package symbol

// SymbolTable is the goscape port of the compiler's SymbolTable.
//
// Outer map is keyed by SymbolType.Key(); inner map is keyed by the symbol's
// name as written. The compiler this pin runs (RuneScriptCompiler.jar) keys
// its table by the name itself — `symbols.put(type, symbol.name, symbol)`,
// `symbols.get(type, name)`, `symbols.column(name)` — and so a name in another
// case or with a blank in it is another name. The TypeScript compiler of the
// later pins lower-cases a config name and turns blanks into underscores
// before both insert and lookup; goscape had that rule here. RUN: the jar
// answers `def_obj $o = COINS;`, `def_obj $o = "bronze axe";` and
// `return(NULL);` with "'…' could not be resolved to a symbol."
// (testdata/vectors245.2 n-norm-00..21, p-null-upper); goscape compiled the
// first two and resolved the third to the npc_mode `null`.
type SymbolTable struct {
	parent  *SymbolTable
	symbols map[string]map[string]Symbol
	// order lists the outer keys of symbols in the order each first had a
	// symbol inserted. The compiler this pin runs (RuneScriptCompiler.jar)
	// keeps its symbols in a Guava HashBasedTable<SymbolType, String, Symbol>
	// — linked hash maps, rows in insertion order — and findAll walks
	// `symbols.column(name).values`: which of several same-named symbols
	// comes first — and so which one an identifier resolves to when no
	// type hint decides it — is the order the symbol types were first
	// loaded in.
	order []string
}

// NewSymbolTable returns a fresh SymbolTable optionally chained to parent.
// Mirrors TS constructor.
func NewSymbolTable(parent *SymbolTable) *SymbolTable {
	return &SymbolTable{parent: parent, symbols: map[string]map[string]Symbol{}}
}

// CreateSubTable returns a SymbolTable whose parent is this table.
// Mirrors TS createSubTable() (TS L93-95).
func (st *SymbolTable) CreateSubTable() *SymbolTable {
	return NewSymbolTable(st)
}

// Insert returns true iff the symbol was inserted. Returns false if the
// symbol already exists in this table OR any parent table. Mirrors TS
// SymbolTable.insert L28-46.
func (st *SymbolTable) Insert(t SymbolType, s Symbol) bool {
	key := s.SymbolName()
	outerKey := t.Key()

	// Walk the parent chain checking for collisions.
	for cur := st; cur != nil; cur = cur.parent {
		if inner, ok := cur.symbols[outerKey]; ok {
			if _, exists := inner[key]; exists {
				return false
			}
		}
	}

	inner, ok := st.symbols[outerKey]
	if !ok {
		inner = map[string]Symbol{}
		st.symbols[outerKey] = inner
		st.order = append(st.order, outerKey)
	}
	inner[key] = s
	return true
}

// Find returns the symbol matching (t, name), walking the parent chain.
// Mirrors TS SymbolTable.find L51-58.
func (st *SymbolTable) Find(t SymbolType, name string) Symbol {
	outerKey := t.Key()
	key := name
	for cur := st; cur != nil; cur = cur.parent {
		if inner, ok := cur.symbols[outerKey]; ok {
			if s, exists := inner[key]; exists {
				return s
			}
		}
	}
	return nil
}

// FindAll returns every Symbol matching name across all symbol-type kinds,
// walking the parent chain. Mirrors TS SymbolTable.findAll (L65-71) which
// collects from findAllIter without a kind filter.
//
// The result slice is fresh; mutating it does not affect the table.
func (st *SymbolTable) FindAll(name string) []Symbol {
	var out []Symbol
	st.findAllInto(name, &out)
	return out
}

// findAllInto walks the parent chain accumulating into out.
//
// The symbol types are visited in the order they were first inserted, as the
// jar's table is (see SymbolTable.order): the symbol loaders run in a fixed
// order (constant, loc, npc, obj, component, ...; setup.go, the same order as
// the jar's ServerScriptCompiler.setup), so the result is deterministic.
// Callers (visitGameVariableExpression, resolveSymbol in
// type_checking_expr.go) `break` on the first match. goscape used to sort the
// outer keys instead, which is deterministic too but not the jar's order:
// `shark`, an npc and an obj in the 245.2 content, resolved to the obj where
// the jar takes the npc.
func (st *SymbolTable) findAllInto(name string, out *[]Symbol) {
	for _, outerKey := range st.order {
		if s, ok := st.symbols[outerKey][name]; ok {
			*out = append(*out, s)
		}
	}
	if st.parent != nil {
		st.parent.findAllInto(name, out)
	}
}

// AsSymbolTableRef satisfies ast.SymbolTableRef.
func (*SymbolTable) AsSymbolTableRef() {}
