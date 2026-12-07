package ui

import (
	"fmt"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"xiaomi-mic/internal/i18n"
	"xiaomi-mic/internal/permissions"
)

type permissionItemSpec struct {
	Kind    permissions.Kind
	Title   string
	DescKey string
	TagKey  string
	TagTone s.Color
}

var permissionSpecs = []permissionItemSpec{
	{Kind: permissions.KindBluetooth, Title: "perm.bluetooth", DescKey: "perm.bluetooth_desc", TagKey: "perm.tag.required", TagTone: s.Palette.Accent},
	{Kind: permissions.KindInputMonitoring, Title: "perm.input_monitoring", DescKey: "perm.input_monitoring_desc", TagKey: "perm.tag.keymap", TagTone: s.Palette.TextMuted},
	{Kind: permissions.KindAccessibility, Title: "perm.accessibility", DescKey: "perm.accessibility_desc", TagKey: "perm.tag.keymap", TagTone: s.Palette.TextMuted},
	{Kind: permissions.KindMicrophone, Title: "perm.microphone", DescKey: "perm.microphone_desc", TagKey: "perm.tag.optional", TagTone: s.Palette.TextMuted},
}

func (a *AppUI) renderPermissionsTab(vibrant ui.Reader[bool]) {
	// Summary Header Card
	cardColumn(vibrant, func() {
		ui.Column().Style(s.Gap(3)).Children(func() {
			ui.Text(func() string {
				lang := a.lang.Get()
				missing := a.snap.Get().Permissions.MissingCount()
				if missing == 0 {
					if lang == i18n.LangZhHans {
						return "所有系统权限均已就绪"
					}
					return "All permissions are granted"
				}
				if lang == i18n.LangZhHans {
					return fmt.Sprintf("还有 %d 项权限需要授权", missing)
				}
				return fmt.Sprintf("%d permission(s) require attention", missing)
			}).Style(sectionTitleStyle)

			ui.Text(func() string {
				return i18n.T(a.lang.Get(), "perm.auto_detect_hint")
			}).Style(mutedTextStyle)
		})

		ui.Row().Style(rowCenterStyle, s.Padding(2, 0, 0, 0)).Children(func() {
			ui.Button(func() string {
				return i18n.T(a.lang.Get(), "perm.reveal_app")
			}).Style(compactButtonStyle).OnClick(func() {
				go func() { _ = a.ctrl.RevealAppInFinder() }()
			})

			ui.Button(func() string {
				return i18n.T(a.lang.Get(), "perm.refresh_status")
			}).Style(compactButtonStyle).OnClick(func() {
				a.ctrl.RequestRefreshPermissions()
			})
		})
	})

	// 4 Permission Cards
	for _, spec := range permissionSpecs {
		item := spec
		cardColumn(vibrant, func() {
			ui.Row().Style(rowBetweenStyle).Children(func() {
				ui.Row().Style(s.Direction(s.Horizontal), s.Align(s.Center), s.Gap(6), s.Grow(1), s.MinWidth(0)).Children(func() {
					ui.Text(func() string {
						return i18n.T(a.lang.Get(), item.Title)
					}).Style(sectionTitleStyle)

					roleTagPill(func() string {
						return i18n.T(a.lang.Get(), item.TagKey)
					}, item.TagTone)
				})

				statusPill(
					func() string {
						st := a.snap.Get().Permissions.StatusFor(item.Kind)
						return permissionStatusLabel(a.lang.Get(), st)
					},
					func() s.Color {
						st := a.snap.Get().Permissions.StatusFor(item.Kind)
						return permissionStatusColor(st)
					},
				)
			})

			ui.Text(func() string {
				return i18n.T(a.lang.Get(), item.DescKey)
			}).Style(mutedTextStyle)

			ui.Show(func() bool {
				return a.snap.Get().Permissions.StatusFor(item.Kind) != permissions.StatusGranted
			}, func() {
				ui.Show(func() bool {
					gp := a.snap.Get().GuidingPermission
					return gp != nil && *gp == item.Kind
				}, func() {
					ui.Row().Style(alertBannerStyle(s.Palette.Accent)).Children(func() {
						ui.Text(func() string {
							return i18n.T(a.lang.Get(), "perm.guiding_status")
						}).Style(s.FontSize(11), s.TextColor(s.Palette.Accent), s.Grow(1))

						ui.Button(func() string {
							return i18n.T(a.lang.Get(), "perm.cancel_guide")
						}).Style(compactButtonStyle).OnClick(func() {
							a.ctrl.CancelPermissionGuide()
						})
					})
				}, func() {
					ui.Row().Style(rowCenterStyle, s.Padding(2, 0, 0, 0)).Children(func() {
						ui.PrimaryButton(func() string {
							return i18n.T(a.lang.Get(), "perm.guide_action")
						}).Style(compactButtonStyle).OnClick(func() {
							a.ctrl.GuidePermission(item.Kind)
						})

						ui.Button(func() string {
							return i18n.T(a.lang.Get(), "perm.open_settings")
						}).Style(compactButtonStyle).OnClick(func() {
							go func() { _ = a.ctrl.OpenPermissionSettings(item.Kind) }()
						})
					})
				})
			})
		})
	}

	// Conditional reauthorize tip card shown only when at least one permission is Denied
	ui.Show(func() bool {
		return hasDeniedPermission(a.snap.Get().Permissions)
	}, func() {
		cardColumn(vibrant, func() {
			ui.Text(func() string {
				return i18n.T(a.lang.Get(), "perm.reauthorize_tip")
			}).Style(mutedTextStyle)
		})
	})
}

func hasDeniedPermission(p permissions.Snapshot) bool {
	return p.Bluetooth == permissions.StatusDenied ||
		p.InputMonitoring == permissions.StatusDenied ||
		p.Accessibility == permissions.StatusDenied ||
		p.Microphone == permissions.StatusDenied
}

func permissionStatusLabel(lang i18n.Lang, st permissions.Status) string {
	switch st {
	case permissions.StatusGranted:
		return i18n.T(lang, "perm.status.granted")
	case permissions.StatusRestricted:
		return i18n.T(lang, "perm.status.restricted")
	case permissions.StatusUnavailable:
		return i18n.T(lang, "perm.status.unavailable")
	default:
		return i18n.T(lang, "perm.status.not_granted")
	}
}

func permissionStatusColor(st permissions.Status) s.Color {
	switch st {
	case permissions.StatusGranted:
		return s.Palette.Success
	case permissions.StatusDenied:
		return s.Palette.Danger
	case permissions.StatusNotDetermined, permissions.StatusRestricted:
		return s.Palette.Warning
	default:
		return s.Palette.TextMuted
	}
}
