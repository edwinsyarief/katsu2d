package katsu2d

import (
	"testing"

	"github.com/edwinsyarief/teishoku"
	"github.com/hajimehoshi/ebiten/v2"
)

const (
	testScopeGameplay InputScope = 1
	testScopeModal    InputScope = 2
)

func TestInputRouterNilSafety(t *testing.T) {
	var r *InputRouter
	r.BeginFrame()
	r.SetScope(testScopeGameplay)
	r.Consume()
	r.Reset()

	if got := r.ActiveScope(); got != InputScopeNone {
		t.Fatalf("nil ActiveScope() = %d, want %d", got, InputScopeNone)
	}
	if !r.Allows(InputScopeNone) || !r.Allows(testScopeGameplay) {
		t.Fatal("nil InputRouter.Allows should always return true")
	}
	if r.IsConsumed() {
		t.Fatal("nil InputRouter.IsConsumed should return false")
	}

	var eng *Engine
	if eng.InputRouter() != nil {
		t.Fatal("nil Engine.InputRouter() should return nil")
	}
	if GetInputRouter(nil) != nil {
		t.Fatal("GetInputRouter(nil) should return nil")
	}
}

func TestInputRouterScopeAndConsumptionLifecycle(t *testing.T) {
	r := NewInputRouter()
	if r.ActiveScope() != InputScopeNone {
		t.Fatalf("initial ActiveScope() = %d, want %d", r.ActiveScope(), InputScopeNone)
	}
	if r.IsConsumed() {
		t.Fatal("initial IsConsumed() = true, want false")
	}
	if !r.Allows(InputScopeNone) {
		t.Fatal("InputScopeNone should be allowed initially")
	}
	if r.Allows(testScopeGameplay) {
		t.Fatal("testScopeGameplay should not be allowed while active scope is InputScopeNone")
	}

	// Changing to a new scope immediately consumes the remainder of the current frame.
	r.SetScope(testScopeGameplay)
	if r.ActiveScope() != testScopeGameplay {
		t.Fatalf("ActiveScope() = %d, want %d", r.ActiveScope(), testScopeGameplay)
	}
	if !r.IsConsumed() {
		t.Fatal("SetScope to new scope should mark current frame consumed")
	}
	if r.Allows(testScopeGameplay) {
		t.Fatal("Allows(testScopeGameplay) should be false on transition frame")
	}
	if !r.Allows(InputScopeNone) {
		t.Fatal("InputScopeNone must always remain allowed even on transition frame")
	}

	// Next frame unblocks the new scope.
	r.BeginFrame()
	if r.IsConsumed() {
		t.Fatal("BeginFrame should clear consumed state")
	}
	if !r.Allows(testScopeGameplay) {
		t.Fatal("Allows(testScopeGameplay) should be true after BeginFrame")
	}
	if r.Allows(testScopeModal) {
		t.Fatal("Allows(testScopeModal) should be false while gameplay scope is active")
	}

	// Calling SetScope with the same scope is idempotent and does NOT consume the frame.
	r.SetScope(testScopeGameplay)
	if r.IsConsumed() {
		t.Fatal("idempotent SetScope should not consume current frame")
	}
	if !r.Allows(testScopeGameplay) {
		t.Fatal("Allows(testScopeGameplay) should remain true after idempotent SetScope")
	}

	// Explicit Consume locks out scoped handlers for the rest of the frame, leaving InputScopeNone allowed.
	r.Consume()
	if !r.IsConsumed() {
		t.Fatal("Consume() should mark frame consumed")
	}
	if r.Allows(testScopeGameplay) {
		t.Fatal("Allows(testScopeGameplay) should be false after Consume()")
	}
	if !r.Allows(InputScopeNone) {
		t.Fatal("Allows(InputScopeNone) should remain true after Consume()")
	}

	// BeginFrame restores access.
	r.BeginFrame()
	if !r.Allows(testScopeGameplay) {
		t.Fatal("Allows(testScopeGameplay) should be true on new frame after Consume()")
	}

	// Reset clears both scope and consumed state.
	r.Consume()
	r.Reset()
	if r.ActiveScope() != InputScopeNone {
		t.Fatalf("ActiveScope() after Reset = %d, want %d", r.ActiveScope(), InputScopeNone)
	}
	if r.IsConsumed() {
		t.Fatal("IsConsumed() after Reset should be false")
	}
	if !r.Allows(InputScopeNone) {
		t.Fatal("Allows(InputScopeNone) after Reset should be true")
	}
}

