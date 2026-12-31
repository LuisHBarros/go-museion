package installer

import (
	"context"
	"errors"
	"io"
	"os"
	"strings"
	"sync/atomic"

	"charm.land/huh/v2"
	"github.com/charmbracelet/x/term"
)

// errNoTerminal is for input that is not a terminal, or that ended.
var errNoTerminal = errors.New("the installer needs a terminal")

// passwordTries bounds how often a password is asked again in accessible mode.
const passwordTries = 3

// form asks the questions: on the cards of the wizard, or, in accessible mode, as plain
// questions and answers that a screen reader can follow. The questions are the same code
// for both; only show differs.
type form struct {
	opts  Options
	print *printer
	// in is nil for stdin. Tests give another input.
	in  io.Reader
	out io.Writer
	// accessible is the plain question and answer mode of huh.
	accessible bool
	// show puts one screen of fields to the user. Tests replace it.
	show func(ctx context.Context, fields ...field) error
	// wizard is nil outside the wizard.
	wizard *navigator
}

var (
	_ questions       = (*form)(nil)
	_ updateQuestions = (*form)(nil)
)

func newForm(opts Options) *form {
	f := &form{
		opts:  opts,
		print: newPrinter(opts.Out),
		out:   opts.Out,
		// huh turns to accessible mode by itself for TERM=dumb.
		accessible: os.Getenv("ACCESSIBLE") != "" || os.Getenv("TERM") == "dumb",
	}
	f.show = f.run
	return f
}

// run asks the fields of one screen in accessible mode, and waits for them.
func (f *form) run(ctx context.Context, fields ...field) error {
	if ctx.Err() != nil {
		return ErrCancelled
	}
	screen := huh.NewForm(huh.NewGroup(f.huhFields(fields)...)).WithOutput(f.out)
	return f.runAccessible(ctx, screen)
}

// runAccessible runs a screen in accessible mode. There huh hides every error and does not
// watch ctx, so this notices itself that the input ended or that the user left.
func (f *form) runAccessible(ctx context.Context, screen *huh.Form) error {
	in := f.in
	if in == nil {
		in = os.Stdin
	}
	lines := &lineReader{r: in}
	var reader io.Reader = lines
	restore := func() {}
	// huh reads passwords from the file descriptor.
	if file, ok := in.(interface{ Fd() uintptr }); ok {
		reader = fileLineReader{lineReader: lines, fd: file.Fd}
		restore = echoRestorer(file.Fd())
	}
	screen.WithAccessible(true).WithTheme(huh.ThemeFunc(huh.ThemeBase)).WithInput(reader)

	done := make(chan error, 1)
	go func() {
		// huh panics if the input ends after an answer that is not on a list.
		defer func() {
			if recover() != nil {
				done <- errNoTerminal
			}
		}()
		done <- screen.Run()
	}()
	select {
	case <-ctx.Done():
		restore()
		return ErrCancelled
	case err := <-done:
		if err != nil || lines.ended.Load() {
			return errNoTerminal
		}
		return nil
	}
}

// echoRestorer returns what puts the terminal back as it is now: a password prompt that is
// left with Ctrl+C has turned off the echo of what is typed.
func echoRestorer(fd uintptr) func() {
	state, err := term.GetState(fd)
	if err != nil {
		return func() {} // not a terminal
	}
	return func() {
		// Nothing can be done if the terminal is gone.
		_ = term.Restore(fd, state)
	}
}

// lineReader reads one byte at a time, so that the scanner that huh makes for each question
// takes no more than its own line, and records that the input ended.
type lineReader struct {
	r     io.Reader
	ended atomic.Bool
}

func (l *lineReader) Read(p []byte) (int, error) {
	n, err := l.r.Read(p[:min(len(p), 1)])
	if err != nil {
		l.ended.Store(true)
	}
	return n, err //nolint:wrapcheck // the scanner looks for io.EOF itself
}

type fileLineReader struct {
	*lineReader
	fd func() uintptr
}

func (l fileLineReader) Fd() uintptr { return l.fd() }

// fieldKind is what a field takes: a line of text, a secret one, yes or no, or one of a
// list.
type fieldKind int

const (
	inputField fieldKind = iota
	secretField
	yesNoField
	choiceField
)

// field is one question on a screen.
type field struct {
	kind fieldKind
	question
	// value is where the text or the choice goes, flag the answer to yes or no.
	value *string
	flag  *bool
	// before is the value that the screen starts with.
	before  string
	options []option
	check   func(string) error
}

// option is one answer of a choice.
type option struct{ Key, Value string }

func newOption(label, value string) option { return option{Key: label, Value: value} }

// question is the text of one field.
type question struct {
	title, help string
}

// input asks for a line of text. The check sees it without the spaces around it.
func (f *form) input(q question, value *string, check func(string) error) field {
	return field{kind: inputField, question: q, value: value, before: *value, check: check}
}

// secret asks for text that is not shown.
func (f *form) secret(q question, value *string, check func(string) error) field {
	return field{kind: secretField, question: q, value: value, before: *value, check: check}
}

func (f *form) yesNo(q question, value *bool) field {
	return field{kind: yesNoField, question: q, flag: value}
}

func (f *form) choose(q question, value *string, options ...option) field {
	return field{kind: choiceField, question: q, value: value, before: *value, options: options}
}

// validate returns why the field cannot take s, or nil.
func (fd field) validate(s string) error {
	if fd.check == nil {
		return nil
	}
	if fd.kind == inputField {
		s = strings.TrimSpace(s)
	}
	return fd.check(s)
}

// valid reports whether the field can stay as it is.
func (fd field) valid() bool {
	return fd.value == nil || fd.validate(*fd.value) == nil
}

// label returns the title and description to give a field of huh. Accessible mode prints
// no description and no present value, so there both are part of the title.
func (f *form) label(q question, present string) (title, description string) {
	if !f.accessible {
		return q.title, q.help
	}
	if present != "" {
		present = " [" + present + "]"
	}
	return q.help + "\n" + q.title + present + ":", ""
}

// huhFields are the fields as huh, which has the accessible mode, takes them.
func (f *form) huhFields(fields []field) []huh.Field {
	all := make([]huh.Field, len(fields))
	for i, fd := range fields {
		all[i] = f.huhField(fd)
	}
	return all
}

func (f *form) huhField(fd field) huh.Field {
	switch fd.kind {
	case yesNoField:
		title, description := f.label(fd.question, "")
		return huh.NewConfirm().Title(title).Description(description).Value(fd.flag)
	case choiceField:
		title, description := f.label(fd.question, "")
		options := make([]huh.Option[string], len(fd.options))
		for i, o := range fd.options {
			options[i] = huh.NewOption(o.Key, o.Value)
		}
		return huh.NewSelect[string]().Title(title).Description(description).Options(options...).Value(fd.value)
	case secretField:
		title, description := f.label(fd.question, "")
		return huh.NewInput().Title(title).Description(description).Value(fd.value).
			EchoMode(huh.EchoModePassword).Validate(fd.validate)
	default:
		title, description := f.label(fd.question, fd.before)
		return huh.NewInput().Title(title).Description(description).Value(fd.value).
			Validate(func(s string) error {
				// In accessible mode Enter keeps the present value, but huh checks "".
				if f.accessible && s == "" {
					s = fd.before
				}
				return fd.validate(s)
			})
	}
}

// trim removes the spaces around what was typed.
func trim(values ...*string) {
	for _, v := range values {
		*v = strings.TrimSpace(*v)
	}
}
