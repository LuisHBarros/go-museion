package installer

import (
	"slices"

	tea "charm.land/bubbletea/v2"
)

// stops are what Tab goes through, in order.
func (m *model) stops() []string {
	switch {
	case m.asking:
		return []string{idKeep, idStop}
	case m.card == nil:
		return nil
	}
	var all []string
	for i := range m.card.fields {
		all = append(all, id(idField, i))
	}
	for i, r := range m.card.rows {
		if m.changeable(r) {
			all = append(all, id(idRow, i))
		}
	}
	all = append(all, idNext)
	switch {
	case m.card.rows != nil:
		all = append(all, idCancel)
	case m.card.back:
		all = append(all, idBack)
	}
	return all
}

// changeable reports whether a line of the summary leads to a step.
func (m *model) changeable(r summaryRow) bool { return r.step > stepFolder }

// jumpable reports whether the list of steps leads to step s: back to one that is done.
func (m *model) jumpable(s int) bool {
	c := m.card
	return c != nil && !c.again && s >= stepDatabase && s < stepReview && s < c.step
}

// field returns the field that has the focus.
func (m *model) field() (field, int, bool) {
	i, ok := number(m.focus, idField)
	if !ok || m.card == nil || i >= len(m.card.fields) {
		return field{}, 0, false
	}
	return m.card.fields[i], i, true
}

// setFocus moves the focus. A line of text that is left is checked.
func (m *model) setFocus(to string) {
	if fd, i, ok := m.field(); ok && to != m.focus && m.inputs[i] != nil {
		m.check(i, fd)
	}
	m.focus = to
	for i, in := range m.inputs {
		if in == nil {
			continue
		}
		if id(idField, i) == to {
			// The command only starts the blinking, which is off.
			_ = in.Focus()
			continue
		}
		in.Blur()
	}
	m.reveal()
}

// check shows under a field why it cannot stay as it is, and reports whether it can.
func (m *model) check(i int, fd field) bool {
	m.errs[i] = ""
	if fd.value != nil && fd.kind != choiceField {
		if err := fd.validate(*fd.value); err != nil {
			m.errs[i] = err.Error()
		}
	}
	return m.errs[i] == ""
}

// move goes n places on among the stops.
func (m *model) move(n int) {
	stops := m.stops()
	if len(stops) == 0 {
		return
	}
	at := slices.Index(stops, m.focus)
	m.setFocus(stops[((at+n)%len(stops)+len(stops))%len(stops)])
}

// submit is Continue: it goes on if every field can stay, and else to the first that not.
func (m *model) submit() tea.Cmd {
	wrong := -1
	for i, fd := range m.card.fields {
		if !m.check(i, fd) && wrong < 0 {
			wrong = i
		}
	}
	if wrong >= 0 {
		// Not through setFocus: the field that is left keeps what was said under it.
		m.focus = ""
		m.setFocus(id(idField, wrong))
		return nil
	}
	return m.answer(userChoice{})
}

// activate is what Enter, the space bar or a click does on a button or a line.
func (m *model) activate(target string) tea.Cmd {
	switch target {
	case idKeep:
		m.keep()
		return nil
	case idStop:
		return m.stop()
	}
	if m.card == nil {
		return nil
	}
	switch target {
	case idNext:
		return m.submit()
	case idBack:
		if m.card.back {
			return m.answer(userChoice{kind: chosenBack})
		}
	case idCancel:
		return m.answer(userChoice{kind: chosenLeave})
	}
	if i, ok := number(target, idRow); ok {
		return m.answer(userChoice{kind: chosenStep, step: m.card.rows[i].step})
	}
	if s, ok := number(target, idStep); ok && m.jumpable(s) {
		return m.answer(userChoice{kind: chosenStep, step: s})
	}
	return nil
}

// enter goes to the next field, or presses Continue after the last one.
func (m *model) enter() tea.Cmd {
	fd, i, ok := m.field()
	if !ok {
		return m.activate(m.focus)
	}
	if i == len(m.card.fields)-1 {
		return m.submit()
	}
	if m.check(i, fd) {
		m.setFocus(id(idField, i+1))
	}
	return nil
}

// press takes a key.
func (m *model) press(msg tea.KeyPressMsg) tea.Cmd {
	key := msg.String()
	switch {
	case key == "ctrl+c":
		return m.interrupt()
	case m.tooSmall():
		return nil
	case m.asking:
		return m.pressAsking(key)
	case m.card == nil:
		m.scrollLog(map[string]int{"up": 1, "down": -1, "pgup": 10, "pgdown": -10}[key])
		return nil
	}
	switch key {
	case "tab":
		m.move(1)
	case "shift+tab":
		m.move(-1)
	case "enter":
		return m.enter()
	case "esc":
		return m.activate(idBack)
	case "up":
		m.vertical(-1)
	case "down":
		m.vertical(1)
	case "pgup":
		m.scrollBy(-m.page())
	case "pgdown":
		m.scrollBy(m.page())
	default:
		return m.pressOn(msg)
	}
	return nil
}

