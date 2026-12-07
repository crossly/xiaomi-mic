package keymap

import (
	"slices"
	"sync"
	"testing"
	"time"

	"xiaomi-mic/internal/config"
	"xiaomi-mic/internal/i18n"
)

func TestButtonCatalogAndHIDUsages(t *testing.T) {
	want := map[RemoteButton]uint16{
		ButtonPower:      0x66,
		ButtonUp:         0x52,
		ButtonLeft:       0x50,
		ButtonOK:         0x28,
		ButtonRight:      0x4F,
		ButtonDown:       0x51,
		ButtonBack:       0xF1,
		ButtonVolumeUp:   0x80,
		ButtonHome:       0x4A,
		ButtonVolumeDown: 0x81,
		ButtonMenu:       0x65,
		ButtonTV:         0x35,
	}
	if len(AllButtons()) != 12 {
		t.Fatalf("len(AllButtons()) = %d, want 12", len(AllButtons()))
	}
	for btn, usage := range want {
		if btn.HIDUsage() != usage {
			t.Errorf("%s HIDUsage() = 0x%02X, want 0x%02X", btn, btn.HIDUsage(), usage)
		}
		got, ok := ButtonFromHIDUsage(usage)
		if !ok || got != btn {
			t.Errorf("ButtonFromHIDUsage(0x%02X) = (%q, %v), want (%q, true)", usage, got, ok, btn)
		}
		if label := i18n.T(i18n.LangEn, btn.LabelKey()); label == btn.LabelKey() {
			t.Errorf("missing i18n label for button %q (%q)", btn, btn.LabelKey())
		}
	}
}

func TestActionCatalogI18nCoverage(t *testing.T) {
	catalog := ActionCatalog()
	if len(catalog) != 36 {
		t.Fatalf("len(ActionCatalog()) = %d, want 36", len(catalog))
	}
	for _, meta := range catalog {
		if en := i18n.T(i18n.LangEn, meta.LabelKey); en == meta.LabelKey {
			t.Errorf("missing English translation for %s (%s)", meta.ID, meta.LabelKey)
		}
		if zh := i18n.T(i18n.LangZhHans, meta.LabelKey); zh == meta.LabelKey {
			t.Errorf("missing zh-Hans translation for %s (%s)", meta.ID, meta.LabelKey)
		}
	}
}

func TestParseHIDReport(t *testing.T) {
	// 7-byte report starting with Report ID 0x01, followed by LE uint16 usages (0x0028, 0x0000, 0x0000)
	got := ParseHIDReport([]byte{0x01, 0x28, 0x00, 0x00, 0x00, 0x00, 0x00})
	if !slices.Equal(got, []uint16{0x0028}) {
		t.Fatalf("ParseHIDReport(7-byte ID 0x01) = %v, want [0x0028]", got)
	}

	// Multiple simultaneous keys without Report ID prefix
	gotMulti := ParseHIDReport([]byte{0x52, 0x00, 0xF1, 0x00, 0x00, 0x00})
	if !slices.Equal(gotMulti, []uint16{0x0052, 0x00F1}) {
		t.Fatalf("ParseHIDReport(multi) = %v, want [0x0052, 0x00F1]", gotMulti)
	}

	// Empty release report
	if gotEmpty := ParseHIDReport([]byte{0x01, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00}); len(gotEmpty) != 0 {
		t.Fatalf("ParseHIDReport(release) = %v, want empty", gotEmpty)
	}
}

// fakeTimer & fakeClock provide deterministic virtual-time scheduling for gesture tests.
type fakeTimer struct {
	id      int
	fireAt  time.Duration
	fn      func()
	stopped bool
}

func (ft *fakeTimer) Stop() bool {
	if ft.stopped {
		return false
	}
	ft.stopped = true
	return true
}

type fakeClock struct {
	mu     sync.Mutex
	now    time.Duration
	nextID int
	timers []*fakeTimer
}

func (fc *fakeClock) AfterFunc(d time.Duration, f func()) Timer {
	fc.mu.Lock()
	defer fc.mu.Unlock()
	fc.nextID++
	t := &fakeTimer{
		id:     fc.nextID,
		fireAt: fc.now + d,
		fn:     f,
	}
	fc.timers = append(fc.timers, t)
	return t
}

func (fc *fakeClock) Advance(d time.Duration) {
	target := fc.now + d
	for {
		fc.mu.Lock()
		var next *fakeTimer
		for _, t := range fc.timers {
			if t.stopped || t.fireAt > target {
				continue
			}
			if next == nil || t.fireAt < next.fireAt || (t.fireAt == next.fireAt && t.id < next.id) {
				next = t
			}
		}
		if next == nil {
			fc.now = target
			fc.mu.Unlock()
			return
		}
		next.stopped = true
		fc.now = next.fireAt
		fn := next.fn
		fc.mu.Unlock()

		fn()
	}
}

