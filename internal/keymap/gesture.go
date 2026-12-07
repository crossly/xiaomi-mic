package keymap

import (
	"sync"
	"time"

	"xiaomi-mic/internal/config"
)

const (
	DefaultDoubleClickWindow   = 300 * time.Millisecond
	DefaultLongPressDuration   = 550 * time.Millisecond
	DefaultRepeatDelay         = 350 * time.Millisecond
	DefaultBackRepeatInterval  = 50 * time.Millisecond
	DefaultArrowRepeatInterval = 100 * time.Millisecond
)

// Timer abstracts a cancellable one-shot timer so tests can inject a deterministic clock.
type Timer interface {
	Stop() bool
}

// Clock schedules callbacks after a duration. Defaults to time.AfterFunc when nil.
type Clock interface {
	AfterFunc(d time.Duration, f func()) Timer
}

type realClock struct{}

func (realClock) AfterFunc(d time.Duration, f func()) Timer {
	return time.AfterFunc(d, f)
}

// GestureEvent is emitted when a button gesture is recognized.
type GestureEvent struct {
	Button  RemoteButton
	Trigger config.ButtonTrigger
}

// GestureConfig configures gesture recognition timings and timer scheduling.
type GestureConfig struct {
	DoubleClickWindow   time.Duration
	LongPressDuration   time.Duration
	RepeatDelay         time.Duration
	BackRepeatInterval  time.Duration
	ArrowRepeatInterval time.Duration
	Clock               Clock
}

func (c GestureConfig) withDefaults() GestureConfig {
	if c.DoubleClickWindow <= 0 {
		c.DoubleClickWindow = DefaultDoubleClickWindow
	}
	if c.LongPressDuration <= 0 {
		c.LongPressDuration = DefaultLongPressDuration
	}
	if c.RepeatDelay <= 0 {
		c.RepeatDelay = DefaultRepeatDelay
	}
	if c.BackRepeatInterval <= 0 {
		c.BackRepeatInterval = DefaultBackRepeatInterval
	}
	if c.ArrowRepeatInterval <= 0 {
		c.ArrowRepeatInterval = DefaultArrowRepeatInterval
	}
	if c.Clock == nil {
		c.Clock = realClock{}
	}
	return c
}

type buttonState struct {
	pressed       bool
	pressGen      uint64
	consumed      bool
	longFired     bool
	repeating     bool
	pendingSingle bool
	doubleGen     uint64
	longTimer     Timer
	doubleTimer   Timer
	repeatTimer   Timer
}

// GestureEngine translates raw remote button press/release transitions and HID reports
// into single-press, double-press, long-press, and key-repeat events.
type GestureEngine struct {
	mu          sync.Mutex
	cfg         GestureConfig
	bindings    map[string]map[config.ButtonTrigger]config.ButtonBinding
	doubleMask  uint16
	longMask    uint16
	states      map[RemoteButton]*buttonState
	pressedMask uint16
	onEmit      func(GestureEvent)
	closed      bool
}

// NewGestureEngine creates a thread-safe GestureEngine.
func NewGestureEngine(
	cfg GestureConfig,
	bindings map[string]map[config.ButtonTrigger]config.ButtonBinding,
	onEmit func(GestureEvent),
) *GestureEngine {
	cloned := cloneBindings(bindings)
	dMask, lMask := computeTriggerMasks(cloned)
	return &GestureEngine{
		cfg:        cfg.withDefaults(),
		bindings:   cloned,
		doubleMask: dMask,
		longMask:   lMask,
		states:     make(map[RemoteButton]*buttonState, ButtonCount),
		onEmit:     onEmit,
	}
}

// SetBindings updates the configured button bindings used to determine whether
// double-press or long-press waiting windows are required.
func (g *GestureEngine) SetBindings(bindings map[string]map[config.ButtonTrigger]config.ButtonBinding) {
	cloned := cloneBindings(bindings)
	dMask, lMask := computeTriggerMasks(cloned)
	g.mu.Lock()
	g.bindings = cloned
	g.doubleMask = dMask
	g.longMask = lMask
	g.mu.Unlock()
}

