package installer

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/colorprofile"
	"github.com/charmbracelet/x/ansi"
)

// pilot plays the user of the wizard: it takes each card that the questions put up, and
// gives the model the messages that a terminal would.
type pilot struct {
	t     *testing.T
	m     *model
	clock time.Time
	plan  []visit
}

// visit is what is expected on a card, and what is done there.
type visit struct {
	shows string
	do    func(p *pilot)
}

func newPilot(t *testing.T, width, height int) *pilot {
	t.Helper()
	p := &pilot{t: t, clock: time.Unix(1000, 0)}
	p.m = newModel(func() {})
	p.m.now = func() time.Time { return p.clock }
	p.m.Init()
	p.send(tea.WindowSizeMsg{Width: width, Height: height})
	p.send(titleMsg("Install museion 1.2.3"))
	return p
}

// wizardForm is a form that asks on the cards of the pilot's wizard.
func (p *pilot) wizardForm() *form {
	f := newForm(formOptions(io.Discard))
	f.accessible = false
	f.wizard = newNavigator(p.ask)
	f.show = f.wizard.show
	p.t.Cleanup(func() {
		if len(p.plan) > 0 && !p.t.Failed() {
			p.t.Errorf("%d cards were not shown, the next is %q", len(p.plan), p.plan[0].shows)
		}
	})
	return f
}

func (p *pilot) ask(_ context.Context, c card) (userChoice, error) {
	t := p.t
	t.Helper()
	given := make(chan userChoice, 1)
	c.reply = given
	p.send(cardMsg{c})
	p.clock = p.clock.Add(time.Second)
	if len(p.plan) == 0 {
		t.Fatalf("one card too many:\n%s", p.view())
	}
	next := p.plan[0]
	p.plan = p.plan[1:]
	p.sees(next.shows)
	next.do(p)
	select {
	case r := <-given:
		return r, nil
	default:
		t.Fatalf("the card %q was not answered:\n%s", next.shows, p.view())
		return userChoice{}, nil
	}
}

func (p *pilot) send(msg tea.Msg) tea.Cmd {
	_, cmd := p.m.Update(msg)
	return cmd
}

func (p *pilot) key(code rune, mod tea.KeyMod) tea.Cmd {
	msg := tea.KeyPressMsg{Code: code, Mod: mod}
	if mod == 0 && code >= ' ' && code < tea.KeyExtended {
		msg.Text = string(code)
	}
	return p.send(msg)
}

func (p *pilot) keys(codes ...rune) {
	for _, c := range codes {
		p.key(c, 0)
	}
}

func (p *pilot) typeText(s string) { p.keys([]rune(s)...) }

// replace types s instead of what is in the focused line.
func (p *pilot) replace(s string) {
	p.key(tea.KeyEnd, 0)
	p.key('u', tea.ModCtrl)
	p.typeText(s)
}

func (p *pilot) view() string { return ansi.Strip(p.m.View().Content) }

func (p *pilot) sees(texts ...string) {
	p.t.Helper()
	view := p.view()
	for _, s := range texts {
		if !strings.Contains(view, s) {
			p.t.Fatalf("no %q in\n%s", s, view)
		}
	}
}

// find returns a place where the click hits id.
func (p *pilot) find(target string) (x, y int) {
	p.t.Helper()
	comp := p.m.compose()
	for y := range p.m.height {
		for x := range p.m.width {
			if comp.Hit(x, y).ID() == target {
				return x, y
			}
		}
	}
	p.t.Fatalf("nothing to click for %q in\n%s", target, p.view())
	return 0, 0
}

func (p *pilot) click(target string) tea.Cmd {
	p.t.Helper()
	x, y := p.find(target)
	p.send(tea.MouseMotionMsg{X: x, Y: y})
	cmd := p.send(tea.MouseClickMsg{X: x, Y: y, Button: tea.MouseLeft})
	p.send(tea.MouseReleaseMsg{X: x, Y: y, Button: tea.MouseLeft})
	return cmd
}

