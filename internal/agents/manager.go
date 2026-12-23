package agents

import (
	"errors"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/eminentai/eminentai-local/internal/admission"
	"github.com/eminentai/eminentai-local/internal/agent"
	"github.com/eminentai/eminentai-local/internal/guardrails"
)

const (
	maxActiveRuns    = 4
	maxGoalBytes     = 4 << 10
	maxModelName     = 200
	defaultRetention = time.Hour
)

var (
	ErrUnknownAgent = errors.New("unknown agent")
	ErrInvalidGoal  = errors.New("goal must be between 1 and 4096 bytes")
	ErrInvalidModel = errors.New("model name is too long")
	ErrTooManyRuns  = errors.New("too many active agent runs")
	ErrNotFound     = errors.New("agent run not found")
	ErrShuttingDown = errors.New("agent manager is shutting down")
)

// View is a run snapshot plus the role and model that produced it.
type View struct {
	agent.RunSnapshot
	Agent     string    `json:"agent"`
	Model     string    `json:"model"`
	Folder    string    `json:"folder,omitempty"` // the project folder it works in
	CreatedAt time.Time `json:"created_at"`
}

// StepObserver receives each completed or denied step, for auditing.
type StepObserver func(ownerID, agentID string, step agent.StepRecord, tainted bool)

// PauseObserver hears when a run starts to wait for its owner's approval.
type PauseObserver func(ownerID, agentID, runID string, pending agent.PendingApproval)

type entry struct {
	owner, agent, model, folder string
	created                     time.Time
	run                         *agent.Run
}

func (e *entry) view() View {
	return View{RunSnapshot: e.run.Snapshot(), Agent: e.agent, Model: e.model, Folder: e.folder, CreatedAt: e.created}
}

func (e *entry) active() bool {
	select {
	case <-e.run.Done():
		return false
	default:
		return true
	}
}

// Manager starts and tracks agent runs in memory. Runs do not survive a restart.
type Manager struct {
	model        Model
	defaultModel string
	ctrl         *admission.Controller
	workspace    Workspace
	fetch        FetchFunc
	onStep       StepObserver
	onPause      PauseObserver
	retention    time.Duration

	mu     sync.Mutex
	closed bool
	runs   map[string]*entry
}

// NewManager wires agents to a model, the shared GPU lane and a workspace. onStep may be nil.
func NewManager(model Model, defaultModel string, ctrl *admission.Controller, ws Workspace, fetch FetchFunc, onStep StepObserver) *Manager {
	return &Manager{
		model: model, defaultModel: defaultModel, ctrl: ctrl, workspace: ws, fetch: fetch, onStep: onStep,
		retention: defaultRetention, runs: make(map[string]*entry),
	}
}

// OnPause sets who hears about runs that wait for approval. Call it before the first run.
func (m *Manager) OnPause(fn PauseObserver) { m.onPause = fn }

// Start launches a run of the given agent on the whole workspace.
func (m *Manager) Start(ownerID, agentID, goal, model string) (View, error) {
	return m.StartIn(ownerID, agentID, goal, model, "", m.workspace)
}

// StartIn launches a run that reaches files only through ws. folder names it for the person.
func (m *Manager) StartIn(ownerID, agentID, goal, model, folder string, ws Workspace) (View, error) {
	def, ok := Lookup(agentID)
	if !ok {
		return View{}, ErrUnknownAgent
	}
	goal = strings.TrimSpace(goal)
	if goal == "" || len(goal) > maxGoalBytes {
		return View{}, ErrInvalidGoal
	}
	if _, err := guardrails.CheckInput(goal); err != nil {
		return View{}, err
	}
	if model = strings.TrimSpace(model); model == "" {
		model = m.defaultModel
	}
	if len(model) > maxModelName {
		return View{}, ErrInvalidModel
	}

	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		return View{}, ErrShuttingDown
	}
	active := 0
	for _, e := range m.runs {
		if e.active() {
			active++
		}
	}
	if active >= maxActiveRuns {
		return View{}, ErrTooManyRuns
	}

	var opts []agent.Option
	if m.onStep != nil {
		opts = append(opts, agent.WithStepObserver(func(st agent.StepRecord, tainted bool) {
			m.onStep(ownerID, agentID, st, tainted)
		}))
	}
	if m.onPause != nil {
		opts = append(opts, agent.WithPauseObserver(func(runID string, pending agent.PendingApproval) {
			m.onPause(ownerID, agentID, runID, pending)
		}))
	}
	run := agent.StartRun(goal, def.StepBudget, m.ctrl, newModelStep(m.model, model, def, ws), newToolExec(def, ws, m.fetch), nil, opts...)
	e := &entry{owner: ownerID, agent: agentID, model: model, folder: folder, created: time.Now(), run: run}
	id := run.Snapshot().ID
	m.runs[id] = e
	go func() {
		run.Wait()
		time.AfterFunc(m.retention, func() {
			m.mu.Lock()
			defer m.mu.Unlock()
			delete(m.runs, id)
		})
	}()
	return e.view(), nil
}

func (m *Manager) lookup(ownerID, id string) (*entry, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	e, ok := m.runs[id]
	if !ok || e.owner != ownerID {
		return nil, ErrNotFound
	}
	return e, nil
}

// Get returns one of the owner's runs.
func (m *Manager) Get(ownerID, id string) (View, error) {
	e, err := m.lookup(ownerID, id)
	if err != nil {
		return View{}, err
	}
	return e.view(), nil
}

// List returns the owner's runs, newest first.
func (m *Manager) List(ownerID string) []View {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]View, 0)
	for _, e := range m.runs {
		if e.owner == ownerID {
			out = append(out, e.view())
		}
	}
	slices.SortFunc(out, func(a, b View) int { return b.CreatedAt.Compare(a.CreatedAt) })
	return out
}

// Decide approves or rejects the exact pending action of a run.
func (m *Manager) Decide(ownerID, id, stepID, digest string, approved bool) error {
	e, err := m.lookup(ownerID, id)
	if err != nil {
		return err
	}
	return e.run.Decide(stepID, digest, approved)
}

// Cancel stops a run.
func (m *Manager) Cancel(ownerID, id string) error {
	e, err := m.lookup(ownerID, id)
	if err != nil {
		return err
	}
	e.run.Cancel()
	return nil
}

// Wait blocks until a run finishes.
func (m *Manager) Wait(ownerID, id string) (View, error) {
	e, err := m.lookup(ownerID, id)
	if err != nil {
		return View{}, err
	}
	e.run.Wait()
	return e.view(), nil
}

// Shutdown cancels every run and rejects new ones.
func (m *Manager) Shutdown() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.closed = true
	for _, e := range m.runs {
		e.run.Cancel()
	}
}
