package query

import (
	"database/sql/driver"
	"strings"

	"modernc.org/sqlite"
)

// SQLite's lower() folds ASCII only, so "århus" would not find "Århus".
func init() {
	sqlite.MustRegisterDeterministicScalarFunction("trail_fold", 1, func(_ *sqlite.FunctionContext, a []driver.Value) (driver.Value, error) {
		s, _ := a[0].(string)
		return strings.ToLower(s), nil
	})
}

// labelExpr is personLabel in SQL, over a row with person and ident.
func labelExpr(t string) string {
	return "CASE WHEN " + t + ".ident THEN " + t + ".person ELSE 'Visitor '||upper(substr(" + t + ".person,1,4)) END"
}

// searchCond keeps rows whose shown columns, joined with spaces, contain p.Search (case ignored).
func searchCond(p Params, cols ...string) (string, []any) {
	for i, c := range cols {
		cols[i] = "coalesce(" + c + ",'')"
	}
	return "instr(trail_fold(" + strings.Join(cols, "||' '||") + "),?)>0", []any{strings.ToLower(p.Search)}
}
