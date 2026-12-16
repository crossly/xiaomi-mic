package ui

import (
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"xiaomi-mic/internal/config"
	"xiaomi-mic/internal/core"
	"xiaomi-mic/internal/i18n"
	"xiaomi-mic/internal/input"
	"xiaomi-mic/internal/keymap"
)

type shortcutKeyOption struct {
	Code  uint16
	Label string
}

var shortcutKeyOptions = []shortcutKeyOption{
	{input.KeyCodeA, "A"},
	{2, "D"},
	{3, "F"},
	{4, "H"},
	{5, "G"},
	{6, "Z"},
	{7, "X"},
	{8, "C"},
	{9, "V"},
	{11, "B"},
	{12, "Q"},
	{13, "W"},
	{14, "E"},
	{15, "R"},
	{16, "Y"},
	{17, "T"},
	{31, "O"},
	{32, "U"},
	{34, "I"},
	{35, "P"},
	{37, "L"},
	{38, "J"},
	{40, "K"},
	{45, "N"},
	{46, "M"},
	{1, "S"},
	{18, "1"},
	{19, "2"},
	{20, "3"},
	{21, "4"},
	{23, "5"},
	{22, "6"},
	{26, "7"},
	{28, "8"},
	{25, "9"},
	{29, "0"},
	{input.KeyCodeReturn, "Return"},
	{input.KeyCodeTab, "Tab"},
	{49, "Space"},
	{input.KeyCodeDelete, "Delete"},
	{input.KeyCodeEscape, "Escape"},
	{input.KeyCodeUp, "Up"},
	{input.KeyCodeDown, "Down"},
	{input.KeyCodeLeft, "Left"},
	{input.KeyCodeRight, "Right"},
	{input.KeyCodePageUp, "PageUp"},
	{input.KeyCodePageDown, "PageDown"},
	{122, "F1"},
	{120, "F2"},
	{99, "F3"},
	{118, "F4"},
	{96, "F5"},
	{97, "F6"},
	{98, "F7"},
	{100, "F8"},
	{101, "F9"},
	{input.KeyCodeF10, "F10"},
	{input.KeyCodeF11, "F11"},
	{111, "F12"},
}

type triggerSegState struct {
	Lang   i18n.Lang
	Single int
	Double int
	Long   int
}

func countTriggerBindings(bindings map[string]map[config.ButtonTrigger]config.ButtonBinding) (single, double, long int) {
	for _, perBtn := range bindings {
		for trig, b := range perBtn {
			if b.Action == "" || b.Action == config.ActionDisabled {
				continue
			}
			switch trig {
			case config.TriggerSingle:
				single++
			case config.TriggerDouble:
				double++
			case config.TriggerLong:
				long++
			}
		}
	}
	return single, double, long
}

func triggerTabLabel(lang i18n.Lang, key string, count int) string {
	base := i18n.T(lang, key)
	if count > 0 {
		return fmt.Sprintf("%s (%d)", base, count)
	}
	return base
}

