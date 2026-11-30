package theme

import (
	"time"

	"github.com/egoist/mygo/ui"
)

// Shared element transitions used across UI modules.
var (
	ColorEase = ui.ElementTransition{
		Colors:    true,
		Shadows:   true,
		Animation: &ui.Animation{Duration: 150 * time.Millisecond, Ease: ui.EaseOut, Oklab: true},
	}
	PillMotion = ui.ElementTransition{
		Animation: &ui.Snappy,
		Enter:     &ui.Motion{Y: 6, Scale: 0.96, Blur: 3},
		Exit:      &ui.Motion{Y: -4, Scale: 0.96, Blur: 3},
	}
	SwitchMotion = ui.ElementTransition{
		Position: true,
		Duration: 180 * time.Millisecond,
		Ease:     ui.EaseOut,
	}
)
