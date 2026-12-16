package ui

import (
	"fmt"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"xiaomi-mic/internal/ble"
	"xiaomi-mic/internal/core"
	"xiaomi-mic/internal/i18n"
	"xiaomi-mic/internal/updater"
)

// RenderPanel builds the reactive native UI tree for the menubar popover window.
func (a *AppUI) RenderPanel() {
	c := ui.Current()
	a.mu.Lock()
	a.panelCtx = c
	a.mu.Unlock()
	ui.OnCleanup(func() {
		a.mu.Lock()
		if a.panelCtx == c {
			a.panelCtx = nil
		}
		a.mu.Unlock()
	})

	c.Root().Style(s.Background(s.Transparent))
	vibrant := c.Vibrancy()

	ui.Shortcut(0, ui.KeyEscape, a.ClosePanel)
	ui.Shortcut(ui.Cmd, ui.KeyW, a.ClosePanel)
	ui.Shortcut(ui.Cmd, ui.KeyQ, mygo.App.Quit)

	ui.Column().Style(s.Dynamic(func() s.Attr {
		return shellStyle(vibrant.Get())
	})).Children(func() {
		// Compact Header
		ui.Row().Style(headerRowStyle).Children(func() {
			ui.Text(func() string {
				return i18n.T(a.lang.Get(), "app.name")
			}).Style(titleTextStyle)

			statusPill(
				func() string {
					return remoteStatusText(a.lang.Get(), a.snap.Get().Remote)
				},
				func() s.Color {
					return remoteStatusColor(a.snap.Get().Remote)
				},
			)

			ui.Spacer()

			// Compact header battery badge (only when connected with battery and no permission alert)
			ui.Show(func() bool {
				snap := a.snap.Get()
				return snap.Remote.Connected && snap.Remote.BatteryPercent != nil && snap.Permissions.MissingCount() == 0
			}, func() {
				ui.Row().
					Label("Header Battery").
					Style(
						s.Align(s.Center),
						s.Padding(3, 7),
						s.Radius(999),
						s.Cursor(s.CursorDefault),
						s.NoShrink(true),
						s.Dynamic(func() s.Attr {
							c := headerBatteryColor(a.snap.Get())
							return s.Of(
								s.Background(c.Alpha(0.12)),
								s.BorderWidth(1),
								s.BorderColor(c.Alpha(0.28)),
							)
						}),
					).
					OnClick(func() {
						a.activeTab.Set(TabOverview)
					}).
					Children(func() {
						ui.Text(func() string {
							r := a.snap.Get().Remote
							if r.BatteryPercent == nil {
								return ""
							}
							return fmt.Sprintf("%d%%", *r.BatteryPercent)
						}).Style(
							s.FontSize(11),
							s.FontWeight(s.Semibold),
							s.SingleLine(true),
							s.FontFeatures("tnum"),
							s.Dynamic(func() s.Attr {
								return s.TextColor(headerBatteryColor(a.snap.Get()))
							}),
						)
					})
			})

			// Conditional update available badge
			ui.Show(func() bool {
				u := a.snap.Get().Update
				return u.Status == updater.StatusAvailable && u.Latest != nil
			}, func() {
				ui.Row().
					Label("Update Available").
					Style(
						s.Align(s.Center),
						s.Gap(4),
						s.Padding(3, 8),
						s.Radius(999),
						s.Background(s.Palette.Accent.Alpha(0.16)),
						s.BorderWidth(1),
						s.BorderColor(s.Palette.Accent.Alpha(0.35)),
						s.Cursor(s.CursorDefault),
						s.NoShrink(true),
						s.Hover(s.Background(s.Palette.Accent.Alpha(0.24))),
					).
					OnClick(func() {
						a.activeTab.Set(TabSettings)
					}).
					Children(func() {
						ui.Text(func() string {
							u := a.snap.Get().Update
							if u.Latest != nil && u.Latest.Version != "" {
								return "v" + u.Latest.Version
							}
							return "Update"
						}).Style(
							s.FontSize(11),
							s.FontWeight(s.Semibold),
							s.TextColor(s.Palette.Accent),
							s.SingleLine(true),
							s.FontFeatures("tnum"),
						)
					})
			})

			// Conditional permission warning badge (only when missing > 0)
			ui.Show(func() bool {
				return a.snap.Get().Permissions.MissingCount() > 0
			}, func() {
				ui.Row().
					Label("Permissions Alert").
					Style(
						s.Align(s.Center),
						s.Gap(4),
						s.Padding(3, 8),
						s.Radius(999),
						s.Background(s.Palette.Warning.Alpha(0.16)),
						s.BorderWidth(1),
						s.BorderColor(s.Palette.Warning.Alpha(0.35)),
						s.Cursor(s.CursorDefault),
						s.NoShrink(true),
						s.Hover(s.Background(s.Palette.Warning.Alpha(0.24))),
					).
					OnClick(func() {
						a.activeTab.Set(TabPermissions)
						a.ctrl.RequestRefreshPermissions()
					}).
					Children(func() {
						ui.Text(func() string {
							n := a.snap.Get().Permissions.MissingCount()
							lang := a.lang.Get()
							if lang == i18n.LangZhHans {
								return fmt.Sprintf("%d 项权限", n)
							}
							return fmt.Sprintf("%d Perm", n)
						}).Style(
							s.FontSize(11),
							s.FontWeight(s.Semibold),
							s.TextColor(s.Palette.Warning),
							s.SingleLine(true),
							s.FontFeatures("tnum"),
						)
					})
			})
		})

		// 4-tab Segmented control (rebuilt only when resolved language changes)
		ui.DynamicOn(a.lang.Get, func(lang i18n.Lang) {
			seg := ui.Segmented(
				a.activeTab,
				i18n.T(lang, "tab.overview"),
				i18n.T(lang, "tab.keys"),
				i18n.T(lang, "tab.permissions"),
				i18n.T(lang, "tab.settings"),
			).FillEqually().Label("Navigation")
			seg.OnChange(func() {
				if a.activeTab.Peek() == TabPermissions {
					a.ctrl.RequestRefreshPermissions()
				}
			})
		})

		// Transient non-blocking notice banner
		ui.Show(func() bool {
			return a.snap.Get().Notice != ""
		}, func() {
			ui.Row().Style(s.Dynamic(func() s.Attr {
				return alertBannerStyle(noticeToneColor(a.snap.Get().NoticeKind))
			})).Children(func() {
				ui.Text(func() string {
					return a.snap.Get().Notice
				}).Style(
					s.FontSize(11.5),
					s.TextColor(s.Palette.Text),
					s.Grow(1),
				)
				ui.Button("×").Label("Dismiss Notice").Style(
					s.Padding(1, 6),
					s.FontSize(12),
					s.Radius(5),
					s.NoShrink(true),
				).OnClick(func() {
					a.ctrl.ClearNotice()
				})
			})
		})

		// Scrollable Tab Body
		ui.ScrollView().Style(scrollTabStyle).Children(func() {
			ui.Column().Style(tabBodyStyle).Children(func() {
				ui.DynamicOn(a.activeTab.Get, func(tab int) {
					switch tab {
					case TabOverview:
						a.renderOverviewTab(vibrant)
					case TabKeys:
						a.renderKeysTab(vibrant)
					case TabPermissions:
						a.renderPermissionsTab(vibrant)
					case TabSettings:
						a.renderSettingsTab(vibrant)
					}
				})
			})
		})

		// Destructive Confirmation Dialogs (localized)
		ui.DynamicOn(a.lang.Get, func(lang i18n.Lang) {
			ui.AlertDialog(
				a.confirmResetKeys,
				i18n.T(lang, "keys.restore_confirm_title"),
				i18n.T(lang, "keys.restore_confirm_body"),
				ui.AlertButton{Label: i18n.T(lang, "common.cancel")},
				ui.AlertButton{
					Label:       i18n.T(lang, "common.confirm"),
					Destructive: true,
					OnClick: func() {
						a.ctrl.ResetKeyBindings()
					},
				},
			)

			ui.AlertDialog(
				a.confirmForgetRemote,
				i18n.T(lang, "settings.forget_confirm_title"),
				i18n.T(lang, "settings.forget_confirm_body"),
				ui.AlertButton{Label: i18n.T(lang, "common.cancel")},
				ui.AlertButton{
					Label:       i18n.T(lang, "common.confirm"),
					Destructive: true,
					OnClick: func() {
						go func() { _ = a.ctrl.ForgetRemote() }()
					},
				},
			)

			ui.AlertDialog(
				a.confirmResetAll,
				i18n.T(lang, "settings.reset_confirm_title"),
				i18n.T(lang, "settings.reset_confirm_body"),
				ui.AlertButton{Label: i18n.T(lang, "common.cancel")},
				ui.AlertButton{
					Label:       i18n.T(lang, "common.confirm"),
					Destructive: true,
					OnClick: func() {
						go func() { _ = a.ctrl.ResetAllSettings() }()
					},
				},
			)

			ui.AlertDialog(
				a.confirmUninstallDriver,
				i18n.T(lang, "audio.driver.uninstall_confirm_title"),
				i18n.T(lang, "audio.driver.uninstall_confirm_body"),
				ui.AlertButton{Label: i18n.T(lang, "common.cancel")},
				ui.AlertButton{
					Label:       i18n.T(lang, "common.confirm"),
					Destructive: true,
					OnClick: func() {
						go func() { _ = a.ctrl.UninstallVirtualAudioDriver() }()
					},
				},
			)
		})
	})
}