func (m *model) pressAsking(key string) tea.Cmd {
	switch key {
	case "y":
		return m.stop()
	case "n", "esc":
		m.keep()
	case "tab", "shift+tab", "left", "right", "up", "down":
		m.move(1)
	case "enter", "space":
		return m.activate(m.focus)
	}
	return nil
}

// vertical is an arrow up or down: in a list it moves the choice, and else the focus.
func (m *model) vertical(n int) {
	fd, _, ok := m.field()
	if ok && fd.kind == choiceField && m.choose(fd, n) {
		m.reveal()
		return
	}
	at := slices.Index(m.stops(), m.focus)
	// Arrows stop at the ends.
	if at+n >= 0 && at+n < len(m.stops()) {
		m.move(n)
	}
}

// choose moves the choice of a list by n, and reports whether there was room to.
func (m *model) choose(fd field, n int) bool {
	at := chosen(fd) + n
	if at < 0 || at >= len(fd.options) {
		return false
	}
	*fd.value = fd.options[at].Value
	return true
}

func chosen(fd field) int {
	return max(slices.IndexFunc(fd.options, func(o option) bool { return o.Value == *fd.value }), 0)
}

// sideways focuses the button on that side of the card, if the card has it.
func (m *model) sideways(targets ...string) {
	for _, t := range targets {
		if slices.Contains(m.stops(), t) {
			m.setFocus(t)
			return
		}
	}
}

// pressOn takes the keys whose meaning depends on what has the focus.
func (m *model) pressOn(msg tea.KeyPressMsg) tea.Cmd {
	key := msg.String()
	fd, _, ok := m.field()
	switch {
	case !ok:
		// On the buttons and the summary.
		switch key {
		case "space":
			return m.activate(m.focus)
		case "left":
			m.sideways(idBack, idCancel)
		case "right":
			m.sideways(idNext)
		}
	case fd.kind == yesNoField:
		switch key {
		case "y":
			*fd.flag = true
		case "n":
			*fd.flag = false
		case "left", "right", "space":
			*fd.flag = !*fd.flag
		}
	default:
		return m.typeIn(msg)
	}
	return nil
}

// typeIn gives the focused line of text a key or a paste.
func (m *model) typeIn(msg tea.Msg) tea.Cmd {
	fd, i, ok := m.field()
	if !ok || m.inputs[i] == nil || m.asking {
		return nil
	}
	before := m.inputs[i].Value()
	in, cmd := m.inputs[i].Update(msg)
	m.inputs[i] = &in
	// Only what the user changes: the input cannot hold every value as it is.
	if in.Value() != before {
		*fd.value = in.Value()
		if m.errs[i] != "" {
			m.check(i, fd)
		}
	}
	m.reveal()
	return cmd
}

// click takes a press of the left button. The release is left alone, so that one click
// counts once.
func (m *model) click(msg tea.MouseClickMsg) tea.Cmd {
	if msg.Button != tea.MouseLeft || m.now().Sub(m.shown) < clickDelay {
		return nil
	}
	target := m.hit(msg.X, msg.Y)
	if m.card != nil && !m.asking {
		if m.clickField(target) {
			return nil
		}
		if target != "" && slices.Contains(m.stops(), target) {
			m.setFocus(target)
		}
	}
	return m.activate(target)
}

// clickField handles a click on a part of a field, and reports whether it was one.
func (m *model) clickField(target string) bool {
	for i, fd := range m.card.fields {
		switch {
		case target == id(idField, i):
		case target == id(idYes, i):
			*fd.flag = true
		case target == id(idNo, i):
			*fd.flag = false
		default:
			k, ok := number(target, id(idOption, i)+":")
			if !ok {
				continue
			}
			*fd.value = fd.options[k].Value
		}
		m.setFocus(id(idField, i))
		return true
	}
	return false
}

// wheel scrolls a long card or the output of docker, and else moves in a list.
func (m *model) wheel(msg tea.MouseWheelMsg) {
	n := map[tea.MouseButton]int{tea.MouseWheelUp: -1, tea.MouseWheelDown: 1}[msg.Button]
	switch {
	case n == 0 || m.tooSmall():
	case m.card == nil:
		m.scrollLog(-3 * n)
	case m.overflows():
		m.scrollBy(3 * n)
	default:
		for _, fd := range m.card.fields {
			if fd.kind == choiceField {
				m.choose(fd, n)
				return
			}
		}
	}
}
