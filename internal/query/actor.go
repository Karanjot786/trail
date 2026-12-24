package query

// Actors. is_bot=1 marks every row that is not a person (bots and AI agents); a non-empty
// agent column marks the agents among them. People metrics stay people only unless the request asks
// for actor=all, which adds the agents (never the other bots).
const (
	ActorHuman = "human"
	ActorAll   = "all"
)

// actorCond is the row condition over events alias for p's actor. Both results are built
// from compile-time constants and the caller's alias (also a constant), never user input.
func actorCond(p Params, alias string) string {
	if p.Actor == ActorAll {
		return "(" + alias + ".is_bot=0 OR " + alias + ".agent<>'')"
	}
	return alias + ".is_bot=0"
}

// journeyCond keeps a person's own rows whether they are a person or an AI agent: a journey
// is one actor's history, so it never mixes the two. Visitors' visit totals use it too, so a
// row and its journey agree.
const journeyCond = "(e.is_bot=0 OR e.agent<>'')"

// Private visitors. A visitor counted without a cookie (private mode, and the default mode before
// consent) gets an id from the server: "p_" and 22 hex characters, made from a key that changes
// every day. So such an id is one person on one day: the same person is another id the next day,
// and nothing ties the two. The reports cannot undo that; they say how many of their people are
// private ids, so the reader knows which numbers add up days and which first visits are only the
// first of a day. A private id that identify() tied to a user is that user, not a private visitor.

// privateCond is true for an ev row (from base) of a private visitor.
const privateCond = "(NOT ident AND length(anon_id)=24 AND substr(anon_id,1,2)='p_')"

// privateID is privateCond for a person id and its identified flag.
func privateID(person string, identified bool) bool {
	return !identified && len(person) == 24 && person[:2] == "p_"
}

// peopleOnly is the actor condition of reports that never include agents (Live, online now,
// the main purchase currency).
func peopleOnly(alias string) string { return actorCond(Params{}, alias) }
