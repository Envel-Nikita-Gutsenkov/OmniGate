//go:build !private

package main

import (
	"private-gateway/internal/config"
	"private-gateway/internal/core"
	"private-gateway/internal/modules"
)

// registerLocalPlugins is the no-op hook for public builds. Private plugins
// live in plugins_private.go behind the `private` build tag.
func registerLocalPlugins(m *modules.Manager, svc *core.Service, cfg config.Config) {}
