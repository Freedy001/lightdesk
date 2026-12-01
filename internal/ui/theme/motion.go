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
	TextColorEase = ui.Animation{
		Duration: 150 * time.Millisecond,
		Ease:     ui.EaseOut,
		Oklab:    true,
	}
	PillMotion = ui.ElementTransition{
		Animation: &ui.Snappy,
		Enter:     &ui.Motion{Y: 6, Scale: 0.96, Blur: 3},
		Exit:      &ui.Motion{Y: -4, Scale: 0.96, Blur: 3},
	}
	SwitchSpring = ui.Animation{
		Spring: ui.SpringOptions{Duration: 260 * time.Millisecond, Bounce: 0.10},
	}
	SwitchMotion = ui.ElementTransition{
		Position:  true,
		Animation: &SwitchSpring,
	}
	TabSpring = ui.Animation{
		Spring: ui.SpringOptions{Duration: 280 * time.Millisecond, Bounce: 0.12},
	}
	CollapseMotion = ui.ElementTransition{
		Animation: &ui.Animation{Duration: 200 * time.Millisecond, Ease: ui.EaseOut},
		Enter:     &ui.Motion{Collapse: true},
		Exit:      &ui.Motion{Collapse: true},
	}
)