func enter(p *pilot) { p.keys(tea.KeyEnter) }

// through submits a card as it is.
func through(p *pilot) { p.click(idNext) }

func back(p *pilot) { p.keys(tea.KeyEscape) }

func install(p *pilot) { p.click(idNext) }

// defaultCards are the cards of an installation with every default, up to the summary.
func defaultCards() []visit {
	return []visit{
		{"SQLite", enter},
		{"Where to keep the data", enter},
		{"Where to keep the books", enter},
		{"Import books", enter},
		{"HTTPS proxy", through},
		{"Your user name", func(p *pilot) {
			p.typeText("robert")
			enter(p)
			p.typeText("r@example.com")
			enter(p)
		}},
		{"Password again", func(p *pilot) {
			p.typeText("hunter2-pw")
			enter(p)
			p.typeText("hunter2-pw")
			enter(p)
		}},
	}
}

func wantDefaults(a answers) answers {
	a.DB.Driver, a.ScanInterval, a.Account = driverSQLite, noScan, scriptedAccount
	return a
}

func TestWizardDefaults(t *testing.T) {
	for _, size := range [][2]int{{60, 20}, {80, 24}, {100, 30}, {140, 45}} {
		p := newPilot(t, size[0], size[1])
		p.plan = append(defaultCards(), visit{"Nothing is written yet", install})
		a := startAnswers(t)
		want := wantDefaults(a)
		if err := p.wizardForm().settings(t.Context(), &a); err != nil {
			t.Fatal(err)
		}
		if a != want {
			t.Errorf("%v: got %+v", size, a)
		}
	}
}

func TestWizardBackKeepsWhatWasTyped(t *testing.T) {
	p := newPilot(t, 100, 30)
	cards := defaultCards()
	// From the password back to the name, to the port, and forward again.
	p.plan = slices.Concat(cards[:6], []visit{
		{"Password again", func(p *pilot) {
			p.typeText("half")
			back(p)
		}},
		{"Your user name", func(p *pilot) {
			p.sees("robert", "r@example.com")
			p.click(idBack)
		}},
		{"HTTPS proxy", func(p *pilot) {
			p.replace("1")
			back(p)
		}},
		{"Import books", enter},
		{"HTTPS proxy", func(p *pilot) {
			// The port that was typed and not confirmed is still there.
			if got := p.m.inputs[0].Value(); got != "1" {
				p.t.Errorf("port %q", got)
			}
			p.replace(freePort(p.t))
			through(p)
		}},
		{"Your user name", enter1},
		{"Password again", func(p *pilot) {
			// The half typed password was kept too.
			p.replace("hunter2-pw")
			p.keys(tea.KeyTab)
			p.replace("hunter2-pw")
			enter(p)
		}},
		{"Nothing is written yet", back},
		{"Password again", through},
		{"Nothing is written yet", install},
	})
	a := startAnswers(t)
	if err := p.wizardForm().settings(t.Context(), &a); err != nil {
		t.Fatal(err)
	}
	if a.Account != scriptedAccount {
		t.Errorf("account %+v", a.Account)
	}
}

// enter1 presses Enter on both fields of a card.
func enter1(p *pilot) {
	enter(p)
	enter(p)
}

