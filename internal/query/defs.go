package query

import "errors"

// Shared SQL fragments and errors for the v3 reports (plan §0.6). Frozen after P0.
// The fragments are compile-time constants; user input never becomes SQL text.

const (
	// propsObj is an event's props for json_extract. Props that are empty or not JSON (an event
	// sent without properties is stored as '') read as {}; json_extract on them is an error.
	propsObj = "CASE WHEN json_valid(props) THEN props ELSE '{}' END"
	// purchaseWhere selects Purchase events (either capitalisation) that carry props. A Purchase
	// sent without props has no amount and no currency and is not a purchase on any screen.
	purchaseWhere = "type='event' AND name<>'' AND name IN ('Purchase','purchase') AND json_valid(props)"
	// amountMinorExpr is a purchase's amount (major units in props) in integer minor units ("minor" is a
	// hundredth of the main unit in every currency, also for JPY and KWD), clamped
	// to plus or minus 1e13 (a hundred thousand million in major units), so an absurd or infinite
	// amount cannot wreck a total. It is total: an amount that is missing or not a number is 0.
	amountMinorExpr = "CAST(coalesce(max(-1e13, min(1e13, round(coalesce(json_extract(" + propsObj + ",'$.amount'),0)*100))),0) AS INTEGER)"
	// currencyExpr is a purchase's ISO 4217 currency, USD when missing.
	currencyExpr = "upper(coalesce(nullif(json_extract(" + propsObj + ",'$.currency'),''),'USD'))"
)

// sumMinor adds minor-unit amounts. sum() fails the whole statement with "integer overflow" once
// the total passes 2^63; total() adds as floating point (exact below 2^53) and the result is
// held inside the int64 range.
func sumMinor(expr string) string {
	return "CAST(max(-9e18, min(9e18, total(" + expr + "))) AS INTEGER)"
}

var (
	// ErrNotImplemented is returned by the P0 stubs until their owner lands the query.
	ErrNotImplemented = errors.New("not implemented")
	// ErrNotFound is a generic 404 for funnels, goals and other ids.
	ErrNotFound = errors.New("not found")
	// ErrNeedSite is returned when site=all reaches a per-site report (400 "pick a site").
	ErrNeedSite = errors.New("pick a site")
)
