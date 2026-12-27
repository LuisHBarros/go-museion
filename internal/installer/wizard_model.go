package installer

import (
	"context"
	"strconv"
	"strings"
	"time"

	"charm.land/bubbles/v2/spinner"
	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/colorprofile"
)

// clickDelay is how long a new card ignores the mouse: the second click of a double
// click must not press what appeared under the pointer, such as Install.
const clickDelay = 250 * time.Millisecond

// spin goes round a cell. Braille, which spinners often use, is missing from fonts.
var spin = spinner.Spinner{Frames: []string{"▖", "▘", "▝", "▗"}, FPS: time.Second / 8}

// The ids of what can be focused or clicked. Those with a number end with it.
const (
	idBack   = "back"
	idNext   = "next"
	idCancel = "cancel"
	idKeep   = "keep"
	idStop   = "stop"
	idField  = "f:"
	idOption = "o:" // field and option
	idYes    = "y:"
	idNo     = "n:"
	idRow    = "row:"
	idStep   = "step:"
)

func id(prefix string, n int) string { return prefix + strconv.Itoa(n) }

// number returns what follows prefix in s.
func number(s, prefix string) (int, bool) {
	rest, ok := strings.CutPrefix(s, prefix)
	if !ok {
		return 0, false
	}
	n, err := strconv.Atoi(rest)
	return n, err == nil
}

// model is the state of the wizard.
type model struct {
	cancel context.CancelFunc
	now    func() time.Time
	// ran means that the program started.
	ran bool

	dark    bool
	profile colorprofile.Profile
	theme   theme

	width, height int
	header        string

	// card is the question on the screen, or nil while the flow works.
	card   *card
	inputs []*textinput.Model // by field, nil for the others
	errs   []string           // by field
	focus  string
	hover  string
	scroll int
	shown  time.Time
	// last is the step of the latest card.
	last int

	progress

	// asking is whether the user is asked if the installation should stop.
	asking, stopping bool
	spin             spinner.Model
	ticking          bool
}

var _ tea.Model = (*model)(nil)

func newModel(cancel context.CancelFunc) *model {
	m := &model{
		cancel: cancel,
		now:    time.Now,
		dark:   true,
		// Until the terminal says what it can do.
		profile: colorprofile.TrueColor,
		spin:    spinner.New(spinner.WithSpinner(spin)),
	}
	m.retheme()
	return m
}

func (m *model) retheme() {
	m.theme = newTheme(m.dark, m.profile)
	for _, in := range m.inputs {
		if in != nil {
			m.styleInput(in)
		}
	}
}

// Init asks for the background colour, which says whether the terminal is dark.
func (m *model) Init() tea.Cmd {
	m.ran = true
	return tea.Batch(tea.RequestBackgroundColor, m.tick())
}

// tick starts the spinner, unless it already turns.
func (m *model) tick() tea.Cmd {
	if m.ticking || m.card != nil {
		return nil
	}
	m.ticking = true
	return m.spin.Tick
}

// Update takes a message of the terminal or of the flow.
func (m *model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.KeyPressMsg:
		return m, m.press(msg)
	case tea.MouseClickMsg:
		return m, m.click(msg)
	case tea.MouseMotionMsg:
		m.hover = m.hit(msg.X, msg.Y)
	case tea.MouseWheelMsg:
		m.wheel(msg)
	case endMsg:
		return m, tea.Quit
	default:
		return m, m.receive(msg)
	}
	return m, nil
}

// receive takes what the user did not do.
func (m *model) receive(msg tea.Msg) tea.Cmd {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
		m.reveal()
	case tea.BackgroundColorMsg:
		m.dark = msg.IsDark()
		m.retheme()
	case tea.ColorProfileMsg:
		m.profile = msg.Profile
		m.retheme()
	case spinner.TickMsg:
		return m.turn(msg)
	case cardMsg:
		m.open(msg.card)
	case titleMsg:
		m.header = string(msg)
	case busyMsg, stepMsg, failMsg, logMsg:
		m.record(msg, m.now())
	default:
		// A paste, or what a command of the focused input answers.
		return m.typeIn(msg)
	}
	return nil
}

func (m *model) turn(msg spinner.TickMsg) tea.Cmd {
	if m.card != nil {
		m.ticking = false
		return nil
	}
	var cmd tea.Cmd
	m.spin, cmd = m.spin.Update(msg)
	return cmd
}

// open shows a card.
func (m *model) open(c card) {
	m.card, m.scroll, m.hover, m.last = &c, 0, "", c.step
	m.shown = m.now()
	m.pause(m.shown)
	m.inputs = make([]*textinput.Model, len(c.fields))
	m.errs = make([]string, len(c.fields))
	for i, fd := range c.fields {
		if fd.kind == inputField || fd.kind == secretField {
			m.inputs[i] = m.newInput(fd)
		}
	}
	m.focus = idNext
	if len(c.fields) > 0 {
		m.setFocus(id(idField, 0))
	}
}

// answer takes the card away and tells the flow what the user did.
func (m *model) answer(r userChoice) tea.Cmd {
	c := m.card
	if c == nil {
		return nil
	}
	m.card, m.inputs, m.errs, m.hover, m.scroll = nil, nil, nil, "", 0
	// The channel has room for the one answer that a card gets.
	select {
	case c.reply <- r:
	default:
	}
	return m.tick()
}

// interrupt is Ctrl+C. Once the installation runs, it asks first.
func (m *model) interrupt() tea.Cmd {
	switch {
	case m.stopping:
		return nil
	case m.installing() && !m.asking:
		m.asking, m.focus, m.scroll = true, idKeep, 0
		return nil
	}
	return m.stop()
}

// stop leaves: the flow gets the answer to its question, or its context is cancelled.
func (m *model) stop() tea.Cmd {
	m.asking, m.stopping = false, true
	cancel := m.cancel
	return tea.Batch(m.answer(userChoice{kind: chosenLeave}), func() tea.Msg {
		cancel()
		return nil
	})
}

// keep goes back from the question whether to stop.
func (m *model) keep() {
	m.asking = false
	m.focus = idNext
	if m.card != nil && len(m.card.fields) > 0 {
		m.setFocus(id(idField, 0))
	}
}