func TestWizardFromTheSummaryAndBack(t *testing.T) {
	p := newPilot(t, 100, 30)
	data := filepath.Join(t.TempDir(), "data")
	p.plan = append(defaultCards(), []visit{
		{"Nothing is written yet", func(p *pilot) {
			p.sees("in a Docker volume", "robert (r@example.com)")
			p.click(id(idRow, 2))
		}},
		{"Where to keep the data", func(p *pilot) {
			p.keys(tea.KeyDown)
			enter(p)
		}},
		{"Data folder", func(p *pilot) {
			p.replace(data)
			enter(p)
		}},
		// What was answered before, and still holds, is not asked again.
		{"Nothing is written yet", func(p *pilot) {
			p.sees(data)
			p.keys(tea.KeyTab, tea.KeyTab)
			// From Cancel to the database line, and Enter on it.
			enter(p)
		}},
		{"SQLite", func(p *pilot) {
			p.click(id(idOption, 0) + ":3")
			through(p)
		}},
		// A new question is asked.
		{"Database server address", enter1},
		{"Database name", func(p *pilot) {
			p.keys(tea.KeyTab, tea.KeyTab)
			p.typeText("db-secret")
			enter(p)
		}},
		{"Nothing is written yet", func(p *pilot) {
			p.sees("PostgreSQL at localhost:5432")
			if strings.Contains(p.view(), "db-secret") || strings.Contains(p.view(), "hunter2-pw") {
				p.t.Error("the summary shows a password")
			}
			p.click(idCancel)
		}},
	}...)
	a := startAnswers(t)
	want := a
	if err := p.wizardForm().settings(t.Context(), &a); !errors.Is(err, ErrCancelled) || a != want {
		t.Errorf("%v, %+v", err, a)
	}
}

func TestWizardStepList(t *testing.T) {
	p := newPilot(t, 100, 30)
	cards := defaultCards()
	p.plan = slices.Concat(cards[:3], []visit{
		{"Import books", func(p *pilot) {
			p.click(id(idStep, stepDatabase))
		}},
		{"SQLite", through},
		// It comes back to where the user was.
		{"Import books", func(p *pilot) {
			if p.m.jumpable(stepImport) || p.m.jumpable(stepFolder) || !p.m.jumpable(stepData) {
				p.t.Error("wrong steps can be clicked")
			}
			p.send(tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl})
		}},
	})
	a := startAnswers(t)
	if err := p.wizardForm().settings(t.Context(), &a); !errors.Is(err, ErrCancelled) {
		t.Error(err)
	}
}

func TestWizardChecksFields(t *testing.T) {
	p := newPilot(t, 80, 24)
	dir := filepath.Join(t.TempDir(), "museion")
	p.plan = []visit{{"Installation folder", func(p *pilot) {
		p.replace("")
		enter(p)
		p.sees("✗ ")
		if p.m.card == nil || p.m.errs[0] == "" {
			p.t.Fatal("an empty folder was taken")
		}
		p.send(tea.PasteMsg{Content: dir})
		if p.m.errs[0] != "" {
			p.t.Error("the error stays on a good value:", p.m.errs[0])
		}
		through(p)
	}}}
	var a answers
	if err := p.wizardForm().folder(t.Context(), &a, ""); err != nil {
		t.Fatal(err)
	}
	if a.Dir != dir {
		t.Errorf("Dir = %q", a.Dir)
	}
}

func TestWizardPasswords(t *testing.T) {
	p := newPilot(t, 80, 24)
	p.plan = []visit{
		{"Your user name", func(p *pilot) {
			p.typeText("robert")
			// Leaving a field checks it.
			p.keys(tea.KeyTab, tea.KeyTab)
			p.sees("too short")
			p.click(id(idField, 1))
			p.typeText("r@example.com")
			through(p)
		}},
		{"Password again", func(p *pilot) {
			p.typeText("hunter2-pw")
			p.keys(tea.KeyTab)
			p.typeText("other-pw")
			through(p)
			p.sees("not the same", "••••••••")
			if view := p.view(); strings.Contains(view, "hunter2-pw") || strings.Contains(view, "other-pw") {
				p.t.Error("a password is shown")
			}
			p.replace("hunter2-pw")
			through(p)
		}},
	}
	var a answers
	f := p.wizardForm()
	f.wizard.begin(stepAccount, true)
	if err := f.askAccount(t.Context(), &a); err != nil {
		t.Fatal(err)
	}
	if a.Account != scriptedAccount {
		t.Errorf("%+v", a.Account)
	}
}

