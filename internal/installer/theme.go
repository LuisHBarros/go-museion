package installer

import (
	"image/color"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/colorprofile"
)

// theme is the look of the wizard: ink and paper, as in the web app. Nothing is told by
// colour alone, so that it still reads with NO_COLOR: bold, reverse, underline and the
// glyphs say the same.
type theme struct {
	ink, title, soft, hair lipgloss.Style
	accent, good, bad      lipgloss.Style
	// button is the one that Enter is about to press.
	button lipgloss.Style
	// spine are the colours of the books in the header.
	spine [4]color.Color
	// fade are the two ends of the ruled lines, the same without 24 bit colour: the
	// steps between would be rounded to colours that do not belong.
	fade [2]color.Color
}

// newTheme makes the colours for a terminal. Each has its own value for 16 and for 256
// colours: the nearest one that would be computed for a warm grey is often unreadable.
func newTheme(dark bool, profile colorprofile.Profile) theme {
	complete := lipgloss.Complete(profile)
	pick := lipgloss.LightDark(dark)
	paint := func(lightANSI, darkANSI, light256, dark256, light, darkHex string) color.Color {
		return complete(
			pick(lipgloss.Color(lightANSI), lipgloss.Color(darkANSI)),
			pick(lipgloss.Color(light256), lipgloss.Color(dark256)),
			pick(lipgloss.Color(light), lipgloss.Color(darkHex)),
		)
	}
	ink := paint("0", "15", "235", "230", "#2e271b", "#efe6d2")
	soft := paint("8", "7", "241", "144", "#6e634d", "#ab9f84")
	hair := paint("8", "8", "144", "240", "#b3a27e", "#5f5541")
	accent := paint("5", "3", "94", "179", "#8a4a1f", "#e0a866")
	good := paint("2", "2", "64", "108", "#4d6a2a", "#9cbd7c")
	bad := paint("1", "1", "124", "167", "#9c2f22", "#e5806c")
	blue := paint("4", "4", "24", "67", "#2f5670", "#7ea6bd")

	style := func(c color.Color) lipgloss.Style { return lipgloss.NewStyle().Foreground(c) }
	fade := [2]color.Color{accent, hair}
	if profile != colorprofile.TrueColor {
		fade = [2]color.Color{hair, hair}
	}
	return theme{
		ink:    style(ink),
		title:  style(ink).Bold(true),
		soft:   style(soft),
		hair:   style(hair),
		accent: style(accent).Bold(true),
		good:   style(good),
		bad:    style(bad).Bold(true),
		button: style(accent).Bold(true).Reverse(true),
		spine:  [4]color.Color{accent, good, blue, soft},
		fade:   fade,
	}
}