func TestEngineAndSceneShareInputRouter(t *testing.T) {
	eng := NewEngine()
	defer eng.Dispose()

	ir := eng.InputRouter()
	if ir == nil {
		t.Fatal("NewEngine should initialize InputRouter")
	}
	if got := GetInputRouter(eng.World()); got != ir {
		t.Fatalf("GetInputRouter(eng.World()) = %p, want %p", got, ir)
	}

	sceneA := NewScene()
	sceneB := NewScene()
	eng.AddScene("a", sceneA)
	eng.AddScene("b", sceneB)

	if got := GetInputRouter(sceneA.World()); got != ir {
		t.Fatalf("GetInputRouter(sceneA.World()) after AddScene = %p, want %p", got, ir)
	}
	if got := GetInputRouter(sceneB.World()); got != ir {
		t.Fatalf("GetInputRouter(sceneB.World()) after AddScene = %p, want %p", got, ir)
	}

	eng.SwitchScene("a")
	if got := GetInputRouter(sceneA.World()); got != ir {
		t.Fatalf("GetInputRouter(sceneA.World()) after SwitchScene = %p, want %p", got, ir)
	}

	ir.SetScope(testScopeGameplay)
	if ir.Allows(testScopeGameplay) {
		t.Fatal("expected transition tick suppression before Engine.Update")
	}

	if err := eng.Update(); err != nil {
		t.Fatalf("Engine.Update() error = %v", err)
	}
	if !ir.Allows(testScopeGameplay) {
		t.Fatal("expected Engine.Update() to call BeginFrame and allow active scope")
	}
}

func TestInputSystemRespectsInputRouterScopes(t *testing.T) {
	w := teishoku.NewWorld()
	ir := NewInputRouter()
	teishoku.AddResource(w.Resources(), ir)

	sys := NewInputSystem()
	state := newFakeInputState()
	wheelX, wheelY := 1.0, -2.0
	sys.pressedFn = func(_ int, code InputCode) bool { return state.pressed[code] }
	sys.justPressFn = func(_ int, code InputCode) bool { return state.justPressed[code] }
	sys.justRelFn = func(_ int, code InputCode) bool { return state.justReleased[code] }
	sys.wheelFn = func() (float64, float64) { return wheelX, wheelY }
	sys.Initialize(w)

	unscopedComp := NewInputComponent(map[Action][]KeyConfig{
		"global": {NewKeyConfig(ebiten.KeySpace)},
	})
	gameplayComp := NewInputComponent(map[Action][]KeyConfig{
		"move": {NewKeyConfig(ebiten.KeyW)},
	})
	gameplayComp.Scope = testScopeGameplay

	modalComp := NewInputComponent(map[Action][]KeyConfig{
		"chord": {NewKeyConfig(ebiten.KeyW, ebiten.KeyControlLeft)},
		"close": {NewKeyConfig(ebiten.KeyEscape)},
	})
	modalComp.Scope = testScopeModal

	builder := teishoku.NewBuilder[InputComponent](w)
	entUnscoped := builder.NewEntityWith(unscopedComp)
	entGameplay := builder.NewEntityWith(gameplayComp)
	entModal := builder.NewEntityWith(modalComp)

	state.key(ebiten.KeySpace, true, true, false)
	state.key(ebiten.KeyW, true, true, false)
	state.key(ebiten.KeyControlLeft, true, false, false)
	state.key(ebiten.KeyEscape, true, true, false)

	// Switch to gameplay; on transition frame gameplayComp is suppressed, unscopedComp remains active.
	ir.SetScope(testScopeGameplay)
	sys.Update(w, 1.0/60.0)
	assertActionState(t, "transition unscoped", teishoku.GetComponent[InputComponent](w, entUnscoped), "global", true, true, false)
	assertActionState(t, "transition gameplay", teishoku.GetComponent[InputComponent](w, entGameplay), "move", false, false, false)
	assertActionState(t, "transition modal", teishoku.GetComponent[InputComponent](w, entModal), "close", false, false, false)

	// Next frame: gameplay is allowed; inactive modal chord (Ctrl+W) must NOT suppress gameplay W.
	ir.BeginFrame()
	sys.Update(w, 1.0/60.0)
	assertActionState(t, "active unscoped", teishoku.GetComponent[InputComponent](w, entUnscoped), "global", true, true, false)
	assertActionState(t, "active gameplay", teishoku.GetComponent[InputComponent](w, entGameplay), "move", true, true, false)
	assertActionState(t, "inactive modal", teishoku.GetComponent[InputComponent](w, entModal), "close", false, false, false)
	if gp := teishoku.GetComponent[InputComponent](w, entGameplay); gp.MouseWheelY != -2.0 {
		t.Fatalf("active gameplay MouseWheelY = %v, want -2.0", gp.MouseWheelY)
	}
	if md := teishoku.GetComponent[InputComponent](w, entModal); md.MouseWheelY != 0 {
		t.Fatalf("inactive modal MouseWheelY = %v, want 0", md.MouseWheelY)
	}

	// Switch to modal: gameplay state & wheel must be cleared immediately.
	ir.SetScope(testScopeModal)
	ir.BeginFrame()
	sys.Update(w, 1.0/60.0)
	assertActionState(t, "modal unscoped", teishoku.GetComponent[InputComponent](w, entUnscoped), "global", true, true, false)
	assertActionState(t, "modal gameplay cleared", teishoku.GetComponent[InputComponent](w, entGameplay), "move", false, false, false)
	assertActionState(t, "modal active", teishoku.GetComponent[InputComponent](w, entModal), "close", true, true, false)
	if gp := teishoku.GetComponent[InputComponent](w, entGameplay); gp.MouseWheelX != 0 || gp.MouseWheelY != 0 {
		t.Fatalf("suppressed gameplay wheel = (%v, %v), want (0, 0)", gp.MouseWheelX, gp.MouseWheelY)
	}
}