func TestGestureEngineSingleImmediate(t *testing.T) {
	clock := &fakeClock{}
	bindings := config.DefaultButtonBindings()
	var events []GestureEvent

	eng := NewGestureEngine(GestureConfig{Clock: clock}, bindings, func(ev GestureEvent) {
		events = append(events, ev)
	})
	defer eng.Close()

	// Press OK via HID report (0x28)
	eng.HandleHIDReport([]byte{0x01, 0x28, 0x00, 0x00, 0x00, 0x00, 0x00})
	if !slices.Equal(events, []GestureEvent{{Button: ButtonOK, Trigger: config.TriggerSingle}}) {
		t.Fatalf("expected immediate single press, got %+v", events)
	}

	eng.HandleHIDReport([]byte{0x01, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00})
	if len(events) != 1 {
		t.Fatalf("expected no extra event on release, got %+v", events)
	}
}

func TestGestureEngineSingleWithDoubleConfigured(t *testing.T) {
	clock := &fakeClock{}
	bindings := config.DefaultButtonBindings()
	bindings["ok"][config.TriggerDouble] = config.ButtonBinding{Action: config.ActionCmdC}

	var events []GestureEvent
	eng := NewGestureEngine(GestureConfig{Clock: clock}, bindings, func(ev GestureEvent) {
		events = append(events, ev)
	})
	defer eng.Close()

	eng.Press(ButtonOK)
	eng.Release(ButtonOK)
	if len(events) != 0 {
		t.Fatalf("expected single press to wait for double-click window, got %+v", events)
	}

	clock.Advance(299 * time.Millisecond)
	if len(events) != 0 {
		t.Fatalf("expected no event before 300ms window, got %+v", events)
	}

	clock.Advance(1 * time.Millisecond)
	if !slices.Equal(events, []GestureEvent{{Button: ButtonOK, Trigger: config.TriggerSingle}}) {
		t.Fatalf("expected single press after 300ms window, got %+v", events)
	}
}

func TestGestureEngineDoublePress(t *testing.T) {
	clock := &fakeClock{}
	bindings := config.DefaultButtonBindings()
	bindings["ok"][config.TriggerDouble] = config.ButtonBinding{Action: config.ActionCmdC}

	var events []GestureEvent
	eng := NewGestureEngine(GestureConfig{Clock: clock}, bindings, func(ev GestureEvent) {
		events = append(events, ev)
	})
	defer eng.Close()

	eng.Press(ButtonOK)
	eng.Release(ButtonOK)
	clock.Advance(150 * time.Millisecond)
	eng.Press(ButtonOK)
	eng.Release(ButtonOK)
	clock.Advance(500 * time.Millisecond)

	if !slices.Equal(events, []GestureEvent{{Button: ButtonOK, Trigger: config.TriggerDouble}}) {
		t.Fatalf("expected single double-press event, got %+v", events)
	}
}

func TestGestureEngineLongPress(t *testing.T) {
	clock := &fakeClock{}
	bindings := config.DefaultButtonBindings()
	bindings["home"][config.TriggerLong] = config.ButtonBinding{Action: config.ActionMissionControl}

	var events []GestureEvent
	eng := NewGestureEngine(GestureConfig{Clock: clock}, bindings, func(ev GestureEvent) {
		events = append(events, ev)
	})
	defer eng.Close()

	eng.Press(ButtonHome)
	clock.Advance(549 * time.Millisecond)
	if len(events) != 0 {
		t.Fatalf("long press fired early: %+v", events)
	}

	clock.Advance(1 * time.Millisecond)
	if !slices.Equal(events, []GestureEvent{{Button: ButtonHome, Trigger: config.TriggerLong}}) {
		t.Fatalf("expected long press at 550ms, got %+v", events)
	}

	eng.Release(ButtonHome)
	clock.Advance(500 * time.Millisecond)
	if len(events) != 1 {
		t.Fatalf("expected no extra events after long press release, got %+v", events)
	}
}

func TestGestureEngineRepeat(t *testing.T) {
	clock := &fakeClock{}
	bindings := config.DefaultButtonBindings()

	var events []GestureEvent
	eng := NewGestureEngine(GestureConfig{Clock: clock}, bindings, func(ev GestureEvent) {
		events = append(events, ev)
	})
	defer eng.Close()

	// Arrow Up: initial press + 350ms delay + 100ms interval -> at 550ms total: initial + 350 + 450 + 550 = 4 events
	eng.Press(ButtonUp)
	clock.Advance(550 * time.Millisecond)
	eng.Release(ButtonUp)
	clock.Advance(300 * time.Millisecond)

	if len(events) != 4 {
		t.Fatalf("arrow repeat count = %d, want 4 (%+v)", len(events), events)
	}

	// Back button: 50ms repeat interval -> initial + 350ms + 400ms + 450ms = 4 events in 450ms
	events = nil
	eng.Press(ButtonBack)
	clock.Advance(450 * time.Millisecond)
	eng.Release(ButtonBack)
	clock.Advance(200 * time.Millisecond)

	if len(events) != 4 {
		t.Fatalf("back repeat count = %d, want 4 (%+v)", len(events), events)
	}
	for _, ev := range events {
		if ev.Button != ButtonBack || ev.Trigger != config.TriggerSingle {
			t.Fatalf("unexpected back repeat event: %+v", ev)
		}
	}
}
