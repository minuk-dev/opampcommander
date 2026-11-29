package port

import (
	"context"

	"github.com/google/uuid"

	agentmodel "github.com/minuk-dev/opampcommander/pkg/apiserver/domain/agent"
)

// AgentRuntimeScope identifies one namespace incarnation in an installation.
type AgentRuntimeScope struct {
	Namespace       string `json:"namespace"`
	InstallationUID string `json:"installationUid"`
	NamespaceUID    string `json:"namespaceUid"`
}

type agentRuntimeScopeKey struct{}

// WithAgentRuntimeScope is for transport adapters after credential verification.
func WithAgentRuntimeScope(ctx context.Context, scope AgentRuntimeScope) context.Context {
	return context.WithValue(ctx, agentRuntimeScopeKey{}, scope)
}

// AgentRuntimeScopeFromContext returns the verified scope, or zero for legacy transport.
func AgentRuntimeScopeFromContext(ctx context.Context) AgentRuntimeScope {
	scope, _ := ctx.Value(agentRuntimeScopeKey{}).(AgentRuntimeScope)

	return scope
}

// AgentRuntimeQuery describes one bounded page of enrolled Agents.
type AgentRuntimeQuery struct {
	Limit         int
	After         string
	Prefix        string
	ConnectedOnly bool
}

// AgentRuntimeStore applies the verified UID scope in storage.
type AgentRuntimeStore interface {
	VisitRuntimeAgents(
		ctx context.Context, scope AgentRuntimeScope, query AgentRuntimeQuery, visit func(*agentmodel.Agent),
	) error
	GetRuntimeAgent(ctx context.Context, scope AgentRuntimeScope, uid uuid.UUID) (*agentmodel.Agent, error)
}