func (a *AppUI) renderKeysTab(vibrant ui.Reader[bool]) {
	// Master Enable Card
	cardColumn(vibrant, func() {
		ui.Row().Style(rowBetweenStyle).Children(func() {
			ui.Column().Style(s.Grow(1), s.Gap(2)).Children(func() {
				ui.Text(func() string {
					return i18n.T(a.lang.Get(), "keys.enable_custom")
				}).Style(sectionTitleStyle)

				ui.Show(func() bool {
					return !a.customMapVal.Get()
				}, func() {
					ui.Text(func() string {
						return i18n.T(a.lang.Get(), "keys.native_hint")
					}).Style(mutedTextStyle)
				})
			})

			ui.Switch(a.customMapVal, "").Label("Enable Custom Key Mapping").OnChange(func() {
				a.ctrl.SetCustomMappingEnabled(a.customMapVal.Peek())
			})
		})
	})

	// Permission alert banner when enabled without Input Monitoring / Accessibility
	ui.Show(func() bool {
		return a.customMapVal.Get() && !a.snap.Get().Permissions.CanMapButtons()
	}, func() {
		ui.Row().Style(alertBannerStyle(s.Palette.Warning)).Children(func() {
			ui.Column().Style(s.Grow(1), s.Gap(2)).Children(func() {
				ui.Text(func() string {
					if a.lang.Get() == i18n.LangZhHans {
						return "需要授予「输入监控」与「辅助功能」权限，自定义按键映射才能生效。"
					}
					return "Input Monitoring and Accessibility permissions are required for custom key mapping."
				}).Style(s.FontSize(11.5), s.TextColor(s.Palette.Text))
			})
			ui.Button(func() string {
				return i18n.T(a.lang.Get(), "tab.permissions")
			}).Style(compactButtonStyle).OnClick(func() {
				a.activeTab.Set(TabPermissions)
				a.ctrl.RequestRefreshPermissions()
			})
		})
	})

	// Enabled key mapping controls
	ui.Show(a.customMapVal.Get, func() {
		ui.DynamicOn(func() triggerSegState {
			single, double, long := countTriggerBindings(a.snap.Get().Config.ButtonBindings)
			return triggerSegState{
				Lang:   a.lang.Get(),
				Single: single,
				Double: double,
				Long:   long,
			}
		}, func(st triggerSegState) {
			ui.Segmented(
				a.selectedTrigger,
				triggerTabLabel(st.Lang, "keys.trigger.single", st.Single),
				triggerTabLabel(st.Lang, "keys.trigger.double", st.Double),
				triggerTabLabel(st.Lang, "keys.trigger.long", st.Long),
			).FillEqually().Label("Button Trigger")
		})

		ui.DynamicOn(a.selectedTrigger.Get, func(trigIdx int) {
			trigger := indexToTrigger(trigIdx)
			cardColumn(vibrant, func() {
				buttons := keymap.AllButtons()
				for idx, btn := range buttons {
					if idx > 0 {
						ui.Divider()
					}
					a.renderButtonRow(btn, trigger)
				}
			})
		})

		ui.Row().Style(rowBetweenStyle, s.Padding(2, 0)).Children(func() {
			ui.Spacer()
			ui.Button(func() string {
				return i18n.T(a.lang.Get(), "keys.restore_defaults")
			}).Style(dangerButtonStyle).OnClick(func() {
				a.confirmResetKeys.Set(true)
			})
		})
	})
}

