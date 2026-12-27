package installer

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"runtime/debug"
	"strings"
	"sync"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/charmbracelet/x/term"
)

// card is one screen of questions, or the summary if it has rows.
type card struct {
	step, reached int
	fields        []field
	rows          []summaryRow
	// note is why it is asked again.
	note string
	// again means that the installation runs.
	again bool
	back  bool
	reply chan<- userChoice
}

// userChoice is what the user did with a card. With chosenNext the fields have the values.
type userChoice struct {
	kind choiceKind
	step int // of chosenStep
}

type choiceKind int

const (
	chosenNext choiceKind = iota
	chosenBack
	chosenStep
	chosenLeave
)

// The messages of the flow to the program.
type (
	cardMsg  struct{ card card }
	titleMsg string
	busyMsg  string
	stepMsg  string
	failMsg  struct{ problem, detail string }
	logMsg   []string
	// endMsg is the end of the flow.
	endMsg struct{}
)

// keptLines bounds the output of docker that is kept, and printedLines what of it is
// printed after a failure.
const (
	keptLines    = 200
	printedLines = 20
)

// clean removes what would move the cursor or change the terminal, and keeps the last
// text of a line that was written over itself.
func clean(line string) string {
	line = strings.TrimRight(ansi.Strip(line), "\r")
	line = line[strings.LastIndexByte(line, '\r')+1:]
	return strings.Map(func(r rune) rune {
		switch {
		case r == '\t':
			return ' '
		case r < ' ' || r >= 0x7f && r < 0xa0:
			return -1
		}
		return r
	}, line)
}

// event is something of the flow that stays on the terminal after the wizard.
type event struct {
	step, problem, detail string
}

// relay is the output of the flow in the wizard: it shows everything on the screen, and
// keeps what must be printed when the screen is gone. The fields are those of the flow's
// goroutine, to read only once that has ended.
type relay struct {
	send func(tea.Msg)

	mu       sync.Mutex
	events   []event
	tail     []string
	partial  string
	finished *answers
	problem  string // why the object storage could not be set up
}

var (
	_ output    = (*relay)(nil)
	_ io.Writer = (*relay)(nil)
)

func (r *relay) title(s string) { r.send(titleMsg(s)) }

func (r *relay) busy(s string) { r.send(busyMsg(s)) }

func (r *relay) step(s string) {
	r.mu.Lock()
	r.events = append(r.events, event{step: s})
	r.mu.Unlock()
	r.send(stepMsg(s))
}

func (r *relay) fail(problem, detail string) {
	lines := strings.Split(strings.TrimRight(detail, "\n"), "\n")
	for i := range lines {
		lines[i] = clean(lines[i])
	}
	detail = strings.Join(lines, "\n")
	r.mu.Lock()
	r.events = append(r.events, event{problem: problem, detail: detail})
	r.mu.Unlock()
	r.send(failMsg{problem, detail})
}

func (r *relay) done(a answers, s3Problem string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.finished, r.problem = &a, s3Problem
}

func (r *relay) docker() io.Writer { return r }

// Write takes the output of docker, line by line.
func (r *relay) Write(p []byte) (int, error) {
	r.mu.Lock()
	parts := strings.Split(r.partial+string(p), "\n")
	r.partial = parts[len(parts)-1]
	var lines []string
	for _, part := range parts[:len(parts)-1] {
		if line := clean(part); strings.TrimSpace(line) != "" {
			lines = append(lines, line)
		}
	}
	r.tail = lastLines(append(r.tail, lines...), printedLines)
	r.mu.Unlock()
	if len(lines) > 0 {
		r.send(logMsg(lines))
	}
	return len(p), nil
}

func lastLines(lines []string, n int) []string { return lines[max(len(lines)-n, 0):] }

// leave prints what must stay on the terminal once the wizard is gone.
func (r *relay) leave(p *printer, err error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	detailed := false
	for _, e := range r.events {
		if e.step != "" {
			p.step(e.step)
			continue
		}
		p.fail(e.problem, e.detail)
		detailed = detailed || e.detail != ""
	}
	// An error may say "see docker's message above".
	if err != nil && !detailed && len(r.tail) > 0 {
		p.line(strings.Join(r.tail, "\n"))
	}
	if err == nil && r.finished != nil {
		p.done(*r.finished, r.problem)
	}
}

// flow is the installation, which the wizard is the face of.
type flow func(ctx context.Context, ask questions, out output) error

// runWizard runs the flow with the wizard on the screen. The flow runs beside the program:
// its questions and output are messages to it, and the answers come back on a channel.
func runWizard(ctx context.Context, f *form, out io.Writer, work flow, options ...tea.ProgramOption) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	m := newModel(cancel)
	// The signals cancel ctx, which ends the flow, which ends the program: the handler of
	// bubbletea would end it first and leave the flow behind.
	program := tea.NewProgram(m, append([]tea.ProgramOption{tea.WithOutput(out), tea.WithoutSignalHandler()}, options...)...)

	screen := &relay{send: program.Send}
	f.wizard = newNavigator(func(ctx context.Context, c card) (userChoice, error) {
		if ctx.Err() != nil {
			return userChoice{}, ErrCancelled
		}
		answer := make(chan userChoice, 1)
		c.reply = answer
		program.Send(cardMsg{c})
		select {
		case a := <-answer:
			return a, nil
		case <-ctx.Done():
			return userChoice{}, ErrCancelled
		}
	})
	f.show = f.wizard.show

	ended := make(chan error, 1)
	go func() {
		var err error
		defer func() {
			// A panic here would leave the terminal as the wizard had it.
			if p := recover(); p != nil {
				err = fmt.Errorf("the installer crashed: %v\n%s", p, debug.Stack())
			}
			ended <- err
			program.Send(endMsg{})
		}()
		err = work(ctx, f, screen)
	}()

	_, runErr := program.Run()
	// If the program ended first, this ends the flow.
	cancel()
	err := <-ended
	if runErr != nil && !errors.Is(runErr, tea.ErrProgramPanic) && !m.ran {
		return fmt.Errorf("%w: %w", errNoTerminal, runErr)
	}
	screen.leave(newPrinter(out), err)
	return errors.Join(err, runErr)
}

// isTerminal reports whether w is a terminal.
func isTerminal(w io.Writer) bool {
	file, ok := w.(*os.File)
	return ok && term.IsTerminal(file.Fd())
}