func TestInputRouterZeroAllocs(t *testing.T) {
	r := NewInputRouter()
	allocs := testing.AllocsPerRun(100, func() {
		r.BeginFrame()
		r.SetScope(testScopeGameplay)
		_ = r.Allows(testScopeGameplay)
		r.BeginFrame()
		_ = r.Allows(testScopeGameplay)
		r.Consume()
		_ = r.Allows(InputScopeNone)
		r.SetScope(testScopeModal)
	})
	if allocs != 0 {
		t.Fatalf("InputRouter operations allocated %v times per run, want 0", allocs)
	}

	w := teishoku.NewWorld()
	teishoku.AddResource(w.Resources(), r)
	sys := NewInputSystem()
	state := newFakeInputState()
	state.attach(sys)
	sys.Initialize(w)

	c1 := NewInputComponent(map[Action][]KeyConfig{
		"confirm": {NewKeyConfig(ebiten.KeyEnter)},
	})
	c2 := NewInputComponent(map[Action][]KeyConfig{
		"move": {NewKeyConfig(ebiten.KeyW)},
	})
	c2.Scope = testScopeGameplay
	c3 := NewInputComponent(map[Action][]KeyConfig{
		"close": {NewKeyConfig(ebiten.KeyEscape)},
	})
	c3.Scope = testScopeModal

	b := teishoku.NewBuilder[InputComponent](w)
	b.NewEntityWith(c1)
	b.NewEntityWith(c2)
	b.NewEntityWith(c3)

	r.SetScope(testScopeGameplay)
	r.BeginFrame()
	state.key(ebiten.KeyEnter, true, false, false)
	state.key(ebiten.KeyW, true, false, false)
	state.key(ebiten.KeyEscape, true, false, false)

	// Warm up
	sys.Update(w, 1.0/60.0)

	sysAllocs := testing.AllocsPerRun(100, func() {
		r.BeginFrame()
		sys.Update(w, 1.0/60.0)
	})
	if sysAllocs != 0 {
		t.Fatalf("InputSystem.Update with InputRouter allocated %v times per run, want 0", sysAllocs)
	}
}
