package ui

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

var (
	shellBaseStyle = s.Of(
		s.Width(s.Fill),
		s.Height(s.Fill),
		s.Direction(s.Vertical),
		s.Padding(14, 14, 12, 14),
		s.Gap(10),
	)

	headerRowStyle = s.Of(
		s.Direction(s.Horizontal),
		s.Align(s.Center),
		s.Gap(8),
		s.NoShrink(true),
	)

	scrollTabStyle = s.Of(
		s.Grow(1),
		s.MinHeight(0),
		s.Width(s.Fill),
	)

	tabBodyStyle = s.Of(
		s.Width(s.Fill),
		s.Direction(s.Vertical),
		s.Gap(10),
		s.Padding(0, 2, 4, 0),
	)

	rowCenterStyle = s.Of(
		s.Direction(s.Horizontal),
		s.Align(s.Center),
		s.Gap(8),
	)

	rowBetweenStyle = s.Of(
		s.Direction(s.Horizontal),
		s.Align(s.Center),
		s.Justify(s.SpaceBetween),
		s.Gap(8),
	)

	titleTextStyle = s.Of(
		s.FontSize(15),
		s.FontWeight(s.Semibold),
		s.TextColor(s.Palette.Text),
		s.SingleLine(true),
	)

	sectionTitleStyle = s.Of(
		s.FontSize(12.5),
		s.FontWeight(s.Semibold),
		s.TextColor(s.Palette.Text),
	)

	bodyTextStyle = s.Of(
		s.FontSize(12.5),
		s.TextColor(s.Palette.Text),
	)

	mutedTextStyle = s.Of(
		s.FontSize(11.5),
		s.TextColor(s.Palette.TextMuted),
	)

	tabularMutedStyle = s.Of(
		s.FontSize(11.5),
		s.TextColor(s.Palette.TextMuted),
		s.FontFeatures("tnum"),
	)

	tabularValueStyle = s.Of(
		s.FontSize(12),
		s.FontWeight(s.Medium),
		s.TextColor(s.Palette.Text),
		s.FontFeatures("tnum"),
	)

	compactButtonStyle = s.Of(
		s.Padding(4, 10),
		s.FontSize(12),
		s.Radius(6),
	)

	dangerButtonStyle = s.Of(
		s.Padding(4, 10),
		s.FontSize(12),
		s.Radius(6),
		s.TextColor(s.Palette.Danger),
	)

	selectTriggerStyle = s.Of(
		s.Direction(s.Horizontal),
		s.Align(s.Center),
		s.Justify(s.SpaceBetween),
		s.Gap(6),
		s.Padding(5, 10),
		s.MinHeight(28),
		s.Radius(6),
		s.Background(s.Palette.Surface),
		s.BorderWidth(1),
		s.BorderColor(s.Palette.Border),
		s.Hover(s.Background(s.Palette.SurfaceHover)),
		s.Pressed(s.Background(s.Palette.SurfacePressed)),
	)

	selectPopupStyle = s.Of(
		s.Padding(4),
		s.Gap(2),
		s.Radius(8),
		s.MinWidth(160),
		s.MaxHeight(260),
		s.Overflow(s.Scroll),
		s.Background(s.Palette.Background),
		s.BorderWidth(1),
		s.BorderColor(s.Palette.Border),
		s.Shadow(s.BoxShadow{Y: 6, Blur: 20, Color: s.RGBA(0, 0, 0, 0.18)}),
	)

	selectOptionStyle = s.Of(
		s.Direction(s.Horizontal),
		s.Align(s.Center),
		s.Gap(6),
		s.Padding(5, 8),
		s.MinHeight(24),
		s.Radius(5),
		s.Cursor(s.CursorDefault),
		s.Hover(s.Background(s.Palette.Accent.Alpha(0.14))),
		s.Focused(s.Background(s.Palette.Accent), s.TextColor(s.Palette.AccentText)),
	)

	selectGroupHeaderStyle = s.Of(
		s.FontSize(10.5),
		s.FontWeight(s.Semibold),
		s.TextColor(s.Palette.TextMuted),
		s.Padding(6, 8, 2, 8),
	)

	cardSurfaceVibrant = s.LightDark(
		s.RGBA(255, 255, 255, 0.72),
		s.RGBA(255, 255, 255, 0.08),
	)
	cardBorderVibrant = s.LightDark(
		s.RGBA(0, 0, 0, 0.08),
		s.RGBA(255, 255, 255, 0.11),
	)
)

func shellStyle(vibrant bool) s.Attr {
	if vibrant {
		return s.Of(
			shellBaseStyle,
			s.Radius(14),
			s.BorderWidth(1),
			s.BorderColor(cardBorderVibrant),
		)
	}
	return s.Of(
		shellBaseStyle,
		s.Background(s.Palette.Background),
		s.Radius(14),
		s.BorderWidth(1),
		s.BorderColor(s.Palette.Border),
	)
}

