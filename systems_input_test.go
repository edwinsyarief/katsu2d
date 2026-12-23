package katsu2d

import (
	"testing"

	"github.com/edwinsyarief/teishoku"
	"github.com/hajimehoshi/ebiten/v2"
)

type fakeInputState struct {
	pressed      map[InputCode]bool
	justPressed  map[InputCode]bool
	justReleased map[InputCode]bool
}

func newFakeInputState() *fakeInputState {
	return &fakeInputState{
		pressed:      make(map[InputCode]bool),
		justPressed:  make(map[InputCode]bool),
		justReleased: make(map[InputCode]bool),
	}
}

func (f *fakeInputState) attach(sys *InputSystem) {
	sys.pressedFn = func(_ int, code InputCode) bool {
		return f.pressed[code]
	}
	sys.justPressFn = func(_ int, code InputCode) bool {
		return f.justPressed[code]
	}
	sys.justRelFn = func(_ int, code InputCode) bool {
		return f.justReleased[code]
	}
	sys.wheelFn = func() (float64, float64) {
		return 0, 0
	}
}

func (f *fakeInputState) key(k ebiten.Key, pressed, justPressed, justReleased bool) {
	code := toInputCode(k)
	f.pressed[code] = pressed
	f.justPressed[code] = justPressed
	f.justReleased[code] = justReleased
}

func assertActionState(t *testing.T, label string, inp *InputComponent, action Action, wantPressed, wantJustPressed, wantJustReleased bool) {
	t.Helper()
	if inp.IsPressed(action) != wantPressed || inp.IsJustPressed(action) != wantJustPressed || inp.IsJustReleased(action) != wantJustReleased {
		t.Fatalf("%s: action %q got (pressed=%v, justPressed=%v, justReleased=%v), want (%v, %v, %v)",
			label, action,
			inp.IsPressed(action), inp.IsJustPressed(action), inp.IsJustReleased(action),
			wantPressed, wantJustPressed, wantJustReleased)
	}
}

func TestInputSystemChordPriorityIntraEntity(t *testing.T) {
	w := teishoku.NewWorld()
	sys := NewInputSystem()
	state := newFakeInputState()
	state.attach(sys)
	sys.Initialize(w)

	ent := teishoku.NewBuilder[InputComponent](w).NewEntityWith(NewInputComponent(map[Action][]KeyConfig{
		"fullscreen": {NewKeyConfig(ebiten.KeyEnter, ebiten.KeyAltLeft)},
		"confirm":    {NewKeyConfig(ebiten.KeyEnter)},
		"save":       {NewKeyConfig(ebiten.KeyS, ebiten.KeyControlLeft)},
		"move_down":  {NewKeyConfig(ebiten.KeyS)},
	}))

	// Alt + Enter fires only fullscreen and suppresses confirm (including JustReleased).
	state.key(ebiten.KeyAltLeft, true, false, false)
	state.key(ebiten.KeyEnter, true, true, true)
	sys.Update(w, 1.0/60.0)

	inp := teishoku.GetComponent[InputComponent](w, ent)
	assertActionState(t, "alt+enter", inp, "fullscreen", true, true, true)
	assertActionState(t, "alt+enter", inp, "confirm", false, false, false)

	// Releasing Alt restores plain Enter on the next frame.
	state.key(ebiten.KeyAltLeft, false, false, false)
	sys.Update(w, 1.0/60.0)
	assertActionState(t, "enter only", inp, "fullscreen", false, false, false)
	assertActionState(t, "enter only", inp, "confirm", true, true, true)

	// Ctrl + S fires only save and suppresses move_down.
	state.key(ebiten.KeyEnter, false, false, false)
	state.key(ebiten.KeyControlLeft, true, false, false)
	state.key(ebiten.KeyS, true, true, true)
	sys.Update(w, 1.0/60.0)

	assertActionState(t, "ctrl+s", inp, "save", true, true, true)
	assertActionState(t, "ctrl+s", inp, "move_down", false, false, false)
}

