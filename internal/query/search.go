package query

import (
	"database/sql/driver"
	"encoding/json"
	"strings"

	"modernc.org/sqlite"

	"trail/internal/enrich"
)

// SQLite's lower() folds ASCII only, so "århus" would not find "Århus".
func init() {
	sqlite.MustRegisterDeterministicScalarFunction("trail_fold", 1, func(_ *sqlite.FunctionContext, a []driver.Value) (driver.Value, error) {
		s, _ := a[0].(string)
		return strings.ToLower(s), nil
	})
	sqlite.MustRegisterDeterministicScalarFunction("trail_path", 1, func(_ *sqlite.FunctionContext, a []driver.Value) (driver.Value, error) {
		s, _ := a[0].(string)
		return enrich.DecodePath(s), nil
	})
}

// labelExpr is personLabel in SQL, over a row with person and ident.
func labelExpr(t string) string {
	return "CASE WHEN " + t + ".ident THEN " + t + ".person ELSE 'Visitor '||upper(substr(" + t + ".person,1,4)) END"
}

// searchCond keeps rows whose shown columns, joined with spaces, contain p.Search (case ignored), and
// those of a country in p.SearchCountry.
func searchCond(p Params, cols ...string) (string, []any) {
	country := ""
	for i, c := range cols {
		if strings.HasSuffix(c, ".country") {
			country = c
		}
		cols[i] = "coalesce(" + c + ",'')"
	}
	cond, args := "instr(trail_fold("+strings.Join(cols, "||' '||")+"),?)>0", []any{strings.ToLower(p.Search)}
	if country != "" && len(p.SearchCountry) > 0 {
		codes, _ := json.Marshal(p.SearchCountry) // strings always encode
		cond, args = "("+cond+" OR "+country+" IN (SELECT value FROM json_each(?)))", append(args, string(codes))
	}
	return cond, args
}
