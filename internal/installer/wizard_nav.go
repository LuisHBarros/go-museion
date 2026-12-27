package installer

import (
	"context"
	"errors"
	"slices"
)

// The steps of the list at the left of the wizard.
const (
	stepFolder = iota
	stepDatabase
	stepData
	stepBooks
	stepImport
	stepNetwork
	stepAccount
	stepReview
	stepInstall
)

var stepNames = [...]string{"Folder", "Database", "Data", "Books", "Import", "Network", "Account", "Review", "Install"}

// backError and jumpError are how a screen says that the user goes elsewhere. They end the
// question function, and settings handles them: they never leave the form.
type backError struct{ screen int }

func (*backError) Error() string { return "back" }

type jumpError struct{ step int }

func (*jumpError) Error() string { return "to another step" }

// draft is what the user last made of a field that started as before.
type draft struct{ before, after string }

// navigator shows the screens of the question functions on the cards of the wizard. Those
// functions are plain sequential code, so going back runs a step again and passes over the
// screens before the wanted one, with the answers that were given to them.
type navigator struct {
	// ask puts a card to the user and waits for the answer.
	ask func(ctx context.Context, c card) (userChoice, error)
	// note is why the next card is asked again.
	note string
	// again means that the installation runs: there is no way back.
	again bool
	step  int
	// screen counts the screens of the present step, and screens those of each step that
	// was completed.
	screen, replay int
	screens        map[int]int
	// reached is the furthest step so far.
	reached int
	// jumped and skim take the user back to where they were after a change to one step:
	// the screens that were answered before, and still can be as they are, are not shown.
	jumped, skim bool
	drafts       map[string]draft
	answered     map[string]bool
}

func newNavigator(ask func(context.Context, card) (userChoice, error)) *navigator {
	return &navigator{ask: ask, screens: map[int]int{}, drafts: map[string]draft{}, answered: map[string]bool{}}
}

// begin starts a step. Outside the wizard, n is nil.
func (n *navigator) begin(step int, again bool) {
	if n == nil {
		return
	}
	if again {
		n.replay, n.skim, n.jumped = 0, false, false
	}
	n.step, n.again, n.screen = step, again, 0
}

// next says which step of settings comes after step i, which ended with err.
func (n *navigator) next(i int, err error) (int, error) {
	var back *backError
	var jump *jumpError
	switch {
	case errors.As(err, &back):
		return n.goBack(i, back.screen), nil
	case errors.As(err, &jump):
		if n != nil {
			n.replay, n.skim, n.jumped = 0, false, true
		}
		return jump.step - stepDatabase, nil
	case err != nil:
		return i, err
	}
	if n != nil {
		n.screens[n.step] = n.screen
		n.replay = 0
		n.skim, n.jumped = n.skim || n.jumped, false
	}
	return i + 1, nil
}

// goBack goes to the screen before: of this step, or the last one of the step before.
func (n *navigator) goBack(i, screen int) int {
	n.skim, n.jumped = false, false
	if screen > 0 {
		n.replay = screen - 1
		return i
	}
	n.replay = max(n.screens[stepDatabase+i-1]-1, 0)
	return max(i-1, 0)
}

func key(fd field) string { return fd.title + "\x00" + fd.help }

func present(fd field) string {
	switch {
	case fd.flag == nil:
		return *fd.value
	case *fd.flag:
		return "y"
	}
	return ""
}

func put(fd field, s string) {
	if fd.flag != nil {
		*fd.flag = s != ""
		return
	}
	*fd.value = s
}

// recall gives the fields what the user last typed in them, unless the program starts
// them differently now, and returns what they started with.
func (n *navigator) recall(fields []field) []string {
	before := make([]string, len(fields))
	for i, fd := range fields {
		before[i] = present(fd)
		if d, ok := n.drafts[key(fd)]; ok && d.before == before[i] {
			put(fd, d.after)
		}
		if fd.kind == choiceField && !slices.ContainsFunc(fd.options, func(o option) bool { return o.Value == *fd.value }) {
			*fd.value = fd.options[0].Value
		}
	}
	return before
}

// passes reports whether the screen needs not be shown again.
func (n *navigator) passes(fields []field) bool {
	for _, fd := range fields {
		if !n.answered[key(fd)] || !fd.valid() {
			return false
		}
	}
	return true
}

// show is the form's show in the wizard.
func (n *navigator) show(ctx context.Context, fields ...field) error {
	screen := n.screen
	n.screen++
	before := n.recall(fields)
	// With a problem to say, the screen is shown: passing over it could loop.
	if n.note == "" && (screen < n.replay || n.skim && n.passes(fields)) {
		return nil
	}
	answer, err := n.put(ctx, card{
		fields: fields,
		back:   !n.again && (screen > 0 || n.step > stepDatabase),
	})
	if err != nil {
		return err
	}
	for i, fd := range fields {
		n.drafts[key(fd)] = draft{before: before[i], after: present(fd)}
	}
	switch answer.kind {
	case chosenBack:
		return &backError{screen: screen}
	case chosenStep:
		return &jumpError{step: answer.step}
	}
	for _, fd := range fields {
		n.answered[key(fd)] = true
	}
	return nil
}

// review shows the summary. It returns nil to install.
func (n *navigator) review(ctx context.Context, a answers) error {
	n.skim, n.jumped, n.replay = false, false, 0
	answer, err := n.put(ctx, card{rows: summaryRows(a), back: true})
	switch {
	case err != nil:
		return err
	case answer.kind == chosenBack:
		return &backError{}
	case answer.kind == chosenStep:
		return &jumpError{step: answer.step}
	}
	return nil
}

// put fills in what every card has, and asks.
func (n *navigator) put(ctx context.Context, c card) (userChoice, error) {
	n.reached = max(n.reached, n.step)
	c.step, c.reached, c.again = n.step, n.reached, n.again
	c.note, n.note = n.note, ""
	answer, err := n.ask(ctx, c)
	if err == nil && answer.kind == chosenLeave {
		err = ErrCancelled
	}
	return answer, err
}