// chose returns what the user did with a card, without waiting for it: a card that was
// not answered fails the test instead of hanging it.
func chose(t *testing.T, given chan userChoice) userChoice {
	t.Helper()
	select {
	case c := <-given:
		return c
	default:
		t.Fatal("the card was not answered")
		return userChoice{}
	}
}

// choiceCard puts up a card with a list and a yes or no, and returns where the answers
// go and the channel of the answer.
func choiceCard(p *pilot, step, n int) (choice *string, flag *bool, given chan userChoice) {
	choice, flag = new(string), new(bool)
	*choice = "0"
	f := &form{}
	var options []option
	for i := range n {
		options = append(options, newOption("choice number "+id("", i)+" (with a remark)", id("", i)))
	}
	given = make(chan userChoice, 1)
	p.send(cardMsg{card{
		step: step, reached: step, back: true, note: "it did not work", reply: given,
		fields: []field{
			f.choose(question{title: "Pick one", help: "One of these."}, choice, options...),
			f.yesNo(question{title: "Sure?", help: "Really."}, flag),
		},
	}})
	p.clock = p.clock.Add(time.Second)
	return choice, flag, given
}

func TestWizardMouse(t *testing.T) {
	p := newPilot(t, 100, 30)
	choice, flag, given := choiceCard(p, stepData, 3)
	p.sees("it did not work", "with a remark")
	p.click(id(idOption, 0) + ":2")
	p.click(id(idYes, 1))
	if *choice != "2" || !*flag || p.m.focus != id(idField, 1) {
		t.Errorf("choice %q, flag %v, focus %q", *choice, *flag, p.m.focus)
	}
	p.click(id(idNo, 1))
	p.click(id(idField, 0))
	if *flag || p.m.focus != id(idField, 0) {
		t.Errorf("flag %v, focus %q", *flag, p.m.focus)
	}
	// The wheel moves in a list that needs no scrolling.
	p.send(tea.MouseWheelMsg{Button: tea.MouseWheelUp})
	if *choice != "1" {
		t.Errorf("choice %q after the wheel", *choice)
	}
	// Only the left button, and not at once on a new card.
	x, y := p.find(idNext)
	p.send(tea.MouseClickMsg{X: x, Y: y, Button: tea.MouseRight})
	p.clock = p.m.shown
	p.send(tea.MouseClickMsg{X: x, Y: y, Button: tea.MouseLeft})
	p.send(tea.MouseReleaseMsg{X: x, Y: y, Button: tea.MouseLeft})
	if len(given) != 0 {
		t.Fatal("answered")
	}
	p.clock = p.clock.Add(time.Second)
	p.click(idBack)
	if r := chose(t, given); r.kind != chosenBack {
		t.Errorf("%+v", r)
	}
}

func TestWizardKeys(t *testing.T) {
	p := newPilot(t, 80, 24)
	choice, flag, given := choiceCard(p, stepData, 3)
	p.keys(tea.KeyDown, tea.KeyDown, tea.KeyDown) // the last choice, then on to yes or no
	p.keys('y')
	if *choice != "2" || !*flag {
		t.Errorf("choice %q, flag %v", *choice, *flag)
	}
	p.keys(tea.KeySpace, tea.KeyLeft, tea.KeyRight, 'n', tea.KeyUp, tea.KeyUp)
	if *choice != "1" || *flag {
		t.Errorf("choice %q, flag %v", *choice, *flag)
	}
	p.key(tea.KeyTab, tea.ModShift) // from the list to the last stop, Back
	if p.m.focus != idBack {
		t.Errorf("focus %q", p.m.focus)
	}
	p.keys(tea.KeyRight) // to Continue
	if p.m.focus != idNext {
		t.Errorf("focus %q", p.m.focus)
	}
	p.keys(tea.KeyPgDown, tea.KeyPgUp, 'z', tea.KeySpace)
	if r := chose(t, given); r.kind != chosenNext {
		t.Errorf("%+v", r)
	}
}