// HandleHIDReport parses a raw HID report and updates button press/release states with zero allocations.
func (g *GestureEngine) HandleHIDReport(report []byte) {
	g.HandleButtonMask(ParseHIDReportMask(report))
}

// HandleHIDUsages converts parsed HID usages into button press/release transitions with zero allocations.
func (g *GestureEngine) HandleHIDUsages(usages []uint16) {
	g.HandleButtonMask(UsagesToMask(usages))
}

// HandleButtonMask reconciles a 12-bit active button mask against previous pressed state with zero allocations.
func (g *GestureEngine) HandleButtonMask(mask uint16) {
	g.mu.Lock()
	if g.closed {
		g.mu.Unlock()
		return
	}
	prev := g.pressedMask
	toRelease := prev &^ mask
	toPress := mask &^ prev
	g.mu.Unlock()

	if toRelease != 0 {
		for i := 0; i < ButtonCount; i++ {
			if toRelease&(uint16(1)<<uint(i)) != 0 {
				g.Release(ButtonByIndex(i))
			}
		}
	}
	if toPress != 0 {
		for i := 0; i < ButtonCount; i++ {
			if toPress&(uint16(1)<<uint(i)) != 0 {
				g.Press(ButtonByIndex(i))
			}
		}
	}
}

// HandleButtonState reconciles the current set of pressed buttons against previous state.
func (g *GestureEngine) HandleButtonState(active map[RemoteButton]bool) {
	var toRelease [ButtonCount]RemoteButton
	var toPress [ButtonCount]RemoteButton
	nRel, nPress := 0, 0

	g.mu.Lock()
	if g.closed {
		g.mu.Unlock()
		return
	}
	for btn, st := range g.states {
		if st.pressed && !active[btn] {
			toRelease[nRel] = btn
			nRel++
		}
	}
	for btn, isDown := range active {
		if !isDown {
			continue
		}
		st := g.states[btn]
		if st == nil || !st.pressed {
			toPress[nPress] = btn
			nPress++
		}
	}
	g.mu.Unlock()

	for i := 0; i < nRel; i++ {
		g.Release(toRelease[i])
	}
	for i := 0; i < nPress; i++ {
		g.Press(toPress[i])
	}
}

// Press records a button-down transition.
func (g *GestureEngine) Press(btn RemoteButton) {
	var emit GestureEvent
	var hasEmit bool

	g.mu.Lock()
	if g.closed {
		g.mu.Unlock()
		return
	}
	st := g.ensureState(btn)
	if st.pressed {
		g.mu.Unlock()
		return
	}

	st.pressed = true
	if idx := ButtonIndex(btn); idx >= 0 {
		g.pressedMask |= uint16(1) << uint(idx)
	}
	st.pressGen++
	gen := st.pressGen
	st.consumed = false
	st.longFired = false
	st.repeating = false

	hasDouble := g.hasBindingLocked(btn, config.TriggerDouble)
	hasLong := g.hasBindingLocked(btn, config.TriggerLong)

	// Second press within the double-click window resolves immediately as TriggerDouble.
	if st.pendingSingle {
		st.pendingSingle = false
		st.doubleGen++
		stopTimer(&st.doubleTimer)
		st.consumed = true
		if hasDouble {
			emit = GestureEvent{Button: btn, Trigger: config.TriggerDouble}
		} else {
			emit = GestureEvent{Button: btn, Trigger: config.TriggerSingle}
		}
		hasEmit = true
		g.mu.Unlock()
		g.dispatchValue(emit, hasEmit)
		return
	}

	switch {
	case !hasDouble && !hasLong:
		// Zero-lag single press when no delayed gesture is configured for this button.
		st.consumed = true
		emit = GestureEvent{Button: btn, Trigger: config.TriggerSingle}
		hasEmit = true
		if btn.IsRepeatable() {
			g.scheduleRepeatLocked(btn, st, gen, g.cfg.RepeatDelay)
		}
	case hasLong:
		st.longTimer = g.cfg.Clock.AfterFunc(g.cfg.LongPressDuration, func() {
			g.onLongPressTimer(btn, gen)
		})
	case hasDouble:
		// Wait for release to open DoubleClickWindow, or enter key repeat if held long enough.
		if btn.IsRepeatable() {
			g.scheduleRepeatLocked(btn, st, gen, g.cfg.RepeatDelay)
		}
	}

	g.mu.Unlock()
	g.dispatchValue(emit, hasEmit)
}