func TestInputSystemThreeKeyChordSpecificity(t *testing.T) {
	w := teishoku.NewWorld()
	sys := NewInputSystem()
	state := newFakeInputState()
	state.attach(sys)
	sys.Initialize(w)

	ent := teishoku.NewBuilder[InputComponent](w).NewEntityWith(NewInputComponent(map[Action][]KeyConfig{
		"debug_super": {NewKeyConfig(ebiten.KeyD, ebiten.KeyControlLeft, ebiten.KeyShiftLeft)},
		"debug_ctrl":  {NewKeyConfig(ebiten.KeyD, ebiten.KeyControlLeft)},
		"move_right":  {NewKeyConfig(ebiten.KeyD)},
	}))

	state.key(ebiten.KeyControlLeft, true, false, false)
	state.key(ebiten.KeyShiftLeft, true, false, false)
	state.key(ebiten.KeyD, true, true, true)
	sys.Update(w, 1.0/60.0)

	inp := teishoku.GetComponent[InputComponent](w, ent)
	assertActionState(t, "ctrl+shift+d", inp, "debug_super", true, true, true)
	assertActionState(t, "ctrl+shift+d", inp, "debug_ctrl", false, false, false)
	assertActionState(t, "ctrl+shift+d", inp, "move_right", false, false, false)

	// Releasing Shift allows Ctrl+D to fire while still suppressing plain D.
	state.key(ebiten.KeyShiftLeft, false, false, false)
	sys.Update(w, 1.0/60.0)

	assertActionState(t, "ctrl+d", inp, "debug_super", false, false, false)
	assertActionState(t, "ctrl+d", inp, "debug_ctrl", true, true, true)
	assertActionState(t, "ctrl+d", inp, "move_right", false, false, false)
}

func TestInputSystemCrossEntityChordSuppression(t *testing.T) {
	w := teishoku.NewWorld()
	sys := NewInputSystem()
	state := newFakeInputState()
	state.attach(sys)
	sys.Initialize(w)

	// Register Entity B before Entity A to verify Pass 1 runs before Pass 2 regardless of iteration order.
	entB := teishoku.NewBuilder[InputComponent](w).NewEntityWith(NewInputComponent(map[Action][]KeyConfig{
		"confirm": {NewKeyConfig(ebiten.KeyEnter)},
	}))
	entA := teishoku.NewBuilder[InputComponent](w).NewEntityWith(NewInputComponent(map[Action][]KeyConfig{
		"fullscreen": {NewKeyConfig(ebiten.KeyEnter, ebiten.KeyAltLeft)},
	}))

	// Pre-populate Enter as active so we also verify suppression clears prior-frame state.
	state.key(ebiten.KeyEnter, true, true, false)
	sys.Update(w, 1.0/60.0)
	assertActionState(t, "baseline enter", teishoku.GetComponent[InputComponent](w, entB), "confirm", true, true, false)

	state.key(ebiten.KeyAltLeft, true, false, false)
	state.key(ebiten.KeyEnter, true, true, true)
	sys.Update(w, 1.0/60.0)

	assertActionState(t, "cross-entity A", teishoku.GetComponent[InputComponent](w, entA), "fullscreen", true, true, true)
	assertActionState(t, "cross-entity B", teishoku.GetComponent[InputComponent](w, entB), "confirm", false, false, false)
}

func TestInputSystemAltMetaSuppressesUnmodifiedKeyboard(t *testing.T) {
	modifierKeys := []struct {
		name string
		key  ebiten.Key
	}{
		{"KeyAlt", ebiten.KeyAlt},
		{"KeyAltLeft", ebiten.KeyAltLeft},
		{"KeyAltRight", ebiten.KeyAltRight},
		{"KeyMeta", ebiten.KeyMeta},
		{"KeyMetaLeft", ebiten.KeyMetaLeft},
		{"KeyMetaRight", ebiten.KeyMetaRight},
	}

	for _, tc := range modifierKeys {
		t.Run(tc.name, func(t *testing.T) {
			w := teishoku.NewWorld()
			sys := NewInputSystem()
			state := newFakeInputState()
			state.attach(sys)
			sys.Initialize(w)

			ent := teishoku.NewBuilder[InputComponent](w).NewEntityWith(NewInputComponent(map[Action][]KeyConfig{
				"confirm":     {NewKeyConfig(ebiten.KeyEnter)},
				"interact":    {NewKeyConfig(ebiten.KeyE)},
				"move_up":     {NewKeyConfig(ebiten.KeyW)},
				"direct_mod":  {NewKeyConfig(tc.key)},
				"mouse_click": {NewKeyConfig(ebiten.MouseButtonLeft)},
			}))

			state.key(tc.key, true, true, false)
			state.key(ebiten.KeyEnter, true, true, true)
			state.key(ebiten.KeyE, true, true, true)
			state.key(ebiten.KeyW, true, true, true)
			mouseCode := toInputCode(ebiten.MouseButtonLeft)
			state.pressed[mouseCode] = true
			state.justPressed[mouseCode] = true

			sys.Update(w, 1.0/60.0)

			inp := teishoku.GetComponent[InputComponent](w, ent)
			assertActionState(t, tc.name, inp, "confirm", false, false, false)
			assertActionState(t, tc.name, inp, "interact", false, false, false)
			assertActionState(t, tc.name, inp, "move_up", false, false, false)
			assertActionState(t, tc.name, inp, "direct_mod", true, true, false)
			assertActionState(t, tc.name, inp, "mouse_click", true, true, false)
		})
	}
}