func TestWizardLongList(t *testing.T) {
	p := newPilot(t, 60, 20)
	choice, _, _ := choiceCard(p, stepBooks, 30)
	p.sees("▾ more", "Step 4 of 9")
	for range 29 {
		p.keys(tea.KeyDown)
	}
	p.sees("choice number 29")
	if *choice != "29" || p.m.scroll == 0 {
		t.Errorf("choice %q, scroll %d", *choice, p.m.scroll)
	}
	before := p.m.scroll
	p.send(tea.MouseWheelMsg{Button: tea.MouseWheelUp})
	if p.m.scroll >= before || *choice != "29" {
		t.Errorf("scroll %d, choice %q", p.m.scroll, *choice)
	}
}

func TestWizardSizes(t *testing.T) {
	p := newPilot(t, 59, 20)
	_, _, given := choiceCard(p, stepData, 3)
	p.sees("at least 60 × 20", "59 × 20")
	p.keys(tea.KeyEnter, tea.KeyEscape)
	p.send(tea.MouseWheelMsg{Button: tea.MouseWheelDown})
	if len(given) != 0 {
		t.Fatal("a card that is not seen was answered")
	}
	for _, size := range [][2]int{{60, 20}, {80, 24}, {140, 45}} {
		p.send(tea.WindowSizeMsg{Width: size[0], Height: size[1]})
		p.sees("Pick one", "Continue", "ctrl+c")
		if lines := strings.Split(p.view(), "\n"); len(lines) > size[1] {
			t.Errorf("%v: %d lines", size, len(lines))
		}
		for l := range strings.SplitSeq(p.view(), "\n") {
			if ansi.StringWidth(l) > size[0] {
				t.Errorf("%v: too wide: %q", size, l)
			}
		}
	}
}

func TestWizardColours(t *testing.T) {
	p := newPilot(t, 100, 30)
	choiceCard(p, stepData, 3)
	dark := p.m.View().Content
	p.send(tea.BackgroundColorMsg{Color: newTheme(true, colorprofile.TrueColor).ink.GetForeground()})
	if p.m.dark || p.m.View().Content == dark {
		t.Error("a light terminal looks as a dark one")
	}
	p.send(tea.ColorProfileMsg{Profile: colorprofile.ANSI})
	if strings.Contains(p.m.View().Content, "38;2;") {
		t.Error("24 bit colours on a terminal with 16")
	}
	if v := p.m.View(); !v.AltScreen || v.MouseMode != tea.MouseModeAllMotion {
		t.Error("no alternate screen or no mouse")
	}
}

func TestWizardProgress(t *testing.T) {
	p := newPilot(t, 80, 24)
	cancelled := false
	p.m.cancel = func() { cancelled = true }
	p.sees("One moment")
	p.send(busyMsg("Starting the server"))
	p.send(logMsg{"first line", "last line"})
	p.send(stepMsg("The server is running"))
	p.send(busyMsg("Making the account"))
	p.clock = p.clock.Add(75 * time.Second)
	p.send(p.m.spin.Tick())
	p.sees("✓ The server is running", "Making the account", "last line", "01:15", "docker")
	p.send(failMsg{"it did not work", "why\nand how"})
	p.sees("✗ Making the account", "✗ it did not work", "and how")
	for range 40 {
		p.send(logMsg{"more"})
	}
	p.keys(tea.KeyPgUp, tea.KeyUp, tea.KeyUp, tea.KeyDown, tea.KeyPgDown, tea.KeyPgUp, tea.KeyPgUp, tea.KeyPgUp, tea.KeyPgUp)
	p.send(tea.MouseWheelMsg{Button: tea.MouseWheelUp})
	p.sees("first line")

	// Ctrl+C asks first.
	p.key('c', tea.ModCtrl)
	p.sees("Stop the installation?", "Keep going")
	p.keys('n')
	p.key('c', tea.ModCtrl)
	p.keys(tea.KeyTab, tea.KeyTab, tea.KeyEnter)
	p.key('c', tea.ModCtrl)
	p.clock = p.clock.Add(time.Second)
	p.click(idKeep)
	if p.m.asking || cancelled {
		t.Fatal("not going on")
	}
	p.key('c', tea.ModCtrl)
	p.keys(tea.KeyEscape)
	p.key('c', tea.ModCtrl)
	execute(p.click(idStop))
	if !cancelled || !p.m.stopping {
		t.Fatal("not stopped")
	}
	p.sees("Stopping")
	if p.key('c', tea.ModCtrl) != nil {
		t.Error("stopped twice")
	}
	if cmd := p.send(endMsg{}); cmd == nil || cmd() != tea.Quit() {
		t.Error("the end of the flow does not end the program")
	}
}

