package agent

import (
	"context"
	"fmt"

	"github.com/google/uuid"

	v1 "github.com/minuk-dev/opampcommander/api/v1"
	"github.com/minuk-dev/opampcommander/pkg/apiserver/application/helper"
	"github.com/minuk-dev/opampcommander/pkg/apiserver/application/port"
	agentmodel "github.com/minuk-dev/opampcommander/pkg/apiserver/domain/agent"
)

// RuntimeReader exposes the bounded Agent projection without legacy management fields.
type RuntimeReader struct {
	store  port.AgentRuntimeStore
	mapper *helper.Mapper
}

// NewRuntimeReader builds the read-only Fleet use case.
func NewRuntimeReader(store port.AgentRuntimeStore) *RuntimeReader {
	return &RuntimeReader{store: store, mapper: helper.NewMapper(nil, 0)}
}

// List returns only records within the verified durable scope.
func (r *RuntimeReader) List(
	ctx context.Context, scope port.AgentRuntimeScope, query port.AgentRuntimeQuery,
) ([]v1.RuntimeAgent, error) {
	items := make([]v1.RuntimeAgent, 0, query.Limit)

	err := r.store.VisitRuntimeAgents(ctx, scope, query, func(agent *agentmodel.Agent) {
		items = append(items, r.mapper.MapRuntimeAgent(agent, false))
	})
	if err != nil {
		return nil, fmt.Errorf("list runtime agents: %w", err)
	}

	return items, nil
}

// Get returns a single enrolled Agent and the attributes needed for selector matching.
func (r *RuntimeReader) Get(ctx context.Context, scope port.AgentRuntimeScope, uid uuid.UUID) (v1.RuntimeAgent, error) {
	agent, err := r.store.GetRuntimeAgent(ctx, scope, uid)
	if err != nil {
		return v1.RuntimeAgent{}, fmt.Errorf("get runtime agent: %w", err)
	}

	return r.mapper.MapRuntimeAgent(agent, true), nil
}