func remoteStatusColor(r ble.DeviceState) s.Color {
	if r.Streaming {
		return s.Palette.Accent
	}
	switch r.Phase {
	case ble.PhaseReady:
		return s.Palette.Success
	case ble.PhaseScanning, ble.PhaseConnecting, ble.PhaseDiscovering, ble.PhaseAwaitingCapabilities, ble.PhaseWaitingReconnect:
		return s.Palette.Warning
	case ble.PhaseBluetoothDenied:
		return s.Palette.Danger
	case ble.PhaseWaitingBluetoothPower:
		if r.Power == ble.PowerOff {
			return s.Palette.Danger
		}
		return s.Palette.TextMuted
	default:
		return s.Palette.TextMuted
	}
}

func headerBatteryColor(snap core.Snapshot) s.Color {
	if snap.Remote.BatteryPercent != nil && *snap.Remote.BatteryPercent <= 20 {
		return s.Palette.Warning
	}
	return s.Palette.Success
}

func noticeToneColor(kind core.NoticeKind) s.Color {
	switch kind {
	case core.NoticeSuccess:
		return s.Palette.Success
	case core.NoticeWarning:
		return s.Palette.Warning
	case core.NoticeError:
		return s.Palette.Danger
	default:
		return s.Palette.Accent
	}
}
