package modules

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"sort"

	"private-gateway/internal/config"
)

// Plugin describes a locally registered, optional MCP module. It is the
// extension point for modules compiled in through a build tag that are not
// part of the public module set (for example, private demo tools).
type Plugin struct {
	// ID identifies the module and becomes the /<id>/mcp route segment.
	ID string
	// MasterEnabled reports the static config switch for the module.
	MasterEnabled func(cfg config.Config) bool
	// DefaultConfig returns the config shown when nothing is stored yet.
	DefaultConfig func() map[string]any
	// ParseConfig validates and normalizes a stored config map.
	ParseConfig func(in map[string]any) (map[string]any, error)
	// Handler builds the module HTTP endpoint.
	Handler func(m *Manager) http.Handler
	// Test performs admin-side configuration diagnostics.
	Test func(ctx context.Context, m *Manager, st State) (bool, []map[string]any)
}

// RegisterPlugin adds a module to the manager. The ID must be a safe lowercase
// slug, must not collide with a built-in module or public API prefix and must
// be unique.
func (m *Manager) RegisterPlugin(p Plugin) error {
	if p.ID == "" || !shareName.MatchString(p.ID) {
		return fmt.Errorf("%w: invalid plugin id %q", ErrInvalidConfig, p.ID)
	}
	switch p.ID {
	case Browser, Drive, AI, "mcp", "oauth", "vk":
		return fmt.Errorf("%w: plugin id %q is reserved", ErrInvalidConfig, p.ID)
	}
	if p.Handler == nil {
		return fmt.Errorf("%w: plugin %q has no handler", ErrInvalidConfig, p.ID)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.plugins == nil {
		m.plugins = map[string]Plugin{}
	}
	if _, exists := m.plugins[p.ID]; exists {
		return fmt.Errorf("%w: plugin %q already registered", ErrInvalidConfig, p.ID)
	}
	m.plugins[p.ID] = p
	return nil
}

func (m *Manager) plugin(id string) (Plugin, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	p, ok := m.plugins[id]
	return p, ok
}

func (m *Manager) pluginSnapshot() map[string]Plugin {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make(map[string]Plugin, len(m.plugins))
	for id, p := range m.plugins {
		out[id] = p
	}
	return out
}

func (m *Manager) isPlugin(id string) bool {
	_, ok := m.plugin(id)
	return ok
}

func (m *Manager) knownID(id string) bool {
	if id == Browser || id == Drive || id == AI {
		return true
	}
	return m.isPlugin(id)
}

func (m *Manager) pluginIDs() []string {
	plugins := m.pluginSnapshot()
	ids := make([]string, 0, len(plugins))
	for id := range plugins {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return ids
}

// PluginCheck runs the plugin's diagnostics against its current state.
func (m *Manager) PluginCheck(ctx context.Context, id string) (bool, []map[string]any, error) {
	p, ok := m.plugin(id)
	if !ok {
		return false, nil, ErrUnknownModule
	}
	st, err := m.Get(ctx, id)
	if err != nil {
		return false, nil, err
	}
	if p.Test == nil {
		return true, []map[string]any{{"name": "config", "ok": true, "detail": "no plugin diagnostics available"}}, nil
	}
	ok, checks := p.Test(ctx, m, st)
	if checks == nil {
		checks = []map[string]any{}
	}
	return ok, checks, nil
}

// PluginHandlers constructs (once) and returns the HTTP handlers of all
// registered plugins keyed by plugin ID.
func (m *Manager) PluginHandlers() map[string]http.Handler {
	m.handlersOnce.Do(func() {
		plugins := m.pluginSnapshot()
		built := make(map[string]http.Handler, len(plugins))
		for id, p := range plugins {
			built[id] = p.Handler(m)
		}
		m.mu.Lock()
		m.handlers = built
		m.mu.Unlock()
	})
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make(map[string]http.Handler, len(m.handlers))
	for id, h := range m.handlers {
		out[id] = h
	}
	return out
}

// ClosePlugins closes plugin handlers that implement io.Closer. It is intended
// to run once during gateway shutdown.
func (m *Manager) ClosePlugins() {
	m.mu.Lock()
	handlers := m.handlers
	m.handlers = nil
	m.mu.Unlock()
	for _, h := range handlers {
		if c, ok := h.(io.Closer); ok {
			_ = c.Close()
		}
	}
}
