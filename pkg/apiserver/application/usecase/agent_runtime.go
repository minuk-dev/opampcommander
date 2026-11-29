package usecase

import (
	"context"

	"github.com/google/uuid"

	v1 "github.com/minuk-dev/opampcommander/api/v1"
	"github.com/minuk-dev/opampcommander/pkg/apiserver/application/port"
)

// AgentRuntimeReader is the private Fleet read use case.
type AgentRuntimeReader interface {
	List(ctx context.Context, scope port.AgentRuntimeScope, query port.AgentRuntimeQuery) ([]v1.RuntimeAgent, error)
	Get(ctx context.Context, scope port.AgentRuntimeScope, uid uuid.UUID) (v1.RuntimeAgent, error)
}