func (a *AppUI) renderButtonRow(btn keymap.RemoteButton, trigger config.ButtonTrigger) {
	btnKey := string(btn)
	initial := lookupBinding(a.snap.Peek().Config, btnKey, trigger)
	initAction := initial.Action
	if initAction == "" {
		initAction = config.ActionDisabled
	}
	initMods := uint64(0)
	initKeyCode := uint16(input.KeyCodeReturn)
	if initial.Shortcut != nil {
		initMods = initial.Shortcut.Modifiers
		initKeyCode = initial.Shortcut.KeyCode
	}

	actionSig := ui.NewSignal(initAction)
	modsSig := ui.NewSignal(initMods)
	keyCodeSig := ui.NewSignal(initKeyCode)
	appPathSig := ui.NewSignal(initial.AppPath)
	appFocused := ui.NewSignal(false)

	ui.Watch(func() config.ButtonBinding {
		return lookupBinding(a.snap.Get().Config, btnKey, trigger)
	}, func(b, _ config.ButtonBinding) {
		act := b.Action
		if act == "" {
			act = config.ActionDisabled
		}
		actionSig.Set(act)
		if b.Shortcut != nil {
			modsSig.Set(b.Shortcut.Modifiers)
			keyCodeSig.Set(b.Shortcut.KeyCode)
		}
		if !appFocused.Peek() {
			appPathSig.Set(b.AppPath)
		}
	})

	saveShortcut := func() {
		mods := modsSig.Peek()
		kc := keyCodeSig.Peek()
		lbl := formatShortcutLabel(mods, kc)
		a.ctrl.SetButtonBinding(btnKey, trigger, config.ButtonBinding{
			Action: config.ActionCustomShortcut,
			Shortcut: &config.CustomShortcut{
				KeyCode:   kc,
				Modifiers: mods,
				Label:     lbl,
			},
		})
	}

	saveAppPath := func() {
		a.ctrl.SetButtonBinding(btnKey, trigger, config.ButtonBinding{
			Action:  config.ActionOpenApp,
			AppPath: strings.TrimSpace(appPathSig.Peek()),
		})
	}

	ui.Column().Style(
		s.Width(s.Fill),
		s.Gap(6),
		s.Radius(6),
		s.Padding(4, 6),
		s.Dynamic(func() s.Attr {
			if a.activeButton.Get() == btn {
				return s.Background(s.Palette.Accent.Alpha(0.12))
			}
			return s.Attr{}
		}),
	).Children(func() {
		ui.Row().Style(rowBetweenStyle).Children(func() {
			ui.Row().Style(
				s.Direction(s.Horizontal),
				s.Align(s.Center),
				s.Gap(4),
				s.MinWidth(86),
				s.NoShrink(true),
			).Children(func() {
				ui.Text(func() string {
					return i18n.T(a.lang.Get(), btn.LabelKey())
				}).Style(bodyTextStyle, s.FontWeight(s.Medium), s.SingleLine(true))

				ui.Show(func() bool {
					return a.activeButton.Get() == btn
				}, func() {
					roleTagPill(func() string {
						return liveTriggerLabel(a.lang.Get(), a.activeTrigger.Get())
					}, s.Palette.Accent)
				})
			})

			renderSelect(
				actionSig,
				btnKey+" action",
				func() string {
					return actionLabel(a.lang.Get(), actionSig.Get())
				},
				func() []selectOption[config.ActionID] {
					return buildActionOptions(a.lang.Peek())
				},
				func(act config.ActionID) {
					switch act {
					case config.ActionCustomShortcut:
						saveShortcut()
					case config.ActionOpenApp:
						saveAppPath()
					default:
						a.ctrl.SetButtonBinding(btnKey, trigger, config.ButtonBinding{Action: act})
					}
				},
				s.Grow(1),
				s.MinWidth(0),
			)
		})

		// Inline Custom Shortcut editor
		ui.Show(func() bool {
			return actionSig.Get() == config.ActionCustomShortcut
		}, func() {
			ui.Row().Style(rowCenterStyle, s.Padding(0, 0, 0, 94)).Children(func() {
				modTogglePill("⌃", input.ModControl, modsSig, saveShortcut)
				modTogglePill("⌥", input.ModOption, modsSig, saveShortcut)
				modTogglePill("⇧", input.ModShift, modsSig, saveShortcut)
				modTogglePill("⌘", input.ModCommand, modsSig, saveShortcut)

				renderSelect(
					keyCodeSig,
					"Shortcut Key",
					func() string {
						return shortcutKeyName(keyCodeSig.Get())
					},
					func() []selectOption[uint16] {
						return shortcutKeySelectOpts
					},
					func(uint16) {
						saveShortcut()
					},
					s.Grow(1),
					s.MinWidth(74),
				)
			})
		})

		// Inline Open Application path / bundle ID input
		ui.Show(func() bool {
			return actionSig.Get() == config.ActionOpenApp
		}, func() {
			ui.Row().Style(
				s.Width(s.Fill),
				s.Direction(s.Horizontal),
				s.Align(s.Center),
				s.Gap(6),
				s.Padding(0, 0, 0, 94),
			).Children(func() {
				inp := ui.TextInput(appPathSig).Placeholder(func() string {
					if a.lang.Get() == i18n.LangZhHans {
						return "/Applications/Safari.app 或 com.apple.Safari"
					}
					return "/Applications/Safari.app or com.apple.Safari"
				}).Label("Application Path or Bundle ID")
				inp.Style(s.Grow(1), s.MinWidth(0), s.FontSize(11.5))
				inp.OnFocus(func(in bool) {
					appFocused.Set(in)
				})
				inp.OnChange(func() {
					saveAppPath()
				})

				ui.Button(func() string {
					return i18n.T(a.lang.Get(), "keys.choose_app_btn")
				}).Label("Choose App").Style(compactButtonStyle, s.NoShrink(true)).OnClick(func() {
					appFocused.Set(false)
					lang := a.lang.Peek()
					title := i18n.T(lang, "keys.choose_app")
					picker := a.pickApp
					if picker == nil {
						return
					}
					go func() {
						chosen, err := picker(title)
						if err != nil {
							a.ctrl.SetNoticeWithKind(core.NoticeError, err.Error(), 3*time.Second)
							return
						}
						chosen = strings.TrimSpace(chosen)
						if chosen == "" {
							return
						}
						a.ctrl.SetButtonBinding(btnKey, trigger, config.ButtonBinding{
							Action:  config.ActionOpenApp,
							AppPath: chosen,
						})
						a.ctrl.SetNoticeWithKind(
							core.NoticeSuccess,
							i18n.Tf(lang, "keys.app_selected_notice", filepath.Base(chosen)),
							3*time.Second,
						)
					}()
				})
			})
		})
	})
}

func liveTriggerLabel(lang i18n.Lang, trigger config.ButtonTrigger) string {
	switch trigger {
	case config.TriggerSingle:
		return i18n.T(lang, "keys.live_single")
	case config.TriggerDouble:
		return i18n.T(lang, "keys.live_double")
	case config.TriggerLong:
		return i18n.T(lang, "keys.live_long")
	default:
		return i18n.T(lang, "keys.live_pressed")
	}
}

