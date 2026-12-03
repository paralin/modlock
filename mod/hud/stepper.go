package hud

import (
	"github.com/paralin/modlock/mod"
	"github.com/paralin/modlock/mod/theme"
	"github.com/paralin/modlock/mod/ui"
)

// Stepper is a value between two arrows, each a full control square, so a
// player steps through a list without a menu. It fills its width unless its
// style says otherwise.
type Stepper struct {
	// Value is the current value's name.
	Value string
	// OnStep takes -1 for the left arrow and 1 for the right.
	OnStep func(p mod.Player, step int)
	// Style is drawn over the row's style.
	Style ui.Style
}

// Render returns the stepper's row.
func (s Stepper) Render() ui.Node {
	arrow := func(glyph string, step int) ui.Node {
		return control(
			ui.Style{
				Width:        ui.Px(theme.Control),
				Height:       ui.Px(theme.Control),
				Background:   theme.Raised,
				BorderRadius: theme.Radius,
			},
			&ui.Style{Background: theme.Lit},
			pick(s.OnStep, step),
			ui.Label{
				Style: ui.Style{
					FontSize:        30,
					Bold:            true,
					Color:           string(theme.Text),
					HorizontalAlign: ui.Center,
					VerticalAlign:   ui.Center,
					Margin:          ui.Edges{0, 0, 3, 0},
				},
				Text: glyph,
			},
		)
	}
	return panel(ui.Style{Flow: ui.Right, Width: ui.Fill}.Merge(s.Style), ui.Nodes{
		arrow("‹", -1),
		panel(ui.Style{
			Width:        ui.Fill,
			Height:       ui.Px(theme.Control),
			Margin:       ui.Edges{0, 4},
			Background:   theme.Plate,
			BorderRadius: theme.Radius,
			BorderWidth:  1,
			BorderColor:  theme.Hairline,
		}, controlText(s.Value, string(theme.Text), false)),
		arrow("›", 1),
	})
}