func cardStyle(vibrant bool) s.Attr {
	base := s.Of(
		s.Width(s.Fill),
		s.Direction(s.Vertical),
		s.Padding(11, 12),
		s.Gap(8),
		s.Radius(10),
		s.BorderWidth(1),
		s.NoShrink(true),
	)
	if vibrant {
		return s.Of(base, s.Background(cardSurfaceVibrant), s.BorderColor(cardBorderVibrant))
	}
	return s.Of(base, s.Background(s.Palette.Surface), s.BorderColor(s.Palette.Border))
}

func alertBannerStyle(tone s.Color) s.Attr {
	return s.Of(
		s.Width(s.Fill),
		s.Direction(s.Horizontal),
		s.Padding(8, 10),
		s.Gap(8),
		s.Align(s.Center),
		s.Radius(8),
		s.Background(tone.Alpha(0.12)),
		s.BorderWidth(1),
		s.BorderColor(tone.Alpha(0.30)),
		s.NoShrink(true),
	)
}

func inlineNoticeBoxStyle(tone s.Color) s.Attr {
	return s.Of(
		s.Width(s.Fill),
		s.Direction(s.Vertical),
		s.Padding(9, 10),
		s.Gap(6),
		s.Radius(8),
		s.Background(tone.Alpha(0.10)),
		s.BorderWidth(1),
		s.BorderColor(tone.Alpha(0.28)),
		s.NoShrink(true),
	)
}

func roleTagPill(textFn func() string, color s.Color) ui.Element {
	return ui.Row().Style(
		s.Align(s.Center),
		s.Padding(2, 6),
		s.Radius(5),
		s.NoShrink(true),
		s.Background(color.Alpha(0.12)),
		s.BorderWidth(1),
		s.BorderColor(color.Alpha(0.24)),
	).Children(func() {
		ui.Text(textFn).Style(
			s.FontSize(10),
			s.FontWeight(s.Medium),
			s.TextColor(color),
			s.SingleLine(true),
		)
	})
}

func cardColumn(vibrant ui.Reader[bool], children func()) ui.Element {
	return ui.Column().Style(s.Dynamic(func() s.Attr {
		return cardStyle(vibrant.Get())
	})).Children(children)
}

func statusPill(textFn func() string, colorFn func() s.Color) ui.Element {
	return ui.Row().Style(
		s.Align(s.Center),
		s.Gap(5),
		s.Padding(3, 8),
		s.Radius(999),
		s.NoShrink(true),
		s.Dynamic(func() s.Attr {
			c := colorFn()
			return s.Of(s.Background(c.Alpha(0.15)), s.BorderWidth(1), s.BorderColor(c.Alpha(0.28)))
		}),
	).Children(func() {
		ui.Column().Style(
			s.Width(6),
			s.Height(6),
			s.Radius(3),
			s.NoShrink(true),
			s.Dynamic(func() s.Attr {
				return s.Background(colorFn())
			}),
		)
		ui.Text(textFn).Style(
			s.FontSize(11),
			s.FontWeight(s.Medium),
			s.SingleLine(true),
			s.Dynamic(func() s.Attr {
				return s.TextColor(colorFn())
			}),
		)
	})
}

type selectOption[T comparable] struct {
	Value   T
	Label   string
	Group   string
	Subtext string
}

func renderSelect[T comparable](
	selected *ui.Signal[T],
	label string,
	displayFn func() string,
	optionsFn func() []selectOption[T],
	onSelect func(T),
	extraStyle ...s.Attr,
) ui.Element {
	sel := ui.SelectBase(selected)
	trigger := sel.Trigger.Label(label).Style(selectTriggerStyle)
	for _, st := range extraStyle {
		trigger.Style(st)
	}
	trigger.Children(func() {
		ui.Text(displayFn).Style(
			s.FontSize(12),
			s.SingleLine(true),
			s.Grow(1),
			s.MinWidth(0),
		)
		ui.Text("▾").Style(s.FontSize(10), s.TextColor(s.Palette.TextMuted), s.NoShrink(true))
	})
	trigger.OnChange(func() {
		if onSelect != nil {
			onSelect(selected.Peek())
		}
	})
	sel.Popup(func(panel ui.Element) {
		panel.Style(selectPopupStyle)
		opts := optionsFn()
		lastGroup := ""
		for _, opt := range opts {
			if opt.Group != "" && opt.Group != lastGroup {
				lastGroup = opt.Group
				ui.Text(opt.Group).Style(selectGroupHeaderStyle)
			}
			itemOpt := opt
			sel.Item(itemOpt.Value).Label(itemOpt.Label).Style(selectOptionStyle).Children(func() {
				ui.Text(func() string {
					if selected.Get() == itemOpt.Value {
						return "✓"
					}
					return ""
				}).Style(s.Width(12), s.FontSize(11), s.NoShrink(true))
				ui.Text(itemOpt.Label).Style(s.FontSize(12), s.SingleLine(true), s.Grow(1))
				if itemOpt.Subtext != "" {
					ui.Text(itemOpt.Subtext).Style(s.FontSize(10.5), s.TextColor(s.Palette.TextMuted), s.NoShrink(true))
				}
			})
		}
	})
	return trigger
}
