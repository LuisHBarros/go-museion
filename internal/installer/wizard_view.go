package installer

import (
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

// The sizes of the screen.
const (
	minWidth, minHeight = 60, 20
	// narrowWidth is below which there is no list of steps at the left.
	narrowWidth = 80
	// tallHeight is from which the header has its drawing.
	tallHeight = 30
	maxWidth   = 98
	maxHeight  = 30
	listWidth  = 16
)

// layout is where the parts of the screen go.
type layout struct {
	narrow, tall bool
	left, top    int
	width        int
	// The card.
	x, y, w, h int
}

func (m *model) layout() layout {
	l := layout{narrow: m.width < narrowWidth}
	l.tall = !l.narrow && m.height >= tallHeight
	header := 2
	if l.tall {
		header = 5
	}
	if l.narrow {
		header++ // for "Step 3 of 9"
	}
	l.width = min(m.width-2, maxWidth)
	l.left = (m.width - l.width) / 2
	l.h = min(m.height-header-1, maxHeight)
	l.top = max((m.height-header-l.h-1)/2, 0)
	l.x, l.y, l.w = l.left, l.top+header, l.width
	if !l.narrow {
		l.x, l.w = l.left+listWidth, l.width-listWidth
	}
	return l
}

// inner is the room in the card: beside the border and two columns of space, and above
// the buttons.
func (l layout) inner() (width, height int) { return l.w - 6, l.h - 4 }

func (m *model) tooSmall() bool { return m.width < minWidth || m.height < minHeight }

// canvas gathers the layers of a screen.
type canvas []*lipgloss.Layer

// put places text, above what has a lower z.
func (c *canvas) put(x, y, z int, id, text string) {
	*c = append(*c, lipgloss.NewLayer(text).X(x).Y(y).Z(z).ID(id))
}

// View draws the screen.
func (m *model) View() tea.View {
	v := tea.NewView("")
	if m.width > 0 && m.height > 0 {
		v.SetContent(lipgloss.NewCanvas(m.width, m.height).Compose(m.compose()).Render())
	}
	v.AltScreen = true
	v.MouseMode = tea.MouseModeAllMotion
	v.WindowTitle = "museion installer"
	return v
}

// hit returns the id of what is at x, y.
func (m *model) hit(x, y int) string {
	if m.width == 0 || m.height == 0 {
		return ""
	}
	return m.compose().Hit(x, y).ID()
}

func (m *model) compose() *lipgloss.Compositor {
	var c canvas
	if m.tooSmall() {
		m.smallScreen(&c)
		return lipgloss.NewCompositor(c...)
	}
	l := m.layout()
	m.drawHeader(&c, l)
	m.drawSteps(&c, l)
	switch {
	case m.asking:
		m.drawCard(&c, l, "Stop?", m.askingBody(l))
		m.drawButtons(&c, l, button{idKeep, "Keep going", false}, button{idStop, "Stop", true})
	case m.card != nil:
		m.drawQuestion(&c, l)
	default:
		m.drawProgress(&c, l)
	}
	c.put(l.left, l.top+m.bottom(l), 1, "", m.keys(l))
	return lipgloss.NewCompositor(c...)
}

// bottom is the line of the keys, below the card.
func (m *model) bottom(l layout) int { return l.y - l.top + l.h }

func (m *model) smallScreen(c *canvas) {
	text := fmt.Sprintf("Please make the window at least %d × %d.\nIt is %d × %d.\n\nCtrl+C leaves.",
		minWidth, minHeight, m.width, m.height)
	c.put(0, 0, 1, "", m.theme.ink.Width(m.width).MaxHeight(m.height).Align(lipgloss.Center).Render(text))
}

// ruled is a line that fades from the accent into the colour of hairlines.
func (m *model) ruled(width int, char string) string {
	if m.theme.fade[0] == m.theme.fade[1] {
		return lipgloss.NewStyle().Foreground(m.theme.fade[0]).Render(strings.Repeat(char, width))
	}
	var s strings.Builder
	for _, colour := range lipgloss.Blend1D(width, m.theme.fade[0], m.theme.fade[1]) {
		s.WriteString(lipgloss.NewStyle().Foreground(colour).Render(char))
	}
	return s.String()
}

// books are spines of several heights, side by side. The gaps of the narrow blocks keep
// them apart without colour.
func (m *model) books() string {
	rows := []string{"a  d  g ", "abcd efg╲", "abcdeefg ╲"}
	colour := map[rune]int{'a': 0, 'b': 3, 'c': 1, 'd': 2, 'e': 0, 'f': 3, 'g': 1}
	glyph := map[rune]string{'a': "▊", 'b': "▌", 'c': "▊", 'd': "▉", 'e': "▍", 'f': "▊", 'g': "▌"}
	lines := make([]string, len(rows))
	for i, r := range rows {
		var s strings.Builder
		for _, book := range r {
			n, ok := colour[book]
			if !ok {
				s.WriteString(m.theme.soft.Render(string(book)))
				continue
			}
			s.WriteString(lipgloss.NewStyle().Foreground(m.theme.spine[n]).Render(glyph[book]))
		}
		lines[i] = s.String()
	}
	return strings.Join(lines, "\n")
}

const tagline = "Your own library of books and comics"

func (m *model) drawHeader(c *canvas, l layout) {
	name := m.theme.title.Render("museion")
	if l.tall {
		c.put(l.left+1, l.top, 1, "", m.books())
		c.put(l.left+14, l.top, 1, "", m.theme.title.Render("m u s e i o n")+"\n"+
			m.theme.soft.Render(tagline)+"\n"+m.theme.accent.Render(m.header))
		c.put(l.left, l.top+3, 1, "", m.ruled(l.width, "▔"))
		return
	}
	mark := lipgloss.NewStyle().Foreground(m.theme.spine[0]).Render("▊") +
		lipgloss.NewStyle().Foreground(m.theme.spine[1]).Render("▌") +
		lipgloss.NewStyle().Foreground(m.theme.spine[2]).Render("▊")
	c.put(l.left, l.top, 1, "", mark+" "+name+m.theme.soft.Render("  ·  ")+m.theme.accent.Render(m.header))
	c.put(l.left, l.top+1, 1, "", m.ruled(l.width, "─"))
}

// current is the step that the list shows as the present one.
func (m *model) current() int {
	switch {
	case m.card != nil:
		return m.card.step
	case m.installing():
		return stepInstall
	}
	return m.last
}

// done reports whether step s has been gone through.
func (m *model) done(s int) bool {
	if s == stepFolder {
		return m.current() != stepFolder
	}
	if m.card != nil && !m.card.again {
		return s < m.card.reached && s != m.card.step
	}
	return s < m.current()
}

func (m *model) drawSteps(c *canvas, l layout) {
	current := m.current()
	if l.narrow {
		var dots strings.Builder
		for s := range stepNames {
			switch {
			case s == current:
				dots.WriteString(m.theme.accent.Render("◆"))
			case m.done(s):
				dots.WriteString(m.theme.good.Render("●"))
			default:
				dots.WriteString(m.theme.hair.Render("○"))
			}
		}
		text := m.theme.soft.Render(fmt.Sprintf("Step %d of %d  ·  ", current+1, len(stepNames))) +
			m.theme.title.Render(stepNames[current])
		c.put(l.left, l.y-1, 1, "", text+strings.Repeat(" ", max(l.width-lipgloss.Width(text)-len(stepNames), 1))+
			dots.String())
		return
	}
	// With room for it, a thread runs from step to step.
	spacing := 1
	if l.h >= 2*len(stepNames)+1 {
		spacing = 2
	}
	for s, name := range stepNames {
		y := l.y + 1 + s*spacing
		target := ""
		if m.jumpable(s) {
			target = id(idStep, s)
		}
		mark, style := m.theme.hair.Render("○"), m.theme.soft
		switch {
		case s == current:
			mark, style = m.theme.accent.Render("◆"), m.theme.accent
		case m.done(s):
			mark, style = m.theme.good.Render("✓"), m.theme.ink
		}
		c.put(l.left+1, y, 1, target, mark+"  "+m.hovered(style, target).Render(fmt.Sprintf("%-10s", name)))
		if spacing == 2 && s < len(stepNames)-1 {
			c.put(l.left+1, y+1, 1, "", m.theme.hair.Render("│"))
		}
	}
}

// drawCard draws the box of the card with a title in its top, and the body in it from the
// present scroll position.
func (m *model) drawCard(c *canvas, l layout, title string, b *body) {
	width, height := l.inner()
	top := "╭─ "
	rest := strings.Repeat("─", max(l.w-lipgloss.Width(title)-5, 0))
	c.put(l.x, l.y, 0, "", m.theme.hair.Render(top)+m.theme.title.Render(title)+m.theme.hair.Render(" "+rest+"╮"))
	side := strings.TrimSuffix(strings.Repeat(m.theme.hair.Render("│")+"\n", l.h-2), "\n")
	c.put(l.x, l.y+1, 0, "", side)
	c.put(l.x+l.w-1, l.y+1, 0, "", side)
	c.put(l.x, l.y+l.h-1, 0, "", m.theme.hair.Render("╰"+strings.Repeat("─", l.w-2)+"╯"))

	from := min(m.scroll, max(len(b.lines)-height, 0))
	for y, spans := range b.lines[from:min(from+height, len(b.lines))] {
		for _, s := range spans {
			c.put(l.x+3+s.x, l.y+1+y, 2, s.id, ansi.Truncate(s.text, width-s.x, "…"))
		}
	}
	if len(b.lines) <= height {
		return
	}
	// A thumb on the right side shows where in a long card this is.
	size := max(height*height/len(b.lines), 1)
	at := (from*(height-size) + (len(b.lines)-height)/2) / (len(b.lines) - height)
	c.put(l.x+l.w-1, l.y+1+at, 1, "", strings.TrimSuffix(strings.Repeat(m.theme.accent.Render("┃")+"\n", size), "\n"))
	if from+height < len(b.lines) {
		c.put(l.x+l.w-10, l.y+l.h-1, 1, "", m.theme.soft.Render(" ▾ more "))
	}
}

// questionBody lays out the present card.
func (m *model) questionBody(l layout) *body {
	width, _ := l.inner()
	b := newBody(width)
	if m.card.note != "" {
		b.text(m.theme.bad, "✗ "+m.card.note)
		b.add()
	}
	if m.card.rows != nil {
		m.rowLines(b)
		return b
	}
	for i := range m.card.fields {
		if i > 0 {
			b.add()
		}
		m.fieldLines(b, i)
	}
	return b
}

type button struct {
	id, label string
	primary   bool
}

func (m *model) drawQuestion(c *canvas, l layout) {
	m.drawCard(c, l, stepNames[m.card.step], m.questionBody(l))
	next := button{idNext, "Continue →", true}
	var back button
	switch {
	case m.card.rows != nil:
		next, back = button{idNext, "Install", true}, button{idCancel, "Cancel", false}
	case m.card.back:
		back = button{idBack, "← Back", false}
	}
	m.drawButtons(c, l, back, next)
}

// drawButtons puts one button at the left of the card and one at the right.
func (m *model) drawButtons(c *canvas, l layout, left, right button) {
	render := func(b button) string {
		switch {
		case m.focus == b.id:
			return m.hovered(m.theme.button, b.id).Render("▸ " + b.label + "  ")
		case b.primary:
			return m.theme.accent.Render("[ ") + m.hovered(m.theme.accent, b.id).Render(b.label) +
				m.theme.accent.Render(" ]")
		}
		return m.theme.hair.Render("[ ") + m.hovered(m.theme.soft, b.id).Render(b.label) + m.theme.hair.Render(" ]")
	}
	y := l.y + l.h - 2
	if left.id != "" {
		c.put(l.x+3, y, 2, left.id, render(left))
	}
	if right.id != "" {
		text := render(right)
		c.put(l.x+l.w-3-lipgloss.Width(text), y, 2, right.id, text)
	}
}

// keys is the line that says what the keys do now.
func (m *model) keys(l layout) string {
	var keys []string
	switch {
	case m.asking:
		keys = []string{"y stop", "n keep going"}
	case m.stopping:
		keys = []string{"stopping"}
	case m.card == nil:
		keys = []string{"↑↓ scroll the output", "ctrl+c stop"}
	default:
		keys = m.cardKeys()
	}
	text := strings.Join(keys, "  ·  ")
	if lipgloss.Width(text) > l.width {
		text = ansi.Truncate(strings.Join(keys, " · "), l.width, "…")
	}
	return m.theme.soft.Width(l.width).Align(lipgloss.Center).Render(text)
}

func (m *model) cardKeys() []string {
	keys := []string{"tab move"}
	fd, _, ok := m.field()
	switch {
	case ok && fd.kind == choiceField:
		keys = append(keys, "↑↓ choose")
	case ok && fd.kind == yesNoField:
		keys = append(keys, "y/n answer")
	}
	keys = append(keys, "enter ok")
	if m.card.back {
		keys = append(keys, "esc back")
	}
	return append(keys, "ctrl+c leave")
}

// page is how far Page Up and Page Down go.
func (m *model) page() int {
	_, height := m.layout().inner()
	return max(height-2, 1)
}

func (m *model) overflows() bool {
	l := m.layout()
	_, height := l.inner()
	return m.card != nil && len(m.questionBody(l).lines) > height
}

// scrollBy moves the card by n lines.
func (m *model) scrollBy(n int) {
	if m.card == nil || m.tooSmall() {
		return
	}
	l := m.layout()
	_, height := l.inner()
	m.scroll = max(min(m.scroll+n, len(m.questionBody(l).lines)-height), 0)
}

// reveal scrolls so that what has the focus is seen: the chosen option of a long list, or
// else the whole field, or its end if it is longer than the card.
func (m *model) reveal() {
	if m.card == nil || m.tooSmall() {
		return
	}
	l := m.layout()
	_, height := l.inner()
	b := m.questionBody(l)
	at, ok := b.at[m.focus]
	if fd, i, isField := m.field(); isField && fd.kind == choiceField && at[1]-at[0] > height {
		at, ok = b.at[id(idOption, i)+":"+id("", chosen(fd))]
	}
	if ok {
		top := at[0]
		// The first stop brings what is above it too: the heading and why it is asked.
		if stops := m.stops(); len(stops) > 0 && stops[0] == m.focus && at[1] <= height {
			top = 0
		}
		m.scroll = max(min(m.scroll, top), at[1]-height)
	}
	m.scroll = max(min(m.scroll, len(b.lines)-height), 0)
}
