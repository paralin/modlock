package hud

import (
	"github.com/paralin/modlock/mod"
	"github.com/paralin/modlock/mod/theme"
	"github.com/paralin/modlock/mod/ui"
)

// Switch is a track whose knob sits right on an accent fill when on and left
// on a lit fill when off, beside the setting's name.
type Switch struct {
	// On is whether the setting is on.
	On bool
	// OnToggle takes the state a press asks for.
	OnToggle func(p mod.Player, on bool)
	// Style is drawn over the switch's style.
	Style ui.Style
	// Text names the setting; empty draws the track alone.
	Text string
}

// Render returns the switch's button.
func (s Switch) Render() ui.Node {
	// The state sets the side the knob sits on and each part's color.
	var align ui.Align = ui.Left
	track, knob, color := theme.Lit, theme.Quiet, theme.Quiet
	if s.On {
		track, knob, align, color = string(theme.Accent), string(theme.OnAccent), ui.Right, string(theme.Text)
	}

	// A press asks for the other state.
	var onPress func(p mod.Player)
	if s.OnToggle != nil {
		onPress = func(p mod.Player) { s.OnToggle(p, !s.On) }
	}

	// The knob sits in the track, and the name reads to the right of it.
	children := ui.Nodes{panel(ui.Style{
		Width:         ui.Px(36),
		Height:        ui.Px(20),
		VerticalAlign: ui.Center,
		BorderRadius:  10,
		Background:    track,
		Transition:    &ui.Transition{Seconds: theme.HoverSeconds},
	}, panel(ui.Style{
		Width:           ui.Px(14),
		Height:          ui.Px(14),
		Margin:          ui.Edges{3},
		BorderRadius:    7,
		HorizontalAlign: align,
		Background:      knob,
	}, nil))}
	if s.Text != "" {
		children = append(children, panel(
			ui.Style{VerticalAlign: ui.Center, Margin: ui.Edges{0, 0, 0, 8}},
			ui.Label{Style: ui.Style{FontSize: 16, Color: color}, Text: s.Text},
		))
	}
	return control(ui.Style{Flow: ui.Right, Height: ui.Px(theme.RowControl)}.Merge(s.Style), nil, onPress, children)
}