func TestInputSystemShiftCtrlMoveCoexist(t *testing.T) {
	w := teishoku.NewWorld()
	sys := NewInputSystem()
	state := newFakeInputState()
	state.attach(sys)
	sys.Initialize(w)

	ent := teishoku.NewBuilder[InputComponent](w).NewEntityWith(NewInputComponent(map[Action][]KeyConfig{
		"move_up": {NewKeyConfig(ebiten.KeyW)},
		"sprint":  {NewKeyConfig(ebiten.KeyShiftLeft)},
		"sneak":   {NewKeyConfig(ebiten.KeyControlLeft)},
		"save":    {NewKeyConfig(ebiten.KeyS, ebiten.KeyControlLeft)},
	}))

	state.key(ebiten.KeyShiftLeft, true, false, false)
	state.key(ebiten.KeyW, true, true, false)
	sys.Update(w, 1.0/60.0)

	inp := teishoku.GetComponent[InputComponent](w, ent)
	assertActionState(t, "shift+w", inp, "sprint", true, false, false)
	assertActionState(t, "shift+w", inp, "move_up", true, true, false)

	state.key(ebiten.KeyShiftLeft, false, false, false)
	state.key(ebiten.KeyControlLeft, true, false, false)
	sys.Update(w, 1.0/60.0)

	assertActionState(t, "ctrl+w", inp, "sneak", true, false, false)
	assertActionState(t, "ctrl+w", inp, "move_up", true, true, false)
}

func TestInputSystemUpdateZeroAllocs(t *testing.T) {
	w := teishoku.NewWorld()
	sys := NewInputSystem()
	state := newFakeInputState()
	state.attach(sys)
	sys.Initialize(w)

	teishoku.NewBuilder[InputComponent](w).NewEntityWith(NewInputComponent(map[Action][]KeyConfig{
		"fullscreen": {NewKeyConfig(ebiten.KeyEnter, ebiten.KeyAltLeft)},
		"confirm":    {NewKeyConfig(ebiten.KeyEnter)},
		"debug":      {NewKeyConfig(ebiten.KeyD, ebiten.KeyControlLeft, ebiten.KeyShiftLeft)},
		"move_right": {NewKeyConfig(ebiten.KeyD)},
	}))
	teishoku.NewBuilder[InputComponent](w).NewEntityWith(NewInputComponent(map[Action][]KeyConfig{
		"confirm": {NewKeyConfig(ebiten.KeyEnter)},
		"move_up": {NewKeyConfig(ebiten.KeyW)},
	}))

	state.key(ebiten.KeyAltLeft, true, false, false)
	state.key(ebiten.KeyControlLeft, true, false, false)
	state.key(ebiten.KeyShiftLeft, true, false, false)
	state.key(ebiten.KeyEnter, true, true, false)
	state.key(ebiten.KeyD, true, false, false)
	state.key(ebiten.KeyW, true, false, false)

	// Warm up scratch slice and state maps.
	sys.Update(w, 1.0/60.0)

	allocs := testing.AllocsPerRun(100, func() {
		sys.Update(w, 1.0/60.0)
	})
	if allocs != 0 {
		t.Fatalf("InputSystem.Update allocated %v times per run, want 0", allocs)
	}
}
