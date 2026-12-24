//go:build ruleguard

// Package lint has the project's own lint rules. golangci-lint runs them through
// gocritic's ruleguard, see .golangci.yml. They are read, never compiled into the
// server. The build tag hides them from go build, but not from go mod tidy, which
// must keep the dsl package in go.mod.
//
// golangci-lint does not notice a change to this file while its results are cached:
// run golangci-lint cache clean after editing it.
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
		`$_.Query($_, $_, $q, $*_)`,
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

// uncheckedError wants the error of fmt.Fprint, Fprintf, Fprintln and of a pipe's
// CloseWithError handled, or dropped on purpose with _ =. It is the same rule as
// Qodana's GoUnhandledErrorResult. errcheck finds the other calls, but it skips
// CloseWithError, and fmt.Fprint* to a bytes.Buffer, a strings.Builder or os.Stderr.
func uncheckedError(m dsl.Matcher) {
	m.Import("fmt")
	m.Import("io")

	m.Match(
		`fmt.Fprint($*_)`,
		`fmt.Fprintf($*_)`,
		`fmt.Fprintln($*_)`,
	).
		Where(m["$$"].Node.Parent().Is(`ExprStmt`)).
		Report(`unhandled error; check it, or drop it with _, _ = if the write can't fail or nothing can be done`)

	m.Match(`$pipe.CloseWithError($_)`).
		Where((m["pipe"].Type.Is(`*io.PipeWriter`) || m["pipe"].Type.Is(`*io.PipeReader`)) &&
			(m["$$"].Node.Parent().Is(`ExprStmt`) || m["$$"].Node.Parent().Is(`DeferStmt`))).
		Report(`unhandled error; it is always nil, so drop it with _ =`)
}

// nilSlice wants an empty slice declared as nil, which allocates nothing. It is the
// same rule as Qodana's GoPreferNilSlice. A nil slice is null in JSON: where the
// answer must be [], use make.
func nilSlice(m dsl.Matcher) {
	m.Match(
		`$x := []$t{}`,
		`var $x = []$t{}`,
	).
		Report(`declare it with var $x []$t, or with make([]$t, 0) if it must be [] in JSON`)
}

// deferClose wants whatever must be closed to be closed by a defer, returned, or kept
// in a field for someone who does it, right after the check of the error. No way out
// of the function can then leak it. It is a stricter form of Qodana's GoResourceLeak. Tests are
// exempt: they use t.Cleanup.
func deferClose(m dsl.Matcher) {
	m.Import("io")

	m.Match(
		`$f, $err := $_($*_); if $err != nil { $*_ }; $next`,
		`$f, $_, $err := $_($*_); if $err != nil { $*_ }; $next`,
	).
		Where(m["f"].Type.Implements(`io.Closer`) &&
			!m["next"].Text.Matches(`^(defer |return |\w+\.\w+ = )`) &&
			!m.File().Name.Matches(`_test\.go$`)).
		At(m["f"]).
		Report(`defer the Close of $f, or return it, right after checking $err`)
}

// savedTime wants the current time from db.Now, in UTC and in the microseconds that
// every database keeps: the answer with a time that was just saved is then the same as
// a later one. No other tool has this rule.
//
// It does not see time.Now() kept in a variable and changed to UTC later.
func savedTime(m dsl.Matcher) {
	m.Import("time")

	m.Match(`time.Now().UTC()`).
		Where(m.File().PkgPath.Matches(`/internal/modules/`) && !m.File().Name.Matches(`_test\.go$`)).
		Report(`use db.Now(), which has the precision that the databases keep`)
}

// noModTime wants content served from a module without the time of its file. Their URLs
// have the id of a book, which SQLite gives to the next one after a delete: if both files
// have the same time, a browser that asks with If-Modified-Since is told to keep the old
// one. An ETag made from the content or the uid tells them apart. No other tool has this
// rule.
//
// It does not see a Last-Modified header that is set by hand.
func noModTime(m dsl.Matcher) {
	m.Import("net/http")

	m.Match(`http.ServeContent($_, $_, $_, $time, $_)`).
		Where(!m["time"].Text.Matches(`^time\.Time\{\}$`) && m.File().PkgPath.Matches(`/internal/modules/`)).
		At(m["time"]).
		Report(`pass time.Time{} and set an ETag; another book can get this URL and have a file of the same time`)

	m.Match(`http.ServeFile($*_)`, `http.ServeFileFS($*_)`).
		Where(m.File().PkgPath.Matches(`/internal/modules/`)).
		Report(`use http.ServeContent with time.Time{} and an ETag; another book can get this URL and have a file of the same time`)
}

// limitWithoutLock wants the count behind a limit to come from a method that locks what it
// counts for, with a name that ends in ForUpdate. A count and an insert in one transaction
// do not keep another request out on Postgres and MySQL. No other tool has this rule.
//
// It goes by the names, so it does not see a count with another name, nor whether ForUpdate
// really locks, and first. The concurrent tests of the limits do.
func limitWithoutLock(m dsl.Matcher) {
	m.Match(
		`$n, $err := $f($*_); if $err != nil { $*_ }; if $n >= $_ { $*_ }`,
		`$n, $_, $err := $f($*_); if $err != nil { $*_ }; if $n >= $_ { $*_ }`,
	).
		Where(m["f"].Text.Matches(`\.Count\w*$`) && !m["f"].Text.Matches(`ForUpdate$`) &&
			!m.File().Name.Matches(`_test\.go$`)).
		At(m["f"]).
		Report(`another request can insert between this count and the insert; count with a ...ForUpdate method that locks the owner first`)
}

// logDuration wants the unit of a duration in the name of its field. slog.Duration writes
// 230.312µs as text, but 230312 as JSON: nanoseconds, which nothing says. Tests are exempt.
//
// It does not see a duration passed as a plain value, as in log.Info("m", "took", d).
func logDuration(m dsl.Matcher) {
	m.Import("log/slog")

	m.Match(`slog.Duration($name, $d)`).
		Where(!m.File().Name.Matches(`_test\.go$`)).
		Report(`use slog.Float64("..._ms", ...): in JSON, slog.Duration is nanoseconds without a unit`)
}

// noURLInLogs keeps the query string of a request out of the logs: it has the signature
// of a signed link, which opens the file for whoever reads the log. The route is in
// r.Pattern, and an error may add r.URL.Path.
//
// It looks at the text of the call that logs, or of log.With. It does not follow variables,
// nor see a URL inside an error.
func noURLInLogs(m dsl.Matcher) {
	m.Import("log/slog")

	const query = `\.(RequestURI|RawQuery|URL\.(String|Query|RequestURI|Redacted)\(|URL\s*[,)])`
	m.Match(`$log.$_($*_)`).
		Where((m["log"].Type.Is(`*slog.Logger`) || m["log"].Text.Matches(`^slog$`)) &&
			m["$$"].Text.Matches(query)).
		Report(`a query string can have the signature of a signed link; log r.Pattern or r.URL.Path`)
}
