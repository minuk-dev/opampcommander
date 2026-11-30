package mongodb

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"github.com/minuk-dev/opampcommander/pkg/apiserver/adapter/secondary/persistence/mongodb/entity"
	"github.com/minuk-dev/opampcommander/pkg/apiserver/application/port"
	agentmodel "github.com/minuk-dev/opampcommander/pkg/apiserver/domain/agent"
)

const (
	runtimeInstallationField = "metadata.installationUID"
	runtimeNamespaceField    = "metadata.namespaceUID"
	runtimeAgentSortField    = "metadata.instanceUidString"
)

var _ port.AgentRuntimeStore = (*AgentRepository)(nil)

// The BSON schema fixes the paths and operators. Search and cursor values
// are encoded as BSON strings, even when the caller is outside HTTP.
type runtimeAgentFilter struct {
	InstallationUID string                `bson:"metadata.installationUID"`
	NamespaceUID    string                `bson:"metadata.namespaceUID"`
	Namespace       string                `bson:"metadata.namespace"`
	InstanceUID     *bson.Binary          `bson:"metadata.instanceUid,omitempty"`
	UIDRange        *runtimeAgentUIDRange `bson:"metadata.instanceUidString,omitempty"`
	Connected       bool                  `bson:"status.connected,omitempty"`
	Freshness       bson.M                `bson:"$expr,omitempty"`
}

type runtimeAgentUIDRange struct {
	After  string `bson:"$gt,omitempty"`
	Prefix string `bson:"$gte,omitempty"`
	Before string `bson:"$lt,omitempty"`
}

func newRuntimeAgentFilter(scope port.AgentRuntimeScope) runtimeAgentFilter {
	return runtimeAgentFilter{
		InstallationUID: scope.InstallationUID,
		NamespaceUID:    scope.NamespaceUID,
		Namespace:       scope.Namespace,
		InstanceUID:     nil,
		UIDRange:        nil,
		Connected:       false,
		Freshness:       nil,
	}
}

func runtimeAgentProjection() bson.M {
	return bson.M{
		entity.AgentKeyFieldName:                         1,
		runtimeInstallationField:                         1,
		runtimeNamespaceField:                            1,
		"metadata.namespace":                             1,
		"metadata.description":                           1,
		"metadata.capabilities":                          1,
		"spec.remoteConfig.configMap":                    1, // Required to compute the desired hash.
		"status.remoteConfigStatus.lastRemoteConfigHash": 1,
		"status.remoteConfigStatus.lastFailedHash":       1,
		"status.remoteConfigStatus.status":               1,
		"status.remoteConfigStatus.lastFailedAt":         1,
		"status.remoteConfigStatus.lastUpdatedAt":        1,
		"status.componentHealth.healthy":                 1,
		"status.healthReported":                          1,
		"status.connected":                               1,
		"status.connectionType":                          1,
		"status.lastCommunicatedAt":                      1,
	}
}

// VisitRuntimeAgents reads an index-ordered page and releases each record after projection.
func (a *AgentRepository) VisitRuntimeAgents(
	ctx context.Context, scope port.AgentRuntimeScope, query port.AgentRuntimeQuery, visit func(*agentmodel.Agent),
) error {
	filter := newRuntimeAgentFilter(scope)

	if query.After != "" || query.Prefix != "" {
		upper, _ := prefixUpperBound(query.Prefix)
		filter.UIDRange = &runtimeAgentUIDRange{After: query.After, Prefix: query.Prefix, Before: upper}
	}

	if query.ConnectedOnly {
		filter.Connected = true
		filter.Freshness = connectedStalenessExpr()
	}

	cursor, err := a.collection.Find(ctx, filter, options.Find().
		SetSort(bson.D{{Key: runtimeAgentSortField, Value: 1}}).
		SetLimit(int64(query.Limit)).
		SetProjection(runtimeAgentProjection()))
	if err != nil {
		return fmt.Errorf("find scoped agents: %w", err)
	}

	defer func() { _ = cursor.Close(ctx) }()

	for cursor.Next(ctx) {
		var doc entity.Agent

		err := cursor.Decode(&doc)
		if err != nil {
			return fmt.Errorf("decode scoped agent: %w", err)
		}

		visit(doc.ToDomain())
	}

	err = cursor.Err()
	if err != nil {
		return fmt.Errorf("iterate scoped agents: %w", err)
	}

	return nil
}

// GetRuntimeAgent requires both durable UIDs in the same lookup as the Agent identifier.
func (a *AgentRepository) GetRuntimeAgent(
	ctx context.Context, scope port.AgentRuntimeScope, uid uuid.UUID,
) (*agentmodel.Agent, error) {
	filter := newRuntimeAgentFilter(scope)
	filter.InstanceUID = &bson.Binary{Subtype: bson.TypeBinaryUUID, Data: uid[:]}

	var doc entity.Agent

	err := a.collection.FindOne(ctx, filter, options.FindOne().SetProjection(runtimeAgentProjection())).Decode(&doc)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return nil, port.ErrAgentEnrollmentNotFound
	}

	if err != nil {
		return nil, fmt.Errorf("find scoped agent: %w", err)
	}

	return doc.ToDomain(), nil
}
