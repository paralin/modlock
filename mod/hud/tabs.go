package hud

import (
	"github.com/paralin/modlock/mod"
	"github.com/paralin/modlock/mod/theme"
	"github.com/paralin/modlock/mod/ui"
)

// Tabs is a row of equal tabs across its width, each a page's name over a
// rule: the selected tab's name lit over an accent rule, the rest quiet over
// a hairline.
type Tabs struct {
	// Tabs are the pages' names, in order.
	Tabs []string
	// Selected is the index of the page the screen shows.
	Selected int
	// OnSelect takes the index of the tab pressed.
	OnSelect func(p mod.Player, index int)
	// Style is drawn over the row's style.
	Style ui.Style
}

// Render returns the row of tabs.
func (t Tabs) Render() ui.Node {
	tabs := make(ui.Nodes, len(t.Tabs))
	for i, name := range t.Tabs {
		color, rule, hover := theme.Quiet, theme.Hairline, &ui.Style{Background: theme.Raised}
		if i == t.Selected {
			color, rule, hover = string(theme.Text), string(theme.Accent), nil
		}
		tabs[i] = control(
			ui.Style{Flow: ui.Down, Width: ui.Fill, Height: ui.Px(theme.Control + 8)},
			hover,
			pick(t.OnSelect, i),
			ui.Nodes{
				panel(ui.Style{Width: ui.Fill, Height: ui.Px(theme.Control + 5)}, controlText(name, color, true)),
				panel(ui.Style{Width: ui.Fill, Height: ui.Px(3), Background: rule}, nil),
			},
		)
	}
	return panel(ui.Style{Flow: ui.Right, Width: ui.Fill}.Merge(t.Style), tabs)
}