// execute runs a command and those of a batch.
func execute(cmd tea.Cmd) {
	if cmd == nil {
		return
	}
	if batch, ok := cmd().(tea.BatchMsg); ok {
		for _, c := range batch {
			execute(c)
		}
	}
}

// A question that comes during the installation has no way back.
func TestWizardAskedAgain(t *testing.T) {
	p := newPilot(t, 100, 30)
	p.send(busyMsg("Starting the server"))
	p.plan = []visit{{"the server did not start", func(p *pilot) {
		p.sees("SQLite", "Continue")
		if strings.Contains(p.view(), "Back") || p.m.jumpable(stepFolder) {
			p.t.Error("there is a way back")
		}
		back(p)
		// Ctrl+C asks before it stops.
		p.key('c', tea.ModCtrl)
		p.sees("Stop the installation?")
		p.keys('y')
	}}}
	var a answers
	err := p.wizardForm().database(t.Context(), &a, "the server did not start")
	if !errors.Is(err, ErrCancelled) || a != (answers{}) {
		t.Errorf("%v, %+v", err, a)
	}
}

func TestRelayLeavesWhatMatters(t *testing.T) {
	var sent []tea.Msg
	r := &relay{send: func(m tea.Msg) { sent = append(sent, m) }}
	r.title("Install")
	r.busy("Starting")
	if _, err := io.WriteString(r.docker(), "\x1b[32mPulling\x1b[0m\r\nold\rnew\ntab\there\n\npart"); err != nil {
		t.Fatal(err)
	}
	if want := (logMsg{"Pulling", "new", "tab here"}); !slices.Equal(sent[2].(logMsg), want) {
		t.Errorf("got %q", sent[2])
	}
	r.step("Files written")
	failed := &strings.Builder{}
	r.leave(newPrinter(failed), errors.New("no"))
	for _, s := range []string{"Files written", "Pulling", "tab here"} {
		if !strings.Contains(failed.String(), s) {
			t.Errorf("no %q in %q", s, failed)
		}
	}
	r.fail("It did not start", "\x1b[2Jthe logs\n")
	r.done(answers{Dir: "/srv/m", Port: "8123"}, "")
	good := &strings.Builder{}
	r.leave(newPrinter(good), nil)
	for _, s := range []string{"It did not start", "the logs", "http://localhost:8123", "cd /srv/m"} {
		if !strings.Contains(good.String(), s) {
			t.Errorf("no %q in %q", s, good)
		}
	}
	if strings.Contains(good.String(), "\x1b") || strings.Contains(good.String(), "Pulling") {
		t.Errorf("%q", good)
	}
}

// running runs the wizard with a real program, on input and output that are no terminal.
func runningWizard(ctx context.Context, work flow) (keys *io.PipeWriter, screen *strings.Builder, ended chan error) {
	reader, writer := io.Pipe()
	screen, ended = &strings.Builder{}, make(chan error, 1)
	f := newForm(formOptions(screen))
	f.accessible = false
	go func() {
		ended <- runWizard(ctx, f, screen, work, tea.WithInput(reader), tea.WithWindowSize(100, 30))
	}()
	return writer, screen, ended
}

