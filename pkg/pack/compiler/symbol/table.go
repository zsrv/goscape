// pkg/pack/compiler/symbol/table.go
package symbol

// SymbolTable is the goscape port of TS class SymbolTable.
//
// Outer map is keyed by SymbolType.Key(); inner map is keyed by the symbol's
// name exactly as it was given. The compiler this pin bundles,
// @lostcityrs/runescript 0.9.4, has no name normalisation (SymbolTable.ts:
// 20-68 at RuneScriptTS 497c0a3: `table.set(symbol.name, symbol)`,
// `table?.get(name)`): `COINS` does not find the obj `coins`, and `NULL` is
// an unresolved identifier, not the npc_mode `null`. The lower-casing and
// whitespace folding of Basic names came later (RuneScriptTS 9414fdb, in
// 0.9.6) and are not on this branch.
type SymbolTable struct {
	parent  *SymbolTable
	symbols map[string]map[string]Symbol
	// order lists the outer keys of symbols in the order each first had a
	// symbol inserted. The reference keeps its tables in a JavaScript Map
	// (`symbols = new Map`, SymbolTable in @lostcityrs/runescript 0.9.4),
	// whose iteration order is insertion order, and findAll walks
	// `this.symbols.values()`: which of several same-named symbols comes
	// first — and so which one an identifier without a type hint resolves
	// to — is decided by that order.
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
// The name is matched exactly, as in Find.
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
// reference's Map is (see SymbolTable.order): the symbol loaders run in a
// fixed order (constant, loc, npc, obj, component, ...; setup.go, the same
// order as the reference's), so the result is deterministic. Callers
// (visitGameVariableExpression, resolveSymbol in type_checking_expr.go)
// `break` on the first match. goscape used to sort the outer keys instead,
// which is deterministic too but not the reference's order: `bronze_axe`,
// an obj and a dbrow in the 225 content, resolved to the dbrow where the
// reference takes the obj.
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
