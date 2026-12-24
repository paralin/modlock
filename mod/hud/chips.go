package hud

import (
	"github.com/paralin/modlock/mod"
	"github.com/paralin/modlock/mod/theme"
	"github.com/paralin/modlock/mod/ui"
)

// Chips is a row of outlined options. The chosen chip fills with the
// accent's wash under an accent edge, and the rest light as the pointer
// enters.
type Chips struct {
	// Options are the choices' names, in order.
	Options []string
	// Selected is the index of the chosen option, or -1 for none.
	Selected int
	// OnSelect takes the index of the chip pressed.
	OnSelect func(p mod.Player, index int)
	// Style is drawn over the row's style.
	Style ui.Style
}

// Render returns the row of chips.
func (c Chips) Render() ui.Node {
	chips := make(ui.Nodes, len(c.Options))
	for i, name := range c.Options {
		style := ui.Style{
			Height:       ui.Px(theme.Control),
			Padding:      ui.Edges{0, 12},
			Margin:       ui.Edges{0, 8, 0, 0},
			BorderRadius: theme.Radius,
			BorderWidth:  1,
			BorderColor:  theme.Hairline,
			Background:   theme.Clear,
		}
		if i == len(c.Options)-1 {
			style.Margin = ui.Edges{0}
		}
		hover := &ui.Style{Background: theme.Raised, BorderColor: theme.Faint}
		if i == c.Selected {
			style.BorderColor, style.Background, hover = string(theme.Accent), theme.Chosen, nil
		}
		chips[i] = control(style, hover, pick(c.OnSelect, i), controlText(name, string(theme.Text), false))
	}
	return panel(ui.Style{Flow: ui.Right}.Merge(c.Style), chips)
}
