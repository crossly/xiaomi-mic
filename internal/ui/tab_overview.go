package ui

import (
	"fmt"
	"time"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"xiaomi-mic/internal/atvv"
	"xiaomi-mic/internal/audio"
	"xiaomi-mic/internal/ble"
	"xiaomi-mic/internal/config"
	"xiaomi-mic/internal/core"
	"xiaomi-mic/internal/i18n"
	"xiaomi-mic/internal/permissions"
)

func (a *AppUI) renderOverviewTab(vibrant ui.Reader[bool]) {
	ctx := ui.Current()

	// 1. Remote Control Card
	cardColumn(vibrant, func() {
		ui.Row().Style(rowBetweenStyle).Children(func() {
			ui.Text(func() string {
				return i18n.T(a.lang.Get(), "overview.remote_section")
			}).Style(sectionTitleStyle)

			ui.Show(func() bool {
				return a.snap.Get().Remote.Connected
			}, func() {
				ui.Button(func() string {
					return i18n.T(a.lang.Get(), "common.refresh")
				}).Label("Refresh Battery").Style(compactButtonStyle).OnClick(func() {
					go func() { _ = a.ctrl.RefreshBattery() }()
				})
			})
		})

		// Inline Bluetooth permission prompt when Bluetooth is not yet granted
		ui.Show(func() bool {
			return a.snap.Get().Permissions.Bluetooth != permissions.StatusGranted
		}, func() {
			ui.Column().Style(inlineNoticeBoxStyle(s.Palette.Warning)).Children(func() {
				ui.Text(func() string {
					return i18n.T(a.lang.Get(), "overview.bluetooth_perm_title")
				}).Style(s.FontSize(12), s.FontWeight(s.Semibold), s.TextColor(s.Palette.Text))

				ui.Text(func() string {
					return i18n.T(a.lang.Get(), "overview.bluetooth_perm_desc")
				}).Style(mutedTextStyle)

				ui.Show(func() bool {
					gp := a.snap.Get().GuidingPermission
					return gp != nil && *gp == permissions.KindBluetooth
				}, func() {
					ui.Row().Style(rowBetweenStyle).Children(func() {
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
					ui.Row().Style(rowCenterStyle).Children(func() {
						ui.PrimaryButton(func() string {
							return i18n.T(a.lang.Get(), "overview.bluetooth_perm_cta")
						}).Style(compactButtonStyle).OnClick(func() {
							a.ctrl.GuidePermission(permissions.KindBluetooth)
						})
					})
				})
			})
		})

		// Connected / active remote details
		ui.Show(func() bool {
			r := a.snap.Get().Remote
			return r.Connected || r.Phase == ble.PhaseConnecting ||
				r.Phase == ble.PhaseDiscovering || r.Phase == ble.PhaseAwaitingCapabilities
		}, func() {
			ui.Column().Style(s.Gap(6)).Children(func() {
				ui.Row().Style(rowBetweenStyle).Children(func() {
					ui.Text(func() string {
						r := a.snap.Get().Remote
						return remoteModelName(a.lang.Get(), r.Model, r.Name)
					}).Style(s.FontSize(13), s.FontWeight(s.Medium))

					ui.Show(func() bool {
						return a.snap.Get().Remote.Streaming
					}, func() {
						statusPill(
							func() string { return i18n.T(a.lang.Get(), "status.streaming") },
							func() s.Color { return s.Palette.Accent },
						)
					})
				})

				ui.Text(func() string {
					lang := a.lang.Get()
					r := a.snap.Get().Remote
					if r.Streaming {
						return i18n.T(lang, "overview.voice_active")
					}
					if r.Connected {
						return i18n.T(lang, "overview.voice_idle")
					}
					return remoteStatusText(lang, r)
				}).Style(mutedTextStyle)

				// Battery bar & status (when reported)
				ui.Show(func() bool {
					return a.snap.Get().Remote.BatteryPercent != nil
				}, func() {
					ui.Column().Style(s.Gap(4), s.Padding(2, 0)).Children(func() {
						ui.Row().Style(rowBetweenStyle).Children(func() {
							ui.Text(func() string {
								return i18n.T(a.lang.Get(), "overview.battery")
							}).Style(mutedTextStyle)

							ui.Text(func() string {
								lang := a.lang.Get()
								r := a.snap.Get().Remote
								pct := 0
								if r.BatteryPercent != nil {
									pct = *r.BatteryPercent
								}
								ps := powerStateText(lang, r.PowerState)
								if ps != "" && r.PowerState != atvv.PowerStateUnknown {
									return fmt.Sprintf("%d%% · %s", pct, ps)
								}
								return fmt.Sprintf("%d%%", pct)
							}).Style(tabularValueStyle)
						})

						ui.ProgressBar(func() float64 {
							r := a.snap.Get().Remote
							if r.BatteryPercent == nil {
								return 0
							}
							return float64(*r.BatteryPercent) / 100.0
						}).Style(s.Width(s.Fill), s.Dynamic(func() s.Attr {
							r := a.snap.Get().Remote
							if r.BatteryPercent != nil && *r.BatteryPercent <= 20 {
								return s.TextColor(s.Palette.Warning)
							}
							return s.TextColor(s.Palette.Success)
						}))
					})
				})

				ui.Row().Style(rowCenterStyle, s.Padding(2, 0, 0, 0)).Children(func() {
					ui.Spacer()
					ui.Button(func() string {
						return i18n.T(a.lang.Get(), "overview.disconnect")
					}).Style(compactButtonStyle).OnClick(func() {
						go func() { _ = a.ctrl.Disconnect() }()
					})
				})
			})
		}, func() {
			// Disconnected / scanning state
			ui.Column().Style(s.Gap(8)).Children(func() {
				ui.Text(func() string {
					return i18n.T(a.lang.Get(), "overview.no_remote")
				}).Style(bodyTextStyle, s.FontWeight(s.Medium))

				ui.Text(func() string {
					lang := a.lang.Get()
					r := a.snap.Get().Remote
					if r.LastError != "" {
						return r.LastError
					}
					return i18n.T(lang, "overview.no_remote_hint")
				}).Style(mutedTextStyle)

				ui.Row().Style(rowCenterStyle).Children(func() {
					ui.PrimaryButton(func() string {
						lang := a.lang.Get()
						if a.snap.Get().Remote.Phase == ble.PhaseScanning {
							return i18n.T(lang, "overview.stop_scan")
						}
						return i18n.T(lang, "overview.scan")
					}).Style(compactButtonStyle).OnClick(func() {
						if a.snap.Peek().Remote.Phase == ble.PhaseScanning {
							go func() { _ = a.ctrl.StopScan() }()
						} else {
							go func() { _ = a.ctrl.StartScan() }()
						}
					})

					ui.Show(func() bool {
						return a.snap.Get().Config.SavedRemote != nil
					}, func() {
						ui.Button(func() string {
							return i18n.T(a.lang.Get(), "overview.reconnect")
						}).Style(compactButtonStyle).OnClick(func() {
							go func() { _ = a.ctrl.ReconnectNow() }()
						})
					})
				})

				// Discovered remotes list
				ui.Show(func() bool {
					return len(a.snap.Get().Remote.Discovered) > 0
				}, func() {
					ui.Divider()
					ui.Text(func() string {
						return i18n.T(a.lang.Get(), "overview.nearby_remotes")
					}).Style(mutedTextStyle, s.FontWeight(s.Semibold))

					ui.For(
						func() []ble.DiscoveredDevice {
							return a.snap.Get().Remote.Discovered
						},
						func(d ble.DiscoveredDevice) string {
							return d.PeripheralID
						},
						func(d ble.DiscoveredDevice) {
							dev := d
							ui.Row().Style(rowBetweenStyle, s.Padding(4, 6), s.Radius(6), s.Background(s.Palette.Background.Alpha(0.5))).Children(func() {
								ui.Column().Style(s.Grow(1), s.Gap(1)).Children(func() {
									name := dev.Name
									if name == "" {
										name = i18n.T(a.lang.Peek(), "remote.model.unknown")
									}
									ui.Text(name).Style(s.FontSize(12), s.FontWeight(s.Medium), s.SingleLine(true))
									ui.Text(fmt.Sprintf("%d dBm", dev.RSSI)).Style(tabularMutedStyle, s.FontSize(10.5))
								})
								ui.Button(func() string {
									return i18n.T(a.lang.Get(), "overview.connect")
								}).Style(compactButtonStyle).OnClick(func() {
									go func() { _ = a.ctrl.ConnectDevice(dev.PeripheralID) }()
								})
							})
						},
					)
				})

				// Compact pairing guide (shown when disconnected and Bluetooth permission is granted)
				ui.Show(func() bool {
					snap := a.snap.Get()
					return !snap.Remote.Connected && snap.Permissions.Bluetooth == permissions.StatusGranted
				}, func() {
					ui.Column().Style(
						s.Width(s.Fill),
						s.Direction(s.Vertical),
						s.Padding(9, 10),
						s.Gap(4),
						s.Radius(8),
						s.Background(s.Palette.Background.Alpha(0.55)),
						s.BorderWidth(1),
						s.BorderColor(s.Palette.Border),
						s.NoShrink(true),
					).Children(func() {
						ui.Text(func() string {
							return i18n.T(a.lang.Get(), "overview.pairing_guide_title")
						}).Style(s.FontSize(11.5), s.FontWeight(s.Semibold), s.TextColor(s.Palette.Text))

						ui.Text(func() string {
							return i18n.T(a.lang.Get(), "overview.pairing_step_wake")
						}).Style(mutedTextStyle, s.FontSize(11))

						ui.Text(func() string {
							return i18n.T(a.lang.Get(), "overview.pairing_step_pair")
						}).Style(mutedTextStyle, s.FontSize(11))

						ui.Text(func() string {
							return i18n.T(a.lang.Get(), "overview.pairing_step_macos")
						}).Style(mutedTextStyle, s.FontSize(11))

						ui.Row().Style(rowCenterStyle, s.Padding(2, 0, 0, 0)).Children(func() {
							ui.Button(func() string {
								return i18n.T(a.lang.Get(), "overview.open_bluetooth_settings")
							}).Style(compactButtonStyle).OnClick(func() {
								go func() { _ = a.ctrl.OpenBluetoothSettings() }()
							})
						})
					})
				})
			})
		})
	})

	// 2. Audio Bridge & Test Card
	cardColumn(vibrant, func() {
		ui.Row().Style(rowBetweenStyle).Children(func() {
			ui.Text(func() string {
				return i18n.T(a.lang.Get(), "audio.section")
			}).Style(sectionTitleStyle)

			ui.Button(func() string {
				return i18n.T(a.lang.Get(), "common.refresh")
			}).Label("Refresh Audio Devices").Style(compactButtonStyle).OnClick(func() {
				go func() { _ = a.ctrl.RefreshAudioDevices() }()
			})
		})

		ui.Column().Style(s.Gap(4)).Children(func() {
			ui.Text(func() string {
				return i18n.T(a.lang.Get(), "audio.output_device")
			}).Style(mutedTextStyle)

			renderSelect(
				a.audioUIDVal,
				"Output Audio Device",
				func() string {
					uid := a.audioUIDVal.Get()
					snap := a.snap.Get()
					lang := a.lang.Get()
					for _, d := range snap.AudioDevices {
						if d.UID == uid {
							if d.IsRecommended {
								return fmt.Sprintf("%s · %s", d.Name, i18n.T(lang, "common.recommended"))
							}
							return d.Name
						}
					}
					if len(snap.AudioDevices) == 0 {
						return i18n.T(lang, "audio.no_devices")
					}
					return i18n.T(lang, "common.not_set")
				},
				func() []selectOption[string] {
					snap := a.snap.Peek()
					lang := a.lang.Peek()
					opts := make([]selectOption[string], 0, len(snap.AudioDevices))
					for _, d := range snap.AudioDevices {
						sub := ""
						if d.IsRecommended {
							sub = i18n.T(lang, "common.recommended")
						}
						opts = append(opts, selectOption[string]{
							Value:   d.UID,
							Label:   d.Name,
							Subtext: sub,
						})
					}
					return opts
				},
				func(uid string) {
					go func() { _ = a.ctrl.SelectAudioDevice(uid) }()
				},
				s.Width(s.Fill),
			)

			// Virtual audio channel confirmation (when selected device is a virtual loopback)
			ui.Show(func() bool {
				_, ok := selectedVirtualChannelKind(a.snap.Get())
				return ok
			}, func() {
				ui.Text(func() string {
					lang := a.lang.Get()
					kind, _ := selectedVirtualChannelKind(a.snap.Get())
					switch kind {
					case audio.ChannelXiaomiMic2ch:
						return i18n.T(lang, "audio.channel.ready_xiaomimic")
					case audio.ChannelMiRemoteV2ch:
						return i18n.T(lang, "audio.channel.ready_miremote")
					case audio.ChannelBlackHole2ch:
						return i18n.T(lang, "audio.channel.ready_blackhole")
					default:
						return i18n.T(lang, "audio.channel.ready_other")
					}
				}).Style(s.FontSize(11), s.TextColor(s.Palette.Success))
			})

			// Friendly setup box when no virtual audio channel is installed
			ui.Show(func() bool {
				return !a.snap.Get().HasVirtualAudioChannel
			}, func() {
				ui.Column().Style(inlineNoticeBoxStyle(s.Palette.Warning)).Children(func() {
					ui.Text(func() string {
						return i18n.T(a.lang.Get(), "audio.channel.missing_title")
					}).Style(s.FontSize(12), s.FontWeight(s.Semibold), s.TextColor(s.Palette.Text))

					ui.Text(func() string {
						snap := a.snap.Get()
						lang := a.lang.Get()
						if snap.DriverPhase == audio.DriverPhaseInstalling {
							return i18n.T(lang, "audio.driver.installing")
						}
						if snap.BundledDriver.BundledAvailable {
							return i18n.T(lang, "audio.channel.missing_builtin")
						}
						return i18n.T(lang, "audio.channel.missing_desc")
					}).Style(mutedTextStyle)

					// Primary built-in driver 1-click install when bundled driver is available
					ui.Show(func() bool {
						snap := a.snap.Get()
						return snap.BundledDriver.BundledAvailable && snap.DriverPhase != audio.DriverPhaseInstalling
					}, func() {
						ui.Row().Style(rowCenterStyle).Children(func() {
							ui.PrimaryButton(func() string {
								return i18n.T(a.lang.Get(), "audio.driver.install_cta")
							}).Label("Install Built-in Virtual Mic").Style(compactButtonStyle).OnClick(func() {
								go func() { _ = a.ctrl.InstallVirtualAudioDriver() }()
							})

							ui.Button(func() string {
								return i18n.T(a.lang.Get(), "audio.refresh_devices")
							}).Style(compactButtonStyle).OnClick(func() {
								go func() { _ = a.ctrl.RefreshAudioDevices() }()
							})
						})
					})

					// Fallback external install options when bundled driver is not present
					ui.Show(func() bool {
						return !a.snap.Get().BundledDriver.BundledAvailable
					}, func() {
						ui.Column().Style(s.Gap(6)).Children(func() {
							ui.Row().Style(rowCenterStyle).Children(func() {
								ui.PrimaryButton(func() string {
									return i18n.T(a.lang.Get(), "audio.channel.copy_brew")
								}).Style(compactButtonStyle).OnClick(func() {
									copyClipboardText(ctx, "brew install blackhole-2ch")
									a.ctrl.SetNoticeWithKind(core.NoticeSuccess, i18n.T(a.lang.Peek(), "audio.channel.copied_notice"), 4*time.Second)
								})

								ui.Button(func() string {
									return i18n.T(a.lang.Get(), "audio.refresh_devices")
								}).Style(compactButtonStyle).OnClick(func() {
									go func() { _ = a.ctrl.RefreshAudioDevices() }()
								})
							})

							ui.Row().Style(rowCenterStyle, s.Gap(6)).Children(func() {
								ui.Button(func() string {
									return i18n.T(a.lang.Get(), "audio.channel.download_blackhole")
								}).Style(s.Padding(3, 8), s.FontSize(11), s.Radius(6)).OnClick(func() {
									go func() { _ = a.ctrl.OpenURL("https://existential.audio/blackhole/") }()
								})

								ui.Button(func() string {
									return i18n.T(a.lang.Get(), "audio.channel.download_miremote")
								}).Style(s.Padding(3, 8), s.FontSize(11), s.Radius(6)).OnClick(func() {
									go func() { _ = a.ctrl.OpenURL("https://github.com/HD838A/remote-mic-app/releases") }()
								})
							})
						})
					})
				})
			})
		})

		// Output Gain Slider
		ui.Column().Style(s.Gap(4)).Children(func() {
			ui.Row().Style(rowBetweenStyle).Children(func() {
				ui.Text(func() string {
					return i18n.T(a.lang.Get(), "audio.output_gain")
				}).Style(mutedTextStyle)

				ui.Row().Style(s.Direction(s.Horizontal), s.Align(s.Center), s.Gap(6)).Children(func() {
					ui.Text(func() string {
						lang := a.lang.Get()
						pct := int(a.volumeVal.Get() + 0.5)
						if pct <= 0 {
							return i18n.Tf(lang, "audio.gain_percent_neg_inf", 0)
						}
						return i18n.Tf(lang, "audio.gain_percent_db", pct, audio.PercentToDB(pct))
					}).Style(tabularValueStyle)

					ui.Show(func() bool {
						return int(a.volumeVal.Get()+0.5) != 100
					}, func() {
						ui.Button("100%").Label("Reset Gain").Style(
							s.Padding(2, 6),
							s.FontSize(10.5),
							s.Radius(5),
						).OnClick(func() {
							a.ctrl.SetVolumePercent(100)
							a.clearClippingWarn()
						})
					})
				})
			})

			ui.Slider(a.volumeVal, 0, 1000).Label("Output Gain").Style(s.Width(s.Fill)).OnChange(func() {
				pct := int(a.volumeVal.Peek() + 0.5)
				a.ctrl.SetVolumePercent(pct)
				if pct <= 100 {
					a.clearClippingWarn()
				}
			})
		})

		// Live Audio Level Meter
		ui.Column().Style(s.Gap(4)).Children(func() {
			ui.Row().Style(rowBetweenStyle).Children(func() {
				ui.Text(func() string {
					return i18n.T(a.lang.Get(), "audio.level_meter")
				}).Style(mutedTextStyle)

				ui.Row().Style(s.Direction(s.Horizontal), s.Align(s.Center), s.Gap(6)).Children(func() {
					ui.Show(a.clippingWarn.Get, func() {
						roleTagPill(func() string {
							return i18n.T(a.lang.Get(), "audio.clipping_warn")
						}, s.Palette.Danger)
					})

					ui.Text(func() string {
						if !a.levelActive.Get() {
							return "-∞ dBFS"
						}
						return fmt.Sprintf("%.1f dBFS", a.levelRMS.Get())
					}).Style(tabularMutedStyle)
				})
			})

			ui.Meter(a.levelNorm, 0, 1, &ui.MeterLevels{
				Warning:  0.72,
				Critical: 0.92,
			}).Label("Audio Level").Style(s.Width(s.Fill), s.Height(8))
		})

		// Test Tone & Local Monitor
		ui.Row().Style(rowBetweenStyle).Children(func() {
			ui.Button(func() string {
				lang := a.lang.Get()
				if a.snap.Get().TestTonePlaying {
					return i18n.T(lang, "audio.stop_test_tone")
				}
				return i18n.T(lang, "audio.play_test_tone")
			}).Style(compactButtonStyle).OnClick(func() {
				go func() { _ = a.ctrl.ToggleTestTone() }()
			})

			ui.Row().Style(s.Direction(s.Horizontal), s.Align(s.Center), s.Gap(8)).Children(func() {
				ui.Text(func() string {
					return i18n.T(a.lang.Get(), "audio.local_monitor")
				}).Style(bodyTextStyle)
				ui.Switch(a.localMonitorVal, "").Label("Local Monitor").OnChange(func() {
					v := a.localMonitorVal.Peek()
					go func() { _ = a.ctrl.SetLocalMonitor(v) }()
				})
			})
		})
	})

	// 3. Voice Key Mode Card
	cardColumn(vibrant, func() {
		ui.Row().Style(rowBetweenStyle).Children(func() {
			ui.Text(func() string {
				return i18n.T(a.lang.Get(), "audio.voice_key_mode")
			}).Style(sectionTitleStyle)
		})

		renderSelect(
			a.voiceModeVal,
			"Voice Key Mode",
			func() string {
				return voiceModeLabel(a.lang.Get(), a.voiceModeVal.Get())
			},
			func() []selectOption[config.VoiceKeyMode] {
				lang := a.lang.Peek()
				return []selectOption[config.VoiceKeyMode]{
					{Value: config.VoiceKeyFn, Label: i18n.T(lang, "audio.voice_key.fn")},
					{Value: config.VoiceKeyLeftCommand, Label: i18n.T(lang, "audio.voice_key.left_cmd")},
					{Value: config.VoiceKeyRightCommand, Label: i18n.T(lang, "audio.voice_key.right_cmd")},
					{Value: config.VoiceKeyLeftOption, Label: i18n.T(lang, "audio.voice_key.left_option")},
					{Value: config.VoiceKeyRightOption, Label: i18n.T(lang, "audio.voice_key.right_option")},
				}
			},
			func(mode config.VoiceKeyMode) {
				go func() { _ = a.ctrl.SetVoiceKeyMode(mode) }()
			},
			s.Width(s.Fill),
		)

		// Contextual Fn Tap Mode (visible only when VoiceKeyMode == fn)
		ui.Show(func() bool {
			return a.voiceModeVal.Get() == config.VoiceKeyFn
		}, func() {
			ui.Row().Style(rowBetweenStyle, s.Padding(2, 0, 0, 0)).Children(func() {
				ui.Column().Style(s.Grow(1), s.Gap(2)).Children(func() {
					ui.Text(func() string {
						return i18n.T(a.lang.Get(), "audio.fn_tap_mode")
					}).Style(bodyTextStyle, s.FontWeight(s.Medium))
					ui.Text(func() string {
						return i18n.T(a.lang.Get(), "audio.fn_tap_mode_hint")
					}).Style(mutedTextStyle)
				})
				ui.Switch(a.fnTapVal, "").Label("Fn Tap Mode").OnChange(func() {
					v := a.fnTapVal.Peek()
					go func() { _ = a.ctrl.SetVoiceFnTapMode(v) }()
				})
			})
		})
	})
}

func powerStateText(lang i18n.Lang, ps atvv.PowerState) string {
	switch ps {
	case atvv.PowerStateOnBattery:
		return i18n.T(lang, "overview.power_state.on_battery")
	case atvv.PowerStateExternalPower:
		return i18n.T(lang, "overview.power_state.external")
	case atvv.PowerStateCharging:
		return i18n.T(lang, "overview.power_state.charging")
	default:
		return i18n.T(lang, "overview.power_state.unknown")
	}
}

func voiceModeLabel(lang i18n.Lang, mode config.VoiceKeyMode) string {
	switch mode {
	case config.VoiceKeyLeftCommand:
		return i18n.T(lang, "audio.voice_key.left_cmd")
	case config.VoiceKeyRightCommand:
		return i18n.T(lang, "audio.voice_key.right_cmd")
	case config.VoiceKeyLeftOption:
		return i18n.T(lang, "audio.voice_key.left_option")
	case config.VoiceKeyRightOption:
		return i18n.T(lang, "audio.voice_key.right_option")
	default:
		return i18n.T(lang, "audio.voice_key.fn")
	}
}

func selectedVirtualChannelKind(snap core.Snapshot) (audio.VirtualChannelKind, bool) {
	if !snap.HasVirtualAudioChannel {
		return audio.ChannelNone, false
	}
	for _, d := range snap.AudioDevices {
		if d.UID == snap.SelectedAudioUID && (d.IsVirtual || d.ChannelKind != audio.ChannelNone) {
			return d.ChannelKind, true
		}
	}
	return audio.ChannelNone, false
}

func copyClipboardText(ctx *ui.Context, text string) {
	if mygo.App.IsReady() {
		mygo.Clipboard.WriteText(text)
		return
	}
	if ctx != nil {
		ctx.WriteClipboard(text)
	}
}