// Release records a button-up transition.
func (g *GestureEngine) Release(btn RemoteButton) {
	var emit GestureEvent
	var hasEmit bool

	g.mu.Lock()
	if g.closed {
		g.mu.Unlock()
		return
	}
	st := g.states[btn]
	if st == nil || !st.pressed {
		g.mu.Unlock()
		return
	}

	st.pressed = false
	if idx := ButtonIndex(btn); idx >= 0 {
		g.pressedMask &^= uint16(1) << uint(idx)
	}
	stopTimer(&st.longTimer)
	stopTimer(&st.repeatTimer)

	if st.consumed || st.longFired || st.repeating {
		g.mu.Unlock()
		return
	}

	if g.hasBindingLocked(btn, config.TriggerDouble) {
		st.pendingSingle = true
		st.doubleGen++
		dGen := st.doubleGen
		st.doubleTimer = g.cfg.Clock.AfterFunc(g.cfg.DoubleClickWindow, func() {
			g.onDoubleWindowExpired(btn, dGen)
		})
	} else {
		emit = GestureEvent{Button: btn, Trigger: config.TriggerSingle}
		hasEmit = true
	}

	g.mu.Unlock()
	g.dispatchValue(emit, hasEmit)
}

// Reset cancels all pending timers and clears pressed button state.
func (g *GestureEngine) Reset() {
	g.mu.Lock()
	g.pressedMask = 0
	for _, st := range g.states {
		st.pressed = false
		st.pendingSingle = false
		st.consumed = false
		st.longFired = false
		st.repeating = false
		st.pressGen++
		st.doubleGen++
		stopTimer(&st.longTimer)
		stopTimer(&st.doubleTimer)
		stopTimer(&st.repeatTimer)
	}
	g.mu.Unlock()
}

// Close stops all pending timers and prevents further events from being emitted.
func (g *GestureEngine) Close() {
	g.mu.Lock()
	g.closed = true
	for _, st := range g.states {
		stopTimer(&st.longTimer)
		stopTimer(&st.doubleTimer)
		stopTimer(&st.repeatTimer)
	}
	g.mu.Unlock()
}

func (g *GestureEngine) onLongPressTimer(btn RemoteButton, gen uint64) {
	g.mu.Lock()
	if g.closed {
		g.mu.Unlock()
		return
	}
	st := g.states[btn]
	if st == nil || !st.pressed || st.pressGen != gen || st.consumed {
		g.mu.Unlock()
		return
	}
	st.longFired = true
	st.consumed = true
	st.longTimer = nil
	g.mu.Unlock()

	g.dispatch(&GestureEvent{Button: btn, Trigger: config.TriggerLong})
}

func (g *GestureEngine) onDoubleWindowExpired(btn RemoteButton, dGen uint64) {
	g.mu.Lock()
	if g.closed {
		g.mu.Unlock()
		return
	}
	st := g.states[btn]
	if st == nil || !st.pendingSingle || st.doubleGen != dGen {
		g.mu.Unlock()
		return
	}
	st.pendingSingle = false
	st.doubleTimer = nil
	g.mu.Unlock()

	g.dispatch(&GestureEvent{Button: btn, Trigger: config.TriggerSingle})
}

