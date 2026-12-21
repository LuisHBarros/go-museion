//go:build ruleguard

// Package lint has the project's own lint rules. golangci-lint runs them through
// gocritic's ruleguard, see .golangci.yml. They are read, never compiled into the
// server. The build tag hides them from go build, but not from go mod tidy, which
// must keep the dsl package in go.mod.
package lint

import "github.com/quasilyte/go-ruleguard/dsl"

// deferCancel wants the cancel function of a new context deferred in the next
// statement, so that no way out of the function leaks it. It is the same rule as
// SonarCloud's go:S8188. A context that must outlive the function should be made by
// whoever waits for its end. Tests are exempt: they often cancel in the middle.
func deferCancel(m dsl.Matcher) {
	m.Import("context")
	m.Import("os/signal")

	m.Match(
		`$_, $cancel := context.WithCancel($*_); $next`,
		`$_, $cancel = context.WithCancel($*_); $next`,
		`$_, $cancel := context.WithTimeout($*_); $next`,
		`$_, $cancel = context.WithTimeout($*_); $next`,
		`$_, $cancel := context.WithDeadline($*_); $next`,
		`$_, $cancel = context.WithDeadline($*_); $next`,
		`$_, $cancel := signal.NotifyContext($*_); $next`,
		`$_, $cancel = signal.NotifyContext($*_); $next`,
	).
		Where(!m["next"].Text.Matches(`^defer \w+\(\)$`) && !m.File().Name.Matches(`_test\.go$`)).
		At(m["cancel"]).
		Report(`defer $cancel() right after creating the context`)
}

// constantSQL wants every query to be a constant, with the values bound to ?
// placeholders. It is like SonarCloud's go:S2077. gosec has the same check, but it
// only knows the types of database/sql, not db.Querier and db.Dialect.
//
// It does not follow variables: a query that is put together first and then passed
// to QueryContext by name is only seen if it goes through Rebind. Two places are
// exempt: platform/db, which gets its queries from the others, and the generic
// library.Repository, whose table and column names are constants in table.go. A
// query from db.Dialect.Upsert is fine too: it only has the names it is given.
func constantSQL(m dsl.Matcher) {
	m.Import("fmt")

	const message = `the query must be a constant; bind its values to ? placeholders`
	exempt := func(m dsl.Matcher) bool {
		return m.File().Name.Matches(`_test\.go$`) ||
			m.File().PkgPath.Matches(`/platform/db$`) ||
			m.File().PkgPath.Matches(`/modules/library$`) && m.File().Name.Matches(`^repository\.go$`)
	}

	m.Match(
		`$_.Rebind($q)`,
		`$_.InsertID($_, $_, $q, $*_)`,
		`$_.QueryRow($_, $_, $q, $*_)`,
		`$_.Exec($_, $_, $q, $*_)`,
	).
		Where(!m["q"].Const && !m["q"].Text.Matches(`^\w+(\.\w+)*\.Upsert\(`) && !exempt(m)).
		At(m["q"]).
		Report(message)

	m.Match(
		`$_.QueryContext($_, $q, $*_)`,
		`$_.QueryRowContext($_, $q, $*_)`,
		`$_.ExecContext($_, $q, $*_)`,
		`$_.PrepareContext($_, $q)`,
	).
		Where(!m["q"].Const && (m["q"].Node.Is(`BinaryExpr`) || m["q"].Text.Matches(`^fmt\.(Sprintf|Sprint)\(`)) && !exempt(m)).
		At(m["q"]).
		Report(message)
}
