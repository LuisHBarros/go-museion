package installer

import (
	"fmt"
	"strings"
	"time"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

type itemState int

const (
	running itemState = iota
	finished
	failed
)

// item is one line of the checklist of the installation.
type item struct {
	text  string
	state itemState
}

// progress is what the flow has said it does.
type progress struct {
	items []item
	log   []string
	// logBack is how many lines before the end of the output the box ends.
	logBack int
	// elapsed is the time that the flow has worked, since has not run while the user is
	// asked something.
	elapsed time.Duration
	since   time.Time
}

// installing reports whether the flow has started to do things.
func (p *progress) installing() bool { return len(p.items) > 0 }

// pause stops the clock.
func (p *progress) pause(now time.Time) {
	if !p.since.IsZero() {
		p.elapsed += now.Sub(p.since)
		p.since = time.Time{}
	}
}

// settle ends the running line, if there is one.
func (p *progress) settle(state itemState) {
	if n := len(p.items); n > 0 && p.items[n-1].state == running {
		p.items[n-1].state = state
	}
}

func (p *progress) record(msg any, now time.Time) {
	if p.since.IsZero() {
		p.since = now
	}
	switch msg := msg.(type) {
	case busyMsg:
		p.settle(finished)
		p.items = append(p.items, item{text: string(msg)})
	case stepMsg:
		// It takes the place of what was busy.
		if n := len(p.items); n > 0 && p.items[n-1].state == running {
			p.items = p.items[:n-1]
		}
		p.items = append(p.items, item{string(msg), finished})
	case failMsg:
		p.settle(failed)
		p.items = append(p.items, item{msg.problem, failed})
		if msg.detail != "" {
			p.add(strings.Split(msg.detail, "\n"))
		}
	case logMsg:
		p.add(msg)
	}
}

func (p *progress) add(lines []string) {
	p.log = lastLines(append(p.log, lines...), keptLines)
}

func (p *progress) scrollLog(n int) {
	p.logBack = max(min(p.logBack+n, len(p.log)-1), 0)
}

func (m *model) askingBody(l layout) *body {
	width, _ := l.inner()
	b := newBody(width)
	b.text(m.theme.title, "Stop the installation?")
	b.add()
	b.text(m.theme.soft, "Docker is told to stop. The files that are written stay in the folder, and the"+
		" message that follows says how to go on.")
	return b
}

// drawProgress shows the checklist, a line that moves and the output of docker.
func (m *model) drawProgress(c *canvas, l layout) {
	width, height := l.inner()
	b := newBody(width)
	title := stepNames[m.current()]
	switch {
	case m.stopping:
		title = "Stopping"
		b.add(span{text: m.spin.View() + " " + m.theme.title.Render("Stopping; this can take a few seconds")})
		b.add()
	case !m.installing():
		b.add(span{text: m.theme.accent.Render(m.spin.View()) + " " + m.theme.soft.Render("One moment")})
		m.drawCard(c, l, title, b)
		return
	}
	for _, it := range m.items {
		m.itemLines(b, it)
	}
	// The buttons have no place here, so the body has their lines too.
	height += 2
	b.add()
	b.add(span{text: m.sweep(width)})
	m.logLines(b, height-len(b.lines))
	// A list longer than the card shows its end.
	b.lines = b.lines[max(len(b.lines)-height, 0):]
	for y, spans := range b.lines {
		for _, s := range spans {
			c.put(l.x+3+s.x, l.y+1+y, 2, s.id, ansi.Truncate(s.text, width-s.x, "…"))
		}
	}
	b.lines = nil
	m.drawCard(c, l, title, b)
	spent := m.elapsed
	if !m.since.IsZero() {
		spent += m.now().Sub(m.since)
	}
	clock := fmt.Sprintf(" %02d:%02d ", int(spent.Minutes()), int(spent.Seconds())%60)
	c.put(l.x+l.w-len(clock)-2, l.y, 3, "", m.theme.soft.Render(clock))
}

func (m *model) itemLines(b *body, it item) {
	mark, style := m.theme.accent.Render(m.spin.View()), m.theme.title
	switch it.state {
	case finished:
		mark, style = m.theme.good.Render("✓"), m.theme.ink
	case failed:
		mark, style = m.theme.bad.Render("✗"), m.theme.bad
	}
	for n, l := range strings.Split(lipgloss.Wrap(it.text, b.width-2, " "), "\n") {
		if n > 0 {
			mark = " "
		}
		b.add(span{text: mark + " " + style.Render(l)})
	}
}

// sweep is a shelf with a light that runs along it, so that something moves while there
// is nothing new to show, as when an image is downloaded.
func (m *model) sweep(width int) string {
	const lamp = 8
	at := int(m.now().UnixMilli()/60) % (width + lamp)
	var s strings.Builder
	for x := range width {
		if x <= at && x > at-lamp {
			s.WriteString(m.theme.accent.Render("━"))
			continue
		}
		s.WriteString(m.theme.hair.Render("─"))
	}
	return s.String()
}

// logLines adds a box with the last lines of docker's output, in height lines.
func (m *model) logLines(b *body, height int) {
	rows := height - 2
	if rows < 1 || len(m.log) == 0 {
		return
	}
	end := max(len(m.log)-m.logBack, min(rows, len(m.log)))
	lines := m.log[max(end-rows, 0):end]
	b.add(span{text: m.theme.hair.Render("╭─ ") + m.theme.soft.Render("docker") + " " +
		m.theme.hair.Render(strings.Repeat("─", max(b.width-11, 0))+"╮")})
	text := m.theme.soft.Width(b.width - 4)
	for _, l := range lines {
		b.add(span{text: m.theme.hair.Render("│ ") + text.Render(ansi.Truncate(l, b.width-4, "…")) +
			m.theme.hair.Render(" │")})
	}
	b.add(span{text: m.theme.hair.Render("╰" + strings.Repeat("─", b.width-2) + "╯")})
}