func (g *GestureEngine) scheduleRepeatLocked(btn RemoteButton, st *buttonState, gen uint64, delay time.Duration) {
	stopTimer(&st.repeatTimer)
	st.repeatTimer = g.cfg.Clock.AfterFunc(delay, func() {
		g.onRepeatTimer(btn, gen)
	})
}

func (g *GestureEngine) onRepeatTimer(btn RemoteButton, gen uint64) {
	g.mu.Lock()
	if g.closed {
		g.mu.Unlock()
		return
	}
	st := g.states[btn]
	if st == nil || !st.pressed || st.pressGen != gen || st.longFired {
		g.mu.Unlock()
		return
	}
	st.repeating = true
	st.consumed = true
	g.scheduleRepeatLocked(btn, st, gen, g.repeatInterval(btn))
	g.mu.Unlock()

	g.dispatch(&GestureEvent{Button: btn, Trigger: config.TriggerSingle})
}

func (g *GestureEngine) repeatInterval(btn RemoteButton) time.Duration {
	if btn == ButtonBack {
		return g.cfg.BackRepeatInterval
	}
	return g.cfg.ArrowRepeatInterval
}

func (g *GestureEngine) ensureState(btn RemoteButton) *buttonState {
	st := g.states[btn]
	if st == nil {
		st = &buttonState{}
		g.states[btn] = st
	}
	return st
}

func (g *GestureEngine) hasBindingLocked(btn RemoteButton, trigger config.ButtonTrigger) bool {
	if idx := ButtonIndex(btn); idx >= 0 {
		bit := uint16(1) << uint(idx)
		if trigger == config.TriggerDouble {
			return g.doubleMask&bit != 0
		}
		if trigger == config.TriggerLong {
			return g.longMask&bit != 0
		}
	}
	triggers, ok := g.bindings[string(btn)]
	if !ok {
		return false
	}
	b, ok := triggers[trigger]
	return ok && b.Action != "" && b.Action != config.ActionDisabled
}

func computeTriggerMasks(bindings map[string]map[config.ButtonTrigger]config.ButtonBinding) (doubleMask, longMask uint16) {
	if bindings == nil {
		return 0, 0
	}
	for idx, btn := range allButtonsOrder {
		triggers, ok := bindings[string(btn)]
		if !ok {
			continue
		}
		if b, ok := triggers[config.TriggerDouble]; ok && b.Action != "" && b.Action != config.ActionDisabled {
			doubleMask |= uint16(1) << uint(idx)
		}
		if b, ok := triggers[config.TriggerLong]; ok && b.Action != "" && b.Action != config.ActionDisabled {
			longMask |= uint16(1) << uint(idx)
		}
	}
	return doubleMask, longMask
}

func (g *GestureEngine) dispatchValue(ev GestureEvent, ok bool) {
	if ok && g.onEmit != nil {
		g.onEmit(ev)
	}
}

func (g *GestureEngine) dispatch(ev *GestureEvent) {
	if ev != nil && g.onEmit != nil {
		g.onEmit(*ev)
	}
}

func stopTimer(t *Timer) {
	if *t != nil {
		(*t).Stop()
		*t = nil
	}
}

func cloneBindings(src map[string]map[config.ButtonTrigger]config.ButtonBinding) map[string]map[config.ButtonTrigger]config.ButtonBinding {
	if src == nil {
		return nil
	}
	dst := make(map[string]map[config.ButtonTrigger]config.ButtonBinding, len(src))
	for btn, triggers := range src {
		inner := make(map[config.ButtonTrigger]config.ButtonBinding, len(triggers))
		for tr, b := range triggers {
			if b.Shortcut != nil {
				sc := *b.Shortcut
				b.Shortcut = &sc
			}
			inner[tr] = b
		}
		dst[btn] = inner
	}
	return dst
}
