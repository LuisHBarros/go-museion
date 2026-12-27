package installer

import (
	"strings"

	"charm.land/bubbles/v2/textinput"
	"charm.land/lipgloss/v2"
)

// span is a piece of a line that can be clicked if it has an id. x is from the left of
// the card.
type span struct {
	x        int
	id, text string
}

type line []span

// body is what is in a card, and where the parts that can be focused are.
type body struct {
	width int
	lines []line
	// at has the first line and the one after the last of each stop.
	at map[string][2]int
}

func newBody(width int) *body { return &body{width: width, at: map[string][2]int{}} }

func (b *body) add(spans ...span) { b.lines = append(b.lines, spans) }

// text adds s, wrapped, in one style.
func (b *body) text(style lipgloss.Style, s string) {
	for l := range strings.SplitSeq(lipgloss.Wrap(s, b.width, "/ "), "\n") {
		b.add(span{text: style.Render(l)})
	}
}

// mark notes that the lines since from are the stop id.
func (b *body) mark(id string, from int) { b.at[id] = [2]int{from, len(b.lines)} }

// hovered underlines what the pointer is on.
func (m *model) hovered(style lipgloss.Style, ids ...string) lipgloss.Style {
	for _, i := range ids {
		if m.hover != "" && m.hover == i {
			return style.Underline(true)
		}
	}
	return style
}

func (m *model) newInput(fd field) *textinput.Model {
	in := textinput.New()
	in.Prompt = ""
	in.EchoCharacter = '•'
	if fd.kind == secretField {
		in.EchoMode = textinput.EchoPassword
	}
	m.styleInput(&in)
	in.SetValue(*fd.value)
	in.CursorEnd()
	return &in
}

func (m *model) styleInput(in *textinput.Model) {
	styles := textinput.DefaultStyles(m.dark)
	styles.Focused.Text, styles.Blurred.Text = m.theme.ink, m.theme.ink
	styles.Cursor.Blink = false
	styles.Cursor.Color = m.theme.accent.GetForeground()
	in.SetStyles(styles)
}

// inputWidth is the widest that a line of text is shown.
const inputWidth = 60

// fieldLines adds the field i: its title, its help, what takes the answer and what is
// wrong with it.
func (m *model) fieldLines(b *body, i int) {
	fd := m.card.fields[i]
	focused := m.focus == id(idField, i)
	start := len(b.lines)
	title := m.theme.title
	if focused {
		title = m.theme.accent
	}
	// A title that only repeats the name of the card is left out.
	if fd.title != stepNames[m.card.step] {
		b.text(title, fd.title)
		b.lines[len(b.lines)-1][0].id = id(idField, i)
	}
	b.text(m.theme.soft, fd.help)
	switch fd.kind {
	case yesNoField:
		b.add()
		m.yesNoLine(b, i)
	case choiceField:
		b.add()
		m.optionLines(b, i)
	default:
		m.inputLines(b, i, focused)
	}
	if m.errs[i] != "" {
		b.text(m.theme.bad, "✗ "+m.errs[i])
	}
	b.mark(id(idField, i), start)
	if focused {
		m.bar(b, start)
	}
}

// bar draws a line at the left of the lines from start, those of what has the focus.
func (m *model) bar(b *body, start int) {
	for i := start; i < len(b.lines); i++ {
		b.lines[i] = append(line{{x: -2, text: m.theme.accent.Render("▎")}}, b.lines[i]...)
	}
}

func (m *model) inputLines(b *body, i int, focused bool) {
	width := min(b.width, inputWidth)
	border := m.theme.hair
	switch {
	case m.errs[i] != "":
		border = m.theme.bad
	case focused:
		border = m.theme.accent
	case m.hover == id(idField, i):
		border = m.theme.ink
	}
	in := m.inputs[i]
	// One column for the cursor behind the text.
	in.SetWidth(width - 5)
	in.SetCursor(in.Position()) // so that the input scrolls to the cursor at this width
	content := lipgloss.NewStyle().Width(width - 4).MaxWidth(width - 4).MaxHeight(1).Render(in.View())
	rule := strings.Repeat("─", width-2)
	target := id(idField, i)
	b.add(span{id: target, text: border.Render("╭" + rule + "╮")})
	b.add(span{id: target, text: border.Render("│ ") + content + border.Render(" │")})
	b.add(span{id: target, text: border.Render("╰" + rule + "╯")})
}

func (m *model) yesNoLine(b *body, i int) {
	fd := m.card.fields[i]
	pill := func(x int, target, label string, on bool) span {
		text, style := "○ "+label, m.theme.soft
		if on {
			text, style = "● "+label, m.theme.button
		}
		return span{x: x, id: target, text: m.hovered(style, target).Render("  " + text + "  ")}
	}
	b.add(pill(0, id(idYes, i), "Yes", *fd.flag), pill(11, id(idNo, i), "No", !*fd.flag))
}

func (m *model) optionLines(b *body, i int) {
	fd := m.card.fields[i]
	focused := m.focus == id(idField, i)
	at := chosen(fd)
	for k, o := range fd.options {
		target := id(idOption, i) + ":" + id("", k)
		pointer, marker := "  ", m.theme.hair.Render("○")
		style, note := m.theme.ink, m.theme.soft
		if k == at {
			marker, style = m.theme.accent.Render("●"), m.theme.title
			if focused {
				pointer = m.theme.accent.Render("▸ ")
			}
		}
		// What is said in brackets after the name of a choice is quieter.
		label, remark, found := strings.Cut(o.Key, " (")
		text := m.hovered(style, target).Render(label)
		if found {
			text += " " + m.hovered(note, target).Render("("+remark)
		}
		start := len(b.lines)
		for n, l := range strings.Split(lipgloss.Wrap(text, b.width-4, " "), "\n") {
			lead := pointer + marker + " "
			if n > 0 {
				lead = "    "
			}
			// The whole width can be clicked, not only the letters.
			b.add(span{id: target, text: lead + l + strings.Repeat(" ", max(b.width-4-lipgloss.Width(l), 0))})
		}
		if k == at {
			b.mark(target, start)
		}
	}
}

// labelWidth is the room for the labels of the summary.
const labelWidth = 14

func (m *model) rowLines(b *body) {
	b.text(m.theme.soft, "Nothing is written yet. Select a line to change it.")
	b.add()
	for i, r := range m.card.rows {
		target := id(idRow, i)
		focused := m.focus == target
		label, value := m.theme.soft, m.theme.ink
		if focused {
			label, value = m.theme.accent, m.theme.title
		}
		if !m.changeable(r) {
			target = ""
		}
		start := len(b.lines)
		for n, l := range strings.Split(lipgloss.Wrap(r.value, b.width-labelWidth, "/ "), "\n") {
			name := ""
			if n == 0 {
				name = r.label
			}
			pad := strings.Repeat(" ", max(b.width-labelWidth-lipgloss.Width(l), 0))
			b.add(span{id: target, text: label.Width(labelWidth).Render(name) + m.hovered(value, target).Render(l) + pad})
		}
		if focused {
			m.bar(b, start)
		}
		b.mark(id(idRow, i), start)
	}
}
