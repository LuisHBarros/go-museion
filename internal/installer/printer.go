package installer

import (
	"cmp"
	"io"
	"strings"

	"charm.land/lipgloss/v2"
)

const readme = "https://github.com/LuisHBarros/go-museion/tree/master/docs/reference"

// spines are three books on a shelf.
const spines = "▊▌▊"

// The styles of the printed text. lipgloss.Fprintln drops the colours where they cannot
// be shown: with NO_COLOR, or without a terminal.
var (
	titleStyle = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("5"))
	okStyle    = lipgloss.NewStyle().Foreground(lipgloss.Color("2"))
	badStyle   = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("1"))
	labelStyle = lipgloss.NewStyle().Bold(true).Width(14)
	boxStyle   = lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).Padding(0, 1)
)

// printer writes what the installer says between the questions.
type printer struct{ out io.Writer }

func newPrinter(out io.Writer) *printer { return &printer{out: out} }

func (p *printer) line(s string) {
	// Nothing can be done if the terminal cannot be written to.
	_, _ = lipgloss.Fprintln(p.out, s)
}

// busy says what is going on until the next step, fail or question.
func (p *printer) busy(s string) { p.line(s + " ...") }

// docker is where the output of docker goes.
func (p *printer) docker() io.Writer { return p.out }

func (p *printer) title(s string) { p.line("\n" + titleStyle.Render(s)) }

// step says that a step is done.
func (p *printer) step(s string) { p.line(okStyle.Render("✓") + " " + s) }

// fail says what went wrong, and below it what was printed about it, if anything.
func (p *printer) fail(problem, detail string) {
	p.line(badStyle.Render("✗ " + problem))
	if detail = strings.TrimRight(detail, "\n"); detail != "" {
		p.line(detail)
	}
}

// valueWidth is what an 80 column terminal has left beside a label, inside the box.
const valueWidth = 62

// row is a label and its value. A long value goes on under itself, so that the box of the
// summary stays whole.
func row(label, value string) string {
	return lipgloss.JoinHorizontal(lipgloss.Top, labelStyle.Render(label), lipgloss.Wrap(value, valueWidth, "/ "))
}

// summaryRow is one line of the summary. step is where it is changed, or stepFolder for
// what cannot be.
type summaryRow struct {
	step         int
	label, value string
}

// summaryRows are the answers as they are shown, never a password or a key.
func summaryRows(a answers) []summaryRow {
	rows := []summaryRow{
		{stepFolder, "Folder", a.Dir},
		{stepDatabase, "Database", databaseText(a.DB)},
		{stepData, "Data", cmp.Or(a.DataDir, "in a Docker volume")},
		{stepBooks, "Books", storageText(a.S3)},
	}
	if a.S3.enabled() {
		rows = append(rows, summaryRow{stepBooks, "Storage keys", keysText(a.S3)})
	}
	return append(rows,
		summaryRow{stepImport, "Import from", importText(a)},
		summaryRow{stepNetwork, "Address", "http://localhost:" + a.Port},
		summaryRow{stepNetwork, "HTTPS proxy", proxyText(a.Proxy)},
		summaryRow{stepAccount, "Account", a.Account.Username + " (" + a.Account.Email + ")"},
	)
}

// summary shows the answers in accessible mode.
func (p *printer) summary(a answers) {
	var rows []string
	for _, r := range summaryRows(a) {
		rows = append(rows, row(r.label, r.value))
	}
	p.title("Summary")
	p.line(boxStyle.Render(strings.Join(rows, "\n")))
}

func databaseText(db database) string {
	name := map[string]string{driverSQLite: "SQLite", driverPostgres: "PostgreSQL", driverMySQL: "MySQL"}[db.Driver]
	switch {
	case db.External:
		return name + " at " + db.Host + ":" + db.Port + ", database " + db.Name + ", user " + db.User
	case db.Driver == driverSQLite:
		return name
	}
	return name + ", started next to the server"
}

func importText(a answers) string {
	if a.ImportDir == "" {
		return "no folder"
	}
	every := map[string]string{
		noScan: "only when asked", "1h": "every hour", defaultInterval: "every 6 hours", "24h": "once a day",
	}[a.ScanInterval]
	return a.ImportDir + " (" + cmp.Or(every, "every "+a.ScanInterval) + ")"
}

func proxyText(proxy bool) string {
	if proxy {
		return "yes, on this computer"
	}
	return "no: only this computer can open the site"
}

// done says how to use and look after the installation. s3Problem, if not empty, says why
// the object storage could not be set up.
func (p *printer) done(a answers, s3Problem string) {
	port := cmp.Or(a.Port, defaultPort)
	rows := []string{row("Open", "http://localhost:"+port)}
	if a.Account.Username != "" {
		rows = append(rows, row("Sign in as", a.Account.Username))
	}
	rows = append(rows, row("Folder", a.Dir))
	p.title(spines + " go-museion is running")
	// No box around the commands below: they are to be copied.
	p.line(boxStyle.Render(strings.Join(rows, "\n")))
	if s3Problem != "" {
		p.line("")
		p.fail("The object storage could not be set up", s3Problem)
		p.line("If you still want it, " + s3ByHand + ".")
	}
	if a.Proxy {
		p.title("HTTPS proxy")
		p.line("Set up your reverse proxy so that it:\n" +
			"  - answers on HTTPS, with a certificate that browsers trust\n" +
			"  - passes the requests to 127.0.0.1:" + port + "\n" +
			"  - sets X-Forwarded-For to the client's address, or adds that address to it\n" +
			"For an example, see the TLS section of the documentation.\n" +
			"After `docker compose down`, run the installer again with this folder: the address\n" +
			"that the server sees the proxy with can change.")
	} else {
		p.line("Only this computer can open it.")
	}
	p.title("Later, in a terminal")
	p.line("  cd " + shellQuote(a.Dir) + `
  docker compose logs server      # see what it says
  docker compose stop             # stop it
  docker compose up -d            # start it again

To upgrade: back up, set MUSEION_VERSION in .env to the new version, and replace
compose.yaml, and whichever of compose.postgres.yaml, compose.mysql.yaml and
compose.rustfs.yaml the folder has, by those of the new release. Never replace
compose.override.yaml. Then
  docker compose pull && docker compose up -d
The documentation, with the backup guide and the TLS section, is at
  ` + readme)
}
