// Package testhost provides a minimal NodeHost implementation for node
// unit tests.
package testhost

import (
	"context"
	"crypto/tls"
	"net/http"

	"github.com/dracory/nodebase"
	nodestore "github.com/dracory/nodestore"
)

// Host implements nodebase.NodeHost with no-op behavior and configurable
// filesystem policy.
type Host struct {
	Mode  nodebase.FileAccessMode
	Root  string
	Store nodebase.ContextStore
}

// New returns a host with the requested filesystem access mode and root.
func New(mode nodebase.FileAccessMode, root string) *Host {
	return &Host{Mode: mode, Root: root}
}

func (h *Host) Emit(string, string, nodestore.MessageInterface, []string) error { return nil }
func (h *Host) EmitEvent(string, string, string, string, string)                {}
func (h *Host) InjectMessage(string, string, nodestore.MessageInterface) (string, chan nodestore.MessageInterface, error) {
	return "", nil, nil
}
func (h *Host) ResolveResponse(string, nodestore.MessageInterface) error { return nil }
func (h *Host) DiscardPending(string)                                    {}
func (h *Host) LookupNode(string, string) (nodestore.NodeInterface, bool) {
	return nil, false
}
func (h *Host) RunningFlow(string) (nodestore.WorkflowInterface, bool) { return nil, false }
func (h *Host) RunContext(string) context.Context                      { return context.Background() }
func (h *Host) GetOrCreateNodeState(_ string, _ string, factory func() interface{}) interface{} {
	return factory()
}
func (h *Host) ExecuteDownstream(context.Context, string, string, nodestore.WorkflowInterface, nodestore.MessageInterface, []string) {
}
func (h *Host) NodeEnv(string, string, string) (interface{}, bool) { return nil, false }
func (h *Host) ResolvedContextStore() nodebase.ContextStore {
	if h.Store != nil {
		return h.Store
	}
	return nodebase.NewMemoryContextStore()
}
func (h *Host) LoadTLSConfig(string, string) (*tls.Config, error) { return nil, nil }
func (h *Host) FileRootPath() string                              { return h.Root }
func (h *Host) FileAccessMode() nodebase.FileAccessMode           { return h.Mode }
func (h *Host) ExecAllowed() bool                                 { return false }
func (h *Host) SharedHTTPRouter() nodebase.HTTPRouter             { return nil }
func (h *Host) HTTPAuthFunc() func(*http.Request) (string, bool)  { return nil }
func (h *Host) QueueService() nodebase.QueueService               { return nil }

var _ nodebase.NodeHost = (*Host)(nil)
