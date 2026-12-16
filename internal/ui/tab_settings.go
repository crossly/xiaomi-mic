package ui

import (
	"math"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"xiaomi-mic/internal/atvv"
	"xiaomi-mic/internal/audio"
	"xiaomi-mic/internal/i18n"
	"xiaomi-mic/internal/startup"
	"xiaomi-mic/internal/updater"
)

func (a *AppUI) renderSettingsTab(vibrant ui.Reader[bool]) {
	// 1. Startup & Appearance Card
	cardColumn(vibrant, func() {
		// Launch at Login
		ui.Column().Style(s.Gap(6)).Children(func() {
			ui.Row().Style(rowBetweenStyle).Children(func() {
				ui.Column().Style(s.Grow(1), s.Gap(2)).Children(func() {
					ui.Text(func() string {
						return i18n.T(a.lang.Get(), "settings.launch_at_login")
					}).Style(bodyTextStyle, s.FontWeight(s.Medium))

					ui.Text(func() string {
						lang := a.lang.Get()
						snap := a.snap.Get()
						switch snap.StartupState {
						case startup.StateEnabled:
							return i18n.T(lang, "settings.launch_status.enabled")
						case startup.StateRequiresApproval:
							return i18n.T(lang, "settings.launch_status.approval")
						case startup.StateUnsupported, startup.StateNotFound:
							if lang == i18n.LangZhHans {
								return "请通过 .app 应用包运行以启用开机自启动"
							}
							return "Run from XiaomiMic.app bundle to enable Launch at Login"
						default:
							return i18n.T(lang, "settings.launch_status.off")
						}
					}).Style(mutedTextStyle)
				})

				ui.Switch(a.launchLoginVal, "").Label("Launch at Login").OnChange(func() {
					v := a.launchLoginVal.Peek()
					go func() { _ = a.ctrl.SetLaunchAtLogin(v) }()
				})
			})

			ui.Show(func() bool {
				snap := a.snap.Get()
				return snap.StartupState.NeedsApproval() || snap.StartupError != ""
			}, func() {
				ui.Row().Style(rowCenterStyle).Children(func() {
					ui.Button(func() string {
						return i18n.T(a.lang.Get(), "settings.open_login_items")
					}).Style(compactButtonStyle).OnClick(func() {
						go func() { _ = a.ctrl.OpenLoginItemsSettings() }()
					})
				})
			})
		})

		ui.Divider()

		// Show Dock Icon
		ui.Row().Style(rowBetweenStyle).Children(func() {
			ui.Text(func() string {
				return i18n.T(a.lang.Get(), "settings.show_dock_icon")
			}).Style(bodyTextStyle, s.FontWeight(s.Medium), s.Grow(1))

			ui.Switch(a.showDockVal, "").Label("Show Dock Icon").OnChange(func() {
				a.ctrl.SetShowDockIcon(a.showDockVal.Peek())
			})
		})

		ui.Divider()

		// Open Panel at Launch
		ui.Row().Style(rowBetweenStyle).Children(func() {
			ui.Text(func() string {
				return i18n.T(a.lang.Get(), "settings.open_panel_at_launch")
			}).Style(bodyTextStyle, s.FontWeight(s.Medium), s.Grow(1))

			ui.Switch(a.openLaunchVal, "").Label("Open Panel at Launch").OnChange(func() {
				a.ctrl.SetOpenPanelAtLaunch(a.openLaunchVal.Peek())
			})
		})

		ui.Divider()

		// Auto Reconnect
		ui.Row().Style(rowBetweenStyle).Children(func() {
			ui.Text(func() string {
				return i18n.T(a.lang.Get(), "settings.auto_reconnect")
			}).Style(bodyTextStyle, s.FontWeight(s.Medium), s.Grow(1))

			ui.Switch(a.autoReconnVal, "").Label("Auto Reconnect").OnChange(func() {
				a.ctrl.SetAutoReconnect(a.autoReconnVal.Peek())
			})
		})
	})

	// 2. Language Card
	cardColumn(vibrant, func() {
		ui.Text(func() string {
			return i18n.T(a.lang.Get(), "settings.language")
		}).Style(sectionTitleStyle)

		ui.DynamicOn(a.lang.Get, func(lang i18n.Lang) {
			seg := ui.Segmented(
				a.langSegVal,
				i18n.T(lang, "tray.language.system"),
				i18n.T(lang, "tray.language.zh_hans"),
				i18n.T(lang, "tray.language.en"),
			).FillEqually().Label("Language")
			seg.OnChange(func() {
				a.ctrl.SetLanguage(indexToLang(a.langSegVal.Peek()))
			})
		})
	})

	// 3. Software Update Card
	cardColumn(vibrant, func() {
		ui.Row().Style(rowBetweenStyle).Children(func() {
			ui.Column().Style(s.Grow(1), s.Gap(2)).Children(func() {
				ui.Text(func() string {
					return i18n.T(a.lang.Get(), "settings.updates")
				}).Style(sectionTitleStyle)

				ui.Text(func() string {
					lang := a.lang.Get()
					u := a.snap.Get().Update
					cur := u.CurrentVersion
					if cur == "" {
						cur = "0.0.0"
					}
					switch u.Status {
					case updater.StatusChecking:
						return i18n.T(lang, "settings.checking_updates")
					case updater.StatusUpToDate:
						return i18n.Tf(lang, "settings.up_to_date", cur)
					case updater.StatusAvailable:
						if u.Latest != nil {
							return i18n.Tf(lang, "settings.update_available", u.Latest.Version)
						}
						return i18n.Tf(lang, "settings.current_version", cur)
					case updater.StatusDownloading:
						pct := int(math.Round(u.Progress * 100))
						return i18n.Tf(lang, "settings.downloading_update", pct)
					case updater.StatusInstalling:
						return i18n.T(lang, "settings.installing_update")
					case updater.StatusError:
						return i18n.Tf(lang, "settings.update_failed", u.Error)
					default:
						return i18n.Tf(lang, "settings.current_version", cur)
					}
				}).Style(mutedTextStyle)
			})

			ui.Show(func() bool {
				st := a.snap.Get().Update.Status
				return st != updater.StatusChecking && st != updater.StatusDownloading && st != updater.StatusInstalling
			}, func() {
				ui.Button(func() string {
					return i18n.T(a.lang.Get(), "settings.check_updates")
				}).Style(compactButtonStyle).OnClick(func() {
					a.ctrl.CheckForUpdates(false)
				})
			})
		})

		ui.Show(func() bool {
			return a.snap.Get().Update.Status == updater.StatusDownloading
		}, func() {
			ui.Column().Style(s.Gap(6)).Children(func() {
				ui.ProgressBar(func() float64 {
					return a.snap.Get().Update.Progress
				}).Style(s.Width(s.Fill))

				ui.Row().Style(rowBetweenStyle).Children(func() {
					ui.Text(func() string {
						u := a.snap.Get().Update
						if u.TotalBytes > 0 {
							const mb = 1024.0 * 1024.0
							return i18n.Tf(
								a.lang.Get(),
								"settings.download_progress_mb",
								float64(u.DownloadedBytes)/mb,
								float64(u.TotalBytes)/mb,
							)
						}
						return ""
					}).Style(tabularMutedStyle, s.Grow(1))

					ui.Button(func() string {
						return i18n.T(a.lang.Get(), "common.cancel")
					}).Label("Cancel Update").Style(compactButtonStyle).OnClick(func() {
						a.ctrl.CancelUpdate()
					})
				})
			})
		})

		ui.Show(func() bool {
			return a.snap.Get().Update.Status == updater.StatusInstalling
		}, func() {
			ui.ProgressBar(func() float64 {
				return 1.0
			}).Style(s.Width(s.Fill))
		})

		ui.Show(func() bool {
			u := a.snap.Get().Update
			return u.Status == updater.StatusAvailable && u.Latest != nil
		}, func() {
			ui.Column().Style(s.Gap(6)).Children(func() {
				ui.Row().Style(rowCenterStyle).Children(func() {
					ui.Show(func() bool {
						u := a.snap.Get().Update
						return u.CanSelfUpdate && u.Latest != nil && u.Latest.AssetURL != ""
					}, func() {
						ui.PrimaryButton(func() string {
							return i18n.T(a.lang.Get(), "settings.update_now")
						}).Style(compactButtonStyle).OnClick(func() {
							go func() { _ = a.ctrl.InstallUpdate() }()
						})
					})

					ui.Show(func() bool {
						u := a.snap.Get().Update
						return !u.CanSelfUpdate || u.Latest == nil || u.Latest.AssetURL == ""
					}, func() {
						ui.PrimaryButton(func() string {
							return i18n.T(a.lang.Get(), "settings.download_release")
						}).Style(compactButtonStyle).OnClick(func() {
							go func() { _ = a.ctrl.OpenReleasePage() }()
						})
					})

					ui.Button(func() string {
						return i18n.T(a.lang.Get(), "settings.release_page")
					}).Style(compactButtonStyle).OnClick(func() {
						go func() { _ = a.ctrl.OpenReleasePage() }()
					})
				})

				ui.Text(func() string {
					return i18n.T(a.lang.Get(), "settings.update_adhoc_note")
				}).Style(mutedTextStyle)
			})
		})
	})

	// 4. Built-in Virtual Microphone Driver Card
	cardColumn(vibrant, func() {
		ui.Row().Style(rowBetweenStyle).Children(func() {
			ui.Column().Style(s.Grow(1), s.Gap(2)).Children(func() {
				ui.Text(func() string {
					return i18n.T(a.lang.Get(), "audio.driver.section")
				}).Style(sectionTitleStyle)

				ui.Text(func() string {
					lang := a.lang.Get()
					snap := a.snap.Get()
					switch snap.DriverPhase {
					case audio.DriverPhaseInstalling:
						return i18n.T(lang, "audio.driver.installing")
					case audio.DriverPhaseUninstalling:
						return i18n.T(lang, "audio.driver.uninstalling")
					}
					if snap.BundledDriver.ActiveInAudio {
						if snap.SelectedAudioUID == audio.XiaomiMicDriverUID {
							return i18n.T(lang, "audio.driver.status_active")
						}
						return i18n.T(lang, "audio.driver.status_installed")
					}
					if snap.BundledDriver.InstalledOnDisk {
						return i18n.T(lang, "audio.driver.status_installed")
					}
					if !snap.BundledDriver.BundledAvailable {
						return i18n.T(lang, "audio.driver.status_unavailable")
					}
					return i18n.T(lang, "audio.driver.status_not_installed")
				}).Style(mutedTextStyle)
			})
		})

		ui.Show(func() bool {
			p := a.snap.Get().DriverPhase
			return p != audio.DriverPhaseInstalling && p != audio.DriverPhaseUninstalling
		}, func() {
			ui.Row().Style(rowCenterStyle).Children(func() {
				// Install button when not installed on disk and bundled driver is present
				ui.Show(func() bool {
					drv := a.snap.Get().BundledDriver
					return !drv.InstalledOnDisk && !drv.ActiveInAudio && drv.BundledAvailable
				}, func() {
					ui.PrimaryButton(func() string {
						return i18n.T(a.lang.Get(), "audio.driver.install_cta")
					}).Label("Install Built-in Virtual Mic Settings").Style(compactButtonStyle).OnClick(func() {
						go func() { _ = a.ctrl.InstallVirtualAudioDriver() }()
					})
				})

				// Switch to XiaomiMic 2ch when active in audio but not currently selected
				ui.Show(func() bool {
					snap := a.snap.Get()
					return snap.BundledDriver.ActiveInAudio && snap.SelectedAudioUID != audio.XiaomiMicDriverUID
				}, func() {
					ui.PrimaryButton(func() string {
						return i18n.T(a.lang.Get(), "audio.driver.use_now")
					}).Style(compactButtonStyle).OnClick(func() {
						go func() { _ = a.ctrl.SelectAudioDevice(audio.XiaomiMicDriverUID) }()
					})
				})

				// Uninstall button when installed on disk
				ui.Show(func() bool {
					drv := a.snap.Get().BundledDriver
					return drv.InstalledOnDisk || drv.ActiveInAudio
				}, func() {
					ui.Button(func() string {
						return i18n.T(a.lang.Get(), "audio.driver.uninstall_cta")
					}).Label("Uninstall Built-in Virtual Mic").Style(dangerButtonStyle).OnClick(func() {
						a.confirmUninstallDriver.Set(true)
					})
				})
			})
		})
	})

	// 5. Saved Remote Card (shown only when a remote is saved)
	ui.Show(func() bool {
		return a.snap.Get().Config.SavedRemote != nil
	}, func() {
		cardColumn(vibrant, func() {
			ui.Row().Style(rowBetweenStyle).Children(func() {
				ui.Column().Style(s.Grow(1), s.Gap(2)).Children(func() {
					ui.Text(func() string {
						return i18n.T(a.lang.Get(), "overview.saved_remote")
					}).Style(sectionTitleStyle)

					ui.Text(func() string {
						sr := a.snap.Get().Config.SavedRemote
						if sr == nil {
							return ""
						}
						return remoteModelName(a.lang.Get(), atvv.RemoteModel(sr.Model), sr.Name)
					}).Style(mutedTextStyle)
				})

				ui.Button(func() string {
					return i18n.T(a.lang.Get(), "settings.forget_saved_remote")
				}).Style(dangerButtonStyle).OnClick(func() {
					a.confirmForgetRemote.Set(true)
				})
			})
		})
	})

	// 4. Reset All Settings Card
	cardColumn(vibrant, func() {
		ui.Row().Style(rowBetweenStyle).Children(func() {
			ui.Column().Style(s.Grow(1), s.Gap(2)).Children(func() {
				ui.Text(func() string {
					return i18n.T(a.lang.Get(), "settings.reset_all")
				}).Style(sectionTitleStyle)

				ui.Text(func() string {
					if a.lang.Get() == i18n.LangZhHans {
						return "将音频、按键映射、语言及配对信息恢复至默认状态。"
					}
					return "Restore audio, key bindings, language, and pairing to defaults."
				}).Style(mutedTextStyle)
			})

			ui.Button(func() string {
				return i18n.T(a.lang.Get(), "common.reset")
			}).Style(dangerButtonStyle).OnClick(func() {
				a.confirmResetAll.Set(true)
			})
		})
	})
}
