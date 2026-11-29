package tui

import "github.com/charmbracelet/lipgloss"

// Adaptive colours only: no background is ever set, so the view follows the
// terminal's own theme. NO_COLOR is honoured by lipgloss/termenv.
var (
	colAccent = lipgloss.AdaptiveColor{Light: "#0b6bcb", Dark: "#5aa9ff"}
	colRed    = lipgloss.AdaptiveColor{Light: "#c9211e", Dark: "#ff6b6b"}
	colAmber  = lipgloss.AdaptiveColor{Light: "#a15c00", Dark: "#f5a623"}
	colDim    = lipgloss.AdaptiveColor{Light: "#7a7a7a", Dark: "#7d7d7d"}
)

var (
	styleActive = lipgloss.NewStyle().Foreground(colRed)    // an active sensor
	styleWarn   = lipgloss.NewStyle().Foreground(colAmber)  // an on service, an all-interfaces listener, a warning
	styleDim    = lipgloss.NewStyle().Foreground(colDim)    // off, idle, loopback, unfocused borders
	styleAccent = lipgloss.NewStyle().Foreground(colAccent) // the focused panel's border
	styleBold   = lipgloss.NewStyle().Bold(true)
)