func modTogglePill(sym string, flag uint64, modsSig *ui.Signal[uint64], onChange func()) {
	ui.Button(sym).
		Label("Modifier "+sym).
		Style(
			s.Padding(4, 7),
			s.FontSize(12),
			s.Radius(5),
			s.NoShrink(true),
			s.Dynamic(func() s.Attr {
				if modsSig.Get()&flag != 0 {
					return s.Of(
						s.Background(s.Palette.Accent),
						s.BorderColor(s.Palette.Accent),
						s.TextColor(s.Palette.AccentText),
					)
				}
				return s.Attr{}
			}),
		).
		OnClick(func() {
			modsSig.Set(modsSig.Peek() ^ flag)
			onChange()
		})
}

func indexToTrigger(idx int) config.ButtonTrigger {
	switch idx {
	case 1:
		return config.TriggerDouble
	case 2:
		return config.TriggerLong
	default:
		return config.TriggerSingle
	}
}

func lookupBinding(cfg config.Config, btn string, trigger config.ButtonTrigger) config.ButtonBinding {
	if cfg.ButtonBindings == nil {
		return config.ButtonBinding{Action: config.ActionDisabled}
	}
	perBtn := cfg.ButtonBindings[btn]
	if perBtn == nil {
		return config.ButtonBinding{Action: config.ActionDisabled}
	}
	b, ok := perBtn[trigger]
	if !ok || b.Action == "" {
		return config.ButtonBinding{Action: config.ActionDisabled}
	}
	return b
}

func actionLabel(lang i18n.Lang, id config.ActionID) string {
	if id == "" {
		id = config.ActionDisabled
	}
	if meta, ok := keymap.FindAction(id); ok {
		return i18n.T(lang, meta.LabelKey)
	}
	return string(id)
}

var (
	actionOptsOnceEn sync.Once
	actionOptsOnceZh sync.Once
	actionOptsEn     []selectOption[config.ActionID]
	actionOptsZh     []selectOption[config.ActionID]

	shortcutKeySelectOpts = func() []selectOption[uint16] {
		opts := make([]selectOption[uint16], 0, len(shortcutKeyOptions))
		for _, k := range shortcutKeyOptions {
			opts = append(opts, selectOption[uint16]{Value: k.Code, Label: k.Label})
		}
		return opts
	}()

	shortcutKeyNameTable = func() [128]string {
		var tbl [128]string
		for _, k := range shortcutKeyOptions {
			if k.Code < 128 {
				tbl[k.Code] = k.Label
			}
		}
		return tbl
	}()
)

func buildActionOptionsFresh(lang i18n.Lang) []selectOption[config.ActionID] {
	catalog := keymap.ActionCatalog()
	opts := make([]selectOption[config.ActionID], 0, len(catalog))
	for _, meta := range catalog {
		groupLbl := ""
		switch meta.Group {
		case keymap.GroupBasic:
			groupLbl = i18n.T(lang, "keys.group.basic")
		case keymap.GroupSystem:
			groupLbl = i18n.T(lang, "keys.group.system")
		case keymap.GroupCustom:
			groupLbl = i18n.T(lang, "keys.group.custom")
		}
		opts = append(opts, selectOption[config.ActionID]{
			Value: meta.ID,
			Label: i18n.T(lang, meta.LabelKey),
			Group: groupLbl,
		})
	}
	return opts
}

func buildActionOptions(lang i18n.Lang) []selectOption[config.ActionID] {
	if i18n.Resolve(lang) == i18n.LangZhHans {
		actionOptsOnceZh.Do(func() {
			actionOptsZh = buildActionOptionsFresh(i18n.LangZhHans)
		})
		return actionOptsZh
	}
	actionOptsOnceEn.Do(func() {
		actionOptsEn = buildActionOptionsFresh(i18n.LangEn)
	})
	return actionOptsEn
}

func shortcutKeyName(code uint16) string {
	if code < 128 {
		if lbl := shortcutKeyNameTable[code]; lbl != "" {
			return lbl
		}
	}
	return fmt.Sprintf("Key(%d)", code)
}

func formatShortcutLabel(mods uint64, code uint16) string {
	var b strings.Builder
	if mods&input.ModControl != 0 {
		b.WriteString("⌃")
	}
	if mods&input.ModOption != 0 {
		b.WriteString("⌥")
	}
	if mods&input.ModShift != 0 {
		b.WriteString("⇧")
	}
	if mods&input.ModCommand != 0 {
		b.WriteString("⌘")
	}
	b.WriteString(shortcutKeyName(code))
	return b.String()
}