func await(t *testing.T, ended chan error) error {
	t.Helper()
	select {
	case err := <-ended:
		return err
	case <-time.After(10 * time.Second):
		t.Fatal("the wizard does not end")
		return nil
	}
}

// waits is a flow that is busy until it is cancelled.
func waits(started chan<- struct{}) flow {
	return func(ctx context.Context, _ questions, out output) error {
		out.busy("Starting the server")
		close(started)
		<-ctx.Done()
		return ErrCancelled
	}
}

// asks is a flow that asks a question.
func asks(ctx context.Context, ask questions, _ output) error {
	var a answers
	return ask.folder(ctx, &a, "")
}

// ends runs the wizard, types keys once ready is closed, and returns how it ended.
func ends(ctx context.Context, t *testing.T, work flow, keys string, ready <-chan struct{}) (string, error) {
	t.Helper()
	input, screen, ended := runningWizard(ctx, work)
	t.Cleanup(func() { _ = input.Close() })
	if ready != nil {
		<-ready
	}
	if _, err := io.WriteString(input, keys); err != nil {
		t.Fatal(err)
	}
	err := await(t, ended)
	return screen.String(), err
}

func TestRunWizard(t *testing.T) {
	failure := errors.New("docker is not installed")
	t.Run("the flow ends at once", func(t *testing.T) {
		screen, err := ends(t.Context(), t, func(_ context.Context, _ questions, out output) error {
			out.title("Install")
			out.step("Found an installation")
			return failure
		}, "", nil)
		if !errors.Is(err, failure) || !strings.Contains(screen, "Found an installation") {
			t.Errorf("%v, %q", err, screen)
		}
	})
	t.Run("the flow panics", func(t *testing.T) {
		_, err := ends(t.Context(), t, func(context.Context, questions, output) error { panic("broken") }, "", nil)
		if err == nil || !strings.Contains(err.Error(), "broken") {
			t.Error(err)
		}
	})
	started := make(chan struct{})
	for name, tc := range map[string]struct {
		work  flow
		keys  string
		ready chan struct{}
		// signal cancels the context, as a signal does.
		signal bool
	}{
		"ctrl+c at a question":      {work: asks, keys: "\x03"},
		"ctrl+c while docker works": {work: waits(started), keys: "\x03y", ready: started},
		"signal while docker works": {work: waits(make(chan struct{})), signal: true},
		"signal at a question":      {work: asks, signal: true},
	} {
		t.Run(name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			if tc.signal {
				time.AfterFunc(100*time.Millisecond, cancel)
			}
			if _, err := ends(ctx, t, tc.work, tc.keys, tc.ready); !errors.Is(err, ErrCancelled) {
				t.Error(err)
			}
		})
	}
}

func TestRunNeedsATerminal(t *testing.T) {
	t.Setenv("ACCESSIBLE", "")
	t.Setenv("TERM", "xterm")
	if err := Run(t.Context(), Options{Out: &strings.Builder{}}); !errors.Is(err, errNoTerminal) {
		t.Error(err)
	}
	file, err := os.Open(os.DevNull)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = file.Close() })
	if isTerminal(file) {
		t.Error("/dev/null is a terminal")
	}
}

func TestNewInstaller(t *testing.T) {
	out := &strings.Builder{}
	p := newPrinter(out)
	in := newInstaller(Options{}, newForm(Options{}), p)
	runner, ok := in.runner.(*terminalRunner)
	if !ok || runner.out != io.Writer(out) || in.uid != os.Geteuid() || in.portFree == nil {
		t.Errorf("%+v", in)
	}
	for _, err := range []error{&backError{}, &jumpError{}} {
		if err.Error() == "" {
			t.Errorf("%T says nothing", err)
		}
	}
}
